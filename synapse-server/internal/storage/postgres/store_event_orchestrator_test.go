package postgres

import (
	"bytes"
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Karlsk/synapse-os/internal/core/apperror"
	"github.com/Karlsk/synapse-os/internal/core/model"
	"github.com/Karlsk/synapse-os/internal/infra/db"
)

func TestSuperAgentStateAndWorkStores(t *testing.T) {
	t.Parallel()

	d := db.NewTestSchemaDB(t, MigrationsFS, "migrations")
	states := NewSuperAgentStateStore(d.Pool())
	works := NewSuperAgentWorkStore(d.Pool())

	// Fail-closed checks without tenant context.
	assertTenantFailClosed(t, "SuperAgentStateStore.List", func(ctx context.Context) error { _, err := states.List(ctx); return err })
	assertTenantFailClosed(t, "SuperAgentStateStore.Find", func(ctx context.Context) error { _, err := states.Find(ctx, "ada"); return err })
	assertTenantFailClosed(t, "SuperAgentStateStore.Save", func(ctx context.Context) error {
		_, err := states.Save(ctx, model.SuperAgentState{Owner: "ada"})
		return err
	})
	assertTenantFailClosed(t, "SuperAgentWorkStore.List", func(ctx context.Context) error { _, err := works.List(ctx, "ada"); return err })
	assertTenantFailClosed(t, "SuperAgentWorkStore.Find", func(ctx context.Context) error { _, err := works.Find(ctx, "t1"); return err })
	assertTenantFailClosed(t, "SuperAgentWorkStore.Save", func(ctx context.Context) error {
		_, err := works.Save(ctx, model.SuperAgentWork{TaskID: "t1"})
		return err
	})
	assertTenantFailClosed(t, "SuperAgentWorkStore.AppendEvent", func(ctx context.Context) error { return works.AppendEvent(ctx, model.SuperAgentWorkEvent{ID: "e1"}) })
	assertTenantFailClosed(t, "SuperAgentWorkStore.Events", func(ctx context.Context) error { _, err := works.Events(ctx, "t1"); return err })

	// Verify V1 purged columns do not exist in superagent_state and event_source.
	for _, col := range [][2]string{
		{"superagent_state", "tracked_json"},
		{"event_source", "secret_cipher"},
		{"event_source", "vip_names"},
		{"event_source", "urgent_keywords"},
		{"event_source", "status"},
		{"event_source", "last_error"},
		{"event_source", "secretary_agent_id"},
	} {
		var cnt int
		err := d.Pool().QueryRow(context.Background(), `
			SELECT COUNT(*)
			  FROM information_schema.columns
			 WHERE table_schema = current_schema()
			   AND table_name = $1
			   AND column_name = $2`, col[0], col[1]).Scan(&cnt)
		if err != nil {
			t.Fatalf("check purged col %s.%s: %v", col[0], col[1], err)
		}
		if cnt != 0 {
			t.Fatalf("purged column %s.%s must not exist in V1 schema", col[0], col[1])
		}
	}

	acme := companyCtx(t, "acme")
	beta := companyCtx(t, "beta")
	t0 := time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC)

	// 1. SuperAgentStateStore: nil PlanJSON, nested JSONB, invalid JSON -> InvalidArgument, upsert & List DESC.
	if got, err := states.Find(acme, "missing"); err != nil || got != nil {
		t.Fatalf("states.Find(missing) = (%+v, %v), want (nil, nil)", got, err)
	}
	sAda := model.SuperAgentState{
		Owner: "ada", AgentID: "sa-ada", ProcessedUntil: nil, PlanJSON: nil, UpdatedAt: t0,
	}
	if _, err := states.Save(acme, sAda); err != nil {
		t.Fatalf("states.Save(ada nil plan): %v", err)
	}
	gotAda, err := states.Find(acme, "ada")
	if err != nil || gotAda == nil || gotAda.ProcessedUntil != nil || len(gotAda.PlanJSON) != 0 {
		t.Fatalf("states.Find(ada nil) = (%+v, %v)", gotAda, err)
	}

	procAt := t0.Add(3 * time.Minute)
	planPayload := []byte(`{"steps":[{"id":"s1","title":"调研\"竞品\"","owner":"研发"}]}`)
	sAda.ProcessedUntil = &procAt
	sAda.PlanID = "plan-1"
	sAda.PlanStatus = model.PlanStatusProposed
	sAda.PlanJSON = planPayload
	sAda.UpdatedAt = procAt
	if _, err := states.Save(acme, sAda); err != nil {
		t.Fatalf("states.Save(ada plan): %v", err)
	}
	gotAda2, err := states.Find(acme, "ada")
	if err != nil || gotAda2 == nil || gotAda2.PlanID != "plan-1" ||
		gotAda2.ProcessedUntil == nil || !gotAda2.ProcessedUntil.Equal(procAt) ||
		!bytes.Contains(gotAda2.PlanJSON, []byte(`调研\"竞品\"`)) {
		t.Fatalf("states.Find(ada plan) = (%+v, %v)", gotAda2, err)
	}
	// Invalid JSON must map PG 22P02 -> apperror.CodeInvalidArgument.
	badState := sAda
	badState.PlanJSON = []byte(`{invalid-json`)
	if _, err := states.Save(acme, badState); apperror.CodeOf(err) != apperror.CodeInvalidArgument {
		t.Fatalf("states.Save(invalid JSON) code = %q (err=%v), want invalid_argument", apperror.CodeOf(err), err)
	}
	if _, err := states.Save(acme, model.SuperAgentState{
		Owner: "bob", AgentID: "sa-bob", UpdatedAt: t0.Add(time.Minute),
	}); err != nil {
		t.Fatalf("states.Save(bob): %v", err)
	}
	stateList, err := states.List(acme)
	if err != nil || len(stateList) != 2 || stateList[0].Owner != "ada" || stateList[1].Owner != "bob" {
		t.Fatalf("states.List(acme) = (%+v, %v), want [ada, bob] by updated_at DESC", stateList, err)
	}

	// 2. SuperAgentWorkStore: upsert with message_id, List(owner) assigned_at DESC, Events(taskID) at_time ASC.
	if got, err := works.Find(acme, "missing"); err != nil || got != nil {
		t.Fatalf("works.Find(missing) = (%+v, %v), want (nil, nil)", got, err)
	}
	w1 := model.SuperAgentWork{
		TaskID: "t1", Owner: "ada", PlanID: "plan-1", Title: "整理周报",
		MemberID: "a1", MemberName: "写手", Status: model.WorkStatusRunning,
		AssignedAt: t0, UpdatedAt: t0, MessageID: "msg-1",
	}
	w2 := model.SuperAgentWork{
		TaskID: "t2", Owner: "ada", Title: "排查报警", Status: model.WorkStatusRunning,
		AssignedAt: t0.Add(time.Minute), UpdatedAt: t0.Add(time.Minute),
	}
	if _, err := works.Save(acme, w1); err != nil {
		t.Fatalf("works.Save(w1): %v", err)
	}
	if _, err := works.Save(acme, w2); err != nil {
		t.Fatalf("works.Save(w2): %v", err)
	}
	finAt := t0.Add(5 * time.Minute)
	w1.Status = model.WorkStatusDone
	w1.Summary = "已输出 4 份文档"
	w1.FinishedAt = &finAt
	w1.UpdatedAt = finAt
	w1.MessageID = "msg-2"
	if _, err := works.Save(acme, w1); err != nil {
		t.Fatalf("works.Save(w1 done): %v", err)
	}
	gotW1, err := works.Find(acme, "t1")
	if err != nil || gotW1 == nil || gotW1.Status != model.WorkStatusDone || gotW1.MessageID != "msg-2" ||
		gotW1.FinishedAt == nil || !gotW1.FinishedAt.Equal(finAt) {
		t.Fatalf("works.Find(t1) = (%+v, %v)", gotW1, err)
	}
	adaWorks, err := works.List(acme, "ada")
	if err != nil || len(adaWorks) != 2 || adaWorks[0].TaskID != "t2" || adaWorks[1].TaskID != "t1" {
		t.Fatalf("works.List(ada) = (%+v, %v), want [t2, t1] by assigned_at DESC", adaWorks, err)
	}
	if err := works.AppendEvent(acme, model.SuperAgentWorkEvent{
		ID: "ev2", TaskID: "t1", Owner: "ada", Kind: "done", Detail: "完成", At: finAt,
	}); err != nil {
		t.Fatalf("AppendEvent(ev2): %v", err)
	}
	if err := works.AppendEvent(acme, model.SuperAgentWorkEvent{
		ID: "ev1", TaskID: "t1", Owner: "ada", Kind: "assigned", Detail: "分配给写手", At: t0,
	}); err != nil {
		t.Fatalf("AppendEvent(ev1): %v", err)
	}
	evs, err := works.Events(acme, "t1")
	if err != nil || len(evs) != 2 || evs[0].ID != "ev1" || evs[1].ID != "ev2" {
		t.Fatalf("works.Events(t1) = (%+v, %v), want [ev1, ev2] by at_time ASC", evs, err)
	}

	// Cross-tenant isolation.
	if got, err := states.Find(beta, "ada"); err != nil || got != nil {
		t.Fatalf("beta states.Find(ada) = (%+v, %v), want nil", got, err)
	}
	if got, err := works.List(beta, "ada"); err != nil || len(got) != 0 {
		t.Fatalf("beta works.List(ada) = (%+v, %v), want empty", got, err)
	}
	if got, err := works.Events(beta, "t1"); err != nil || len(got) != 0 {
		t.Fatalf("beta works.Events(t1) = (%+v, %v), want empty", got, err)
	}
}

