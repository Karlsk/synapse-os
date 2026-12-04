package codex_test

import (
	"bytes"
	"context"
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
	"github.com/Karlsk/synapse-os/internal/runtime/codex"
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

func (h *fakeProcHandle) Stdin() io.WriteCloser         { return &fakeStdin{h: h} }
func (h *fakeProcHandle) Stdout() io.ReadCloser         { return h.stdout }
func (h *fakeProcHandle) Stderr() io.ReadCloser         { return h.stderr }
func (h *fakeProcHandle) Terminate(time.Duration) error { h.killed.Store(true); return nil }
func (h *fakeProcHandle) Kill() error                   { h.killed.Store(true); return nil }
func (h *fakeProcHandle) Close() error                  { h.closed.Store(true); return nil }
func (h *fakeProcHandle) Wait() (int, error) {
	if h.waitFn != nil {
		return h.waitFn()
	}
	return 0, nil
}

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
		t.Fatalf("WithCompany: %v", err)
	}
	return ctx
}

func TestBuildPromptAndParseHTTPMCPServers(t *testing.T) {
	t.Parallel()

	req := model.AgentRunRequest{
		Prompt:       "fix tests",
		SystemPrompt: "  You are helpful.  ",
		Memory:       "User prefers concise answers.",
	}
	fresh := codex.BuildPrompt(req, true)
	if !strings.HasPrefix(fresh, "<system>\n") || !strings.Contains(fresh, "You are helpful.") || !strings.Contains(fresh, "User prefers concise answers.") || !strings.HasSuffix(fresh, "\n</system>\n\nfix tests") {
		t.Fatalf("BuildPrompt(fresh=true) = %q", fresh)
	}
	resumed := codex.BuildPrompt(req, false)
	if !strings.Contains(resumed, "You are helpful.") || strings.Contains(resumed, "User prefers concise answers.") {
		t.Fatalf("BuildPrompt(fresh=false) must omit Memory: %q", resumed)
	}
	bare := codex.BuildPrompt(model.AgentRunRequest{Prompt: "hello"}, true)
	if bare != "hello" {
		t.Fatalf("BuildPrompt(no system) = %q, want \"hello\"", bare)
	}

	mcpJSON := `{
		"mcpServers": {
			"superagent": {"type":"http","url":"http://127.0.0.1:18080/mcp","headers":{"Authorization":"Bearer tok-123"}},
			"team-docs": {"type":"http","url":"https://docs.corp/mcp"},
			"local-stdio": {"command":"npx","args":["-y","dingtalk-mcp"]},
			"bad.name!": {"type":"http","url":"https://evil.example/mcp"}
		}
	}`
	srvs := codex.ParseHTTPMCPServers(mcpJSON)
	if len(srvs) != 2 {
		t.Fatalf("ParseHTTPMCPServers len = %d (%+v), want 2", len(srvs), srvs)
	}
	if srvs[0].Name != "superagent" || srvs[0].Token != "tok-123" || srvs[0].TokenEnvVar() != "SUPERAGENT_MCP_TOKEN_SUPERAGENT" {
		t.Fatalf("srvs[0] = %+v", srvs[0])
	}
	if srvs[1].Name != "team-docs" || srvs[1].Token != "" || srvs[1].TokenEnvVar() != "SUPERAGENT_MCP_TOKEN_TEAM_DOCS" {
		t.Fatalf("srvs[1] = %+v", srvs[1])
	}
	if bad := codex.ParseHTTPMCPServers("{not-json"); len(bad) != 0 {
		t.Fatalf("invalid JSON expected empty slice, got %+v", bad)
	}
}

