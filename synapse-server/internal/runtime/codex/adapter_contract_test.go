package codex_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Karlsk/synapse-os/internal/core/model"
	"github.com/Karlsk/synapse-os/internal/core/spi"
	"github.com/Karlsk/synapse-os/internal/runtime/codex"
	"github.com/Karlsk/synapse-os/internal/runtime/gateway"
	"github.com/Karlsk/synapse-os/internal/runtime/runner"
	"github.com/shopspring/decimal"
)

type contractCase struct {
	name          string
	newRunner     func(l spi.ProcessLauncher) spi.AgentRunner
	okOutput      string
	zeroUseOutput string
	waitCancelOut string
}

// verifyRunnerContract asserts all 8 pluggable CLI adapter invariants from
// spec_13 §5.3 against any spi.AgentRunner implementation.
func verifyRunnerContract(t *testing.T, tc contractCase) {
	t.Helper()

	t.Run(tc.name, func(t *testing.T) {
		t.Parallel()
		ws := t.TempDir()

		// 1. Capability self-description.
		noopLauncher := &fakeLauncher{
			startFn: func(_ context.Context, _ spi.ProcessSpec) (spi.ProcessHandle, error) {
				return &fakeProcHandle{
					stdout: io.NopCloser(strings.NewReader(tc.okOutput)),
					stderr: io.NopCloser(strings.NewReader("")),
				}, nil
			},
		}
		ar := tc.newRunner(noopLauncher)
		caps := ar.Capabilities()
		if ar.Type() == "" || caps.Type != ar.Type() {
			t.Fatalf("invariant 1 failed: Type()=%q Capabilities().Type=%q", ar.Type(), caps.Type)
		}
		if !slices.Contains([]string{"ga", "beta", "experimental"}, caps.Maturity) {
			t.Fatalf("invariant 1 failed: invalid Maturity=%q", caps.Maturity)
		}

		// 2, 3, 5, 7, 8: Launcher-only, zero secrets in argv, monotonic Seq & SessionID,
		// non-negative 5D tokens, and interface-only execution via runner.Registry.
		reg := runner.NewRegistry()
		if err := reg.Register(ar); err != nil {
			t.Fatalf("invariant 8 failed: Registry.Register: %v", err)
		}
		resolved, ok := reg.Get(ar.Type())
		if !ok {
			t.Fatalf("invariant 8 failed: Registry.Get(%s) not found", ar.Type())
		}

		var evs []model.AgentEvent
		req := model.AgentRunRequest{
			SessionID:    "contract-sess-1",
			WorkspaceDir: ws,
			Prompt:       "hello",
			Model:        "test-model",
			MCPConfig:    `{"mcpServers":{"superagent":{"type":"http","url":"http://127.0.0.1:18080/mcp","headers":{"Authorization":"Bearer contract-mcp-secret"}}}}`,
			Credential:   &model.RunCredential{ID: "c1", BaseURL: "https://api.example/v1", APIKey: "sk-contract-secret"},
		}
		if err := resolved.Run(tenantCtx(t, "acme"), req, func(ev model.AgentEvent) { evs = append(evs, ev) }); err != nil {
			t.Fatalf("first turn Run: %v", err)
		}
		// Follow-up turn via interface.
		req2 := req
		req2.AgentSessionID = "11111111-2222-3333-4444-555555555555"
		if err := resolved.RunChat(tenantCtx(t, "acme"), req2, func(model.AgentEvent) {}); err != nil {
			t.Fatalf("follow-up RunChat: %v", err)
		}

		if len(noopLauncher.specs) != 2 {
			t.Fatalf("invariant 2 failed: launcher calls=%d, want 2", len(noopLauncher.specs))
		}
		for _, spec := range noopLauncher.specs {
			for _, arg := range spec.Args {
				if strings.Contains(arg, "sk-contract-secret") || strings.Contains(arg, "contract-mcp-secret") {
					t.Fatalf("invariant 3 failed: secret leaked in argv: %v", spec.Args)
				}
			}
		}

		var prevSeq int64 = -1
		var sawTokens bool
		for _, ev := range evs {
			if ev.SessionID != req.SessionID {
				t.Fatalf("invariant 5 failed: ev.SessionID=%q, want %q", ev.SessionID, req.SessionID)
			}
			if ev.Seq <= prevSeq {
				t.Fatalf("invariant 5 failed: non-monotonic Seq %d after %d", ev.Seq, prevSeq)
			}
			prevSeq = ev.Seq
			if ev.Type == model.EventTokens {
				toks, err := runner.ParseTokens(ev.Payload)
				if err != nil || len(toks) == 0 {
					t.Fatalf("invariant 7 failed: invalid TOKENS payload %q (%v)", ev.Payload, err)
				}
				for _, u := range toks {
					if u.Input < 0 || u.CacheRead < 0 || u.CacheWrite < 0 || u.Output < 0 || u.Reasoning < 0 {
						t.Fatalf("invariant 7 failed: negative token count %+v", u)
					}
				}
				sawTokens = true
			}
		}
		if !sawTokens {
			t.Fatalf("invariant 7 failed: expected TOKENS event on non-zero turn, got %+v", evs)
		}

		// 7b: Zero-usage turn MUST NOT emit empty EventTokens.
		zeroLauncher := &fakeLauncher{
			startFn: func(_ context.Context, _ spi.ProcessSpec) (spi.ProcessHandle, error) {
				return &fakeProcHandle{
					stdout: io.NopCloser(strings.NewReader(tc.zeroUseOutput)),
					stderr: io.NopCloser(strings.NewReader("")),
				}, nil
			},
		}
		var zeroEvs []model.AgentEvent
		_ = tc.newRunner(zeroLauncher).Run(tenantCtx(t, "acme"), req, func(ev model.AgentEvent) { zeroEvs = append(zeroEvs, ev) })
		for _, ev := range zeroEvs {
			if ev.Type == model.EventTokens {
				t.Fatalf("invariant 7 failed: zero-usage turn emitted EventTokens: %+v", ev)
			}
		}

		// 4. Context cancellation stops promptly without fake EventResult.
		cancelLauncher := &fakeLauncher{
			startFn: func(ctx context.Context, _ spi.ProcessSpec) (spi.ProcessHandle, error) {
				pr, pw := io.Pipe()
				go func() {
					if tc.waitCancelOut != "" {
						_, _ = io.WriteString(pw, tc.waitCancelOut)
					}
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
		cCtx, cancel := context.WithCancel(tenantCtx(t, "acme"))
		go func() {
			time.Sleep(25 * time.Millisecond)
			cancel()
		}()
		var cancelEvs []model.AgentEvent
		err := tc.newRunner(cancelLauncher).Run(cCtx, req, func(ev model.AgentEvent) { cancelEvs = append(cancelEvs, ev) })
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("invariant 4 failed: Run(canceled) err=%v, want context.Canceled", err)
		}
		for _, ev := range cancelEvs {
			if ev.Type == model.EventResult {
				t.Fatalf("invariant 4 failed: canceled run emitted fake RESULT: %+v", ev)
			}
		}

		// 6. Non-zero exit without RESULT/ERROR emits explicit EventError with code & stderr.
		failLauncher := &fakeLauncher{
			startFn: func(_ context.Context, _ spi.ProcessSpec) (spi.ProcessHandle, error) {
				return &fakeProcHandle{
					stdout: io.NopCloser(strings.NewReader("")),
					stderr: io.NopCloser(strings.NewReader("fatal boom\n")),
					waitFn: func() (int, error) { return 7, errors.New("exit 7") },
				}, nil
			},
		}
		var failEvs []model.AgentEvent
		_ = tc.newRunner(failLauncher).Run(tenantCtx(t, "acme"), req, func(ev model.AgentEvent) { failEvs = append(failEvs, ev) })
		var sawExitErr bool
		for _, ev := range failEvs {
			if ev.Type == model.EventError && strings.Contains(ev.Payload, "7") && strings.Contains(ev.Payload, "fatal boom") {
				sawExitErr = true
			}
		}
		if !sawExitErr {
			t.Fatalf("invariant 6 failed: expected exit-code + stderr EventError, got %+v", failEvs)
		}
	})
}

// stubVendorAdapter demonstrates extending Synapse-OS with a new NDJSON CLI
// (e.g. DeepSeek) atop runner.JSONLineRunner with zero upper-layer changes.
type stubVendorAdapter struct{}

func (a *stubVendorAdapter) Type() model.AgentType { return model.AgentTypeDeepSeek }
func (a *stubVendorAdapter) Capabilities() spi.RunnerCapabilities {
	return spi.RunnerCapabilities{Type: model.AgentTypeDeepSeek, Maturity: "experimental"}
}
func (a *stubVendorAdapter) Command() string                          { return "deepseek" }
func (a *stubVendorAdapter) Timeout() time.Duration                   { return 30 * time.Second }
func (a *stubVendorAdapter) Precondition(model.AgentRunRequest) error { return nil }
func (a *stubVendorAdapter) BuildProcessSpec(req model.AgentRunRequest, resumeID string) (spi.ProcessSpec, []byte, error) {
	args := []string{"run", "--json"}
	if resumeID != "" {
		args = append(args, "--resume", resumeID)
	}
	env := map[string]string{}
	if req.Credential != nil {
		env["DEEPSEEK_API_KEY"] = req.Credential.APIKey
	}
	return spi.ProcessSpec{
		Command: "deepseek",
		Args:    args,
		WorkDir: req.WorkspaceDir,
		Env:     env,
	}, []byte(req.Prompt), nil
}
func (a *stubVendorAdapter) NewParser() spi.StreamParser { return &stubVendorParser{} }

type stubVendorParser struct {
	input  int64
	output int64
}

func (p *stubVendorParser) ParseLine(line []byte) ([]model.AgentEvent, error) {
	var msg struct {
		Type   string `json:"type"`
		Text   string `json:"text"`
		Input  int64  `json:"input"`
		Output int64  `json:"output"`
	}
	if err := json.Unmarshal(line, &msg); err != nil {
		return nil, nil
	}
	switch msg.Type {
	case "init":
		return []model.AgentEvent{{Type: model.EventSystem, Payload: msg.Text}}, nil
	case "done":
		p.input += msg.Input
		p.output += msg.Output
		return []model.AgentEvent{{Type: model.EventResult, Payload: msg.Text}}, nil
	}
	return nil, nil
}
func (p *stubVendorParser) Finish() []model.AgentEvent { return nil }
func (p *stubVendorParser) Usage(fallbackModel string) ([]model.TokenUsage, *decimal.Decimal) {
	return []model.TokenUsage{{Model: runner.ModelOrDefault(fallbackModel), Input: p.input, Output: p.output}}, nil
}

func TestAdapterContract(t *testing.T) {
	t.Parallel()

	verifyRunnerContract(t, contractCase{
		name: "codex_runner",
		newRunner: func(l spi.ProcessLauncher) spi.AgentRunner {
			return codex.NewCodexRunner(codex.Config{}, l, gateway.NewEnvAssembler(gateway.EnvPolicy{}), nil)
		},
		okOutput: strings.Join([]string{
			`{"type":"thread.started","thread_id":"11111111-2222-3333-4444-555555555555"}`,
			`{"type":"item.completed","item":{"type":"agent_message","text":"done"}}`,
			`{"type":"turn.completed","usage":{"input_tokens":100,"cached_input_tokens":20,"output_tokens":30}}`,
		}, "\n") + "\n",
		zeroUseOutput: `{"type":"turn.completed"}` + "\n",
	})

	verifyRunnerContract(t, contractCase{
		name: "stub_vendor_jsonline_adapter",
		newRunner: func(l spi.ProcessLauncher) spi.AgentRunner {
			return runner.NewJSONLineRunner(&stubVendorAdapter{}, l)
		},
		okOutput: strings.Join([]string{
			`{"type":"init","text":"11111111-2222-3333-4444-555555555555"}`,
			`{"type":"done","text":"ok","input":40,"output":12}`,
		}, "\n") + "\n",
		zeroUseOutput: `{"type":"done","text":"ok","input":0,"output":0}` + "\n",
	})
}
