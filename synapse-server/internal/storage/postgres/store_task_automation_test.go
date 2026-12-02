package postgres

import (
	"bytes"
	"context"
	"slices"
	"testing"
	"time"

	"github.com/Karlsk/synapse-os/internal/core/apperror"
	"github.com/Karlsk/synapse-os/internal/core/model"
	"github.com/Karlsk/synapse-os/internal/infra/db"
	"github.com/shopspring/decimal"
)

func TestTaskPhaseAndRunStateStores(t *testing.T) {
	t.Parallel()

	d := db.NewTestSchemaDB(t, MigrationsFS, "migrations")
	tasks := NewTaskStore(d.Pool())
	phases := NewTaskPhaseStore(d.Pool())
	runStates := NewTaskRunStateStore(d.Pool())

	// Fail-closed checks across all 3 stores.
	assertTenantFailClosed(t, "TaskStore.ListTasks", func(ctx context.Context) error { _, err := tasks.ListTasks(ctx); return err })
	assertTenantFailClosed(t, "TaskStore.FindTask", func(ctx context.Context) error { _, err := tasks.FindTask(ctx, "t1"); return err })
	assertTenantFailClosed(t, "TaskStore.Save", func(ctx context.Context) error { _, err := tasks.Save(ctx, model.Task{ID: "t1"}); return err })
	assertTenantFailClosed(t, "TaskStore.Delete", func(ctx context.Context) error { return tasks.Delete(ctx, "t1") })
	assertTenantFailClosed(t, "TaskPhaseStore.FindPhasesJSON", func(ctx context.Context) error { _, _, err := phases.FindPhasesJSON(ctx, "t1"); return err })
	assertTenantFailClosed(t, "TaskPhaseStore.Save", func(ctx context.Context) error { return phases.Save(ctx, "t1", nil) })
	assertTenantFailClosed(t, "TaskPhaseStore.Delete", func(ctx context.Context) error { return phases.Delete(ctx, "t1") })
	assertTenantFailClosed(t, "TaskRunStateStore.Find", func(ctx context.Context) error { _, err := runStates.Find(ctx, "t1"); return err })
	assertTenantFailClosed(t, "TaskRunStateStore.Save", func(ctx context.Context) error {
		_, err := runStates.Save(ctx, model.TaskRunState{TaskID: "t1"})
		return err
	})
	assertTenantFailClosed(t, "TaskRunStateStore.Delete", func(ctx context.Context) error { return runStates.Delete(ctx, "t1") })

	acme := companyCtx(t, "acme")
	beta := companyCtx(t, "beta")
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	// 1. TaskStore: NUMERIC(16,6) exact spend round-trip, nullable StartedAt/FinishedAt, ListTasks DESC, Delete.
	if got, err := tasks.FindTask(acme, "missing"); err != nil || got != nil {
		t.Fatalf("FindTask(missing) = (%+v, %v), want (nil, nil)", got, err)
	}
	started := t0.Add(5 * time.Second)
	finished := t0.Add(65 * time.Second)
	t1 := model.Task{
		ID: "t1", Title: "修复 Bug", Brief: "详述", Source: model.TaskSourceWebChat,
		Repo: "repo-a", Branch: "main", Flow: model.TaskKindCoding, Status: model.TaskStatusRunning,
		Progress: 40, Spend: decimal.RequireFromString("0.000123"), Model: "claude-sonnet",
		AgentType: model.AgentTypeClaude, WorkspaceDir: "/ws/t1", CreatedBy: "ada",
		CreatedAt: t0, StartedAt: &started, FinishedAt: nil, UpdatedAt: t0,
	}
	t2 := model.Task{
		ID: "t2", Title: "复杂调研", Source: model.TaskSourceTaskForm,
		Flow: model.TaskKindComplex, Status: model.TaskStatusDone, Progress: 100,
		Spend: decimal.RequireFromString("12345.678901"), AgentType: model.AgentTypeCodex,
		CreatedAt: t0.Add(time.Minute), StartedAt: &started, FinishedAt: &finished, UpdatedAt: t0.Add(time.Minute),
	}
	if _, err := tasks.Save(acme, t1); err != nil {
		t.Fatalf("tasks.Save(t1): %v", err)
	}
	if _, err := tasks.Save(acme, t2); err != nil {
		t.Fatalf("tasks.Save(t2): %v", err)
	}
	gotT1, err := tasks.FindTask(acme, "t1")
	if err != nil || gotT1 == nil || gotT1.Spend.StringFixed(6) != "0.000123" ||
		gotT1.StartedAt == nil || !gotT1.StartedAt.Equal(started) || gotT1.FinishedAt != nil {
		t.Fatalf("FindTask(t1) = (%+v, %v)", gotT1, err)
	}
	gotT2, err := tasks.FindTask(acme, "t2")
	if err != nil || gotT2 == nil || gotT2.Spend.StringFixed(6) != "12345.678901" ||
		gotT2.FinishedAt == nil || !gotT2.FinishedAt.Equal(finished) {
		t.Fatalf("FindTask(t2) = (%+v, %v)", gotT2, err)
	}
	// Upsert status transition.
	t1.Status = model.TaskStatusNeedsConfirmation
	t1.Progress = 80
	t1.Spend = decimal.RequireFromString("1.234567")
	t1.UpdatedAt = t0.Add(2 * time.Minute)
	if _, err := tasks.Save(acme, t1); err != nil {
		t.Fatalf("tasks.Save(t1 update): %v", err)
	}
	list, err := tasks.ListTasks(acme)
	if err != nil || len(list) != 2 || list[0].ID != "t2" || list[1].ID != "t1" {
		t.Fatalf("ListTasks(acme) = (%+v, %v), want [t2, t1] by created_at DESC", list, err)
	}
	if list[1].Status != model.TaskStatusNeedsConfirmation || list[1].Spend.StringFixed(6) != "1.234567" {
		t.Fatalf("updated t1 = %+v", list[1])
	}

	// 2. TaskPhaseStore: JSONB CJK/quotes round-trip, empty slice -> "[]", invalid JSON -> InvalidArg, Delete.
	if raw, ok, err := phases.FindPhasesJSON(acme, "t1"); err != nil || ok || raw != nil {
		t.Fatalf("FindPhasesJSON(missing) = (%q, %v, %v), want (nil, false, nil)", raw, ok, err)
	}
	if err := phases.Save(acme, "t1", nil); err != nil {
		t.Fatalf("phases.Save(nil): %v", err)
	}
	if raw, ok, err := phases.FindPhasesJSON(acme, "t1"); err != nil || !ok || string(bytes.TrimSpace(raw)) != "[]" {
		t.Fatalf("FindPhasesJSON(empty normalized) = (%q, %v, %v), want ('[]', true, nil)", raw, ok, err)
	}
	validJSON := []byte(`[{"key":"plan","name":"方案\"设计\"","status":"DONE"}]`)
	if err := phases.Save(acme, "t1", validJSON); err != nil {
		t.Fatalf("phases.Save(valid): %v", err)
	}
	if raw, ok, err := phases.FindPhasesJSON(acme, "t1"); err != nil || !ok || !bytes.Contains(raw, []byte(`方案\"设计\"`)) {
		t.Fatalf("FindPhasesJSON(valid) = (%q, %v, %v)", raw, ok, err)
	}
	if err := phases.Save(acme, "t1", []byte(`{not-valid-json`)); apperror.CodeOf(err) != apperror.CodeInvalidArgument {
		t.Fatalf("phases.Save(invalid JSON) code = %q (err=%v), want invalid_argument", apperror.CodeOf(err), err)
	}
	if err := phases.Delete(acme, "t1"); err != nil {
		t.Fatalf("phases.Delete(t1): %v", err)
	}
	if _, ok, err := phases.FindPhasesJSON(acme, "t1"); err != nil || ok {
		t.Fatalf("FindPhasesJSON(after delete) ok=%v err=%v, want false", ok, err)
	}

	// 3. TaskRunStateStore: Save upsert counters, Find, Delete.
	if got, err := runStates.Find(acme, "t1"); err != nil || got != nil {
		t.Fatalf("runStates.Find(missing) = (%+v, %v), want (nil, nil)", got, err)
	}
	if _, err := runStates.Save(acme, model.TaskRunState{
		TaskID: "t1", AgentSessionID: "cli-1", FailureCount: 1, AttemptCount: 2, UpdatedAt: t0,
	}); err != nil {
		t.Fatalf("runStates.Save(initial): %v", err)
	}
	if _, err := runStates.Save(acme, model.TaskRunState{
		TaskID: "t1", AgentSessionID: "cli-2", FailureCount: 2, AttemptCount: 3, UpdatedAt: t0.Add(time.Minute),
	}); err != nil {
		t.Fatalf("runStates.Save(upsert): %v", err)
	}
	gotRS, err := runStates.Find(acme, "t1")
	if err != nil || gotRS == nil || gotRS.AgentSessionID != "cli-2" || gotRS.FailureCount != 2 || gotRS.AttemptCount != 3 {
		t.Fatalf("runStates.Find(t1) = (%+v, %v)", gotRS, err)
	}
	if err := runStates.Delete(acme, "t1"); err != nil {
		t.Fatalf("runStates.Delete(t1): %v", err)
	}
	if got, err := runStates.Find(acme, "t1"); err != nil || got != nil {
		t.Fatalf("runStates.Find(after delete) = (%+v, %v), want nil", got, err)
	}

	// Cross-tenant isolation + Delete.
	if got, err := tasks.FindTask(beta, "t1"); err != nil || got != nil {
		t.Fatalf("beta FindTask(t1) = (%+v, %v), want nil", got, err)
	}
	if err := tasks.Delete(beta, "t1"); err != nil {
		t.Fatalf("beta tasks.Delete(t1): %v", err)
	}
	if got, err := tasks.FindTask(acme, "t1"); err != nil || got == nil {
		t.Fatalf("acme t1 after beta Delete = (%+v, %v), want present", got, err)
	}
	if err := tasks.Delete(acme, "t1"); err != nil {
		t.Fatalf("acme tasks.Delete(t1): %v", err)
	}
	if got, err := tasks.FindTask(acme, "t1"); err != nil || got != nil {
		t.Fatalf("acme t1 after delete = (%+v, %v), want nil", got, err)
	}
}

