package runner_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Karlsk/synapse-os/internal/core/model"
	"github.com/Karlsk/synapse-os/internal/core/spi"
	"github.com/Karlsk/synapse-os/internal/runtime/launcher"
	"github.com/Karlsk/synapse-os/internal/runtime/runner"
	"github.com/shopspring/decimal"
)

type fakeHandle struct {
	mu          sync.Mutex
	stdinBuf    bytes.Buffer
	stdinClosed bool
	stdout      io.ReadCloser
	stderr      io.ReadCloser
	waitFn      func() (int, error)
	killed      atomic.Bool
	closed      atomic.Bool
}

type bufWriteCloser struct {
	h *fakeHandle
}

func (w *bufWriteCloser) Write(p []byte) (int, error) {
	w.h.mu.Lock()
	defer w.h.mu.Unlock()
	return w.h.stdinBuf.Write(p)
}

func (w *bufWriteCloser) Close() error {
	w.h.mu.Lock()
	defer w.h.mu.Unlock()
	w.h.stdinClosed = true
	return nil
}

func (h *fakeHandle) Stdin() io.WriteCloser { return &bufWriteCloser{h: h} }
func (h *fakeHandle) Stdout() io.ReadCloser { return h.stdout }
func (h *fakeHandle) Stderr() io.ReadCloser { return h.stderr }
func (h *fakeHandle) Wait() (int, error) {
	if h.waitFn != nil {
		return h.waitFn()
	}
	return 0, nil
}
func (h *fakeHandle) Terminate(_ time.Duration) error { h.killed.Store(true); return nil }
func (h *fakeHandle) Kill() error                     { h.killed.Store(true); return nil }
func (h *fakeHandle) Close() error                    { h.closed.Store(true); return nil }

type fakeLauncher struct {
	mu      sync.Mutex
	specs   []spi.ProcessSpec
	startFn func(ctx context.Context, spec spi.ProcessSpec) (spi.ProcessHandle, error)
}

func (f *fakeLauncher) Mode() string { return "fake" }

func (f *fakeLauncher) Start(ctx context.Context, spec spi.ProcessSpec) (spi.ProcessHandle, error) {
	f.mu.Lock()
	f.specs = append(f.specs, spec)
	f.mu.Unlock()
	return f.startFn(ctx, spec)
}

type stubParser struct {
	finishEvents []model.AgentEvent
	usage        []model.TokenUsage
}

func (p *stubParser) ParseLine(line []byte) ([]model.AgentEvent, error) {
	s := strings.TrimSpace(string(line))
	switch {
	case strings.HasPrefix(s, "SYS:"):
		return []model.AgentEvent{{Type: model.EventSystem, Payload: strings.TrimPrefix(s, "SYS:")}}, nil
	case strings.HasPrefix(s, "TXT:"):
		return []model.AgentEvent{{Type: model.EventText, Payload: strings.TrimPrefix(s, "TXT:")}}, nil
	case strings.HasPrefix(s, "RES:"):
		return []model.AgentEvent{{Type: model.EventResult, Payload: strings.TrimPrefix(s, "RES:")}}, nil
	case strings.HasPrefix(s, "ERR:"):
		return []model.AgentEvent{{Type: model.EventError, Payload: strings.TrimPrefix(s, "ERR:")}}, nil
	default:
		return nil, nil
	}
}

func (p *stubParser) Finish() []model.AgentEvent { return p.finishEvents }

func (p *stubParser) Usage(fallbackModel string) ([]model.TokenUsage, *decimal.Decimal) {
	return runner.WithModel(p.usage, fallbackModel), nil
}

type stubAdapter struct {
	typ          model.AgentType
	cmd          string
	timeout      time.Duration
	precondFn    func(req model.AgentRunRequest) error
	buildFn      func(req model.AgentRunRequest, resumeID string) (spi.ProcessSpec, []byte, error)
	parserFn     func() spi.StreamParser
	beforeRunFn  func(req model.AgentRunRequest) any
	loggedToksFn func(req model.AgentRunRequest, before any) []model.TokenUsage
}

