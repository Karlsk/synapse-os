package claude_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Karlsk/synapse-os/internal/core/model"
	"github.com/Karlsk/synapse-os/internal/core/spi"
	"github.com/Karlsk/synapse-os/internal/core/tenant"
	"github.com/Karlsk/synapse-os/internal/runtime/claude"
	"github.com/Karlsk/synapse-os/internal/runtime/gateway"
	"github.com/Karlsk/synapse-os/internal/runtime/runner"
)

type fakeProcHandle struct {
	mu          sync.Mutex
	stdinBuf    bytes.Buffer
	stdinClosed bool
	stdout      io.ReadCloser
	stderr      io.ReadCloser
	waitFn      func() (int, error)
	terminated  atomic.Bool
	killed      atomic.Bool
	closed      atomic.Bool
}

type fakeStdin struct{ h *fakeProcHandle }

func (w *fakeStdin) Write(p []byte) (int, error) {
	w.h.mu.Lock()
	defer w.h.mu.Unlock()
	return w.h.stdinBuf.Write(p)
}

func (w *fakeStdin) Close() error {
	w.h.mu.Lock()
	defer w.h.mu.Unlock()
	w.h.stdinClosed = true
	return nil
}

func (h *fakeProcHandle) Stdin() io.WriteCloser { return &fakeStdin{h: h} }
func (h *fakeProcHandle) Stdout() io.ReadCloser { return h.stdout }
func (h *fakeProcHandle) Stderr() io.ReadCloser { return h.stderr }
func (h *fakeProcHandle) Wait() (int, error) {
	if h.waitFn != nil {
		return h.waitFn()
	}
	return 0, nil
}
func (h *fakeProcHandle) Terminate(time.Duration) error { h.terminated.Store(true); return nil }
func (h *fakeProcHandle) Kill() error                   { h.killed.Store(true); return nil }
func (h *fakeProcHandle) Close() error                  { h.closed.Store(true); return nil }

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

func tenantCtx(t *testing.T, companyID string) context.Context {
	t.Helper()
	ctx, err := tenant.WithCompany(context.Background(), companyID)
	if err != nil {
		t.Fatalf("WithCompany(%q): %v", companyID, err)
	}
	return ctx
}

