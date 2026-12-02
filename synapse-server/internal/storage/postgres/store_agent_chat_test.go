package postgres

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/Karlsk/synapse-os/internal/core/apperror"
	"github.com/Karlsk/synapse-os/internal/core/model"
	"github.com/Karlsk/synapse-os/internal/infra/db"
)

func TestMigrations00004And00005UpDownUpAndPurifiedSchema(t *testing.T) {
	t.Parallel()

	d := db.NewTestSchemaDB(t, MigrationsFS, "migrations")
	ctx := context.Background()

	verBefore, err := db.MigrateVersion(ctx, d.Pool(), MigrationsFS, "migrations")
	if err != nil {
		t.Fatalf("MigrateVersion(before): %v", err)
	}
	if verBefore < 5 {
		t.Fatalf("expected migration version >= 5, got %d", verBefore)
	}

	// Verify V1 deprecated columns (character_key, *.tier) do NOT exist on agent, task, automation.
	for _, check := range [][2]string{
		{"agent", "character_key"},
		{"agent", "tier"},
		{"task", "tier"},
		{"automation", "tier"},
	} {
		var cnt int
		err := d.Pool().QueryRow(ctx, `
			SELECT COUNT(*)
			  FROM information_schema.columns
			 WHERE table_schema = current_schema()
			   AND table_name = $1
			   AND column_name = $2`, check[0], check[1]).Scan(&cnt)
		if err != nil {
			t.Fatalf("check deprecated column %s.%s: %v", check[0], check[1], err)
		}
		if cnt != 0 {
			t.Fatalf("deprecated column %s.%s must not exist in V1 schema", check[0], check[1])
		}
	}

	// Roll back 00005 and 00004 (2 steps), then re-apply cleanly.
	if err := MigrateDownOne(ctx, d.Pool()); err != nil {
		t.Fatalf("MigrateDownOne(00005): %v", err)
	}
	if err := MigrateDownOne(ctx, d.Pool()); err != nil {
		t.Fatalf("MigrateDownOne(00004): %v", err)
	}
	verDown, err := db.MigrateVersion(ctx, d.Pool(), MigrationsFS, "migrations")
	if err != nil || verDown != verBefore-2 {
		t.Fatalf("version after 2 downs = (%d, %v), want %d", verDown, err, verBefore-2)
	}

	if err := Migrate(ctx, d.Pool()); err != nil {
		t.Fatalf("Migrate(re-apply 00004-00005): %v", err)
	}
	verAfter, err := db.MigrateVersion(ctx, d.Pool(), MigrationsFS, "migrations")
	if err != nil || verAfter != verBefore {
		t.Fatalf("version after re-up = (%d, %v), want %d", verAfter, err, verBefore)
	}
}

