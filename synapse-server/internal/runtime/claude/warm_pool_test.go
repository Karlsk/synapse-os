package claude_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Karlsk/synapse-os/internal/core/apperror"
	"github.com/Karlsk/synapse-os/internal/core/model"
	"github.com/Karlsk/synapse-os/internal/core/spi"
	"github.com/Karlsk/synapse-os/internal/core/tenant"
	"github.com/Karlsk/synapse-os/internal/infra/lifecycle"
	"github.com/Karlsk/synapse-os/internal/infra/obs"
	"github.com/Karlsk/synapse-os/internal/runtime/claude"
	"github.com/Karlsk/synapse-os/internal/runtime/mcp"
	"github.com/Karlsk/synapse-os/internal/runtime/runner"
)

func warmPoolGaugeValue(t *testing.T, m *obs.Metrics) float64 {
	t.Helper()
	families, err := m.Gatherer().Gather()
	if err != nil {
		t.Fatalf("Gather: %v", err)
	}
	for _, mf := range families {
		if mf.GetName() == "superagent_cli_warm_pool_size" {
			if metrics := mf.GetMetric(); len(metrics) > 0 && metrics[0].GetGauge() != nil {
				return metrics[0].GetGauge().GetValue()
			}
		}
	}
	t.Fatalf("superagent_cli_warm_pool_size metric not found")
	return 0
}

type interactiveWarmHandle struct {
	inW        *io.PipeWriter
	outR       *io.PipeReader
	errR       io.ReadCloser
	done       chan struct{}
	terminated atomic.Bool
	closed     atomic.Bool
	closeOnce  sync.Once
}

func newInteractiveWarmHandle(onTurn func(turn int, line string, out io.Writer)) *interactiveWarmHandle {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	h := &interactiveWarmHandle{
		inW:  inW,
		outR: outR,
		errR: io.NopCloser(strings.NewReader("")),
		done: make(chan struct{}),
	}
	go func() {
		defer close(h.done)
		defer outW.Close()
		sc := bufio.NewScanner(inR)
		turn := 0
		for sc.Scan() {
			turn++
			onTurn(turn, sc.Text(), outW)
		}
	}()
	return h
}

func (h *interactiveWarmHandle) Stdin() io.WriteCloser { return h.inW }
func (h *interactiveWarmHandle) Stdout() io.ReadCloser { return h.outR }
func (h *interactiveWarmHandle) Stderr() io.ReadCloser { return h.errR }
func (h *interactiveWarmHandle) Wait() (int, error) {
	<-h.done
	return 0, nil
}
func (h *interactiveWarmHandle) Terminate(time.Duration) error {
	h.terminated.Store(true)
	h.closeOnce.Do(func() { _ = h.inW.Close() })
	<-h.done
	return nil
}
func (h *interactiveWarmHandle) Kill() error {
	h.terminated.Store(true)
	h.closeOnce.Do(func() { _ = h.inW.Close() })
	<-h.done
	return nil
}
func (h *interactiveWarmHandle) Close() error {
	h.closed.Store(true)
	h.closeOnce.Do(func() { _ = h.inW.Close() })
	return nil
}