func TestTaskAgentLinkTagAndAutomationStores(t *testing.T) {
	t.Parallel()

	d := db.NewTestSchemaDB(t, MigrationsFS, "migrations")
	taskAgents := NewTaskAgentStore(d.Pool())
	taskLinks := NewTaskLinkStore(d.Pool())
	taskTags := NewTaskTagStore(d.Pool())
	autos := NewAutomationStore(d.Pool())

	// Fail-closed checks across all 4 stores (including empty-arg no-op/short-circuit paths).
	assertTenantFailClosed(t, "TaskAgentStore.Link(empty)", func(ctx context.Context) error { return taskAgents.Link(ctx, "", "a1", "", "") })
	assertTenantFailClosed(t, "TaskAgentStore.TasksForAgent", func(ctx context.Context) error { _, err := taskAgents.TasksForAgent(ctx, "a1"); return err })
	assertTenantFailClosed(t, "TaskAgentStore.AgentOf", func(ctx context.Context) error { _, _, err := taskAgents.AgentOf(ctx, "t1"); return err })
	assertTenantFailClosed(t, "TaskAgentStore.Origin", func(ctx context.Context) error { _, err := taskAgents.Origin(ctx, "t1"); return err })
	assertTenantFailClosed(t, "TaskAgentStore.OriginsForAgent", func(ctx context.Context) error { _, err := taskAgents.OriginsForAgent(ctx, "a1"); return err })
	assertTenantFailClosed(t, "TaskLinkStore.Save", func(ctx context.Context) error { return taskLinks.Save(ctx, model.TaskLink{TaskID: "t1"}) })
	assertTenantFailClosed(t, "TaskLinkStore.Find", func(ctx context.Context) error { _, err := taskLinks.Find(ctx, "t1"); return err })
	assertTenantFailClosed(t, "TaskLinkStore.All", func(ctx context.Context) error { _, err := taskLinks.All(ctx); return err })
	assertTenantFailClosed(t, "TaskLinkStore.Children(empty)", func(ctx context.Context) error { _, err := taskLinks.Children(ctx, ""); return err })
	assertTenantFailClosed(t, "TaskLinkStore.FollowUps(empty)", func(ctx context.Context) error { _, err := taskLinks.FollowUps(ctx, ""); return err })
	assertTenantFailClosed(t, "TaskTagStore.Set", func(ctx context.Context) error { return taskTags.Set(ctx, "t1", []string{"go"}) })
	assertTenantFailClosed(t, "TaskTagStore.Tags", func(ctx context.Context) error { _, err := taskTags.Tags(ctx, "t1"); return err })
	assertTenantFailClosed(t, "TaskTagStore.All", func(ctx context.Context) error { _, err := taskTags.All(ctx); return err })
	assertTenantFailClosed(t, "AutomationStore.List", func(ctx context.Context) error { _, err := autos.List(ctx); return err })
	assertTenantFailClosed(t, "AutomationStore.Find", func(ctx context.Context) error { _, err := autos.Find(ctx, "au1"); return err })
	assertTenantFailClosed(t, "AutomationStore.Save", func(ctx context.Context) error { _, err := autos.Save(ctx, model.Automation{ID: "au1"}); return err })
	assertTenantFailClosed(t, "AutomationStore.Delete", func(ctx context.Context) error { return autos.Delete(ctx, "au1") })
	assertTenantFailClosed(t, "AutomationStore.AppendRun", func(ctx context.Context) error { return autos.AppendRun(ctx, model.AutomationRun{ID: "r1"}) })
	assertTenantFailClosed(t, "AutomationStore.ListRuns", func(ctx context.Context) error { _, err := autos.ListRuns(ctx, "au1", 10); return err })
	assertTenantFailClosed(t, "AutomationStore.FindRunByTask(empty)", func(ctx context.Context) error { _, err := autos.FindRunByTask(ctx, ""); return err })

	acme := companyCtx(t, "acme")
	beta := companyCtx(t, "beta")
	t0 := time.Date(2026, 12, 1, 11, 0, 0, 0, time.UTC)

	// 1. TaskAgentStore: empty-arg no-op, Option 1A re-link moves to front (created_at refreshed).
	if err := taskAgents.Link(acme, "", "dev", "", ""); err != nil {
		t.Fatalf("Link(empty taskID): %v", err)
	}
	if err := taskAgents.Link(acme, "t0", "", "", ""); err != nil {
		t.Fatalf("Link(empty agentID): %v", err)
	}
	if err := taskAgents.Link(acme, "t1", "dev", "", ""); err != nil {
		t.Fatalf("Link(t1): %v", err)
	}
	time.Sleep(5 * time.Millisecond)
	if err := taskAgents.Link(acme, "t2", "dev", "s1", "m1"); err != nil {
		t.Fatalf("Link(t2): %v", err)
	}
	time.Sleep(5 * time.Millisecond)
	// Re-link t1: Option 1A updates created_at so t1 moves ahead of t2.
	if err := taskAgents.Link(acme, "t1", "dev", "s2", "m2"); err != nil {
		t.Fatalf("re-Link(t1): %v", err)
	}
	if ids, err := taskAgents.TasksForAgent(acme, "dev"); err != nil || !slices.Equal(ids, []string{"t1", "t2"}) {
		t.Fatalf("TasksForAgent(dev) = (%v, %v), want [t1, t2]", ids, err)
	}
	if ag, ok, err := taskAgents.AgentOf(acme, "t1"); err != nil || !ok || ag != "dev" {
		t.Fatalf("AgentOf(t1) = (%q, %v, %v), want ('dev', true, nil)", ag, ok, err)
	}
	if ag, ok, err := taskAgents.AgentOf(acme, "missing"); err != nil || ok || ag != "" {
		t.Fatalf("AgentOf(missing) = (%q, %v, %v), want ('', false, nil)", ag, ok, err)
	}
	orig, err := taskAgents.Origin(acme, "t1")
	if err != nil || orig == nil || orig.AgentID != "dev" || orig.SessionID != "s2" || orig.MessageID != "m2" {
		t.Fatalf("Origin(t1) = (%+v, %v)", orig, err)
	}
	if origMissing, err := taskAgents.Origin(acme, "missing"); err != nil || origMissing != nil {
		t.Fatalf("Origin(missing) = (%+v, %v), want (nil, nil)", origMissing, err)
	}
	origins, err := taskAgents.OriginsForAgent(acme, "dev")
	if err != nil || len(origins) != 2 || origins[0].TaskID != "t1" || origins[1].TaskID != "t2" {
		t.Fatalf("OriginsForAgent(dev) = (%+v, %v), want [t1, t2]", origins, err)
	}

	// 2. TaskLinkStore: ON CONFLICT DO NOTHING (immutable first link), ASC order, Option 2A empty short-circuit.
	if got, err := taskLinks.Find(acme, "missing"); err != nil || got != nil {
		t.Fatalf("taskLinks.Find(missing) = (%+v, %v), want (nil, nil)", got, err)
	}
	if err := taskLinks.Save(acme, model.TaskLink{TaskID: "c1", ParentID: "root", CreatedAt: t0}); err != nil {
		t.Fatalf("taskLinks.Save(c1): %v", err)
	}
	// Repeat save for c1 with different parent must be ignored (DO NOTHING).
	if err := taskLinks.Save(acme, model.TaskLink{TaskID: "c1", ParentID: "hijack", CreatedAt: t0.Add(time.Minute)}); err != nil {
		t.Fatalf("taskLinks.Save(c1 dup): %v", err)
	}
	if err := taskLinks.Save(acme, model.TaskLink{TaskID: "c2", ParentID: "root", CreatedAt: t0.Add(time.Second)}); err != nil {
		t.Fatalf("taskLinks.Save(c2): %v", err)
	}
	if err := taskLinks.Save(acme, model.TaskLink{TaskID: "f1", ContinuesFrom: "root", CreatedAt: t0.Add(2 * time.Second)}); err != nil {
		t.Fatalf("taskLinks.Save(f1): %v", err)
	}
	if got, err := taskLinks.Find(acme, "c1"); err != nil || got == nil || got.ParentID != "root" {
		t.Fatalf("taskLinks.Find(c1) = (%+v, %v), want ParentID=root", got, err)
	}
	if kids, err := taskLinks.Children(acme, "root"); err != nil || !slices.Equal(kids, []string{"c1", "c2"}) {
		t.Fatalf("Children(root) = (%v, %v), want [c1, c2]", kids, err)
	}
	if fups, err := taskLinks.FollowUps(acme, "root"); err != nil || !slices.Equal(fups, []string{"f1"}) {
		t.Fatalf("FollowUps(root) = (%v, %v), want [f1]", fups, err)
	}
	// Option 2A: empty parentID / taskID must NOT match default '' rows (like f1 or c1)!
	if kids, err := taskLinks.Children(acme, ""); err != nil || len(kids) != 0 {
		t.Fatalf("Children('') = (%v, %v), want empty slice", kids, err)
	}
	if fups, err := taskLinks.FollowUps(acme, ""); err != nil || len(fups) != 0 {
		t.Fatalf("FollowUps('') = (%v, %v), want empty slice", fups, err)
	}
	if allLinks, err := taskLinks.All(acme); err != nil || len(allLinks) != 3 {
		t.Fatalf("taskLinks.All = (%+v, %v), want 3", allLinks, err)
	}

	// 3. TaskTagStore: Set, Tags, All ignores empty tag rows.
	if tags, err := taskTags.Tags(acme, "missing"); err != nil || len(tags) != 0 {
		t.Fatalf("Tags(missing) = (%v, %v), want empty", tags, err)
	}
	if err := taskTags.Set(acme, "t1", []string{"后端", "PG17"}); err != nil {
		t.Fatalf("taskTags.Set(t1): %v", err)
	}
	if err := taskTags.Set(acme, "t2", []string{}); err != nil {
		t.Fatalf("taskTags.Set(t2 empty): %v", err)
	}
	if tags, err := taskTags.Tags(acme, "t1"); err != nil || !slices.Equal(tags, []string{"后端", "PG17"}) {
		t.Fatalf("Tags(t1) = (%v, %v), want [后端 PG17]", tags, err)
	}
	allTags, err := taskTags.All(acme)
	if err != nil || len(allTags) != 1 || !slices.Equal(allTags["t1"], []string{"后端", "PG17"}) {
		t.Fatalf("taskTags.All = (%v, %v), want only non-empty t1", allTags, err)
	}

	// 4. AutomationStore: Save, List, AppendRun, ListRuns DESC, Delete preserves runs, Option 2A FindRunByTask("").
	if got, err := autos.Find(acme, "missing"); err != nil || got != nil {
		t.Fatalf("autos.Find(missing) = (%+v, %v), want (nil, nil)", got, err)
	}
	nextRun := t0.Add(time.Hour)
	au := model.Automation{
		ID: "au1", Name: "日报汇总", Prompt: "汇总昨日进展", Type: model.AutomationRecurring,
		Cron: "0 9 * * 1-5", Timezone: "Asia/Shanghai", Overlap: model.OverlapSkip,
		Enabled: true, Source: "chat", Owner: "ada", NextRunAt: &nextRun,
		CreatedAt: t0, UpdatedAt: t0,
	}
	if _, err := autos.Save(acme, au); err != nil {
		t.Fatalf("autos.Save(au1): %v", err)
	}
	lastRun := t0.Add(2 * time.Minute)
	au.LastRunAt = &lastRun
	au.LastTaskID = "task-run-1"
	au.UpdatedAt = lastRun
	if _, err := autos.Save(acme, au); err != nil {
		t.Fatalf("autos.Save(au1 update): %v", err)
	}
	if list, err := autos.List(acme); err != nil || len(list) != 1 || list[0].LastTaskID != "task-run-1" {
		t.Fatalf("autos.List = (%+v, %v)", list, err)
	}

	if err := autos.AppendRun(acme, model.AutomationRun{
		ID: "r1", AutomationID: "au1", Trigger: "schedule", TaskID: "task-run-1", FiredAt: t0.Add(time.Minute),
	}); err != nil {
		t.Fatalf("AppendRun(r1): %v", err)
	}
	// Skipped run has empty TaskID.
	if err := autos.AppendRun(acme, model.AutomationRun{
		ID: "r2", AutomationID: "au1", Trigger: "schedule", TaskID: "", SkippedReason: "still running", FiredAt: t0.Add(2 * time.Minute),
	}); err != nil {
		t.Fatalf("AppendRun(r2 skipped): %v", err)
	}

	// Option 2A: FindRunByTask("") MUST NOT return skipped run r2!
	if got, err := autos.FindRunByTask(acme, ""); err != nil || got != nil {
		t.Fatalf("FindRunByTask('') = (%+v, %v), want (nil, nil)", got, err)
	}

	// Delete automation definition: Find returns nil, but ListRuns & FindRunByTask preserve history!
	if err := autos.Delete(acme, "au1"); err != nil {
		t.Fatalf("autos.Delete(au1): %v", err)
	}
	if got, err := autos.Find(acme, "au1"); err != nil || got != nil {
		t.Fatalf("autos.Find(au1 after delete) = (%+v, %v), want (nil, nil)", got, err)
	}
	runs, err := autos.ListRuns(acme, "au1", 0) // also exercises default limit
	if err != nil || len(runs) != 2 || runs[0].ID != "r2" || runs[1].ID != "r1" {
		t.Fatalf("ListRuns(au1 after delete) = (%+v, %v), want [r2, r1]", runs, err)
	}
	byTask, err := autos.FindRunByTask(acme, "task-run-1")
	if err != nil || byTask == nil || byTask.ID != "r1" || byTask.AutomationID != "au1" {
		t.Fatalf("FindRunByTask(task-run-1 after delete) = (%+v, %v), want r1", byTask, err)
	}

	// Cross-tenant isolation across all 4 stores.
	if got, err := taskAgents.TasksForAgent(beta, "dev"); err != nil || len(got) != 0 {
		t.Fatalf("beta TasksForAgent = (%v, %v), want empty", got, err)
	}
	if got, err := taskLinks.All(beta); err != nil || len(got) != 0 {
		t.Fatalf("beta taskLinks.All = (%+v, %v), want empty", got, err)
	}
	if got, err := taskTags.All(beta); err != nil || len(got) != 0 {
		t.Fatalf("beta taskTags.All = (%v, %v), want empty", got, err)
	}
	if got, err := autos.FindRunByTask(beta, "task-run-1"); err != nil || got != nil {
		t.Fatalf("beta FindRunByTask = (%+v, %v), want nil", got, err)
	}
}
