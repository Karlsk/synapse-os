package runner_test

import (
	"testing"

	"github.com/Karlsk/synapse-os/internal/core/model"
	"github.com/Karlsk/synapse-os/internal/runtime/runner"
	"github.com/shopspring/decimal"
)

func TestTokensFromTotalInputWithModelEmitAndParse(t *testing.T) {
	t.Parallel()

	// 1. FromTotalInput normal split & negative clamp.
	split := runner.FromTotalInput("gpt-5", 1000, 300, 100, 250, 80)
	if split.Model != "gpt-5" || split.Input != 600 || split.CacheRead != 300 || split.CacheWrite != 100 ||
		split.CacheWrite1h != 0 || split.Output != 250 || split.Reasoning != 80 || split.CLICostUSD != nil {
		t.Fatalf("FromTotalInput normal = %+v", split)
	}
	clamped := runner.FromTotalInput("gpt-5", 100, 80, 50, 10, 0)
	if clamped.Input != 0 {
		t.Fatalf("FromTotalInput clamped Input = %d, want 0", clamped.Input)
	}

	// 2. WithModel populates blank models without mutating caller slice.
	orig := []model.TokenUsage{
		{Model: "", Input: 10},
		{Model: "   ", Output: 20},
		{Model: "claude-sonnet", Input: 30},
	}
	filled := runner.WithModel(orig, "claude-opus")
	if filled[0].Model != "claude-opus" || filled[1].Model != "claude-opus" || filled[2].Model != "claude-sonnet" {
		t.Fatalf("WithModel(fallback) = %+v", filled)
	}
	if orig[0].Model != "" {
		t.Fatalf("WithModel mutated input slice")
	}
	filledDefault := runner.WithModel([]model.TokenUsage{{Input: 1}}, "  ")
	if filledDefault[0].Model != "default" {
		t.Fatalf("WithModel(blank fallback) = %q, want default", filledDefault[0].Model)
	}

	// 3. EmitTokens skips zero-usage entries and emits nothing when all are zero.
	var emitted []model.AgentEvent
	sink := func(ev model.AgentEvent) { emitted = append(emitted, ev) }

	runner.EmitTokens(sink, "sess-1", 1, nil)
	runner.EmitTokens(sink, "sess-1", 2, []model.TokenUsage{
		{Model: "m1", Reasoning: 50}, // reasoning alone does not count as billed total
	})
	if len(emitted) != 0 {
		t.Fatalf("expected zero emitted events for empty/zero usage, got %+v", emitted)
	}

	// Nil sink is safe.
	runner.EmitTokens(nil, "sess-1", 3, []model.TokenUsage{{Model: "m1", Input: 10}})

	cost := decimal.RequireFromString("0.0125")
	runner.EmitTokens(sink, "sess-1", 7, []model.TokenUsage{
		{Model: "zero-model"},
		{Model: "claude-sonnet", Input: 100, CacheRead: 200, CacheWrite: 50, CacheWrite1h: 25, Output: 40, Reasoning: 10, CLICostUSD: &cost},
	})
	if len(emitted) != 1 {
		t.Fatalf("emitted count = %d, want 1", len(emitted))
	}
	ev := emitted[0]
	if ev.SessionID != "sess-1" || ev.Seq != 7 || ev.Type != model.EventTokens || ev.CreatedAt.IsZero() {
		t.Fatalf("unexpected EventTokens metadata: %+v", ev)
	}

	parsed, err := runner.ParseTokens(ev.Payload)
	if err != nil {
		t.Fatalf("ParseTokens: %v", err)
	}
	if len(parsed) != 1 || parsed[0].Model != "claude-sonnet" || parsed[0].Input != 100 ||
		parsed[0].CacheRead != 200 || parsed[0].CacheWrite != 50 || parsed[0].CacheWrite1h != 25 ||
		parsed[0].Output != 40 || parsed[0].Reasoning != 10 || parsed[0].CLICostUSD == nil ||
		!parsed[0].CLICostUSD.Equal(cost) {
		t.Fatalf("ParseTokens round-trip mismatch: %+v", parsed)
	}

	// ParseTokens rejects invalid JSON.
	if _, err := runner.ParseTokens("not-json"); err == nil {
		t.Fatalf("expected error from ParseTokens on invalid JSON")
	}

	// NewEvent populates UTC timestamp.
	ne := runner.NewEvent("s-9", 3, model.EventText, "hello")
	if ne.SessionID != "s-9" || ne.Seq != 3 || ne.Type != model.EventText || ne.Payload != "hello" || ne.CreatedAt.IsZero() {
		t.Fatalf("unexpected NewEvent: %+v", ne)
	}
}
