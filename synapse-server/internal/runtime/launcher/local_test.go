//go:build !windows

package launcher_test

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/Karlsk/synapse-os/internal/core/spi"
	"github.com/Karlsk/synapse-os/internal/runtime/launcher"
)

type stubResolver struct {
	findFn     func(cli string) (string, bool)
	buildEnvFn func(base []string, extra map[string]string, strip []string) []string
}

func (s *stubResolver) Find(cli string) (string, bool) {
	if s.findFn != nil {
		return s.findFn(cli)
	}
	return "", false
}

func (s *stubResolver) BuildEnv(base []string, extra map[string]string, strip []string) []string {
	if s.buildEnvFn != nil {
		return s.buildEnvFn(base, extra, strip)
	}
	return base
}

func waitUntilPIDGone(t *testing.T, pid int, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		err := syscall.Kill(pid, 0)
		if errors.Is(err, syscall.ESRCH) {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	err := syscall.Kill(pid, 0)
	t.Fatalf("expected PID %d to be gone (ESRCH), got err=%v", pid, err)
}

func TestLocalLauncherModeAndPreCanceledContext(t *testing.T) {
	t.Parallel()

	l := launcher.NewLocalLauncher(nil)
	var _ spi.ProcessLauncher = l
	if got := l.Mode(); got != launcher.ModeLocal {
		t.Fatalf("Mode() = %q, want %q", got, launcher.ModeLocal)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	h, err := l.Start(ctx, spi.ProcessSpec{
		Command: "/bin/echo",
		Args:    []string{"should-not-run"},
		MountFiles: []spi.TempFileSpec{
			{Key: "cfg", Prefix: "synapse-cancel-test-", Suffix: ".json", Content: []byte(`{"k":"v"}`)},
		},
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Start(canceled ctx) err = %v, want context.Canceled", err)
	}
	if h != nil {
		t.Fatalf("expected nil handle on canceled context")
	}
}

func TestLocalLauncherKillsGrandchildProcessGroupOnCancel(t *testing.T) {
	t.Parallel()

	// Write a tiny helper script to avoid any shell-wrapper confusion in production code.
	script := filepath.Join(t.TempDir(), "spawn_grandchild.sh")
	body := "#!/bin/sh\nsleep 60 &\nchild_pid=$!\necho \"$$ $child_pid\"\nwait $child_pid\n"
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatalf("write script: %v", err)
	}

	l := launcher.NewLocalLauncher(nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	h, err := l.Start(ctx, spi.ProcessSpec{
		Command: script,
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer h.Close()

	sc := bufio.NewScanner(h.Stdout())
	if !sc.Scan() {
		t.Fatalf("failed to read child/grandchild PIDs: %v", sc.Err())
	}
	parts := strings.Fields(sc.Text())
	if len(parts) != 2 {
		t.Fatalf("unexpected PID line: %q", sc.Text())
	}
	childPID, err := strconv.Atoi(parts[0])
	if err != nil {
		t.Fatalf("parse child PID: %v", err)
	}
	grandchildPID, err := strconv.Atoi(parts[1])
	if err != nil {
		t.Fatalf("parse grandchild PID: %v", err)
	}

	// Cancel context -> entire process group (-pgid) must be killed.
	cancel()
	_, _ = h.Wait()

	waitUntilPIDGone(t, childPID, 3*time.Second)
	waitUntilPIDGone(t, grandchildPID, 3*time.Second)
}

func TestLocalLauncherTerminateGracefulAndForceKillFallback(t *testing.T) {
	t.Parallel()

	l := launcher.NewLocalLauncher(nil)

	t.Run("exits_within_grace_on_SIGTERM", func(t *testing.T) {
		t.Parallel()
		script := filepath.Join(t.TempDir(), "graceful.sh")
		body := "#!/bin/sh\ntrap 'exit 0' TERM\necho ready\nwhile true; do sleep 1; done\n"
		if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
			t.Fatalf("write script: %v", err)
		}

		h, err := l.Start(context.Background(), spi.ProcessSpec{Command: script})
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
		defer h.Close()

		sc := bufio.NewScanner(h.Stdout())
		if !sc.Scan() || sc.Text() != "ready" {
			t.Fatalf("expected ready line, got %q (err=%v)", sc.Text(), sc.Err())
		}

		start := time.Now()
		if err := h.Terminate(3 * time.Second); err != nil {
			t.Fatalf("Terminate: %v", err)
		}
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Fatalf("graceful Terminate took %v, expected prompt exit", elapsed)
		}
		code, err := h.Wait()
		if err != nil || code != 0 {
			t.Fatalf("Wait() = (%d, %v), want (0, nil)", code, err)
		}
	})

	t.Run("falls_back_to_SIGKILL_when_SIGTERM_ignored", func(t *testing.T) {
		t.Parallel()
		script := filepath.Join(t.TempDir(), "stubborn.sh")
		body := "#!/bin/sh\ntrap '' TERM\nsleep 60 &\ngc=$!\necho \"ready $gc\"\nwhile true; do sleep 1; done\n"
		if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
			t.Fatalf("write script: %v", err)
		}

		h, err := l.Start(context.Background(), spi.ProcessSpec{Command: script})
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
		defer h.Close()

		sc := bufio.NewScanner(h.Stdout())
		if !sc.Scan() {
			t.Fatalf("read ready line: %v", sc.Err())
		}
		fields := strings.Fields(sc.Text())
		if len(fields) != 2 || fields[0] != "ready" {
			t.Fatalf("unexpected ready line: %q", sc.Text())
		}
		gcPID, err := strconv.Atoi(fields[1])
		if err != nil {
			t.Fatalf("parse grandchild pid: %v", err)
		}

		if err := h.Terminate(150 * time.Millisecond); err != nil {
			t.Fatalf("Terminate: %v", err)
		}
		_, waitErr := h.Wait()
		if waitErr == nil {
			t.Fatalf("expected non-nil wait error after SIGKILL")
		}
		waitUntilPIDGone(t, gcPID, 3*time.Second)

		// Post-exit Kill and Terminate must be safe no-ops.
		if err := h.Kill(); err != nil {
			t.Fatalf("post-exit Kill() = %v, want nil", err)
		}
		if err := h.Terminate(10 * time.Millisecond); err != nil {
			t.Fatalf("post-exit Terminate() = %v, want nil", err)
		}
	})
}

func TestLocalLauncherMountFiles0600ReplacementAndCleanup(t *testing.T) {
	t.Parallel()

	// Script prints resolved path, octal mode, and file contents.
	script := filepath.Join(t.TempDir(), "inspect_mount.sh")
	body := "#!/bin/sh\npath=\"$1\"\necho \"$path\"\ncat \"$path\"\necho \"\"\n"
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatalf("write script: %v", err)
	}

	l := launcher.NewLocalLauncher(nil)
	h, err := l.Start(context.Background(), spi.ProcessSpec{
		Command: script,
		Args:    []string{"${mount:settings}", "${mount:unknown}"},
		MountFiles: []spi.TempFileSpec{
			{
				Key:     "settings",
				Prefix:  "superagent-settings-",
				Suffix:  ".json",
				Content: []byte(`{"apiKey":"secret-value"}`),
				Mode:    0o644, // must be strictly enforced down to 0600
			},
		},
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}

	out, err := io.ReadAll(h.Stdout())
	if err != nil {
		t.Fatalf("read stdout: %v", err)
	}
	code, err := h.Wait()
	if err != nil || code != 0 {
		t.Fatalf("Wait() = (%d, %v), want (0, nil)", code, err)
	}

	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) < 2 {
		t.Fatalf("unexpected stdout: %q", string(out))
	}
	mountedPath := lines[0]
	if !strings.HasSuffix(mountedPath, ".json") {
		t.Fatalf("mountedPath = %q, want .json suffix", mountedPath)
	}
	if lines[1] != `{"apiKey":"secret-value"}` {
		t.Fatalf("mounted content = %q, want JSON content", lines[1])
	}

	// Verify file exists with strict 0600 before Close().
	info, err := os.Stat(mountedPath)
	if err != nil {
		t.Fatalf("stat mounted file before Close: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("mounted file perm = %04o, want 0600", perm)
	}

	// Idempotent Close() deletes mounted file.
	if err := h.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	if err := h.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if _, err := os.Stat(mountedPath); !os.IsNotExist(err) {
		t.Fatalf("expected mounted file %q to be deleted after Close, stat err=%v", mountedPath, err)
	}
}

func TestLocalLauncherStartFailureRollsBackMountFiles(t *testing.T) {
	t.Parallel()

	l := launcher.NewLocalLauncher(nil)
	prefix := "synapse-rollback-check-" + strconv.FormatInt(time.Now().UnixNano(), 10) + "-"
	_, err := l.Start(context.Background(), spi.ProcessSpec{
		Command: "/nonexistent/binary/path/definitely-missing",
		Args:    []string{"${mount:cfg}"},
		MountFiles: []spi.TempFileSpec{
			{Key: "cfg", Prefix: prefix, Suffix: ".json", Content: []byte(`{}`)},
		},
	})
	if err == nil {
		t.Fatalf("expected Start error for missing binary")
	}

	matches, globErr := filepath.Glob(filepath.Join(os.TempDir(), prefix+"*.json"))
	if globErr != nil {
		t.Fatalf("glob temp dir: %v", globErr)
	}
	if len(matches) != 0 {
		t.Fatalf("expected temp mount files rolled back, found: %v", matches)
	}
}

func TestLocalLauncherStderrModesEnvAndConcurrentWaitClose(t *testing.T) {
	// Not parallel: mutates process env via t.Setenv to verify StripEnvKeys.

	script := filepath.Join(t.TempDir(), "io_env.sh")
	body := "#!/bin/sh\necho \"OUT:$FOO:$STRIP_ME:$SECRET_KEY:$SYNAPSE_PG_DSN:$ANTHROPIC_API_KEY\"\necho \"ERR_LINE\" >&2\n"
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatalf("write script: %v", err)
	}

	t.Setenv("STRIP_ME", "should-be-removed")
	t.Setenv("SECRET_KEY", "host-kek-must-not-leak")
	t.Setenv("SYNAPSE_PG_DSN", "postgres://secret@db/synapse")
	t.Setenv("ANTHROPIC_API_KEY", "host-anthropic-must-not-leak")

	// 1. MergeStderr + fallback mergeEnv (resolver == nil): platform secrets must be stripped by default
	l := launcher.NewLocalLauncher(nil)
	h, err := l.Start(context.Background(), spi.ProcessSpec{
		Command:      script,
		Env:          map[string]string{"FOO": "bar"},
		StripEnvKeys: []string{"STRIP_ME"},
		MergeStderr:  true,
	})
	if err != nil {
		t.Fatalf("Start MergeStderr: %v", err)
	}
	if h.Stderr() != nil {
		t.Fatalf("expected nil Stderr() when MergeStderr=true")
	}
	merged, err := io.ReadAll(h.Stdout())
	if err != nil {
		t.Fatalf("read merged stdout: %v", err)
	}
	if !strings.Contains(string(merged), "OUT:bar::::") || !strings.Contains(string(merged), "ERR_LINE") {
		t.Fatalf("unexpected merged output (platform secrets must be stripped): %q", string(merged))
	}

	// Concurrent Wait and Close must be race-free and idempotent.
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			code, werr := h.Wait()
			if werr != nil || code != 0 {
				t.Errorf("concurrent Wait() = (%d, %v), want (0, nil)", code, werr)
			}
		}()
	}
	wg.Wait()
	if err := h.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// 2. DiscardStderr + PathResolver Find & BuildEnv delegation
	var buildEnvCalled bool
	rl := launcher.NewLocalLauncher(&stubResolver{
		findFn: func(cli string) (string, bool) {
			if cli == "my-tool" {
				return script, true
			}
			return "", false
		},
		buildEnvFn: func(base []string, extra map[string]string, strip []string) []string {
			buildEnvCalled = true
			return []string{"FOO=from-resolver"}
		},
	})
	h2, err := rl.Start(context.Background(), spi.ProcessSpec{
		Command:       "my-tool",
		DiscardStderr: true,
	})
	if err != nil {
		t.Fatalf("Start DiscardStderr: %v", err)
	}
	defer h2.Close()
	if !buildEnvCalled {
		t.Fatalf("expected resolver.BuildEnv to be called")
	}
	if h2.Stderr() != nil {
		t.Fatalf("expected nil Stderr() when DiscardStderr=true")
	}
	out2, err := io.ReadAll(h2.Stdout())
	if err != nil {
		t.Fatalf("read stdout2: %v", err)
	}
	if strings.Contains(string(out2), "ERR_LINE") || !strings.Contains(string(out2), "OUT:from-resolver:") {
		t.Fatalf("unexpected output2: %q", string(out2))
	}
	if code, err := h2.Wait(); err != nil || code != 0 {
		t.Fatalf("Wait2 = (%d, %v), want (0, nil)", code, err)
	}
}
