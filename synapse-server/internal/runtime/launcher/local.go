package launcher

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Karlsk/synapse-os/internal/core/spi"
)

const (
	// ModeLocal identifies the V1 local subprocess launcher
	// (V2 evolves to "docker" | "gvisor" | "kata" | "worker").
	ModeLocal = "local"
)

// defaultBlockedHostEnvKeys are always stripped from the inherited host
// environment on every subprocess launch (defense-in-depth against callers
// forgetting StripEnvKeys); explicit spec.Env entries still take precedence.
var defaultBlockedHostEnvKeys = []string{
	"SECRET_KEY", "SUPERAGENT_SECRET_KEY", "SYNAPSE_SECRET_KEY_FILE",
	"SUPER_ADMIN_TOKEN", "SYNAPSE_SUPER_ADMIN_TOKEN", "SYNAPSE_PROMETHEUS_TOKEN",
	"DATABASE_URL", "SYNAPSE_PG_DSN", "PGPASSWORD", "PGPASSFILE", "PGUSER",
	"S3_ACCESS_KEY", "S3_SECRET_KEY", "AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN",
	"FEISHU_APP_SECRET", "DINGTALK_CLIENT_SECRET",
	"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_BASE_URL",
	"OPENAI_API_KEY", "OPENAI_BASE_URL", "CODEX_API_KEY",
}

// PathResolver decouples executable path discovery and environment construction
// (implemented by runner.CliPaths) from launcher so there is no package cycle.
type PathResolver interface {
	Find(cli string) (string, bool)
	BuildEnv(base []string, extra map[string]string, strip []string) []string
}

// LocalLauncher implements spi.ProcessLauncher using direct os/exec invocations
// with OS process-group isolation and owner-only (0600) mounted temporary files.
type LocalLauncher struct {
	resolver PathResolver
}

// NewLocalLauncher creates a LocalLauncher using resolver (may be nil to fall
// back to host PATH and basic environment merging).
func NewLocalLauncher(resolver PathResolver) *LocalLauncher {
	return &LocalLauncher{resolver: resolver}
}

// Mode returns ModeLocal ("local").
func (l *LocalLauncher) Mode() string {
	return ModeLocal
}

// Start creates mounted 0600 temp files, resolves ${mount:<Key>} argument
// placeholders, starts the command directly (without a shell wrapper) in its
// own process group, and monitors ctx for cancellation.
func (l *LocalLauncher) Start(ctx context.Context, spec spi.ProcessSpec) (spi.ProcessHandle, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	mounted := make(map[string]string, len(spec.MountFiles))
	created := make([]string, 0, len(spec.MountFiles))
	cleanup := func() {
		for _, p := range created {
			_ = os.Remove(p)
		}
	}

	for _, mf := range spec.MountFiles {
		f, err := os.CreateTemp("", mf.Prefix+"*"+mf.Suffix)
		if err != nil {
			cleanup()
			return nil, fmt.Errorf("create mount file %q: %w", mf.Key, err)
		}
		p := f.Name()
		created = append(created, p)

		// Enforce strict 0600 permissions regardless of caller Mode or umask.
		if err := f.Chmod(0o600); err != nil {
			_ = f.Close()
			cleanup()
			return nil, fmt.Errorf("chmod mount file %q: %w", mf.Key, err)
		}
		if _, err := f.Write(mf.Content); err != nil {
			_ = f.Close()
			cleanup()
			return nil, fmt.Errorf("write mount file %q: %w", mf.Key, err)
		}
		if err := f.Close(); err != nil {
			cleanup()
			return nil, fmt.Errorf("close mount file %q: %w", mf.Key, err)
		}
		mounted[mf.Key] = p
	}

	args := make([]string, len(spec.Args))
	for i, a := range spec.Args {
		args[i] = expandMountPlaceholders(a, mounted)
	}

	bin := spec.Command
	if l.resolver != nil {
		if found, ok := l.resolver.Find(bin); ok {
			bin = found
		}
	}

	stripKeys := make([]string, 0, len(defaultBlockedHostEnvKeys)+len(spec.StripEnvKeys))
	stripKeys = append(stripKeys, defaultBlockedHostEnvKeys...)
	stripKeys = append(stripKeys, spec.StripEnvKeys...)

	cmd := exec.Command(bin, args...)
	cmd.Dir = spec.WorkDir
	if l.resolver != nil {
		cmd.Env = l.resolver.BuildEnv(os.Environ(), spec.Env, stripKeys)
	} else {
		cmd.Env = mergeEnv(os.Environ(), spec.Env, stripKeys)
	}
	setProcGroup(cmd)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		cleanup()
		return nil, fmt.Errorf("open stdin pipe: %w", err)
	}

	// Use explicit os.Pipe pairs for stdout/stderr instead of cmd.StdoutPipe /
	// cmd.StderrPipe so cmd.Wait() never closes caller-owned read descriptors while
	// concurrent readers (e.g. ClaudeWarmPool, McpClient, Terminate) are still draining.
	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		cleanup()
		return nil, fmt.Errorf("open stdout pipe: %w", err)
	}
	cmd.Stdout = stdoutW

	var stderrR, stderrW *os.File
	switch {
	case spec.MergeStderr:
		cmd.Stderr = stdoutW
	case spec.DiscardStderr:
		cmd.Stderr = io.Discard
	default:
		stderrR, stderrW, err = os.Pipe()
		if err != nil {
			_ = stdoutR.Close()
			_ = stdoutW.Close()
			cleanup()
			return nil, fmt.Errorf("open stderr pipe: %w", err)
		}
		cmd.Stderr = stderrW
	}

	if err := cmd.Start(); err != nil {
		_ = stdoutR.Close()
		_ = stdoutW.Close()
		if stderrR != nil {
			_ = stderrR.Close()
			_ = stderrW.Close()
		}
		cleanup()
		return nil, fmt.Errorf("start command %q: %w", spec.Command, err)
	}
	// Close child write ends in parent immediately so EOF reaches readers once
	// the child process group exits.
	_ = stdoutW.Close()
	if stderrW != nil {
		_ = stderrW.Close()
	}

	var stderr io.ReadCloser
	if stderrR != nil {
		stderr = stderrR
	}

	pid := 0
	if cmd.Process != nil {
		pid = cmd.Process.Pid
	}

	h := &localHandle{
		cmd:       cmd,
		pid:       pid,
		stdin:     stdin,
		stdout:    stdoutR,
		stderr:    stderr,
		tempFiles: created,
		done:      make(chan struct{}),
	}

	// Terminate the entire process group immediately if ctx cancels before Wait completes.
	go func() {
		select {
		case <-ctx.Done():
			_ = h.Kill()
		case <-h.done:
		}
	}()

	return h, nil
}

