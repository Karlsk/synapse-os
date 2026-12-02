package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/Karlsk/synapse-os/internal/core/apperror"
	"github.com/Karlsk/synapse-os/internal/core/model"
	"github.com/Karlsk/synapse-os/internal/infra/db"
	"github.com/shopspring/decimal"
)

func TestDecimalHelpers(t *testing.T) {
	t.Parallel()

	if got := decimalToNullableString(nil); got != nil {
		t.Fatalf("decimalToNullableString(nil) = %v, want nil", got)
	}
	v := decimal.RequireFromString("0.000123")
	encoded := decimalToNullableString(&v)
	if encoded == nil || *encoded != "0.000123" {
		t.Fatalf("decimalToNullableString(0.000123) = %v, want 0.000123", encoded)
	}
	decoded, err := nullableStringToDecimal(encoded)
	if err != nil || decoded == nil || !decoded.Equal(v) {
		t.Fatalf("nullableStringToDecimal = (%v, %v), want 0.000123", decoded, err)
	}
	if decoded, err := nullableStringToDecimal(nil); err != nil || decoded != nil {
		t.Fatalf("nullableStringToDecimal(nil) = (%v, %v), want (nil, nil)", decoded, err)
	}
	empty := ""
	if decoded, err := nullableStringToDecimal(&empty); err != nil || decoded != nil {
		t.Fatalf("nullableStringToDecimal('') = (%v, %v), want (nil, nil)", decoded, err)
	}
	bad := "not-a-number"
	if _, err := nullableStringToDecimal(&bad); err == nil {
		t.Fatalf("nullableStringToDecimal(bad) expected error, got nil")
	}
}