func (a *stubAdapter) Type() model.AgentType { return a.typ }
func (a *stubAdapter) Capabilities() spi.RunnerCapabilities {
	return spi.RunnerCapabilities{Type: a.typ, Maturity: "beta"}
}
func (a *stubAdapter) Command() string        { return a.cmd }
func (a *stubAdapter) Timeout() time.Duration { return a.timeout }
func (a *stubAdapter) Precondition(req model.AgentRunRequest) error {
	if a.precondFn != nil {
		return a.precondFn(req)
	}
	return nil
}
func (a *stubAdapter) BuildProcessSpec(req model.AgentRunRequest, resumeID string) (spi.ProcessSpec, []byte, error) {
	if a.buildFn != nil {
		return a.buildFn(req, resumeID)
	}
	return spi.ProcessSpec{Command: a.cmd, WorkDir: req.WorkspaceDir}, []byte(runner.BuildPromptWithMemory(req, resumeID)), nil
}
func (a *stubAdapter) NewParser() spi.StreamParser {
	if a.parserFn != nil {
		return a.parserFn()
	}
	return &stubParser{}
}

type stubLoggedAdapter struct {
	*stubAdapter
}

func (a *stubLoggedAdapter) BeforeRun(req model.AgentRunRequest) any {
	if a.beforeRunFn != nil {
		return a.beforeRunFn(req)
	}
	return nil
}

func (a *stubLoggedAdapter) LoggedTokens(req model.AgentRunRequest, before any) []model.TokenUsage {
	if a.loggedToksFn != nil {
		return a.loggedToksFn(req, before)
	}
	return nil
}

func TestJSONLineHelpersCanWritePromptAndModelOrDefault(t *testing.T) {
	t.Parallel()

	if runner.CanWrite(model.AgentRunRequest{AllowedTools: []string{"Read", "Grep"}}) {
		t.Fatalf("read-only tools must not grant write")
	}
	if !runner.CanWrite(model.AgentRunRequest{SkipPermissions: true}) {
		t.Fatalf("SkipPermissions must grant write")
	}
	for _, tool := range []string{"Edit", "Write", "Bash"} {
		if !runner.CanWrite(model.AgentRunRequest{AllowedTools: []string{"Read", tool}}) {
			t.Fatalf("tool %q must grant write", tool)
		}
	}

	req := model.AgentRunRequest{
		SystemPrompt: "You are an engineer.",
		Memory:       "Remember Go 1.26.",
		Prompt:       "Fix bug",
	}
	first := runner.BuildPromptWithMemory(req, "")
	if !strings.Contains(first, "You are an engineer.") || !strings.Contains(first, "Remember Go 1.26.") || !strings.HasSuffix(first, "\n\n---\n\nFix bug") {
		t.Fatalf("unexpected fresh prompt: %q", first)
	}
	resumed := runner.BuildPromptWithMemory(req, "ext-123")
	if resumed != "Fix bug" {
		t.Fatalf("resumed prompt = %q, want %q", resumed, "Fix bug")
	}

	if got := runner.ModelOrDefault("  "); got != "default" {
		t.Fatalf("ModelOrDefault(blank) = %q, want default", got)
	}
	if got := runner.ModelOrDefault("kimi-k2"); got != "kimi-k2" {
		t.Fatalf("ModelOrDefault(kimi-k2) = %q, want kimi-k2", got)
	}
}

func TestJSONLineRunnerPreconditionAndMissingCredential(t *testing.T) {
	t.Parallel()

	fl := &fakeLauncher{
		startFn: func(_ context.Context, _ spi.ProcessSpec) (spi.ProcessHandle, error) {
			t.Fatalf("launcher.Start must not be called when precondition fails")
			return nil, nil
		},
	}

	// Default missing-credential localized error.
	ad := &stubAdapter{typ: model.AgentTypeKimi, cmd: "kimi", timeout: 5 * time.Second}
	jr := runner.NewJSONLineRunner(ad, fl)
	if jr.Type() != model.AgentTypeKimi || jr.Capabilities().Type != model.AgentTypeKimi {
		t.Fatalf("Type/Capabilities mismatch")
	}

	var events []model.AgentEvent
	err := jr.Run(context.Background(), model.AgentRunRequest{SessionID: "s-1"}, func(ev model.AgentEvent) {
		events = append(events, ev)
	})
	if err != nil {
		t.Fatalf("Run returned unexpected err: %v", err)
	}
	if len(events) != 1 || events[0].Type != model.EventError ||
		events[0].Payload != "还没有配置 kimi 的 API Key：请到 Models 页的 API Key 里添加" {
		t.Fatalf("missing credential events = %+v", events)
	}

	// Custom Precondition error overrides default.
	adCustom := &stubAdapter{
		typ:     model.AgentTypeQwen,
		cmd:     "qwen",
		timeout: 5 * time.Second,
		precondFn: func(_ model.AgentRunRequest) error {
			return errors.New("custom precondition failed")
		},
	}
	events = nil
	_ = runner.NewJSONLineRunner(adCustom, fl).Run(context.Background(), model.AgentRunRequest{
		SessionID:  "s-2",
		Credential: &model.RunCredential{APIKey: "k"},
	}, func(ev model.AgentEvent) {
		events = append(events, ev)
	})
	if len(events) != 1 || events[0].Type != model.EventError || events[0].Payload != "custom precondition failed" {
		t.Fatalf("custom precondition events = %+v", events)
	}
}