func TestInboxEventTodoSourceAndNoticeStores(t *testing.T) {
	t.Parallel()

	d := db.NewTestSchemaDB(t, MigrationsFS, "migrations")
	events := NewInboxEventStore(d.Pool())
	todos := NewInboxTodoStore(d.Pool())
	sources := NewEventSourceStore(d.Pool())
	notices := NewNoticeStore(d.Pool())

	// Fail-closed checks across all 4 stores.
	assertTenantFailClosed(t, "InboxEventStore.InsertIfAbsent", func(ctx context.Context) error {
		_, err := events.InsertIfAbsent(ctx, model.InboxEvent{ID: "e1"})
		return err
	})
	assertTenantFailClosed(t, "InboxEventStore.Update", func(ctx context.Context) error { return events.Update(ctx, model.InboxEvent{ID: "e1"}) })
	assertTenantFailClosed(t, "InboxEventStore.Pending", func(ctx context.Context) error {
		_, err := events.Pending(ctx, "ada", model.PriorityP1, 10)
		return err
	})
	assertTenantFailClosed(t, "InboxEventStore.Recent", func(ctx context.Context) error { _, err := events.Recent(ctx, "ada", 10); return err })
	assertTenantFailClosed(t, "InboxEventStore.FindEvent", func(ctx context.Context) error { _, err := events.FindEvent(ctx, "e1"); return err })
	assertTenantFailClosed(t, "InboxEventStore.DeleteBefore", func(ctx context.Context) error { _, err := events.DeleteBefore(ctx, time.Now()); return err })
	assertTenantFailClosed(t, "InboxTodoStore.Save", func(ctx context.Context) error { return todos.Save(ctx, model.InboxTodo{ID: "td1"}) })
	assertTenantFailClosed(t, "InboxTodoStore.Find", func(ctx context.Context) error { _, err := todos.Find(ctx, "td1"); return err })
	assertTenantFailClosed(t, "InboxTodoStore.List", func(ctx context.Context) error { _, err := todos.List(ctx, "ada"); return err })
	assertTenantFailClosed(t, "EventSourceStore.Find", func(ctx context.Context) error { _, err := sources.Find(ctx, "ada", "feishu"); return err })
	assertTenantFailClosed(t, "EventSourceStore.ListEnabled", func(ctx context.Context) error { _, err := sources.ListEnabled(ctx, "feishu"); return err })
	assertTenantFailClosed(t, "EventSourceStore.List", func(ctx context.Context) error { _, err := sources.List(ctx); return err })
	assertTenantFailClosed(t, "EventSourceStore.Save", func(ctx context.Context) error {
		return sources.Save(ctx, model.EventSource{Owner: "ada", Type: "feishu"})
	})
	assertTenantFailClosed(t, "NoticeStore.Save", func(ctx context.Context) error { return notices.Save(ctx, model.Notice{ID: "n1"}) })
	assertTenantFailClosed(t, "NoticeStore.Find", func(ctx context.Context) error { _, err := notices.Find(ctx, "n1"); return err })
	assertTenantFailClosed(t, "NoticeStore.FindByKey", func(ctx context.Context) error { _, err := notices.FindByKey(ctx, "ada", "k1"); return err })
	assertTenantFailClosed(t, "NoticeStore.List", func(ctx context.Context) error { _, err := notices.List(ctx, "ada", 10); return err })

	acme := companyCtx(t, "acme")
	beta := companyCtx(t, "beta")
	t0 := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)

	// 1. InboxEventStore: 16-goroutine concurrent InsertIfAbsent -> exactly 1 true, Pending/Recent/Update/DeleteBefore.
	if got, err := events.FindEvent(acme, "missing"); err != nil || got != nil {
		t.Fatalf("FindEvent(missing) = (%+v, %v), want (nil, nil)", got, err)
	}
	mkEv := func(id string, pri model.EventPriority, at time.Time) model.InboxEvent {
		occ := at.Add(-time.Second)
		return model.InboxEvent{
			ID: id, Owner: "ada", Source: model.EventSourceFeishu, ExternalID: "ext-" + id,
			ChatID: "c1", ChatName: "研发群", ChatType: "group", SenderID: "u1", SenderName: "老板",
			Text: "上线了吗", MentionsMe: true, Raw: "{}", Priority: pri, TriageReason: "rule",
			OccurredAt: &occ, ReceivedAt: at, UpdatedAt: at,
		}
	}

	const workers = 16
	var (
		wg       sync.WaitGroup
		inserted atomic.Int32
		errCh    = make(chan error, workers)
	)
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ok, err := events.InsertIfAbsent(acme, mkEv("e1", model.PriorityP1, t0))
			if err != nil {
				errCh <- err
				return
			}
			if ok {
				inserted.Add(1)
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent InsertIfAbsent error: %v", err)
	}
	if inserted.Load() != 1 {
		t.Fatalf("concurrent InsertIfAbsent returned true %d times, want exactly 1", inserted.Load())
	}

	if ok, err := events.InsertIfAbsent(acme, mkEv("e2", model.PriorityP1, t0.Add(time.Minute))); err != nil || !ok {
		t.Fatalf("InsertIfAbsent(e2) = (%v, %v), want (true, nil)", ok, err)
	}
	if ok, err := events.InsertIfAbsent(acme, mkEv("e3", model.PriorityP2, t0.Add(2*time.Minute))); err != nil || !ok {
		t.Fatalf("InsertIfAbsent(e3) = (%v, %v), want (true, nil)", ok, err)
	}
	if ok, err := events.InsertIfAbsent(beta, mkEv("e1", model.PriorityP1, t0)); err != nil || !ok {
		t.Fatalf("beta InsertIfAbsent(e1) = (%v, %v), want (true, nil)", ok, err)
	}

	pend, err := events.Pending(acme, "ada", model.PriorityP1, 0)
	if err != nil || len(pend) != 2 || pend[0].ID != "e1" || pend[1].ID != "e2" {
		t.Fatalf("Pending(acme, P1) = (%+v, %v), want [e1, e2] ASC", pend, err)
	}
	// Mark e1 processed via Update.
	e1Upd := pend[0]
	e1Upd.Processed = true
	e1Upd.Handling = "todo"
	e1Upd.UpdatedAt = t0.Add(3 * time.Minute)
	if err := events.Update(acme, e1Upd); err != nil {
		t.Fatalf("events.Update(e1): %v", err)
	}
	if got, err := events.FindEvent(acme, "e1"); err != nil || got == nil || !got.Processed || got.Handling != "todo" {
		t.Fatalf("FindEvent(e1 updated) = (%+v, %v)", got, err)
	}
	if pend2, err := events.Pending(acme, "ada", model.PriorityP1, 10); err != nil || len(pend2) != 1 || pend2[0].ID != "e2" {
		t.Fatalf("Pending(after process e1) = (%+v, %v), want [e2]", pend2, err)
	}
	if rec, err := events.Recent(acme, "ada", 0); err != nil || len(rec) != 3 || rec[0].ID != "e3" || rec[2].ID != "e1" {
		t.Fatalf("Recent(acme) = (%+v, %v), want [e3, e2, e1] DESC", rec, err)
	}
	// DeleteBefore with zero time (utcExact) must delete 0 rows!
	if n, err := events.DeleteBefore(acme, time.Time{}); err != nil || n != 0 {
		t.Fatalf("DeleteBefore(zero) = (%d, %v), want (0, nil)", n, err)
	}
	// DeleteBefore(t0+30s) deletes only acme's e1 (1 row), leaving beta's e1 untouched.
	if n, err := events.DeleteBefore(acme, t0.Add(30*time.Second)); err != nil || n != 1 {
		t.Fatalf("DeleteBefore(acme) = (%d, %v), want (1, nil)", n, err)
	}
	if got, err := events.FindEvent(beta, "e1"); err != nil || got == nil {
		t.Fatalf("beta e1 after acme DeleteBefore = (%+v, %v), want present", got, err)
	}

	// 2. InboxTodoStore: Save upsert, Find, List DESC.
	if got, err := todos.Find(acme, "missing"); err != nil || got != nil {
		t.Fatalf("todos.Find(missing) = (%+v, %v), want (nil, nil)", got, err)
	}
	td1 := model.InboxTodo{
		ID: "td1", Owner: "ada", Title: "回复老板", Requester: "老板", Due: "今天",
		EventIDs: "e2", Source: "研发群", Status: model.TodoOpen, CreatedAt: t0, UpdatedAt: t0,
	}
	td2 := model.InboxTodo{
		ID: "td2", Owner: "ada", Title: "发版审批", Status: model.TodoOpen,
		CreatedAt: t0.Add(time.Minute), UpdatedAt: t0.Add(time.Minute),
	}
	if err := todos.Save(acme, td1); err != nil {
		t.Fatalf("todos.Save(td1): %v", err)
	}
	if err := todos.Save(acme, td2); err != nil {
		t.Fatalf("todos.Save(td2): %v", err)
	}
	td1.Status = model.TodoTasked
	td1.TaskID = "task-9"
	td1.UpdatedAt = t0.Add(2 * time.Minute)
	if err := todos.Save(acme, td1); err != nil {
		t.Fatalf("todos.Save(td1 update): %v", err)
	}
	if got, err := todos.Find(acme, "td1"); err != nil || got == nil || got.Status != model.TodoTasked || got.TaskID != "task-9" {
		t.Fatalf("todos.Find(td1) = (%+v, %v)", got, err)
	}
	todoList, err := todos.List(acme, "ada")
	if err != nil || len(todoList) != 2 || todoList[0].ID != "td2" || todoList[1].ID != "td1" {
		t.Fatalf("todos.List(ada) = (%+v, %v), want [td2, td1] DESC", todoList, err)
	}

	// 3. EventSourceStore: nullable LastHourlyAt, ListEnabled, List(owner ASC, type ASC).
	if got, err := sources.Find(acme, "ada", model.EventSourceFeishu); err != nil || got != nil {
		t.Fatalf("sources.Find(missing) = (%+v, %v), want (nil, nil)", got, err)
	}
	esAda := model.EventSource{
		Owner: "ada", Type: model.EventSourceFeishu, AppID: "cli_1", Enabled: true,
		OwnerExternalID: "ou_ada", DigestTime: "09:00", Timezone: "Asia/Shanghai",
		LastHourlyAt: nil, CreatedAt: t0, UpdatedAt: t0,
	}
	esBob := model.EventSource{
		Owner: "bob", Type: model.EventSourceFeishu, AppID: "cli_1", Enabled: false,
		CreatedAt: t0, UpdatedAt: t0,
	}
	if err := sources.Save(acme, esAda); err != nil {
		t.Fatalf("sources.Save(ada): %v", err)
	}
	if err := sources.Save(acme, esBob); err != nil {
		t.Fatalf("sources.Save(bob): %v", err)
	}
	gotES, err := sources.Find(acme, "ada", model.EventSourceFeishu)
	if err != nil || gotES == nil || gotES.LastHourlyAt != nil || !gotES.LinkedTo("cli_1") {
		t.Fatalf("sources.Find(ada) = (%+v, %v)", gotES, err)
	}
	hourlyAt := t0.Add(time.Hour)
	esAda.LastDigestDate = "2026-12-02"
	esAda.LastHourlyAt = &hourlyAt
	esAda.UpdatedAt = hourlyAt
	if err := sources.Save(acme, esAda); err != nil {
		t.Fatalf("sources.Save(ada hourly): %v", err)
	}
	gotES2, err := sources.Find(acme, "ada", model.EventSourceFeishu)
	if err != nil || gotES2 == nil || gotES2.LastHourlyAt == nil || !gotES2.LastHourlyAt.Equal(hourlyAt) || gotES2.LastDigestDate != "2026-12-02" {
		t.Fatalf("sources.Find(ada hourly) = (%+v, %v)", gotES2, err)
	}
	enabledFS, err := sources.ListEnabled(acme, model.EventSourceFeishu)
	if err != nil || len(enabledFS) != 1 || enabledFS[0].Owner != "ada" {
		t.Fatalf("ListEnabled(feishu) = (%+v, %v), want [ada]", enabledFS, err)
	}
	allES, err := sources.List(acme)
	if err != nil || len(allES) != 2 || allES[0].Owner != "ada" || allES[1].Owner != "bob" {
		t.Fatalf("sources.List(acme) = (%+v, %v), want [ada, bob]", allES, err)
	}

	// 4. NoticeStore: upsert on (company_id, owner, notice_key) with new ID preserves original ID, List excludes TRACK.
	if got, err := notices.Find(acme, "missing"); err != nil || got != nil {
		t.Fatalf("notices.Find(missing) = (%+v, %v), want (nil, nil)", got, err)
	}
	if got, err := notices.FindByKey(acme, "ada", "missing"); err != nil || got != nil {
		t.Fatalf("notices.FindByKey(missing) = (%+v, %v), want (nil, nil)", got, err)
	}
	nTrack := model.Notice{
		ID: "n1", Owner: "ada", Key: "task:t1", Kind: model.NoticeKindTrack, State: model.NoticeStateOpen,
		Title: "写周报", Actor: "写手", LinkType: "task", LinkID: "t1", CreatedAt: t0, UpdatedAt: t0,
	}
	if err := notices.Save(acme, nTrack); err != nil {
		t.Fatalf("notices.Save(track): %v", err)
	}
	if list, err := notices.List(acme, "ada", 10); err != nil || len(list) != 0 {
		t.Fatalf("notices.List(only TRACK) = (%+v, %v), want empty", list, err)
	}
	// Save same (owner, notice_key) with DIFFERENT ID "n1-new": must update in place without 23505 and keep original ID "n1"!
	nDone := nTrack
	nDone.ID = "n1-new"
	nDone.Kind = model.NoticeKindDone
	nDone.Body = "已完成"
	nDone.UpdatedAt = t0.Add(time.Minute)
	if err := notices.Save(acme, nDone); err != nil {
		t.Fatalf("notices.Save(upsert by notice_key): %v", err)
	}
	gotByKey, err := notices.FindByKey(acme, "ada", "task:t1")
	if err != nil || gotByKey == nil || gotByKey.ID != "n1" || gotByKey.Kind != model.NoticeKindDone || gotByKey.Body != "已完成" {
		t.Fatalf("notices.FindByKey(task:t1) = (%+v, %v), want ID=n1 Kind=DONE", gotByKey, err)
	}
	if gotByID, err := notices.Find(acme, "n1"); err != nil || gotByID == nil || gotByID.Kind != model.NoticeKindDone {
		t.Fatalf("notices.Find(n1) = (%+v, %v)", gotByID, err)
	} else {
		// Same ID + same (owner, notice_key) state transition (Find -> mutate State -> Save)
		// must succeed via PG17 arbiter index without tripping notice_pkey.
		gotByID.State = model.NoticeStateDone
		gotByID.UpdatedAt = t0.Add(2 * time.Minute)
		if err := notices.Save(acme, *gotByID); err != nil {
			t.Fatalf("notices.Save(same ID state transition): %v", err)
		}
		if gotAfter, err := notices.Find(acme, "n1"); err != nil || gotAfter == nil || gotAfter.State != model.NoticeStateDone {
			t.Fatalf("notices.Find(n1 after DONE) = (%+v, %v)", gotAfter, err)
		}
	}
	nList, err := notices.List(acme, "ada", 0)
	if err != nil || len(nList) != 1 || nList[0].ID != "n1" {
		t.Fatalf("notices.List(ada) = (%+v, %v), want [n1]", nList, err)
	}

	// Cross-tenant isolation on NoticeStore & EventSourceStore.
	if list, err := notices.List(beta, "ada", 10); err != nil || len(list) != 0 {
		t.Fatalf("beta notices.List(ada) = (%+v, %v), want empty", list, err)
	}
	if err := notices.Save(beta, model.Notice{
		ID: "n1", Owner: "ada", Key: "task:t1", Kind: model.NoticeKindDone, State: model.NoticeStateOpen,
		Title: "别家通知", CreatedAt: t0, UpdatedAt: t0,
	}); err != nil {
		t.Fatalf("beta notices.Save: %v", err)
	}
	if got, err := notices.Find(acme, "n1"); err != nil || got == nil || got.Title != "写周报" {
		t.Fatalf("acme notices.Find(n1) after beta write = (%+v, %v)", got, err)
	}
}