func TestTaskModelChoiceUsageAndTurnTimingStores(t *testing.T) {
	t.Parallel()

	d := db.NewTestSchemaDB(t, MigrationsFS, "migrations")
	choices := NewTaskModelChoiceStore(d.Pool())
	usage := NewUsageStore(d.Pool())
	timings := NewTurnTimingStore(d.Pool())

	// Fail-closed checks without tenant context (including empty-slice short-circuit).
	assertTenantFailClosed(t, "TaskModelChoiceStore.Save", func(ctx context.Context) error {
		return choices.Save(ctx, model.TaskModelChoice{TaskID: "t1", Seq: 1, By: model.ChoiceByJudge})
	})
	assertTenantFailClosed(t, "TaskModelChoiceStore.List", func(ctx context.Context) error { _, err := choices.List(ctx, "t1"); return err })
	assertTenantFailClosed(t, "UsageStore.Save", func(ctx context.Context) error {
		return usage.Save(ctx, model.UsageRecord{ID: "u1", Source: model.UsageSourceTask})
	})
	assertTenantFailClosed(t, "UsageStore.ForTask", func(ctx context.Context) error { _, err := usage.ForTask(ctx, "t1"); return err })
	assertTenantFailClosed(t, "UsageStore.Between", func(ctx context.Context) error {
		_, err := usage.Between(ctx, "", time.Now().Add(-time.Hour), time.Now())
		return err
	})
	assertTenantFailClosed(t, "TurnTimingStore.Save", func(ctx context.Context) error {
		return timings.Save(ctx, model.TurnTiming{MessageID: "m1", SessionID: "s1"})
	})
	assertTenantFailClosed(t, "TurnTimingStore.ForSessions(nil)", func(ctx context.Context) error {
		_, err := timings.ForSessions(ctx, nil)
		return err
	})

	acme := companyCtx(t, "acme")
	beta := companyCtx(t, "beta")
	t0 := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)

	// 1. TaskModelChoiceStore: out-of-order append -> seq ASC + duplicate Conflict + tenant isolation.
	if err := choices.Save(acme, model.TaskModelChoice{
		TaskID: "t1", Seq: 3, By: model.ChoiceByEscalation, Tier: "strong", Model: "claude-opus",
		CLI: "claude", Reasoning: "escalated", CreatedAt: t0.Add(2 * time.Second),
	}); err != nil {
		t.Fatalf("choices.Save(seq=3): %v", err)
	}
	if err := choices.Save(acme, model.TaskModelChoice{
		TaskID: "t1", Seq: 1, By: model.ChoiceByJudge, Difficulty: "easy", Tier: "fast", Model: "claude-haiku",
		CLI: "claude", Judge: "claude-opus", Candidates: "- haiku | fast", Reasoning: "simple", CreatedAt: t0,
	}); err != nil {
		t.Fatalf("choices.Save(seq=1): %v", err)
	}
	if err := choices.Save(acme, model.TaskModelChoice{
		TaskID: "t1", Seq: 2, By: model.ChoiceByFallback, Tier: "standard", Model: "claude-sonnet",
		CLI: "claude", Reasoning: "fallback", CreatedAt: t0.Add(time.Second),
	}); err != nil {
		t.Fatalf("choices.Save(seq=2): %v", err)
	}
	// Duplicate (company_id, task_id, seq) must map to apperror.CodeConflict.
	dupErr := choices.Save(acme, model.TaskModelChoice{
		TaskID: "t1", Seq: 1, By: model.ChoiceByUser, Model: "gpt-5", CreatedAt: t0,
	})
	if apperror.CodeOf(dupErr) != apperror.CodeConflict {
		t.Fatalf("duplicate TaskModelChoice.Save code = %q (err=%v), want conflict", apperror.CodeOf(dupErr), dupErr)
	}
	gotChoices, err := choices.List(acme, "t1")
	if err != nil || len(gotChoices) != 3 ||
		gotChoices[0].Seq != 1 || gotChoices[0].Model != "claude-haiku" ||
		gotChoices[1].Seq != 2 || gotChoices[1].Model != "claude-sonnet" ||
		gotChoices[2].Seq != 3 || gotChoices[2].Model != "claude-opus" {
		t.Fatalf("choices.List(t1) = (%+v, %v), want seq [1,2,3]", gotChoices, err)
	}
	// Beta can reuse same (t1, seq=1) without collision.
	if got, err := choices.List(beta, "t1"); err != nil || len(got) != 0 {
		t.Fatalf("beta choices.List(t1) = (%+v, %v), want empty", got, err)
	}
	if err := choices.Save(beta, model.TaskModelChoice{
		TaskID: "t1", Seq: 1, By: model.ChoiceByUser, Model: "beta-model", CreatedAt: t0,
	}); err != nil {
		t.Fatalf("beta choices.Save(t1, seq=1): %v", err)
	}

	// 2. UsageStore: NUMERIC(16,6) exact round-trip (0.000123 & nil), [from, to) window, userID filter.
	cExact := decimal.RequireFromString("0.000123")
	cCLI := decimal.RequireFromString("12.345678")
	cZero := decimal.RequireFromString("0.000000")

	if err := usage.Save(acme, model.UsageRecord{
		ID: "u1", At: t0, User: "ada", Source: model.UsageSourceTask, AgentID: "a1", TaskID: "t1",
		SessionID: "s1", CLI: "claude", Model: "claude-opus",
		Input: 100, CacheRead: 2000, CacheWrite: 300, CacheWrite1h: 50, Output: 50, Reasoning: 10,
		CostUSD: &cExact, CLICostUSD: &cCLI,
	}); err != nil {
		t.Fatalf("usage.Save(u1): %v", err)
	}
	if err := usage.Save(acme, model.UsageRecord{
		ID: "u2", At: t0.Add(time.Minute), User: "ada", Source: model.UsageSourceChat, AgentID: "a1",
		SessionID: "s2", CLI: "codex", Model: "gpt-5",
		Input: 10, Output: 5, CostUSD: nil, CLICostUSD: nil,
	}); err != nil {
		t.Fatalf("usage.Save(u2): %v", err)
	}
	if err := usage.Save(acme, model.UsageRecord{
		ID: "u3", At: t0.Add(2 * time.Minute), User: "bob", Source: model.UsageSourceTask, TaskID: "t1",
		CLI: "claude", Model: "claude-haiku", Input: 1, Output: 1, CostUSD: &cZero,
	}); err != nil {
		t.Fatalf("usage.Save(u3): %v", err)
	}
	// Boundary row at exact `to` timestamp: must be EXCLUDED by [from, to).
	if err := usage.Save(acme, model.UsageRecord{
		ID: "u4", At: t0.Add(3 * time.Minute), User: "ada", Source: model.UsageSourceChat,
		CLI: "claude", Model: "claude-haiku", Input: 5, Output: 5,
	}); err != nil {
		t.Fatalf("usage.Save(u4): %v", err)
	}

	taskUsage, err := usage.ForTask(acme, "t1")
	if err != nil || len(taskUsage) != 2 || taskUsage[0].ID != "u1" || taskUsage[1].ID != "u3" {
		t.Fatalf("ForTask(t1) = (%+v, %v), want [u1, u3] by at ASC", taskUsage, err)
	}
	if taskUsage[0].CostUSD == nil || taskUsage[0].CostUSD.StringFixed(6) != "0.000123" {
		t.Fatalf("u1 CostUSD = %v, want 0.000123", taskUsage[0].CostUSD)
	}
	if taskUsage[0].CLICostUSD == nil || taskUsage[0].CLICostUSD.StringFixed(6) != "12.345678" {
		t.Fatalf("u1 CLICostUSD = %v, want 12.345678", taskUsage[0].CLICostUSD)
	}
	if taskUsage[0].Total() != 2450 {
		t.Fatalf("u1 Total() = %d, want 2450", taskUsage[0].Total())
	}

	// Half-open [t0, t0+3m): includes u1 (at == from), u2, u3; excludes u4 (at == to).
	allWindow, err := usage.Between(acme, "", t0, t0.Add(3*time.Minute))
	if err != nil || len(allWindow) != 3 || allWindow[0].ID != "u1" || allWindow[1].ID != "u2" || allWindow[2].ID != "u3" {
		t.Fatalf("Between('', [t0, t0+3m)) = (%+v, %v), want [u1, u2, u3]", allWindow, err)
	}
	if allWindow[1].CostUSD != nil || allWindow[1].CLICostUSD != nil {
		t.Fatalf("u2 unpriced costs = (%v, %v), want (nil, nil)", allWindow[1].CostUSD, allWindow[1].CLICostUSD)
	}
	adaWindow, err := usage.Between(acme, "ada", t0, t0.Add(3*time.Minute))
	if err != nil || len(adaWindow) != 2 || adaWindow[0].ID != "u1" || adaWindow[1].ID != "u2" {
		t.Fatalf("Between('ada', [t0, t0+3m)) = (%+v, %v), want [u1, u2]", adaWindow, err)
	}
	// Zero lower-bound `from` must NOT silently default to time.Now().
	unboundedStart, err := usage.Between(acme, "", time.Time{}, t0.Add(3*time.Minute))
	if err != nil || len(unboundedStart) != 3 || unboundedStart[0].ID != "u1" || unboundedStart[2].ID != "u3" {
		t.Fatalf("Between('', [zero, t0+3m)) = (%+v, %v), want [u1, u2, u3]", unboundedStart, err)
	}
	if got, err := usage.Between(beta, "", t0, t0.Add(time.Hour)); err != nil || len(got) != 0 {
		t.Fatalf("beta Between = (%+v, %v), want empty", got, err)
	}

	// 3. TurnTimingStore: JSONB special characters round-trip, nil Tools -> [], upsert, empty ForSessions.
	if got, err := timings.ForSessions(acme, nil); err != nil || len(got) != 0 {
		t.Fatalf("ForSessions(nil) = (%+v, %v), want empty slice", got, err)
	}

	specialTools := []model.ToolTime{
		{Name: "中文工具\t带制表符\n换行\"引号\"", Count: 3, Ms: 1250},
		{Name: "mcp__synapse__file_write", Count: 1, Ms: 500},
	}
	if err := timings.Save(acme, model.TurnTiming{
		SessionID: "s1", MessageID: "m2", Label: "prd",
		StartedAt: t0.Add(10 * time.Second), FinishedAt: t0.Add(19 * time.Second),
		PrepMs: 100, StartupMs: 3000, ModelMs: 2000, ToolsMs: 2500, OutputMs: 1000, RetryMs: 300, SaveMs: 100,
		Attempts: 2, Tools: specialTools,
	}); err != nil {
		t.Fatalf("timings.Save(m2): %v", err)
	}
	// Upsert same message_id m1 with nil Tools -> stored as '[]'::jsonb.
	if err := timings.Save(acme, model.TurnTiming{
		SessionID: "s1", MessageID: "m1", Label: "draft",
		StartedAt: t0, FinishedAt: t0.Add(time.Second),
		PrepMs: 50, Attempts: 1, Tools: nil,
	}); err != nil {
		t.Fatalf("timings.Save(m1 initial): %v", err)
	}
	if err := timings.Save(acme, model.TurnTiming{
		SessionID: "s1", MessageID: "m1", Label: "final",
		StartedAt: t0, FinishedAt: t0.Add(2 * time.Second),
		PrepMs: 80, Attempts: 1, Tools: nil,
	}); err != nil {
		t.Fatalf("timings.Save(m1 upsert): %v", err)
	}

	gotTimings, err := timings.ForSessions(acme, []string{"s1"})
	if err != nil || len(gotTimings) != 2 || gotTimings[0].MessageID != "m1" || gotTimings[1].MessageID != "m2" {
		t.Fatalf("ForSessions([s1]) = (%+v, %v), want [m1, m2] by started_at ASC", gotTimings, err)
	}
	if gotTimings[0].Label != "final" || gotTimings[0].PrepMs != 80 || gotTimings[0].Tools == nil || len(gotTimings[0].Tools) != 0 {
		t.Fatalf("m1 = %+v, want Label=final, PrepMs=80, empty non-nil Tools", gotTimings[0])
	}
	if len(gotTimings[1].Tools) != 2 ||
		gotTimings[1].Tools[0].Name != specialTools[0].Name ||
		gotTimings[1].Tools[0].Count != 3 ||
		gotTimings[1].Tools[0].Ms != 1250 {
		t.Fatalf("m2 tools = %+v, want lossless special-char round-trip", gotTimings[1].Tools)
	}

	// Cross-tenant isolation for TurnTimingStore.
	if got, err := timings.ForSessions(beta, []string{"s1"}); err != nil || len(got) != 0 {
		t.Fatalf("beta ForSessions([s1]) = (%+v, %v), want empty", got, err)
	}
	if err := timings.Save(beta, model.TurnTiming{
		SessionID: "s1", MessageID: "m1", Label: "beta",
		StartedAt: t0, FinishedAt: t0.Add(time.Second), Attempts: 1,
	}); err != nil {
		t.Fatalf("beta timings.Save(m1): %v", err)
	}
	if got, err := timings.ForSessions(acme, []string{"s1"}); err != nil || got[0].Label != "final" {
		t.Fatalf("acme ForSessions after beta write = (%+v, %v)", got, err)
	}
}
