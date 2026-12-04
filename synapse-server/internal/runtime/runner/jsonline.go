package runner

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Karlsk/synapse-os/internal/core/apperror"
	"github.com/Karlsk/synapse-os/internal/core/model"
	"github.com/Karlsk/synapse-os/internal/core/spi"
	"github.com/Karlsk/synapse-os/internal/core/tenant"
	"github.com/Karlsk/synapse-os/internal/runtime/launcher"
)

var defaultStderrIgnoreSubstrs = []string{
	"NODE_TLS_REJECT_UNAUTHORIZED",
	"--trace-warnings",
}

// JSONLineAdapter defines the extension hooks required by any NDJSON CLI engine
// running on top of JSONLineRunner.
type JSONLineAdapter interface {
	Type() model.AgentType
	Capabilities() spi.RunnerCapabilities
	Command() string
	Timeout() time.Duration
	Precondition(req model.AgentRunRequest) error
	BuildProcessSpec(req model.AgentRunRequest, resumeID string) (spec spi.ProcessSpec, stdinPayload []byte, err error)
	NewParser() spi.StreamParser
}

// LoggedTokensHook is an optional extension interface for CLIs that write token
// usage to external log files rather than stdout JSONL frames.
type LoggedTokensHook interface {
	BeforeRun(req model.AgentRunRequest) any
	LoggedTokens(req model.AgentRunRequest, before any) []model.TokenUsage
}

// JSONLineRunner is a reusable spi.AgentRunner template for NDJSON CLI engines.
type JSONLineRunner struct {
	adapter  JSONLineAdapter
	launcher spi.ProcessLauncher
}

var _ spi.AgentRunner = (*JSONLineRunner)(nil)

// NewJSONLineRunner constructs a JSONLineRunner combining adapter and l.
func NewJSONLineRunner(adapter JSONLineAdapter, l spi.ProcessLauncher) *JSONLineRunner {
	return &JSONLineRunner{
		adapter:  adapter,
		launcher: l,
	}
}

// Type returns the adapter's AgentType.
func (r *JSONLineRunner) Type() model.AgentType {
	return r.adapter.Type()
}

// Capabilities returns the adapter's declared RunnerCapabilities.
func (r *JSONLineRunner) Capabilities() spi.RunnerCapabilities {
	return r.adapter.Capabilities()
}

// RunChat delegates to Run for stateless NDJSON CLI adapters.
func (r *JSONLineRunner) RunChat(ctx context.Context, req model.AgentRunRequest, sink spi.EventSink) error {
	return r.Run(ctx, req, sink)
}