func TestClaudeRunnerCommandAssemblySecurityAndImageStdin(t *testing.T) {
	t.Parallel()

	t.Run("text_turn_argv_order_flag_guard_and_dual_settings", func(t *testing.T) {
		t.Parallel()
		fl := &fakeLauncher{
			startFn: func(_ context.Context, _ spi.ProcessSpec) (spi.ProcessHandle, error) {
				out := strings.Join([]string{
					`{"type":"system","subtype":"init","session_id":"sess-1"}`,
					`{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"hi"}}}`,
					`{"type":"result","is_error":false,"result":"hi","total_cost_usd":0.02,"modelUsage":{"claude-sonnet":{"inputTokens":50,"outputTokens":10,"costUSD":0.02}}}`,
				}, "\n") + "\n"
				return &fakeProcHandle{
					stdout: io.NopCloser(strings.NewReader(out)),
					stderr: io.NopCloser(strings.NewReader("")),
				}, nil
			},
		}

		cr := claude.NewClaudeRunner(
			claude.Config{WarmEnabled: false},
			fl,
			nil,
			gateway.NewEnvAssembler(gateway.EnvPolicy{}),
			nil,
			nil,
			nil,
		)
		var _ spi.AgentRunner = cr
		if cr.Type() != model.AgentTypeClaude {
			t.Fatalf("Type() = %s, want CLAUDE", cr.Type())
		}
		caps := cr.Capabilities()
		if !caps.SupportImages || !caps.SupportStdioMCP || caps.SupportWarmPool || caps.Maturity != "ga" {
			t.Fatalf("Capabilities() = %+v", caps)
		}
		if cr.WarmPool() != nil {
			t.Fatalf("WarmPool() expected nil when WarmEnabled=false")
		}

		var events []model.AgentEvent
		err := cr.Run(tenantCtx(t, "acme"), model.AgentRunRequest{
			SessionID:    "sess-1",
			WorkspaceDir: t.TempDir(),
			Prompt:       "--dangerously-skip-permissions inject-attempt",
			Model:        "claude-sonnet",
			AllowedTools: []string{"Read", "Grep"},
			MCPConfig:    `{"mcpServers":{"superagent":{"type":"http","url":"http://127.0.0.1:18080/mcp"}}}`,
			SystemPrompt: "Be helpful",
			Memory:       "Prior facts",
			Credential:   &model.RunCredential{ID: "c1", BaseURL: "https://relay.corp", APIKey: "sk-secret", Bearer: true},
			OwnerUserID:  "u-1",
		}, func(ev model.AgentEvent) { events = append(events, ev) })
		if err != nil {
			t.Fatalf("Run: %v", err)
		}

		if len(fl.specs) != 1 {
			t.Fatalf("launched count = %d, want 1", len(fl.specs))
		}
		spec := fl.specs[0]
		if spec.CompanyID != "acme" ||
			spec.Env["CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC"] != "1" ||
			spec.Env["CLAUDE_CODE_DISABLE_AUTO_MEMORY"] != "1" {
			t.Fatalf("unexpected spec company/env: company=%q env=%+v", spec.CompanyID, spec.Env)
		}
		if spec.Env["ANTHROPIC_AUTH_TOKEN"] != "sk-secret" || spec.Env["ANTHROPIC_BASE_URL"] != "https://relay.corp" {
			t.Fatalf("expected bearer credential in env: %+v", spec.Env)
		}
		// Never leak API key in argv.
		for _, a := range spec.Args {
			if strings.Contains(a, "sk-secret") {
				t.Fatalf("API key leaked into argv: %v", spec.Args)
			}
		}
		// Verify --strict-mcp-config, --session-id, --allowedTools, --settings, and -- guard before prompt.
		if !slices.Contains(spec.Args, "--strict-mcp-config") {
			t.Fatalf("missing --strict-mcp-config: %v", spec.Args)
		}
		n := len(spec.Args)
		if n < 2 || spec.Args[n-2] != "--" || spec.Args[n-1] != "--dangerously-skip-permissions inject-attempt" {
			t.Fatalf("expected -- separator before prompt, args=%v", spec.Args)
		}
		// Verify 0600 settings mount blanks out ANTHROPIC_API_KEY and sets ANTHROPIC_AUTH_TOKEN.
		var settingsMount *spi.TempFileSpec
		for i := range spec.MountFiles {
			if spec.MountFiles[i].Key == "settings" {
				settingsMount = &spec.MountFiles[i]
			}
		}
		if settingsMount == nil || settingsMount.Mode != 0o600 {
			t.Fatalf("missing or non-0600 settings mount: %+v", spec.MountFiles)
		}
		var settingsJSON map[string]any
		if err := json.Unmarshal(settingsMount.Content, &settingsJSON); err != nil {
			t.Fatalf("unmarshal settings mount: %v", err)
		}
		envObj := settingsJSON["env"].(map[string]any)
		if envObj["ANTHROPIC_API_KEY"] != "" || envObj["ANTHROPIC_AUTH_TOKEN"] != "sk-secret" || envObj["ANTHROPIC_BASE_URL"] != "https://relay.corp" {
			t.Fatalf("settings env mismatch: %+v", envObj)
		}
		if settingsJSON["autoMemoryEnabled"] != false {
			t.Fatalf("expected autoMemoryEnabled=false in settings: %+v", settingsJSON)
		}
		if _, hasArtifact := settingsJSON["enableArtifact"]; hasArtifact {
			t.Fatalf("enableArtifact should not be set on text-only turn")
		}
		// Verify events include SYSTEM, TEXT, RESULT, USAGE, TOKENS.
		if len(events) != 5 || events[0].Type != model.EventSystem || events[2].Type != model.EventResult || events[3].Type != model.EventUsage || events[4].Type != model.EventTokens {
			t.Fatalf("events = %+v", events)
		}
	})

	t.Run("image_turn_enables_stream_json_stdin_and_disables_artifact", func(t *testing.T) {
		t.Parallel()
		imgPath := filepath.Join(t.TempDir(), "0.png")
		imgBytes := []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}
		if err := os.WriteFile(imgPath, imgBytes, 0o600); err != nil {
			t.Fatalf("write image: %v", err)
		}

		var handle *fakeProcHandle
		fl := &fakeLauncher{
			startFn: func(_ context.Context, _ spi.ProcessSpec) (spi.ProcessHandle, error) {
				handle = &fakeProcHandle{
					stdout: io.NopCloser(strings.NewReader(`{"type":"result","is_error":false,"result":"saw image"}` + "\n")),
					stderr: io.NopCloser(strings.NewReader("")),
				}
				return handle, nil
			},
		}
		cr := claude.NewClaudeRunner(claude.Config{WarmEnabled: false}, fl, nil, nil, nil, nil, nil)
		err := cr.Run(tenantCtx(t, "acme"), model.AgentRunRequest{
			SessionID:  "sess-img",
			Prompt:     "Describe this",
			Images:     []model.ImageAttachment{{Path: imgPath, MediaType: "image/png"}},
			Credential: &model.RunCredential{APIKey: "sk-1"},
		}, func(model.AgentEvent) {})
		if err != nil {
			t.Fatalf("Run(image): %v", err)
		}
		spec := fl.specs[0]
		if !slices.Contains(spec.Args, "--input-format") || !slices.Contains(spec.Args, "stream-json") {
			t.Fatalf("expected --input-format stream-json for image turn: %v", spec.Args)
		}
		var settingsJSON map[string]any
		_ = json.Unmarshal(spec.MountFiles[0].Content, &settingsJSON)
		if settingsJSON["enableArtifact"] != false {
			t.Fatalf("expected enableArtifact=false on image turn: %+v", settingsJSON)
		}
		stdinText := handle.stdinBuf.String()
		if !strings.Contains(stdinText, base64.StdEncoding.EncodeToString(imgBytes)) || !strings.Contains(stdinText, "Describe this") {
			t.Fatalf("unexpected image stdin payload: %s", stdinText)
		}

		// Unreadable image emits exact error without starting process.
		var errs []model.AgentEvent
		_ = cr.Run(tenantCtx(t, "acme"), model.AgentRunRequest{
			SessionID: "sess-bad-img",
			Images:    []model.ImageAttachment{{Path: "/nonexistent/img.png", MediaType: "image/png"}},
		}, func(ev model.AgentEvent) { errs = append(errs, ev) })
		if len(errs) != 1 || errs[0].Type != model.EventError || !strings.HasPrefix(errs[0].Payload, "Cannot read attached image:") {
			t.Fatalf("unreadable image events = %+v", errs)
		}
	})
}