type localHandle struct {
	cmd       *exec.Cmd
	pid       int
	stdin     io.WriteCloser
	stdout    io.ReadCloser
	stderr    io.ReadCloser
	tempFiles []string

	done      chan struct{}
	exited    atomic.Bool
	waitOnce  sync.Once
	exitCode  int
	waitErr   error
	stdinOnce sync.Once
	closeOnce sync.Once
}

func (h *localHandle) Stdin() io.WriteCloser { return h.stdin }
func (h *localHandle) Stdout() io.ReadCloser { return h.stdout }
func (h *localHandle) Stderr() io.ReadCloser { return h.stderr }

func (h *localHandle) alive() bool {
	return !h.exited.Load() && h.pid > 0
}

func (h *localHandle) closeStdin() {
	h.stdinOnce.Do(func() {
		if h.stdin != nil {
			_ = h.stdin.Close()
		}
	})
}

func (h *localHandle) Wait() (int, error) {
	h.waitOnce.Do(func() {
		defer close(h.done)
		err := h.cmd.Wait()
		h.exited.Store(true)
		if err != nil {
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) {
				h.exitCode = exitErr.ExitCode()
			} else {
				h.exitCode = -1
			}
			h.waitErr = err
			return
		}
		h.exitCode = 0
	})
	return h.exitCode, h.waitErr
}

// Terminate performs graceful shutdown: close stdin -> SIGTERM(-pgid) -> wait up to grace -> SIGKILL(-pgid).
func (h *localHandle) Terminate(grace time.Duration) error {
	h.closeStdin()
	if !h.alive() {
		return nil
	}
	if grace <= 0 {
		err := h.Kill()
		go func() { _, _ = h.Wait() }()
		return err
	}
	_ = terminateProcGroup(h.pid)
	go func() { _, _ = h.Wait() }()

	timer := time.NewTimer(grace)
	defer timer.Stop()
	select {
	case <-h.done:
		return nil
	case <-timer.C:
		return h.Kill()
	}
}

// Kill immediately sends SIGKILL to the entire process group while alive.
func (h *localHandle) Kill() error {
	if !h.alive() {
		return nil
	}
	return killProcGroup(h.pid)
}

// Close idempotently closes stdin, stdout/stderr read pipes, and removes all
// mounted 0600 temporary files.
func (h *localHandle) Close() error {
	h.closeOnce.Do(func() {
		h.closeStdin()
		if h.stdout != nil {
			_ = h.stdout.Close()
		}
		if h.stderr != nil {
			_ = h.stderr.Close()
		}
		for _, p := range h.tempFiles {
			_ = os.Remove(p)
		}
	})
	return nil
}

func expandMountPlaceholders(arg string, mounted map[string]string) string {
	if len(mounted) == 0 || !strings.Contains(arg, "${mount:") {
		return arg
	}
	out := arg
	for key, path := range mounted {
		out = strings.ReplaceAll(out, "${mount:"+key+"}", path)
	}
	return out
}

func mergeEnv(base []string, extra map[string]string, strip []string) []string {
	stripSet := make(map[string]struct{}, len(strip))
	for _, k := range strip {
		stripSet[k] = struct{}{}
	}
	envMap := make(map[string]string, len(base)+len(extra))
	order := make([]string, 0, len(base)+len(extra))
	for _, kv := range base {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		if _, drop := stripSet[k]; drop {
			continue
		}
		if _, seen := envMap[k]; !seen {
			order = append(order, k)
		}
		envMap[k] = v
	}
	for k, v := range extra {
		if _, seen := envMap[k]; !seen {
			order = append(order, k)
		}
		envMap[k] = v
	}
	out := make([]string, 0, len(order))
	for _, k := range order {
		out = append(out, k+"="+envMap[k])
	}
	return out
}