// Run executes a single NDJSON CLI turn: enforces preconditions, restores/saves
// workspace session IDs, drains stderr concurrently, scans up to 16 MiB lines,
// reports timeouts/non-zero exits, and emits combined token usage on exit.
func (r *JSONLineRunner) Run(ctx context.Context, req model.AgentRunRequest, sink spi.EventSink) error {
	if r.adapter == nil || r.launcher == nil {
		return apperror.InvalidArg("jsonline runner requires non-nil adapter and launcher")
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	var seq int64
	emitEvent := func(ev model.AgentEvent) {
		ev.SessionID = req.SessionID
		ev.Seq = seq
		seq++
		if ev.CreatedAt.IsZero() {
			ev.CreatedAt = time.Now().UTC()
		}
		if sink != nil {
			sink(ev)
		}
	}
	emitError := func(msg string) {
		emitEvent(NewEvent(req.SessionID, seq, model.EventError, msg))
	}

	// 1. Precondition checks (adapter-specific plus fail-closed missing credential default).
	if err := r.adapter.Precondition(req); err != nil {
		emitError(err.Error())
		return nil
	}
	if req.Credential == nil {
		emitError(fmt.Sprintf("还没有配置 %s 的 API Key：请到 Models 页的 API Key 里添加", r.adapter.Type().CLIName()))
		return nil
	}

	// 2. Resume session ID from workspace on follow-up turns.
	resumeID := ""
	if !req.IsFirstTurn() {
		resumeID = r.readSession(req)
	}

	// 3. Optional pre-run snapshot for CLIs reporting usage via external logs.
	var (
		loggedHook LoggedTokensHook
		before     any
	)
	if h, ok := r.adapter.(LoggedTokensHook); ok {
		loggedHook = h
		before = h.BeforeRun(req)
	}

	// 4. Build process spec & optional stdin payload.
	spec, stdinPayload, err := r.adapter.BuildProcessSpec(req, resumeID)
	if err != nil {
		emitError(err.Error())
		return nil
	}

	// 5. Launch subprocess under adapter timeout.
	timeout := r.adapter.Timeout()
	var (
		turnCtx context.Context
		cancel  context.CancelFunc
	)
	if timeout > 0 {
		turnCtx, cancel = context.WithTimeout(ctx, timeout)
	} else {
		turnCtx, cancel = context.WithCancel(ctx)
	}
	defer cancel()

	cmdName := r.adapter.Command()
	if strings.TrimSpace(cmdName) == "" {
		cmdName = spec.Command
	}

	proc, err := r.launcher.Start(turnCtx, spec)
	if err != nil {
		emitError(fmt.Sprintf("Failed to start %s: %v", cmdName, err))
		return nil
	}
	defer func() { _ = proc.Close() }()

	parser := r.adapter.NewParser()
	defer func() {
		var used []model.TokenUsage
		if parser != nil {
			parsedUsage, _ := parser.Usage(ModelOrDefault(req.Model))
			used = append(used, parsedUsage...)
		}
		if loggedHook != nil {
			used = append(used, loggedHook.LoggedTokens(req, before)...)
		}
		EmitTokens(sink, req.SessionID, seq, used)
	}()

	// 6. Drain stderr concurrently BEFORE writing stdin so a large stdin payload
	// can never deadlock against a child filling stderr/stdout pipes.
	tail := launcher.NewRollingTail(launcher.DefaultStderrTailBytes)
	stderrDone := make(chan struct{})
	go func() {
		defer close(stderrDone)
		launcher.DrainStderr(turnCtx, proc.Stderr(), tail, launcher.DrainOptions{
			SessionID:     req.SessionID,
			CLIName:       r.adapter.Type().CLIName(),
			IgnoreSubstrs: defaultStderrIgnoreSubstrs,
		})
	}()

	// 7. Write stdin payload asynchronously and close stdin to signal EOF.
	stdinDone := make(chan error, 1)
	if stdin := proc.Stdin(); stdin != nil {
		go func() {
			var werr error
			if len(stdinPayload) > 0 {
				_, werr = stdin.Write(stdinPayload)
			}
			_ = stdin.Close()
			stdinDone <- werr
		}()
	} else {
		stdinDone <- nil
	}

	// 8. Scan stdout JSONL lines up to 16 MiB.
	concluded := false
	sc := launcher.NewLineScanner(proc.Stdout(), launcher.DefaultScannerMaxLine)
	for sc.Scan() {
		rawLine := sc.Bytes()
		if len(bytes.TrimSpace(rawLine)) == 0 {
			continue
		}
		if parser == nil {
			continue
		}
		parsed, _ := parser.ParseLine(rawLine)
		for _, ev := range parsed {
			if ev.Type == model.EventSystem {
				r.recordSession(req, ev.Payload)
			}
			if ev.Type == model.EventResult || ev.Type == model.EventError {
				concluded = true
			}
			emitEvent(ev)
		}
	}

	scanErr := sc.Err()
	if scanErr != nil && ctx.Err() == nil && !errors.Is(turnCtx.Err(), context.DeadlineExceeded) {
		_ = proc.Kill()
		concluded = true
		if errors.Is(scanErr, bufio.ErrTooLong) {
			emitError(fmt.Sprintf("%s output line exceeded 16 MiB buffer limit", cmdName))
		} else {
			emitError(fmt.Sprintf("%s run failed: %v", cmdName, scanErr))
		}
	} else if parser != nil && ctx.Err() == nil && !errors.Is(turnCtx.Err(), context.DeadlineExceeded) {
		for _, ev := range parser.Finish() {
			if ev.Type == model.EventResult || ev.Type == model.EventError {
				concluded = true
			}
			emitEvent(ev)
		}
	}

	// 9. Join pipe goroutines BEFORE proc.Wait() (os/exec requires pipe reads to
	// complete before Cmd.Wait closes pipe file descriptors).
	<-stderrDone
	stdinErr := <-stdinDone
	exitCode, waitErr := proc.Wait()
	if err := ctx.Err(); err != nil {
		return err
	}
	if errors.Is(turnCtx.Err(), context.DeadlineExceeded) {
		_ = proc.Kill()
		emitError(fmt.Sprintf("%s timed out after %ds", cmdName, int64(timeout/time.Second)))
		return nil
	}
	if waitErr != nil && !concluded {
		why := strings.TrimSpace(tail.String())
		if why != "" {
			emitError(fmt.Sprintf("%s exited with code %d: %s", cmdName, exitCode, why))
		} else {
			emitError(fmt.Sprintf("%s exited with code %d", cmdName, exitCode))
		}
	} else if stdinErr != nil && !concluded {
		emitError(fmt.Sprintf("%s run failed: %v", cmdName, stdinErr))
	}
	return nil
}

func (r *JSONLineRunner) sessionFilePath(req model.AgentRunRequest) (string, error) {
	if strings.TrimSpace(req.WorkspaceDir) == "" || strings.TrimSpace(req.SessionID) == "" {
		return "", apperror.InvalidArg("missing workspace or session id")
	}
	if strings.ContainsAny(req.SessionID, `/\`) || strings.Contains(req.SessionID, "..") {
		return "", apperror.InvalidArg("invalid session id")
	}
	name := r.adapter.Type().CLIName() + "-session-" + req.SessionID
	return tenant.SafeJoin(req.WorkspaceDir, ".superagent", name)
}

func (r *JSONLineRunner) readSession(req model.AgentRunRequest) string {
	path, err := r.sessionFilePath(req)
	if err != nil {
		return ""
	}
	fi, err := os.Lstat(path)
	if err != nil || fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		return ""
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func (r *JSONLineRunner) recordSession(req model.AgentRunRequest, id string) {
	trimmed := strings.TrimSpace(id)
	if trimmed == "" {
		return
	}
	path, err := r.sessionFilePath(req)
	if err != nil {
		return
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	// Re-verify canonical containment now that .superagent exists, then write atomically
	// via temp+rename so a symlink planted at path can never be followed.
	if verified, err := r.sessionFilePath(req); err != nil || verified != path {
		return
	}
	_ = writeFileAtomic(dir, path, []byte(trimmed), 0o600)
}

// CanWrite reports whether req grants write or shell-execution capability
// (SkipPermissions or any of Edit, Write, Bash in AllowedTools).
func CanWrite(req model.AgentRunRequest) bool {
	if req.SkipPermissions {
		return true
	}
	return slices.ContainsFunc(req.AllowedTools, func(tool string) bool {
		return tool == "Edit" || tool == "Write" || tool == "Bash"
	})
}

// BuildPromptWithMemory prepends req.SystemPromptWithMemory() separated by a
// horizontal rule on new conversations (resumeID == ""), or returns req.Prompt
// unchanged when resuming an existing conversation.
func BuildPromptWithMemory(req model.AgentRunRequest, resumeID string) string {
	if strings.TrimSpace(resumeID) != "" {
		return req.Prompt
	}
	sys := strings.TrimSpace(req.SystemPromptWithMemory())
	if sys == "" {
		return req.Prompt
	}
	return sys + "\n\n---\n\n" + req.Prompt
}