func TestClaudeWarmPoolTenantIsolationFingerprintStandInAndDifferentialBilling(t *testing.T) {
	t.Parallel()

	grants := mcp.NewMcpGrants("http://127.0.0.1:18080/mcp", 18080, nil, nil)
	metrics, err := obs.NewMetrics("test-warm")
	if err != nil {
		t.Fatalf("NewMetrics: %v", err)
	}

	var starts atomic.Int32
	var standInActiveDuringTurn2 atomic.Bool
	var standingTokenMu sync.Mutex
	var standingToken string

	fl := &fakeLauncher{
		startFn: func(_ context.Context, spec spi.ProcessSpec) (spi.ProcessHandle, error) {
			idx := starts.Add(1)
			// Capture the standing token of process #1 from its mcp-config mount.
			if idx == 1 {
				for _, mf := range spec.MountFiles {
					if mf.Key == "mcp-config" {
						standingTokenMu.Lock()
						standingToken = mcp.TokenIn(string(mf.Content))
						standingTokenMu.Unlock()
					}
				}
			}
			return newInteractiveWarmHandle(func(turn int, _ string, out io.Writer) {
				if idx == 1 && turn == 1 {
					_, _ = fmt.Fprintln(out, `{"type":"system","subtype":"init","session_id":"conv-1"}`)
					_, _ = fmt.Fprintln(out, `{"type":"result","is_error":false,"result":"reply-1","total_cost_usd":0.10,"modelUsage":{"claude-sonnet":{"inputTokens":100,"outputTokens":20,"costUSD":0.10}}}`)
					return
				}
				if idx == 1 && turn == 2 {
					standingTokenMu.Lock()
					st := standingToken
					standingTokenMu.Unlock()
					if g, ok := grants.Find(st); ok && g.MessageID == "msg-2" {
						standInActiveDuringTurn2.Store(true)
					}
					// Cumulative totals: cost 0.35 (delta 0.25), sonnet input 260 (delta 160), haiku unchanged 0.
					_, _ = fmt.Fprintln(out, `{"type":"result","is_error":false,"result":"reply-2","total_cost_usd":0.35,"modelUsage":{"claude-sonnet":{"inputTokens":260,"outputTokens":50,"costUSD":0.35},"claude-haiku":{"inputTokens":0,"outputTokens":0,"costUSD":0}}}`)
					return
				}
				_, _ = fmt.Fprintf(out, "{\"type\":\"result\",\"is_error\":false,\"result\":\"p%d-t%d\"}\n", idx, turn)
			}), nil
		},
	}

	cr := claude.NewClaudeRunner(
		claude.Config{
			WarmEnabled:  true,
			WarmMax:      5,
			WarmIdle:     time.Minute,
			ReapInterval: time.Hour,
			CloseGrace:   200 * time.Millisecond,
		},
		fl,
		grants,
		nil,
		nil,
		metrics,
		nil,
	)
	defer func() { _ = cr.Close() }()

	if !cr.Capabilities().SupportWarmPool {
		t.Fatalf("expected SupportWarmPool=true")
	}

	ctxAcme := tenantCtx(t, "acme")
	ctxGlobex := tenantCtx(t, "globex")

	// Turn 1 (acme, sess-1, grant1).
	g1, err := grants.OpenChat(ctxAcme, "u1", "ag1", "sess-1", "msg-1", t.TempDir())
	if err != nil {
		t.Fatalf("OpenChat g1: %v", err)
	}
	req1 := model.AgentRunRequest{
		SessionID:    "sess-1",
		WorkspaceDir: g1.Workspace,
		Prompt:       "first",
		Model:        "claude-sonnet",
		SystemPrompt: "sys",
		MCPConfig:    grants.McpConfig(g1),
		Credential:   &model.RunCredential{ID: "c1", APIKey: "sk-1"},
	}
	var ev1 []model.AgentEvent
	if err := cr.RunChat(ctxAcme, req1, func(ev model.AgentEvent) { ev1 = append(ev1, ev) }); err != nil {
		t.Fatalf("RunChat turn 1: %v", err)
	}
	grants.Close(g1)

	if starts.Load() != 1 {
		t.Fatalf("starts after turn 1 = %d, want 1", starts.Load())
	}
	if gauge := warmPoolGaugeValue(t, metrics); gauge != 1 {
		t.Fatalf("CLIWarmPoolSize = %v, want 1", gauge)
	}

	// Turn 2 (acme, SAME sess-1, NEW per-turn MCP token g2) MUST reuse process #1!
	g2, err := grants.OpenChat(ctxAcme, "u1", "ag1", "sess-1", "msg-2", g1.Workspace)
	if err != nil {
		t.Fatalf("OpenChat g2: %v", err)
	}
	req2 := req1
	req2.AgentSessionID = "conv-1"
	req2.Prompt = "second"
	req2.MCPConfig = grants.McpConfig(g2)
	var ev2 []model.AgentEvent
	if err := cr.RunChat(ctxAcme, req2, func(ev model.AgentEvent) { ev2 = append(ev2, ev) }); err != nil {
		t.Fatalf("RunChat turn 2: %v", err)
	}

	if starts.Load() != 1 {
		t.Fatalf("rotating only per-turn MCP token must NOT rebuild warm process (starts=%d)", starts.Load())
	}
	if !standInActiveDuringTurn2.Load() {
		t.Fatalf("expected StandIn active during turn 2 resolving to msg-2 grant")
	}
	// After turn 2 ends, Release(standing) must have run so standing token immediately fails Find!
	standingTokenMu.Lock()
	st := standingToken
	standingTokenMu.Unlock()
	if _, stillValid := grants.Find(st); stillValid {
		t.Fatalf("expected standing token released immediately after turn 2")
	}
	grants.Close(g2)

	// Verify exact fixed-point decimal USAGE delta "0.25" and incremental TOKENS (160 input, 30 output; haiku omitted).
	var gotUsage string
	var gotToks []model.TokenUsage
	for _, ev := range ev2 {
		if ev.Type == model.EventUsage {
			gotUsage = ev.Payload
		}
		if ev.Type == model.EventTokens {
			gotToks, _ = runner.ParseTokens(ev.Payload)
		}
	}
	if gotUsage != "0.25" {
		t.Fatalf("turn 2 USAGE delta = %q, want \"0.25\"", gotUsage)
	}
	if len(gotToks) != 1 || gotToks[0].Model != "claude-sonnet" || gotToks[0].Input != 160 || gotToks[0].Output != 30 {
		t.Fatalf("turn 2 TOKENS delta = %+v, want single claude-sonnet (160/30)", gotToks)
	}

	// Cross-tenant isolation: globex with SAME SessionID "sess-1" MUST NOT hit acme's warm process!
	reqGlobex := req1
	reqGlobex.MCPConfig = ""
	if err := cr.RunChat(ctxGlobex, reqGlobex, func(model.AgentEvent) {}); err != nil {
		t.Fatalf("RunChat globex: %v", err)
	}
	if starts.Load() != 2 {
		t.Fatalf("expected separate warm process for tenant globex (starts=%d, want 2)", starts.Load())
	}

	// Fingerprint change (model change) invalidates acme's warm process and starts process #3.
	reqModelChange := req2
	reqModelChange.Model = "claude-opus"
	reqModelChange.MCPConfig = ""
	if err := cr.RunChat(ctxAcme, reqModelChange, func(model.AgentEvent) {}); err != nil {
		t.Fatalf("RunChat model change: %v", err)
	}
	if starts.Load() != 3 {
		t.Fatalf("expected rebuild on model change (starts=%d, want 3)", starts.Load())
	}
}