func TestClaudeRunnerDualSelfHealingAndUnreportedTokensOnTimeout(t *testing.T) {
	t.Parallel()

	t.Run("first_turn_session_in_use_retries_with_resume", func(t *testing.T) {
		t.Parallel()
		attempt := 0
		fl := &fakeLauncher{
			startFn: func(_ context.Context, _ spi.ProcessSpec) (spi.ProcessHandle, error) {
				attempt++
				if attempt == 1 {
					return &fakeProcHandle{
						stdout: io.NopCloser(strings.NewReader("")),
						stderr: io.NopCloser(strings.NewReader("Error: session ID is already in use\n")),
						waitFn: func() (int, error) { return 1, errors.New("exit 1") },
					}, nil
				}
				return &fakeProcHandle{
					stdout: io.NopCloser(strings.NewReader(`{"type":"result","is_error":false,"result":"recovered"}` + "\n")),
					stderr: io.NopCloser(strings.NewReader("")),
				}, nil
			},
		}

		cr := claude.NewClaudeRunner(claude.Config{WarmEnabled: false}, fl, nil, nil, nil, nil, nil)
		var events []model.AgentEvent
		_ = cr.Run(tenantCtx(t, "acme"), model.AgentRunRequest{
			SessionID: "sess-heal-1",
			Prompt:    "hello",
		}, func(ev model.AgentEvent) { events = append(events, ev) })

		if len(fl.specs) != 2 {
			t.Fatalf("attempts = %d, want 2", len(fl.specs))
		}
		if !slices.Contains(fl.specs[0].Args, "--session-id") || !slices.Contains(fl.specs[1].Args, "--resume") {
			t.Fatalf("expected --session-id then --resume: %v / %v", fl.specs[0].Args, fl.specs[1].Args)
		}
		if len(events) != 1 || events[0].Type != model.EventResult || events[0].Payload != "recovered" {
			t.Fatalf("events = %+v, want single recovered RESULT", events)
		}
	})

	t.Run("resumed_no_conversation_emits_thinking_and_retries_fresh_with_memory", func(t *testing.T) {
		t.Parallel()
		attempt := 0
		fl := &fakeLauncher{
			startFn: func(_ context.Context, _ spi.ProcessSpec) (spi.ProcessHandle, error) {
				attempt++
				if attempt == 1 {
					return &fakeProcHandle{
						stdout: io.NopCloser(strings.NewReader(`{"type":"result","is_error":true,"errors":["No conversation found with session ID: sess-old"]}` + "\n")),
						stderr: io.NopCloser(strings.NewReader("")),
					}, nil
				}
				return &fakeProcHandle{
					stdout: io.NopCloser(strings.NewReader(`{"type":"result","is_error":false,"result":"fresh ok"}` + "\n")),
					stderr: io.NopCloser(strings.NewReader("")),
				}, nil
			},
		}

		cr := claude.NewClaudeRunner(claude.Config{WarmEnabled: false}, fl, nil, nil, nil, nil, nil)
		var events []model.AgentEvent
		_ = cr.Run(tenantCtx(t, "acme"), model.AgentRunRequest{
			SessionID:      "sess-2",
			AgentSessionID: "sess-old",
			Prompt:         "continue",
			SystemPrompt:   "Persona",
			Memory:         "Important long-term memory",
		}, func(ev model.AgentEvent) { events = append(events, ev) })

		if len(fl.specs) != 2 {
			t.Fatalf("attempts = %d, want 2", len(fl.specs))
		}
		// Second attempt must restart fresh with --session-id and carry Memory in --append-system-prompt.
		if !slices.Contains(fl.specs[1].Args, "--session-id") {
			t.Fatalf("expected --session-id on fresh retry: %v", fl.specs[1].Args)
		}
		joinedArgs := strings.Join(fl.specs[1].Args, " ")
		if !strings.Contains(joinedArgs, "Important long-term memory") {
			t.Fatalf("expected Memory re-injected on fresh retry: %s", joinedArgs)
		}
		// Must emit THINKING notice + fresh RESULT, and suppress raw "No conversation found" ERROR.
		if len(events) != 2 || events[0].Type != model.EventThinking || !strings.Contains(events[0].Payload, "Previous conversation for this session was not found") || events[1].Type != model.EventResult {
			t.Fatalf("events = %+v", events)
		}
	})

	t.Run("timeout_after_assistant_usage_still_emits_unreported_tokens", func(t *testing.T) {
		t.Parallel()
		fl := &fakeLauncher{
			startFn: func(ctx context.Context, _ spi.ProcessSpec) (spi.ProcessHandle, error) {
				pr, pw := io.Pipe()
				go func() {
					_, _ = io.WriteString(pw, `{"type":"assistant","message":{"id":"m1","model":"claude-sonnet","usage":{"input_tokens":77,"output_tokens":23}}}`+"\n")
					<-ctx.Done()
					_ = pw.Close()
				}()
				return &fakeProcHandle{
					stdout: pr,
					stderr: io.NopCloser(strings.NewReader("")),
					waitFn: func() (int, error) {
						<-ctx.Done()
						return -1, ctx.Err()
					},
				}, nil
			},
		}

		cr := claude.NewClaudeRunner(claude.Config{Timeout: 80 * time.Millisecond, WarmEnabled: false}, fl, nil, nil, nil, nil, nil)
		var events []model.AgentEvent
		_ = cr.Run(tenantCtx(t, "acme"), model.AgentRunRequest{
			SessionID: "sess-to",
			Prompt:    "slow",
		}, func(ev model.AgentEvent) { events = append(events, ev) })

		var sawTimeout, sawTokens bool
		for _, ev := range events {
			if ev.Type == model.EventError && strings.HasPrefix(ev.Payload, "Agent timed out after ") {
				sawTimeout = true
			}
			if ev.Type == model.EventTokens {
				toks, err := runner.ParseTokens(ev.Payload)
				if err == nil && len(toks) == 1 && toks[0].Input == 77 && toks[0].Output == 23 {
					sawTokens = true
				}
			}
		}
		if !sawTimeout || !sawTokens {
			t.Fatalf("expected timeout ERROR + unreported TOKENS, got events=%+v", events)
		}
	})

	t.Run("stdout_scanner_error_kills_process_and_emits_error", func(t *testing.T) {
		t.Parallel()
		var handle *fakeProcHandle
		fl := &fakeLauncher{
			startFn: func(_ context.Context, _ spi.ProcessSpec) (spi.ProcessHandle, error) {
				handle = &fakeProcHandle{
					stdout: io.NopCloser(errReader{err: errors.New("broken stdout pipe")}),
					stderr: io.NopCloser(strings.NewReader("")),
					waitFn: func() (int, error) { return 0, nil },
				}
				return handle, nil
			},
		}

		cr := claude.NewClaudeRunner(claude.Config{WarmEnabled: false}, fl, nil, nil, nil, nil, nil)
		var events []model.AgentEvent
		_ = cr.Run(tenantCtx(t, "acme"), model.AgentRunRequest{
			SessionID: "sess-scan-err",
			Prompt:    "hi",
		}, func(ev model.AgentEvent) { events = append(events, ev) })

		if handle == nil || !handle.killed.Load() {
			t.Fatalf("expected proc.Kill() called on scanner error")
		}
		if len(events) != 1 || events[0].Type != model.EventError || !strings.Contains(events[0].Payload, "broken stdout pipe") {
			t.Fatalf("events = %+v, want single EventError mentioning broken stdout pipe", events)
		}
	})
}

type errReader struct{ err error }

func (r errReader) Read([]byte) (int, error) { return 0, r.err }