func TestJSONLineRunnerFirstTurnResumeSessionAndLoggedTokens(t *testing.T) {
	t.Parallel()

	ws := t.TempDir()
	var seenResumeIDs []string
	var lastHandle *fakeHandle

	ad := &stubLoggedAdapter{
		stubAdapter: &stubAdapter{
			typ:     model.AgentTypeKimi,
			cmd:     "kimi",
			timeout: 5 * time.Second,
			buildFn: func(req model.AgentRunRequest, resumeID string) (spi.ProcessSpec, []byte, error) {
				seenResumeIDs = append(seenResumeIDs, resumeID)
				return spi.ProcessSpec{Command: "kimi", WorkDir: req.WorkspaceDir}, []byte("prompt-payload"), nil
			},
			parserFn: func() spi.StreamParser {
				return &stubParser{
					finishEvents: []model.AgentEvent{{Type: model.EventResult, Payload: "final-answer"}},
					usage:        []model.TokenUsage{{Input: 100, Output: 50}},
				}
			},
			beforeRunFn: func(_ model.AgentRunRequest) any { return int64(42) },
			loggedToksFn: func(_ model.AgentRunRequest, before any) []model.TokenUsage {
				if before.(int64) != 42 {
					t.Errorf("BeforeRun state not passed to LoggedTokens: %v", before)
				}
				return []model.TokenUsage{{Model: "logged-model", Input: 20, Output: 10}}
			},
		},
	}

	fl := &fakeLauncher{
		startFn: func(_ context.Context, _ spi.ProcessSpec) (spi.ProcessHandle, error) {
			lastHandle = &fakeHandle{
				stdout: io.NopCloser(strings.NewReader("SYS:cli-sess-999\nTXT:hello\n")),
				stderr: io.NopCloser(strings.NewReader("")),
			}
			return lastHandle, nil
		},
	}

	jr := runner.NewJSONLineRunner(ad, fl)

	// First turn via RunChat (delegates to Run).
	var events []model.AgentEvent
	req1 := model.AgentRunRequest{
		SessionID:    "sa-sess-1",
		WorkspaceDir: ws,
		Prompt:       "hi",
		Model:        "kimi-k2",
		Credential:   &model.RunCredential{APIKey: "secret"},
	}
	if err := jr.RunChat(context.Background(), req1, func(ev model.AgentEvent) {
		events = append(events, ev)
	}); err != nil {
		t.Fatalf("RunChat first turn: %v", err)
	}

	if len(seenResumeIDs) != 1 || seenResumeIDs[0] != "" {
		t.Fatalf("first turn resumeID = %v, want [\"\"]", seenResumeIDs)
	}
	if !lastHandle.closed.Load() || !lastHandle.stdinClosed || lastHandle.stdinBuf.String() != "prompt-payload" {
		t.Fatalf("expected stdin written+closed and handle closed")
	}

	// Verify session file written with 0600 permissions.
	sessFile := filepath.Join(ws, ".superagent", "kimi-session-sa-sess-1")
	info, err := os.Stat(sessFile)
	if err != nil {
		t.Fatalf("stat session file: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("session file perm = %04o, want 0600", perm)
	}
	rawSess, _ := os.ReadFile(sessFile)
	if strings.TrimSpace(string(rawSess)) != "cli-sess-999" {
		t.Fatalf("session file content = %q, want cli-sess-999", string(rawSess))
	}

	// Verify monotonic Seq, SessionID, and combined TOKENS event.
	if len(events) != 4 {
		t.Fatalf("expected 4 events (SYSTEM, TEXT, RESULT, TOKENS), got %+v", events)
	}
	for i, ev := range events {
		if ev.SessionID != "sa-sess-1" {
			t.Fatalf("event %d SessionID = %q, want sa-sess-1", i, ev.SessionID)
		}
		if i > 0 && ev.Seq <= events[i-1].Seq {
			t.Fatalf("non-monotonic Seq at %d: %d <= %d", i, ev.Seq, events[i-1].Seq)
		}
	}
	if events[3].Type != model.EventTokens {
		t.Fatalf("last event type = %s, want TOKENS", events[3].Type)
	}
	toks, err := runner.ParseTokens(events[3].Payload)
	if err != nil || len(toks) != 2 || toks[0].Model != "kimi-k2" || toks[1].Model != "logged-model" {
		t.Fatalf("parsed combined tokens = (%+v, %v)", toks, err)
	}

	// Follow-up turn (!IsFirstTurn) automatically reads saved resumeID.
	req2 := req1
	req2.AgentSessionID = "cli-sess-999"
	if err := jr.Run(context.Background(), req2, func(_ model.AgentEvent) {}); err != nil {
		t.Fatalf("Run second turn: %v", err)
	}
	if len(seenResumeIDs) != 2 || seenResumeIDs[1] != "cli-sess-999" {
		t.Fatalf("second turn resumeID = %v, want [\"\", \"cli-sess-999\"]", seenResumeIDs)
	}
}

func TestJSONLineRunnerErrorsTimeoutLineOverflowAndCancel(t *testing.T) {
	t.Parallel()

	cred := &model.RunCredential{APIKey: "k"}

	t.Run("nonzero_exit_includes_filtered_stderr_and_emits_tokens", func(t *testing.T) {
		t.Parallel()
		stderr := "(node:1) NODE_TLS_REJECT_UNAUTHORIZED warning\n--trace-warnings ignored\nboom: api failure\n"
		ad := &stubAdapter{
			typ:     model.AgentTypeDeepSeek,
			cmd:     "deepseek",
			timeout: 5 * time.Second,
			parserFn: func() spi.StreamParser {
				return &stubParser{usage: []model.TokenUsage{{Model: "ds", Input: 5}}}
			},
		}
		fl := &fakeLauncher{
			startFn: func(_ context.Context, _ spi.ProcessSpec) (spi.ProcessHandle, error) {
				return &fakeHandle{
					stdout: io.NopCloser(strings.NewReader("")),
					stderr: io.NopCloser(strings.NewReader(stderr)),
					waitFn: func() (int, error) { return 2, errors.New("exit status 2") },
				}, nil
			},
		}
		var events []model.AgentEvent
		_ = runner.NewJSONLineRunner(ad, fl).Run(context.Background(), model.AgentRunRequest{
			SessionID:  "s-err",
			Credential: cred,
		}, func(ev model.AgentEvent) { events = append(events, ev) })

		if len(events) != 2 || events[0].Type != model.EventError || events[1].Type != model.EventTokens {
			t.Fatalf("events = %+v, want [ERROR, TOKENS]", events)
		}
		if events[0].Payload != "deepseek exited with code 2: boom: api failure" {
			t.Fatalf("ERROR payload = %q", events[0].Payload)
		}
	})

	t.Run("oversized_line_kills_process_and_reports_16MiB_limit", func(t *testing.T) {
		t.Parallel()
		var h *fakeHandle
		ad := &stubAdapter{typ: model.AgentTypeQwen, cmd: "qwen", timeout: 5 * time.Second}
		fl := &fakeLauncher{
			startFn: func(_ context.Context, _ spi.ProcessSpec) (spi.ProcessHandle, error) {
				big := strings.Repeat("a", launcher.DefaultScannerMaxLine+1024) + "\n"
				h = &fakeHandle{
					stdout: io.NopCloser(strings.NewReader(big)),
					stderr: io.NopCloser(strings.NewReader("")),
				}
				return h, nil
			},
		}
		var events []model.AgentEvent
		_ = runner.NewJSONLineRunner(ad, fl).Run(context.Background(), model.AgentRunRequest{
			SessionID:  "s-big",
			Credential: cred,
		}, func(ev model.AgentEvent) { events = append(events, ev) })

		if !h.killed.Load() {
			t.Fatalf("expected process killed on >16MiB line")
		}
		if len(events) == 0 || events[0].Type != model.EventError ||
			events[0].Payload != "qwen output line exceeded 16 MiB buffer limit" {
			t.Fatalf("oversized events = %+v", events)
		}
	})

	t.Run("adapter_timeout_emits_timeout_error_and_tokens", func(t *testing.T) {
		t.Parallel()
		ad := &stubAdapter{
			typ:     model.AgentTypeKimi,
			cmd:     "kimi",
			timeout: 80 * time.Millisecond,
			parserFn: func() spi.StreamParser {
				return &stubParser{usage: []model.TokenUsage{{Model: "kimi", Input: 12}}}
			},
		}
		fl := &fakeLauncher{
			startFn: func(ctx context.Context, _ spi.ProcessSpec) (spi.ProcessHandle, error) {
				pr, pw := io.Pipe()
				go func() {
					<-ctx.Done()
					_ = pw.Close()
				}()
				return &fakeHandle{
					stdout: pr,
					stderr: io.NopCloser(strings.NewReader("")),
					waitFn: func() (int, error) {
						<-ctx.Done()
						return -1, ctx.Err()
					},
				}, nil
			},
		}
		var events []model.AgentEvent
		_ = runner.NewJSONLineRunner(ad, fl).Run(context.Background(), model.AgentRunRequest{
			SessionID:  "s-to",
			Credential: cred,
		}, func(ev model.AgentEvent) { events = append(events, ev) })

		if len(events) != 2 || events[0].Type != model.EventError || !strings.HasPrefix(events[0].Payload, "kimi timed out after ") || events[1].Type != model.EventTokens {
			t.Fatalf("timeout events = %+v", events)
		}
	})

	t.Run("caller_cancel_returns_ctx_err_without_spurious_error", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(context.Background())
		ad := &stubAdapter{typ: model.AgentTypeKimi, cmd: "kimi", timeout: 5 * time.Second}
		fl := &fakeLauncher{
			startFn: func(tctx context.Context, _ spi.ProcessSpec) (spi.ProcessHandle, error) {
				pr, pw := io.Pipe()
				go func() {
					<-tctx.Done()
					_ = pw.Close()
				}()
				return &fakeHandle{
					stdout: pr,
					stderr: io.NopCloser(strings.NewReader("")),
					waitFn: func() (int, error) {
						<-tctx.Done()
						return -1, tctx.Err()
					},
				}, nil
			},
		}
		go func() {
			time.Sleep(30 * time.Millisecond)
			cancel()
		}()
		var events []model.AgentEvent
		err := runner.NewJSONLineRunner(ad, fl).Run(ctx, model.AgentRunRequest{
			SessionID:  "s-cancel",
			Credential: cred,
		}, func(ev model.AgentEvent) { events = append(events, ev) })
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Run err = %v, want context.Canceled", err)
		}
		for _, ev := range events {
			if ev.Type == model.EventResult || ev.Type == model.EventError {
				t.Fatalf("unexpected %s event after caller cancel: %+v", ev.Type, ev)
			}
		}
	})

	t.Run("launcher_start_failure_emits_error_event", func(t *testing.T) {
		t.Parallel()
		ad := &stubAdapter{typ: model.AgentTypeKimi, cmd: "kimi", timeout: 5 * time.Second}
		fl := &fakeLauncher{
			startFn: func(_ context.Context, _ spi.ProcessSpec) (spi.ProcessHandle, error) {
				return nil, errors.New("exec not found")
			},
		}
		var events []model.AgentEvent
		_ = runner.NewJSONLineRunner(ad, fl).Run(context.Background(), model.AgentRunRequest{
			SessionID:  "s-start-err",
			Credential: cred,
		}, func(ev model.AgentEvent) { events = append(events, ev) })
		if len(events) != 1 || events[0].Type != model.EventError || !strings.Contains(events[0].Payload, "Failed to start kimi") {
			t.Fatalf("start failure events = %+v", events)
		}
	})
}