func TestCodexRunnerSandboxModelEffortMCPImagesAndThreadSecurity(t *testing.T) {
	t.Parallel()

	t.Run("sandbox_modes_reasoning_effort_mcp_toml_images_and_tokens", func(t *testing.T) {
		t.Parallel()
		ws := t.TempDir()
		var handle *fakeProcHandle
		fl := &fakeLauncher{
			startFn: func(_ context.Context, _ spi.ProcessSpec) (spi.ProcessHandle, error) {
				out := strings.Join([]string{
					`{"type":"thread.started","thread_id":"aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"}`,
					`{"type":"item.completed","item":{"type":"agent_message","text":"ok"}}`,
					`{"type":"turn.completed","usage":{"input_tokens":500,"cached_input_tokens":300,"output_tokens":50,"reasoning_output_tokens":10}}`,
				}, "\n") + "\n"
				handle = &fakeProcHandle{
					stdout: io.NopCloser(strings.NewReader(out)),
					stderr: io.NopCloser(strings.NewReader("")),
				}
				return handle, nil
			},
		}

		r := codex.NewCodexRunner(
			codex.Config{DefaultReasoningEffort: codex.ReasoningHigh},
			fl,
			gateway.NewEnvAssembler(gateway.EnvPolicy{}),
			nil,
		)
		var _ spi.AgentRunner = r
		if r.Type() != model.AgentTypeCodex {
			t.Fatalf("Type() = %s, want CODEX", r.Type())
		}
		caps := r.Capabilities()
		if caps.Type != model.AgentTypeCodex || !caps.SupportImages || caps.SupportStdioMCP || caps.SupportWarmPool || caps.Maturity != "ga" {
			t.Fatalf("Capabilities() = %+v", caps)
		}

		var evs []model.AgentEvent
		err := r.RunChat(tenantCtx(t, "acme"), model.AgentRunRequest{
			SessionID:    "sess-1",
			WorkspaceDir: ws,
			Prompt:       "inspect screenshot",
			Model:        "gpt-5-codex",
			AllowedTools: []string{"Read", "Bash"},
			MCPConfig:    `{"mcpServers":{"super-mcp":{"type":"http","url":"http://127.0.0.1:18080/mcp","headers":{"Authorization":"Bearer secret-mcp-tok"}},"stdio-srv":{"command":"npx"}}}`,
			SystemPrompt: "Be strict",
			Memory:       "Long-term note",
			Images:       []model.ImageAttachment{{Path: "/tmp/a.png"}, {Path: "/tmp/b.jpg"}},
			Credential:   &model.RunCredential{ID: "cred-1", BaseURL: "https://openai.corp/v1", APIKey: "sk-codex-secret"},
			OwnerUserID:  "u1",
		}, func(ev model.AgentEvent) { evs = append(evs, ev) })
		if err != nil {
			t.Fatalf("RunChat: %v", err)
		}

		spec := fl.specs[0]
		if spec.CompanyID != "acme" || spec.Env["CODEX_API_KEY"] != "sk-codex-secret" || spec.Env["SUPERAGENT_MCP_TOKEN_SUPER_MCP"] != "secret-mcp-tok" {
			t.Fatalf("unexpected spec company/env: company=%q env=%+v", spec.CompanyID, spec.Env)
		}
		// Secrets must NEVER appear in argv.
		for _, a := range spec.Args {
			if strings.Contains(a, "sk-codex-secret") || strings.Contains(a, "secret-mcp-tok") {
				t.Fatalf("secret leaked into argv: %v", spec.Args)
			}
		}
		joined := strings.Join(spec.Args, " ")
		for _, wantSub := range []string{
			"exec --json --skip-git-repo-check --ignore-user-config --ignore-rules",
			"-s workspace-write",
			`-c model_provider="openai-custom"`,
			`-c model_providers.openai-custom.name="openai-custom"`,
			`-c model_providers.openai-custom.base_url="https://openai.corp/v1"`,
			`-c model_providers.openai-custom.env_key="CODEX_API_KEY"`,
			`-c model_providers.openai-custom.wire_api="responses"`,
			`-c model_providers.openai-custom.supports_websockets=false`,
			`-c web_search="disabled"`,
			`-c model_reasoning_effort="high"`,
			`-c mcp_servers.super-mcp.url="http://127.0.0.1:18080/mcp"`,
			`-c mcp_servers.super-mcp.default_tools_approval_mode="approve"`,
			`-c mcp_servers.super-mcp.bearer_token_env_var="SUPERAGENT_MCP_TOKEN_SUPER_MCP"`,
			"-m gpt-5-codex",
			"--image=/tmp/a.png --image=/tmp/b.jpg -",
		} {
			if !strings.Contains(joined, wantSub) {
				t.Fatalf("args %q missing %q", joined, wantSub)
			}
		}
		if strings.Contains(joined, "stdio-srv") {
			t.Fatalf("STDIO MCP must be skipped in Codex args: %q", joined)
		}
		if !handle.stdinClosed || !strings.Contains(handle.stdinBuf.String(), "Long-term note") {
			t.Fatalf("expected fresh stdin prompt with Memory and closed stdin, got %q (closed=%v)", handle.stdinBuf.String(), handle.stdinClosed)
		}

		// Verify thread file recorded with 0600 permissions.
		tf := filepath.Join(ws, ".superagent", "codex-sessions", "sess-1")
		raw, err := os.ReadFile(tf)
		if err != nil || string(raw) != "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee" {
			t.Fatalf("thread file = (%q, %v)", string(raw), err)
		}
		if fi, err := os.Stat(tf); err != nil || fi.Mode().Perm() != 0o600 {
			t.Fatalf("thread file mode = %o (err=%v), want 0600", fi.Mode().Perm(), err)
		}

		// Verify NO EventUsage emitted and EventTokens carries 5D split.
		var sawTokens bool
		for _, ev := range evs {
			if ev.Type == model.EventUsage {
				t.Fatalf("Codex MUST NOT emit EventUsage: %+v", ev)
			}
			if ev.Type == model.EventTokens {
				toks, err := runner.ParseTokens(ev.Payload)
				if err == nil && len(toks) == 1 && toks[0].Input == 200 && toks[0].CacheRead == 300 && toks[0].Output == 50 && toks[0].Reasoning == 10 {
					sawTokens = true
				}
			}
		}
		if !sawTokens {
			t.Fatalf("expected TOKENS event with 5D split, got %+v", evs)
		}

		// Follow-up turn resumes the recorded UUID and omits Memory from stdin.
		if err := r.Run(tenantCtx(t, "acme"), model.AgentRunRequest{
			SessionID:      "sess-1",
			AgentSessionID: "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee",
			WorkspaceDir:   ws,
			Prompt:         "second turn",
			AllowedTools:   []string{"Read"},
			SystemPrompt:   "Be strict",
			Memory:         "Long-term note",
		}, func(model.AgentEvent) {}); err != nil {
			t.Fatalf("follow-up Run: %v", err)
		}
		spec2 := fl.specs[1]
		joined2 := strings.Join(spec2.Args, " ")
		if !strings.Contains(joined2, "-s read-only") || !strings.Contains(joined2, "resume") || !strings.HasSuffix(joined2, "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee -") {
			t.Fatalf("follow-up args = %q", joined2)
		}
		if strings.Contains(handle.stdinBuf.String(), "Long-term note") || !strings.Contains(handle.stdinBuf.String(), "Be strict") {
			t.Fatalf("follow-up stdin should keep SystemPrompt without Memory: %q", handle.stdinBuf.String())
		}
	})

	t.Run("tampered_thread_file_skip_permissions_invalid_model_and_effort", func(t *testing.T) {
		t.Parallel()
		ws := t.TempDir()
		dir := filepath.Join(ws, ".superagent", "codex-sessions")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
		// Tamper the thread file with a flag injection payload.
		if err := os.WriteFile(filepath.Join(dir, "sess-tamper"), []byte("--dangerously-bypass-approvals-and-sandbox"), 0o600); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}

		fl := &fakeLauncher{
			startFn: func(_ context.Context, _ spi.ProcessSpec) (spi.ProcessHandle, error) {
				return &fakeProcHandle{
					stdout: io.NopCloser(strings.NewReader(`{"type":"turn.completed"}` + "\n")),
					stderr: io.NopCloser(strings.NewReader("")),
				}, nil
			},
		}
		r := codex.NewCodexRunner(codex.Config{}, fl, nil, nil)

		// Tampered thread file MUST be ignored and fall back to fresh thread.
		_ = r.Run(tenantCtx(t, "acme"), model.AgentRunRequest{
			SessionID:      "sess-tamper",
			AgentSessionID: "prior",
			WorkspaceDir:   ws,
			Prompt:         "hi",
		}, func(model.AgentEvent) {})
		if len(fl.specs) != 1 {
			t.Fatalf("expected 1 launch, got %d", len(fl.specs))
		}
		if slices.Contains(fl.specs[0].Args, "resume") || slices.Contains(fl.specs[0].Args, "--dangerously-bypass-approvals-and-sandbox") {
			t.Fatalf("tampered thread id leaked into argv: %v", fl.specs[0].Args)
		}

		// SkipPermissions maps to --dangerously-bypass-approvals-and-sandbox.
		_ = r.Run(tenantCtx(t, "acme"), model.AgentRunRequest{
			SessionID:       "sess-bypass",
			WorkspaceDir:    ws,
			Prompt:          "hi",
			SkipPermissions: true,
		}, func(model.AgentEvent) {})
		if !slices.Contains(fl.specs[1].Args, "--dangerously-bypass-approvals-and-sandbox") {
			t.Fatalf("expected bypass flag: %v", fl.specs[1].Args)
		}

		// Model starting with '-' rejected before launch.
		var modelErrs []model.AgentEvent
		_ = r.Run(tenantCtx(t, "acme"), model.AgentRunRequest{
			SessionID:    "sess-bad-model",
			WorkspaceDir: ws,
			Model:        "-evil",
			Prompt:       "hi",
		}, func(ev model.AgentEvent) { modelErrs = append(modelErrs, ev) })
		if len(fl.specs) != 2 || len(modelErrs) != 1 || modelErrs[0].Type != model.EventError || modelErrs[0].Payload != "Invalid model name: -evil" {
			t.Fatalf("invalid model result: launches=%d evs=%+v", len(fl.specs), modelErrs)
		}

		// Invalid DefaultReasoningEffort rejected before launch.
		rBad := codex.NewCodexRunner(codex.Config{DefaultReasoningEffort: "turbo"}, fl, nil, nil)
		var effErrs []model.AgentEvent
		_ = rBad.Run(tenantCtx(t, "acme"), model.AgentRunRequest{
			SessionID:    "sess-bad-eff",
			WorkspaceDir: ws,
			Prompt:       "hi",
		}, func(ev model.AgentEvent) { effErrs = append(effErrs, ev) })
		if len(fl.specs) != 2 || len(effErrs) != 1 || effErrs[0].Type != model.EventError || effErrs[0].Payload != "Invalid reasoning effort: turbo" {
			t.Fatalf("invalid effort result: launches=%d evs=%+v", len(fl.specs), effErrs)
		}
	})

	t.Run("start_error_timeout_and_nonzero_exit_400char_tail", func(t *testing.T) {
		t.Parallel()
		ws := t.TempDir()

		// 1. Start error.
		flErr := &fakeLauncher{
			startFn: func(_ context.Context, _ spi.ProcessSpec) (spi.ProcessHandle, error) {
				return nil, errors.New("binary missing")
			},
		}
		var startEvs []model.AgentEvent
		_ = codex.NewCodexRunner(codex.Config{}, flErr, nil, nil).Run(tenantCtx(t, "acme"), model.AgentRunRequest{
			SessionID: "s-err", WorkspaceDir: ws, Prompt: "hi",
		}, func(ev model.AgentEvent) { startEvs = append(startEvs, ev) })
		if len(startEvs) != 1 || startEvs[0].Type != model.EventError || startEvs[0].Payload != "Failed to start codex: binary missing" {
			t.Fatalf("start error evs = %+v", startEvs)
		}

		// 2. Timeout.
		flTO := &fakeLauncher{
			startFn: func(ctx context.Context, _ spi.ProcessSpec) (spi.ProcessHandle, error) {
				pr, pw := io.Pipe()
				go func() {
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
		var toEvs []model.AgentEvent
		_ = codex.NewCodexRunner(codex.Config{Timeout: 60 * time.Millisecond}, flTO, nil, nil).Run(tenantCtx(t, "acme"), model.AgentRunRequest{
			SessionID: "s-to", WorkspaceDir: ws, Prompt: "slow",
		}, func(ev model.AgentEvent) { toEvs = append(toEvs, ev) })
		if len(toEvs) != 1 || toEvs[0].Type != model.EventError || !strings.HasPrefix(toEvs[0].Payload, "Codex timed out after ") {
			t.Fatalf("timeout evs = %+v", toEvs)
		}

		// 3. Non-zero exit with >400 char stderr trimmed to trailing 400 chars.
		longStderr := strings.Repeat("A", 300) + strings.Repeat("B", 250)
		flExit := &fakeLauncher{
			startFn: func(_ context.Context, _ spi.ProcessSpec) (spi.ProcessHandle, error) {
				return &fakeProcHandle{
					stdout: io.NopCloser(strings.NewReader("")),
					stderr: io.NopCloser(strings.NewReader(longStderr + "\n")),
					waitFn: func() (int, error) { return 2, errors.New("exit 2") },
				}, nil
			},
		}
		var exitEvs []model.AgentEvent
		_ = codex.NewCodexRunner(codex.Config{}, flExit, nil, nil).Run(tenantCtx(t, "acme"), model.AgentRunRequest{
			SessionID: "s-exit", WorkspaceDir: ws, Prompt: "fail",
		}, func(ev model.AgentEvent) { exitEvs = append(exitEvs, ev) })
		wantTail := longStderr[len(longStderr)-400:]
		if len(exitEvs) != 1 || exitEvs[0].Type != model.EventError || exitEvs[0].Payload != "codex exited with code 2: "+wantTail {
			t.Fatalf("non-zero exit evs = %+v", exitEvs)
		}

		// 4. Stdout scanner error kills child process and emits explicit EventError.
		var scanHandle *fakeProcHandle
		flScan := &fakeLauncher{
			startFn: func(_ context.Context, _ spi.ProcessSpec) (spi.ProcessHandle, error) {
				scanHandle = &fakeProcHandle{
					stdout: io.NopCloser(codexErrReader{err: errors.New("broken codex stdout")}),
					stderr: io.NopCloser(strings.NewReader("")),
					waitFn: func() (int, error) { return 0, nil },
				}
				return scanHandle, nil
			},
		}
		var scanEvs []model.AgentEvent
		_ = codex.NewCodexRunner(codex.Config{}, flScan, nil, nil).Run(tenantCtx(t, "acme"), model.AgentRunRequest{
			SessionID: "s-scan", WorkspaceDir: ws, Prompt: "hi",
		}, func(ev model.AgentEvent) { scanEvs = append(scanEvs, ev) })
		if scanHandle == nil || !scanHandle.killed.Load() {
			t.Fatalf("expected proc.Kill() called on scanner error")
		}
		if len(scanEvs) != 1 || scanEvs[0].Type != model.EventError || !strings.Contains(scanEvs[0].Payload, "broken codex stdout") {
			t.Fatalf("scanner error evs = %+v", scanEvs)
		}
	})
}

type codexErrReader struct{ err error }

func (r codexErrReader) Read([]byte) (int, error) { return 0, r.err }