func TestAgentCollabInviteParentAndMemoryStores(t *testing.T) {
	t.Parallel()

	d := db.NewTestSchemaDB(t, MigrationsFS, "migrations")
	agents := NewAgentStore(d.Pool())
	members := NewAgentMemberStore(d.Pool())
	invites := NewAgentInviteStore(d.Pool())
	parents := NewAgentParentStore(d.Pool())
	memory := NewAgentMemoryStateStore(d.Pool())

	// Fail-closed checks across all 5 stores.
	assertTenantFailClosed(t, "AgentStore.Create", func(ctx context.Context) error { _, err := agents.Create(ctx, model.Agent{ID: "a1"}); return err })
	assertTenantFailClosed(t, "AgentStore.Find", func(ctx context.Context) error { _, err := agents.Find(ctx, "a1"); return err })
	assertTenantFailClosed(t, "AgentStore.List", func(ctx context.Context) error { _, err := agents.List(ctx); return err })
	assertTenantFailClosed(t, "AgentStore.Update", func(ctx context.Context) error { return agents.Update(ctx, model.Agent{ID: "a1"}) })
	assertTenantFailClosed(t, "AgentMemberStore.Save", func(ctx context.Context) error {
		return members.Save(ctx, model.AgentMember{AgentID: "a1", Username: "ada"})
	})
	assertTenantFailClosed(t, "AgentMemberStore.Members", func(ctx context.Context) error { _, err := members.Members(ctx, "a1"); return err })
	assertTenantFailClosed(t, "AgentMemberStore.AgentsOf", func(ctx context.Context) error { _, err := members.AgentsOf(ctx, "ada"); return err })
	assertTenantFailClosed(t, "AgentInviteStore.Save", func(ctx context.Context) error { return invites.Save(ctx, model.AgentInvite{ID: "i1"}) })
	assertTenantFailClosed(t, "AgentInviteStore.Find", func(ctx context.Context) error { _, err := invites.Find(ctx, "i1"); return err })
	assertTenantFailClosed(t, "AgentInviteStore.ForAgent", func(ctx context.Context) error { _, err := invites.ForAgent(ctx, "a1"); return err })
	assertTenantFailClosed(t, "AgentParentStore.Set", func(ctx context.Context) error { return parents.Set(ctx, "a1", "p1") })
	assertTenantFailClosed(t, "AgentParentStore.ParentOf", func(ctx context.Context) error { _, _, err := parents.ParentOf(ctx, "a1"); return err })
	assertTenantFailClosed(t, "AgentParentStore.All", func(ctx context.Context) error { _, err := parents.All(ctx); return err })
	assertTenantFailClosed(t, "AgentMemoryStateStore.Find", func(ctx context.Context) error { _, err := memory.Find(ctx, "a1"); return err })
	assertTenantFailClosed(t, "AgentMemoryStateStore.Save", func(ctx context.Context) error {
		_, err := memory.Save(ctx, model.AgentMemoryState{AgentID: "a1"})
		return err
	})
	assertTenantFailClosed(t, "AgentMemoryStateStore.Delete", func(ctx context.Context) error { return memory.Delete(ctx, "a1") })

	acme := companyCtx(t, "acme")
	beta := companyCtx(t, "beta")
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

	// 1. AgentStore: Create, duplicate Conflict, Update upsert, List DESC.
	if got, err := agents.Find(acme, "missing"); err != nil || got != nil {
		t.Fatalf("agents.Find(missing) = (%+v, %v), want (nil, nil)", got, err)
	}
	a1 := model.Agent{
		ID: "a1", Name: "研发助手", Avatar: "bot", Persona: "专注 Go", Model: "claude-sonnet",
		Status: model.AgentStatusActive, Owner: "ada", Kind: model.AgentKindStandard,
		CreatedAt: t0, UpdatedAt: t0,
	}
	if _, err := agents.Create(acme, a1); err != nil {
		t.Fatalf("agents.Create(a1): %v", err)
	}
	if _, err := agents.Create(acme, a1); apperror.CodeOf(err) != apperror.CodeConflict {
		t.Fatalf("duplicate AgentStore.Create code = %q (err=%v), want conflict", apperror.CodeOf(err), err)
	}
	a2 := model.Agent{
		ID: "a2", Name: "个人总管", Status: model.AgentStatusActive, Owner: "ada", Kind: model.AgentKindSuper,
		CreatedAt: t0, UpdatedAt: t0.Add(time.Minute),
	}
	if _, err := agents.Create(acme, a2); err != nil {
		t.Fatalf("agents.Create(a2): %v", err)
	}
	a1.Name = "Go 架构师"
	a1.ManagedBy = "a2"
	a1.UpdatedAt = t0.Add(2 * time.Minute)
	if err := agents.Update(acme, a1); err != nil {
		t.Fatalf("agents.Update(a1): %v", err)
	}
	gotA1, err := agents.Find(acme, "a1")
	if err != nil || gotA1 == nil || gotA1.Name != "Go 架构师" || gotA1.ManagedBy != "a2" {
		t.Fatalf("agents.Find(a1) = (%+v, %v)", gotA1, err)
	}
	agentList, err := agents.List(acme)
	if err != nil || len(agentList) != 2 || agentList[0].ID != "a1" || agentList[1].ID != "a2" {
		t.Fatalf("agents.List = (%+v, %v), want [a1, a2] by updated_at DESC", agentList, err)
	}

	// 2. AgentMemberStore: active filter & created_at ASC.
	if err := members.Save(acme, model.AgentMember{AgentID: "a1", Username: "carol", AddedBy: "ada", Active: true, CreatedAt: t0.Add(2 * time.Second), UpdatedAt: t0.Add(2 * time.Second)}); err != nil {
		t.Fatalf("members.Save(carol): %v", err)
	}
	if err := members.Save(acme, model.AgentMember{AgentID: "a1", Username: "bob", AddedBy: "ada", Active: true, CreatedAt: t0, UpdatedAt: t0}); err != nil {
		t.Fatalf("members.Save(bob): %v", err)
	}
	if err := members.Save(acme, model.AgentMember{AgentID: "a1", Username: "dave", AddedBy: "ada", Active: true, CreatedAt: t0.Add(time.Second), UpdatedAt: t0.Add(time.Second)}); err != nil {
		t.Fatalf("members.Save(dave active): %v", err)
	}
	if err := members.Save(acme, model.AgentMember{AgentID: "a1", Username: "dave", AddedBy: "ada", Active: false, CreatedAt: t0.Add(time.Second), UpdatedAt: t0.Add(3 * time.Second)}); err != nil {
		t.Fatalf("members.Save(dave inactive): %v", err)
	}
	gotMembers, err := members.Members(acme, "a1")
	if err != nil || len(gotMembers) != 2 || gotMembers[0].Username != "bob" || gotMembers[1].Username != "carol" {
		t.Fatalf("Members(a1) = (%+v, %v), want [bob, carol]", gotMembers, err)
	}
	if ags, err := members.AgentsOf(acme, "dave"); err != nil || len(ags) != 0 {
		t.Fatalf("AgentsOf(dave) = (%v, %v), want empty", ags, err)
	}
	if ags, err := members.AgentsOf(acme, "bob"); err != nil || !slices.Equal(ags, []string{"a1"}) {
		t.Fatalf("AgentsOf(bob) = (%v, %v), want [a1]", ags, err)
	}

	// 3. AgentInviteStore: CSV usernames round-trip, Find, ForAgent DESC.
	if got, err := invites.Find(acme, "missing"); err != nil || got != nil {
		t.Fatalf("invites.Find(missing) = (%+v, %v), want (nil, nil)", got, err)
	}
	i1 := model.AgentInvite{
		ID: "i1", AgentID: "a1", Owner: "ada", Usernames: []string{"bob", "carol"},
		SessionID: "s1", MessageID: "m1", Status: model.AgentInvitePending, CreatedAt: t0, UpdatedAt: t0,
	}
	i2 := model.AgentInvite{
		ID: "i2", AgentID: "a1", Owner: "ada", Usernames: []string{"eve"},
		Status: model.AgentInviteConfirmed, CreatedAt: t0.Add(time.Minute), UpdatedAt: t0.Add(time.Minute),
	}
	if err := invites.Save(acme, i1); err != nil {
		t.Fatalf("invites.Save(i1): %v", err)
	}
	if err := invites.Save(acme, i2); err != nil {
		t.Fatalf("invites.Save(i2): %v", err)
	}
	i1.Status = model.AgentInviteCancelled
	i1.UpdatedAt = t0.Add(2 * time.Minute)
	if err := invites.Save(acme, i1); err != nil {
		t.Fatalf("invites.Save(i1 cancel): %v", err)
	}
	gotI1, err := invites.Find(acme, "i1")
	if err != nil || gotI1 == nil || gotI1.Status != model.AgentInviteCancelled || !slices.Equal(gotI1.Usernames, []string{"bob", "carol"}) {
		t.Fatalf("invites.Find(i1) = (%+v, %v)", gotI1, err)
	}
	invList, err := invites.ForAgent(acme, "a1")
	if err != nil || len(invList) != 2 || invList[0].ID != "i2" || invList[1].ID != "i1" {
		t.Fatalf("invites.ForAgent(a1) = (%+v, %v), want [i2, i1] by created_at DESC", invList, err)
	}

	// 4. AgentParentStore: Set, overwrite, delete on empty parentID, All.
	if p, ok, err := parents.ParentOf(acme, "a1"); err != nil || ok || p != "" {
		t.Fatalf("ParentOf(missing) = (%q, %v, %v), want ('', false, nil)", p, ok, err)
	}
	if err := parents.Set(acme, "a1", "a2"); err != nil {
		t.Fatalf("parents.Set(a1->a2): %v", err)
	}
	if err := parents.Set(acme, "a3", "a1"); err != nil {
		t.Fatalf("parents.Set(a3->a1): %v", err)
	}
	if p, ok, err := parents.ParentOf(acme, "a1"); err != nil || !ok || p != "a2" {
		t.Fatalf("ParentOf(a1) = (%q, %v, %v), want ('a2', true, nil)", p, ok, err)
	}
	if allP, err := parents.All(acme); err != nil || len(allP) != 2 || allP["a1"] != "a2" || allP["a3"] != "a1" {
		t.Fatalf("parents.All = (%v, %v)", allP, err)
	}
	if err := parents.Set(acme, "a1", ""); err != nil {
		t.Fatalf("parents.Set(a1->''): %v", err)
	}
	if p, ok, err := parents.ParentOf(acme, "a1"); err != nil || ok || p != "" {
		t.Fatalf("ParentOf(a1 after clear) = (%q, %v, %v), want ('', false, nil)", p, ok, err)
	}

	// 5. AgentMemoryStateStore: nullable SummarizedUntil, upsert, Delete.
	if got, err := memory.Find(acme, "a1"); err != nil || got != nil {
		t.Fatalf("memory.Find(missing) = (%+v, %v), want (nil, nil)", got, err)
	}
	st1 := model.AgentMemoryState{
		AgentID: "a1", Owner: "ada", SummarizedUntil: nil, LastModel: "claude-sonnet",
		SessionFailures: 1, Memory: "初始记忆", UpdatedAt: t0,
	}
	if _, err := memory.Save(acme, st1); err != nil {
		t.Fatalf("memory.Save(nil summarized_until): %v", err)
	}
	gotSt, err := memory.Find(acme, "a1")
	if err != nil || gotSt == nil || gotSt.SummarizedUntil != nil || gotSt.SessionFailures != 1 {
		t.Fatalf("memory.Find(a1 nil) = (%+v, %v)", gotSt, err)
	}
	sumAt := t0.Add(5 * time.Minute)
	st1.SummarizedUntil = &sumAt
	st1.SessionFailures = 3
	st1.Memory = "更新后记忆"
	st1.UpdatedAt = sumAt
	if _, err := memory.Save(acme, st1); err != nil {
		t.Fatalf("memory.Save(update): %v", err)
	}
	gotSt2, err := memory.Find(acme, "a1")
	if err != nil || gotSt2 == nil || gotSt2.SummarizedUntil == nil || !gotSt2.SummarizedUntil.Equal(sumAt) || gotSt2.SessionFailures != 3 || gotSt2.Memory != "更新后记忆" {
		t.Fatalf("memory.Find(a1 updated) = (%+v, %v)", gotSt2, err)
	}
	if err := memory.Delete(acme, "a1"); err != nil {
		t.Fatalf("memory.Delete(a1): %v", err)
	}
	if got, err := memory.Find(acme, "a1"); err != nil || got != nil {
		t.Fatalf("memory.Find(a1 after delete) = (%+v, %v), want (nil, nil)", got, err)
	}

	// Cross-tenant isolation across all 5 stores.
	if got, err := agents.Find(beta, "a1"); err != nil || got != nil {
		t.Fatalf("beta agents.Find(a1) = (%+v, %v), want nil", got, err)
	}
	if _, err := agents.Create(beta, model.Agent{ID: "a1", Name: "别家", Status: model.AgentStatusActive, CreatedAt: t0, UpdatedAt: t0}); err != nil {
		t.Fatalf("beta agents.Create(a1): %v", err)
	}
	if got, err := agents.Find(acme, "a1"); err != nil || got == nil || got.Name != "Go 架构师" {
		t.Fatalf("acme agents.Find(a1) after beta write = (%+v, %v)", got, err)
	}
	if got, err := parents.All(beta); err != nil || len(got) != 0 {
		t.Fatalf("beta parents.All = (%v, %v), want empty", got, err)
	}
}