func TestClaudeWarmPoolLRUEvictionIdleReapFallbackWarmupAndShutdown(t *testing.T) {
	t.Parallel()

	t.Run("lru_eviction_and_idle_reap_and_shutdown", func(t *testing.T) {
		t.Parallel()
		metrics, _ := obs.NewMetrics("test-lru")
		var handles []*interactiveWarmHandle
		var mu sync.Mutex
		fl := &fakeLauncher{
			startFn: func(_ context.Context, _ spi.ProcessSpec) (spi.ProcessHandle, error) {
				h := newInteractiveWarmHandle(func(_ int, _ string, out io.Writer) {
					_, _ = fmt.Fprintln(out, `{"type":"result","is_error":false,"result":"ok"}`)
				})
				mu.Lock()
				handles = append(handles, h)
				mu.Unlock()
				return h, nil
			},
		}

		bg := lifecycle.NewBackgroundGroup(context.Background())
		sm := lifecycle.NewShutdownManager(5*time.Second, nil)

		cr := claude.NewClaudeRunner(
			claude.Config{
				WarmEnabled:  true,
				WarmMax:      2,
				WarmIdle:     120 * time.Millisecond,
				ReapInterval: 40 * time.Millisecond,
				CloseGrace:   100 * time.Millisecond,
			},
			fl, nil, nil, nil, metrics, bg,
		)
		pool := cr.WarmPool()
		pool.RegisterShutdown(sm)

		ctx := tenantCtx(t, "acme")
		// Warmup s1 twice (second is idempotent).
		if err := pool.Warmup(ctx, model.AgentRunRequest{SessionID: "s1", WorkspaceDir: "/w"}); err != nil {
			t.Fatalf("Warmup s1: %v", err)
		}
		if err := pool.Warmup(ctx, model.AgentRunRequest{SessionID: "s1", WorkspaceDir: "/w"}); err != nil {
			t.Fatalf("Warmup s1 idempotent: %v", err)
		}
		if pool.Stats().IdleCount != 1 {
			t.Fatalf("IdleCount after idempotent Warmup = %d, want 1", pool.Stats().IdleCount)
		}

		// Add s2 and s3 -> WarmMax=2 evicts s1 (LRU).
		_ = pool.Warmup(ctx, model.AgentRunRequest{SessionID: "s2", WorkspaceDir: "/w"})
		_ = pool.Warmup(ctx, model.AgentRunRequest{SessionID: "s3", WorkspaceDir: "/w"})
		if pool.Stats().IdleCount != 2 {
			t.Fatalf("IdleCount after 3 warmups with WarmMax=2 = %d, want 2", pool.Stats().IdleCount)
		}
		mu.Lock()
		h0 := handles[0]
		mu.Unlock()
		if !h0.terminated.Load() || !h0.closed.Load() {
			t.Fatalf("expected evicted LRU handle s1 closed outside lock")
		}

		// EvictSession removes s2 explicitly.
		pool.EvictSession("acme", "s2")
		if pool.Stats().IdleCount != 1 {
			t.Fatalf("IdleCount after EvictSession = %d, want 1", pool.Stats().IdleCount)
		}

		// Wait for BackgroundGroup idle reaper to reap s3 after WarmIdle (120ms).
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) && pool.Stats().IdleCount > 0 {
			time.Sleep(25 * time.Millisecond)
		}
		if pool.Stats().IdleCount != 0 {
			t.Fatalf("expected s3 reaped after idle TTL, IdleCount=%d", pool.Stats().IdleCount)
		}

		// Shutdown closes pool, resets gauge to 0, and rejects subsequent Warmup with Conflict.
		_ = pool.Warmup(ctx, model.AgentRunRequest{SessionID: "s4", WorkspaceDir: "/w"})
		if err := bg.Stop(context.Background()); err != nil {
			t.Fatalf("bg.Stop: %v", err)
		}
		if err := sm.Shutdown(context.Background()); err != nil {
			t.Fatalf("sm.Shutdown: %v", err)
		}
		if gauge := warmPoolGaugeValue(t, metrics); gauge != 0 {
			t.Fatalf("CLIWarmPoolSize after CloseAll = %v, want 0", gauge)
		}
		if err := pool.Warmup(ctx, model.AgentRunRequest{SessionID: "s5"}); apperror.CodeOf(err) != apperror.CodeConflict || err.Error() != "claude warm pool is closed" {
			t.Fatalf("Warmup after CloseAll err = (%v, %v), want Conflict", apperror.CodeOf(err), err)
		}
	})

	t.Run("outcomeNothing_falls_back_to_cold_and_outcomeBroken_bills_unreported", func(t *testing.T) {
		t.Parallel()
		var calls atomic.Int32
		fl := &fakeLauncher{
			startFn: func(_ context.Context, _ spi.ProcessSpec) (spi.ProcessHandle, error) {
				n := calls.Add(1)
				if n == 1 {
					// Warm attempt returns immediate EOF before any output -> outcomeNothing -> RunChat falls back to cold Run!
					return &fakeProcHandle{
						stdout: io.NopCloser(strings.NewReader("")),
						stderr: io.NopCloser(strings.NewReader("")),
					}, nil
				}
				// Cold fallback succeeds.
				return &fakeProcHandle{
					stdout: io.NopCloser(strings.NewReader(`{"type":"result","is_error":false,"result":"cold-ok"}` + "\n")),
					stderr: io.NopCloser(strings.NewReader("")),
				}, nil
			},
		}

		cr := claude.NewClaudeRunner(claude.Config{WarmEnabled: true, WarmMax: 2, CloseGrace: 50 * time.Millisecond}, fl, nil, nil, nil, nil, nil)
		defer func() { _ = cr.Close() }()

		var evs []model.AgentEvent
		if err := cr.RunChat(tenantCtx(t, "acme"), model.AgentRunRequest{SessionID: "s-fb", Prompt: "hi"}, func(ev model.AgentEvent) {
			evs = append(evs, ev)
		}); err != nil {
			t.Fatalf("RunChat fallback: %v", err)
		}
		if calls.Load() != 2 || len(evs) != 1 || evs[0].Type != model.EventResult || evs[0].Payload != "cold-ok" {
			t.Fatalf("expected cold fallback after outcomeNothing: calls=%d evs=%+v", calls.Load(), evs)
		}

		// outcomeBroken: warm emits partial text + assistant usage then dies -> emits error + TOKENS and does NOT cold retry.
		var brokenCalls atomic.Int32
		flBroken := &fakeLauncher{
			startFn: func(_ context.Context, _ spi.ProcessSpec) (spi.ProcessHandle, error) {
				brokenCalls.Add(1)
				body := strings.Join([]string{
					`{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"partial"}}}`,
					`{"type":"assistant","message":{"id":"mb1","model":"claude-sonnet","usage":{"input_tokens":55,"output_tokens":11}}}`,
				}, "\n") + "\n"
				return &fakeProcHandle{
					stdout: io.NopCloser(strings.NewReader(body)),
					stderr: io.NopCloser(strings.NewReader("oom killed\n")),
				}, nil
			},
		}
		crBroken := claude.NewClaudeRunner(claude.Config{WarmEnabled: true, WarmMax: 2, CloseGrace: 50 * time.Millisecond}, flBroken, nil, nil, nil, nil, nil)
		defer func() { _ = crBroken.Close() }()

		var bEvs []model.AgentEvent
		_ = crBroken.RunChat(tenantCtx(t, "acme"), model.AgentRunRequest{SessionID: "s-br", Prompt: "hi"}, func(ev model.AgentEvent) {
			bEvs = append(bEvs, ev)
		})
		if brokenCalls.Load() != 1 {
			t.Fatalf("outcomeBroken MUST NOT trigger cold retry (calls=%d)", brokenCalls.Load())
		}
		var sawBrokenErr, sawBrokenToks bool
		for _, ev := range bEvs {
			if ev.Type == model.EventError && strings.Contains(ev.Payload, "claude exited before finishing") {
				sawBrokenErr = true
			}
			if ev.Type == model.EventTokens {
				var parsed []model.TokenUsage
				_ = json.Unmarshal([]byte(ev.Payload), &parsed)
				if len(parsed) == 1 && parsed[0].Input == 55 && parsed[0].Output == 11 {
					sawBrokenToks = true
				}
			}
		}
		if !sawBrokenErr || !sawBrokenToks {
			t.Fatalf("expected broken error + unreported tokens, got %+v", bEvs)
		}

		// Missing tenant context fails closed on Warmup and falls back on WarmPool.Run.
		if err := crBroken.WarmPool().Warmup(context.Background(), model.AgentRunRequest{SessionID: "no-t"}); err != tenant.ErrMissingTenant {
			t.Fatalf("Warmup(no tenant) = %v, want ErrMissingTenant", err)
		}
		if handled := crBroken.WarmPool().Run(context.Background(), model.AgentRunRequest{SessionID: "no-t"}, nil); handled {
			t.Fatalf("WarmPool.Run(no tenant) expected false (fail closed)")
		}
	})
}