func TestAgentLogStoreWindowedPruneAndIsolation(t *testing.T) {
	t.Parallel()

	d := db.NewTestSchemaDB(t, MigrationsFS, "migrations")
	logs := NewAgentLogStore(d.Pool())

	assertTenantFailClosed(t, "AgentLogStore.Append", func(ctx context.Context) error { return logs.Append(ctx, model.AgentLogEntry{ID: "l1"}) })
	assertTenantFailClosed(t, "AgentLogStore.List", func(ctx context.Context) error { _, err := logs.List(ctx, "a1", "", 10); return err })
	assertTenantFailClosed(t, "AgentLogStore.Prune", func(ctx context.Context) error { return logs.Prune(ctx, time.Now(), 3) })
	assertTenantFailClosed(t, "AgentLogStore.DeleteAgent", func(ctx context.Context) error { return logs.DeleteAgent(ctx, "a1") })

	acme := companyCtx(t, "acme")
	beta := companyCtx(t, "beta")
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	// acme: a1 has 1 ancient (>30d) + 5 recent; a2 has 4 recent; beta: a1 has 5 ancient/recent.
	if err := logs.Append(acme, model.AgentLogEntry{
		ID: "old-1", AgentID: "a1", Owner: "ada", At: now.Add(-40 * 24 * time.Hour),
		Level: "info", Category: "turn", Summary: "ancient",
	}); err != nil {
		t.Fatalf("Append(old-1): %v", err)
	}
	for i := range 5 {
		cat := "turn"
		if i%2 == 1 {
			cat = "session"
		}
		if err := logs.Append(acme, model.AgentLogEntry{
			ID: fmt.Sprintf("a1-%d", i), AgentID: "a1", Owner: "ada",
			At: now.Add(-time.Duration(10-i) * time.Second), Level: "info", Category: cat,
			Summary: fmt.Sprintf("line %d", i), Detail: "detail",
		}); err != nil {
			t.Fatalf("Append(a1-%d): %v", i, err)
		}
	}
	for i := range 4 {
		if err := logs.Append(acme, model.AgentLogEntry{
			ID: fmt.Sprintf("a2-%d", i), AgentID: "a2", Owner: "bob",
			At: now.Add(-time.Duration(10-i) * time.Second), Level: "warn", Category: "memory",
			Summary: fmt.Sprintf("a2 line %d", i),
		}); err != nil {
			t.Fatalf("Append(a2-%d): %v", i, err)
		}
	}
	for i := range 5 {
		if err := logs.Append(beta, model.AgentLogEntry{
			ID: fmt.Sprintf("b-%d", i), AgentID: "a1", Owner: "eve",
			At:    now.Add(-45 * 24 * time.Hour).Add(time.Duration(i) * time.Second),
			Level: "error", Category: "turn", Summary: "beta log",
		}); err != nil {
			t.Fatalf("Append(beta b-%d): %v", i, err)
		}
	}

	// Category filtering and default limit <= 0.
	catLogs, err := logs.List(acme, "a1", "session", 0)
	if err != nil || len(catLogs) != 2 || catLogs[0].ID != "a1-3" || catLogs[1].ID != "a1-1" {
		t.Fatalf("List(a1, session, 0) = (%+v, %v), want [a1-3, a1-1]", catLogs, err)
	}

	// Prune acme: cutoff=now-30d, keepPerAgent=3 -> old-1 deleted; a1 keeps [a1-4, a1-3, a1-2]; a2 keeps [a2-3, a2-2, a2-1]; beta untouched (5 rows).
	if err := logs.Prune(acme, now.Add(-30*24*time.Hour), 3); err != nil {
		t.Fatalf("Prune(acme): %v", err)
	}
	a1After, err := logs.List(acme, "a1", "", 20)
	if err != nil || len(a1After) != 3 || a1After[0].ID != "a1-4" || a1After[1].ID != "a1-3" || a1After[2].ID != "a1-2" {
		t.Fatalf("acme a1 after Prune = (%+v, %v), want [a1-4, a1-3, a1-2]", a1After, err)
	}
	a2After, err := logs.List(acme, "a2", "", 20)
	if err != nil || len(a2After) != 3 || a2After[0].ID != "a2-3" || a2After[1].ID != "a2-2" || a2After[2].ID != "a2-1" {
		t.Fatalf("acme a2 after Prune = (%+v, %v), want [a2-3, a2-2, a2-1]", a2After, err)
	}
	betaAfter, err := logs.List(beta, "a1", "", 20)
	if err != nil || len(betaAfter) != 5 {
		t.Fatalf("beta a1 after acme Prune = (%d rows, %v), want 5 untouched", len(betaAfter), err)
	}

	// Zero `before` MUST skip time-cutoff deletion (never defaulting to time.Now()) and only apply keepPerAgent.
	if err := logs.Prune(acme, time.Time{}, 2); err != nil {
		t.Fatalf("Prune(acme, zero, 2): %v", err)
	}
	a1ZeroCutoff, err := logs.List(acme, "a1", "", 20)
	if err != nil || len(a1ZeroCutoff) != 2 || a1ZeroCutoff[0].ID != "a1-4" || a1ZeroCutoff[1].ID != "a1-3" {
		t.Fatalf("acme a1 after zero-before Prune = (%+v, %v), want [a1-4, a1-3]", a1ZeroCutoff, err)
	}
	a2ZeroCutoff, err := logs.List(acme, "a2", "", 20)
	if err != nil || len(a2ZeroCutoff) != 2 || a2ZeroCutoff[0].ID != "a2-3" || a2ZeroCutoff[1].ID != "a2-2" {
		t.Fatalf("acme a2 after zero-before Prune = (%+v, %v), want [a2-3, a2-2]", a2ZeroCutoff, err)
	}

	// DeleteAgent in acme does not touch beta.
	if err := logs.DeleteAgent(acme, "a1"); err != nil {
		t.Fatalf("DeleteAgent(acme, a1): %v", err)
	}
	if got, err := logs.List(acme, "a1", "", 10); err != nil || len(got) != 0 {
		t.Fatalf("acme a1 after DeleteAgent = (%+v, %v), want empty", got, err)
	}
	if got, err := logs.List(beta, "a1", "", 10); err != nil || len(got) != 5 {
		t.Fatalf("beta a1 after acme DeleteAgent = (%d rows, %v), want 5", len(got), err)
	}
}

func TestChatStoreConcurrentBigSerialEventsAndCursorReplay(t *testing.T) {
	t.Parallel()

	d := db.NewTestSchemaDB(t, MigrationsFS, "migrations")
	chats := NewChatStore(d.Pool())

	// Fail-closed checks across all 11 methods.
	assertTenantFailClosed(t, "ChatStore.CreateSession", func(ctx context.Context) error {
		_, err := chats.CreateSession(ctx, model.ChatSession{ID: "s1"})
		return err
	})
	assertTenantFailClosed(t, "ChatStore.FindSession", func(ctx context.Context) error { _, err := chats.FindSession(ctx, "s1"); return err })
	assertTenantFailClosed(t, "ChatStore.ListSessions", func(ctx context.Context) error { _, err := chats.ListSessions(ctx); return err })
	assertTenantFailClosed(t, "ChatStore.ListSessionsByAgent", func(ctx context.Context) error { _, err := chats.ListSessionsByAgent(ctx, "a1"); return err })
	assertTenantFailClosed(t, "ChatStore.UpdateSession", func(ctx context.Context) error { return chats.UpdateSession(ctx, model.ChatSession{ID: "s1"}) })
	assertTenantFailClosed(t, "ChatStore.AppendMessage", func(ctx context.Context) error {
		_, err := chats.AppendMessage(ctx, model.ChatMessage{ID: "m1"})
		return err
	})
	assertTenantFailClosed(t, "ChatStore.ListMessages", func(ctx context.Context) error { _, err := chats.ListMessages(ctx, "s1"); return err })
	assertTenantFailClosed(t, "ChatStore.UpdateMessage", func(ctx context.Context) error { return chats.UpdateMessage(ctx, "s1", "m1", "x") })
	assertTenantFailClosed(t, "ChatStore.AppendEvent", func(ctx context.Context) error {
		_, err := chats.AppendEvent(ctx, model.AgentEvent{SessionID: "s1"})
		return err
	})
	assertTenantFailClosed(t, "ChatStore.ListEvents", func(ctx context.Context) error { _, err := chats.ListEvents(ctx, "s1"); return err })
	assertTenantFailClosed(t, "ChatStore.ListEventsAfter", func(ctx context.Context) error { _, err := chats.ListEventsAfter(ctx, "s1", 0, 50); return err })

	acme := companyCtx(t, "acme")
	beta := companyCtx(t, "beta")
	t0 := time.Date(2026, 12, 1, 14, 0, 0, 0, time.UTC)

	if got, err := chats.FindSession(acme, "missing"); err != nil || got != nil {
		t.Fatalf("FindSession(missing) = (%+v, %v), want (nil, nil)", got, err)
	}

	s1 := model.ChatSession{
		ID: "s1", Title: "初始会话", AgentType: model.AgentTypeClaude, AgentSessionID: "cli-1",
		WorkspaceDir: "/ws/acme", AgentID: "a1", Status: model.SessionStatusActive,
		CreatedAt: t0, UpdatedAt: t0, Model: "claude-opus", Reason: model.SessionReasonModelDown, CLIRestarts: 0,
	}
	if _, err := chats.CreateSession(acme, s1); err != nil {
		t.Fatalf("CreateSession(s1): %v", err)
	}
	// UpdateSession with intentionally empty AgentID/Model/Reason (mirrors SuperAgentService.java:L373):
	// must update only the 6 mutable columns and preserve AgentID, WorkspaceDir, Model, Reason.
	if err := chats.UpdateSession(acme, model.ChatSession{
		ID: "s1", Title: "重命名会话", AgentType: model.AgentTypeCodex, AgentSessionID: "cli-2",
		Status: model.SessionStatusActive, UpdatedAt: t0.Add(time.Minute), CLIRestarts: 1,
	}); err != nil {
		t.Fatalf("UpdateSession(s1): %v", err)
	}
	gotS1, err := chats.FindSession(acme, "s1")
	if err != nil || gotS1 == nil ||
		gotS1.Title != "重命名会话" || gotS1.AgentType != model.AgentTypeCodex ||
		gotS1.AgentSessionID != "cli-2" || gotS1.CLIRestarts != 1 ||
		gotS1.AgentID != "a1" || gotS1.WorkspaceDir != "/ws/acme" ||
		gotS1.Model != "claude-opus" || gotS1.Reason != model.SessionReasonModelDown {
		t.Fatalf("FindSession(s1 after UpdateSession) = (%+v, %v)", gotS1, err)
	}
	if list, err := chats.ListSessions(acme); err != nil || len(list) != 1 {
		t.Fatalf("ListSessions(acme) = (%+v, %v)", list, err)
	}
	if list, err := chats.ListSessionsByAgent(acme, "a1"); err != nil || len(list) != 1 {
		t.Fatalf("ListSessionsByAgent(acme, a1) = (%+v, %v)", list, err)
	}

	// Messages + scoped UpdateMessage.
	if _, err := chats.AppendMessage(acme, model.ChatMessage{
		ID: "m1", SessionID: "s1", Role: model.MessageRoleUser, Content: "hello", CreatedAt: t0, Author: "ada",
	}); err != nil {
		t.Fatalf("AppendMessage(m1): %v", err)
	}
	if _, err := chats.AppendMessage(acme, model.ChatMessage{
		ID: "m2", SessionID: "s1", Role: model.MessageRoleAssistant, Content: "draft", CreatedAt: t0.Add(time.Second),
	}); err != nil {
		t.Fatalf("AppendMessage(m2): %v", err)
	}
	// Wrong session_id must NOT update m2.
	if err := chats.UpdateMessage(acme, "other-session", "m2", "wrong"); err != nil {
		t.Fatalf("UpdateMessage(wrong session): %v", err)
	}
	if err := chats.UpdateMessage(acme, "s1", "m2", "final reply"); err != nil {
		t.Fatalf("UpdateMessage(m2): %v", err)
	}
	msgs, err := chats.ListMessages(acme, "s1")
	if err != nil || len(msgs) != 2 || msgs[0].Content != "hello" || msgs[1].Content != "final reply" {
		t.Fatalf("ListMessages(s1) = (%+v, %v)", msgs, err)
	}

	// 16-goroutine concurrent AppendEvent -> strictly unique BIGSERIAL IDs + lossless cursor replay.
	const workers = 16
	const perWorker = 4
	totalEvents := workers * perWorker
	var (
		wg     sync.WaitGroup
		mu     sync.Mutex
		gotIDs = make([]int64, 0, totalEvents)
		errCh  = make(chan error, totalEvents)
	)
	for w := range workers {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for j := range perWorker {
				seq := int64(worker*perWorker + j + 1)
				id, err := chats.AppendEvent(acme, model.AgentEvent{
					SessionID: "s1", MessageID: "m2", Seq: seq,
					Type: model.EventText, Payload: fmt.Sprintf("chunk-%d", seq), CreatedAt: t0.Add(time.Duration(seq) * time.Millisecond),
				})
				if err != nil {
					errCh <- err
					return
				}
				mu.Lock()
				gotIDs = append(gotIDs, id)
				mu.Unlock()
			}
		}(w)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent AppendEvent error: %v", err)
	}
	slices.Sort(gotIDs)
	for i := 1; i < len(gotIDs); i++ {
		if gotIDs[i] <= gotIDs[i-1] {
			t.Fatalf("non-unique or non-increasing BIGSERIAL IDs: %v", gotIDs)
		}
	}

	// Cursor pagination via ListEventsAfter with page size 25.
	var replayed []model.AgentEvent
	var cursor int64
	for {
		page, err := chats.ListEventsAfter(acme, "s1", cursor, 25)
		if err != nil {
			t.Fatalf("ListEventsAfter(cursor=%d): %v", cursor, err)
		}
		if len(page) == 0 {
			break
		}
		for _, ev := range page {
			if ev.ID <= cursor {
				t.Fatalf("event ID %d not strictly greater than cursor %d", ev.ID, cursor)
			}
			cursor = ev.ID
		}
		replayed = append(replayed, page...)
	}
	if len(replayed) != totalEvents {
		t.Fatalf("replayed %d events, want %d", len(replayed), totalEvents)
	}
	if allEv, err := chats.ListEvents(acme, "s1"); err != nil || len(allEv) != totalEvents {
		t.Fatalf("ListEvents(s1) = (%d, %v), want %d", len(allEv), err, totalEvents)
	}
	// Default limit (<=0) check.
	if page, err := chats.ListEventsAfter(acme, "s1", 0, 0); err != nil || len(page) != totalEvents {
		t.Fatalf("ListEventsAfter(limit=0) = (%d, %v), want %d", len(page), err, totalEvents)
	}

	// Cross-tenant isolation on ChatStore.
	if got, err := chats.FindSession(beta, "s1"); err != nil || got != nil {
		t.Fatalf("beta FindSession(s1) = (%+v, %v), want nil", got, err)
	}
	if got, err := chats.ListEventsAfter(beta, "s1", 0, 50); err != nil || len(got) != 0 {
		t.Fatalf("beta ListEventsAfter(s1) = (%+v, %v), want empty", got, err)
	}
	if err := chats.UpdateMessage(beta, "s1", "m1", "hacked"); err != nil {
		t.Fatalf("beta UpdateMessage: %v", err)
	}
	if msgsAfter, err := chats.ListMessages(acme, "s1"); err != nil || msgsAfter[0].Content != "hello" {
		t.Fatalf("acme m1 after beta update = (%+v, %v)", msgsAfter, err)
	}
}
