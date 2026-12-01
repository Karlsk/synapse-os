package postgres

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/Karlsk/synapse-os/internal/core/model"
	"github.com/Karlsk/synapse-os/internal/infra/db"
)

func TestMigration00003UpDownUpRoundTrip(t *testing.T) {
	t.Parallel()

	d := db.NewTestSchemaDB(t, MigrationsFS, "migrations")
	ctx := context.Background()

	verBefore, err := db.MigrateVersion(ctx, d.Pool(), MigrationsFS, "migrations")
	if err != nil {
		t.Fatalf("MigrateVersion(before): %v", err)
	}
	if verBefore < 3 {
		t.Fatalf("expected migration version >= 3, got %d", verBefore)
	}

	// Roll back 00003 (1 step) and re-apply cleanly.
	if err := MigrateDownOne(ctx, d.Pool()); err != nil {
		t.Fatalf("MigrateDownOne(00003): %v", err)
	}
	verDown, err := db.MigrateVersion(ctx, d.Pool(), MigrationsFS, "migrations")
	if err != nil {
		t.Fatalf("MigrateVersion(after down): %v", err)
	}
	if verDown != verBefore-1 {
		t.Fatalf("version after down = %d, want %d", verDown, verBefore-1)
	}

	if err := Migrate(ctx, d.Pool()); err != nil {
		t.Fatalf("Migrate(re-apply 00003): %v", err)
	}
	verAfter, err := db.MigrateVersion(ctx, d.Pool(), MigrationsFS, "migrations")
	if err != nil {
		t.Fatalf("MigrateVersion(after re-up): %v", err)
	}
	if verAfter != verBefore {
		t.Fatalf("version after re-up = %d, want %d", verAfter, verBefore)
	}
}

func TestProjectAndProjectItemStores(t *testing.T) {
	t.Parallel()

	d := db.NewTestSchemaDB(t, MigrationsFS, "migrations")
	projects := NewProjectStore(d.Pool())
	items := NewProjectItemStore(d.Pool())

	// Fail-closed checks without tenant context.
	assertTenantFailClosed(t, "ProjectStore.Save", func(ctx context.Context) error { return projects.Save(ctx, model.Project{ID: "p1"}) })
	assertTenantFailClosed(t, "ProjectStore.Find", func(ctx context.Context) error { _, err := projects.Find(ctx, "p1"); return err })
	assertTenantFailClosed(t, "ProjectStore.List", func(ctx context.Context) error { _, err := projects.List(ctx); return err })
	assertTenantFailClosed(t, "ProjectStore.SaveMember", func(ctx context.Context) error {
		return projects.SaveMember(ctx, model.ProjectMember{ProjectID: "p1", Username: "ada"})
	})
	assertTenantFailClosed(t, "ProjectStore.Members", func(ctx context.Context) error { _, err := projects.Members(ctx, "p1"); return err })
	assertTenantFailClosed(t, "ProjectStore.ProjectsOf", func(ctx context.Context) error { _, err := projects.ProjectsOf(ctx, "ada"); return err })
	assertTenantFailClosed(t, "ProjectItemStore.Assign", func(ctx context.Context) error { return items.Assign(ctx, model.ProjectItemAgent, "a1", "p1") })
	assertTenantFailClosed(t, "ProjectItemStore.Unassign", func(ctx context.Context) error { return items.Unassign(ctx, model.ProjectItemAgent, "a1") })
	assertTenantFailClosed(t, "ProjectItemStore.ProjectOf", func(ctx context.Context) error {
		_, _, err := items.ProjectOf(ctx, model.ProjectItemAgent, "a1")
		return err
	})
	assertTenantFailClosed(t, "ProjectItemStore.Items", func(ctx context.Context) error { _, err := items.Items(ctx, model.ProjectItemAgent, "p1"); return err })

	acme := companyCtx(t, "acme")
	beta := companyCtx(t, "beta")
	t0 := time.Date(2026, 11, 30, 8, 0, 0, 0, time.UTC)

	if got, err := projects.Find(acme, "missing"); err != nil || got != nil {
		t.Fatalf("Find(missing) = (%+v, %v), want (nil, nil)", got, err)
	}

	p1 := model.Project{
		ID:          "p1",
		Name:        "看板",
		Description: "项目说明",
		Owner:       "ada",
		Status:      model.ProjectStatusActive,
		CreatedAt:   t0,
		UpdatedAt:   t0,
	}
	if err := projects.Save(acme, p1); err != nil {
		t.Fatalf("projects.Save(p1): %v", err)
	}
	archivedAt := t0.Add(2 * time.Minute)
	p1.Status = model.ProjectStatusArchived
	p1.UpdatedAt = archivedAt
	p1.ArchivedAt = &archivedAt
	if err := projects.Save(acme, p1); err != nil {
		t.Fatalf("projects.Save(p1 archive): %v", err)
	}
	p2 := model.Project{
		ID:        "p2",
		Name:      "研发",
		Owner:     "bob",
		Status:    model.ProjectStatusActive,
		CreatedAt: t0,
		UpdatedAt: t0.Add(time.Minute),
	}
	if err := projects.Save(acme, p2); err != nil {
		t.Fatalf("projects.Save(p2): %v", err)
	}

	gotP1, err := projects.Find(acme, "p1")
	if err != nil || gotP1 == nil || gotP1.Status != model.ProjectStatusArchived || gotP1.ArchivedAt == nil || !gotP1.ArchivedAt.Equal(archivedAt) {
		t.Fatalf("Find(p1) = (%+v, %v)", gotP1, err)
	}
	list, err := projects.List(acme)
	if err != nil || len(list) != 2 || list[0].ID != "p1" || list[1].ID != "p2" {
		t.Fatalf("List(acme) = (%+v, %v), want [p1, p2] by updated_at DESC", list, err)
	}

	// Members: active filter & created_at ASC ordering.
	if err := projects.SaveMember(acme, model.ProjectMember{ProjectID: "p1", Username: "carol", AddedBy: "ada", Active: true, CreatedAt: t0.Add(2 * time.Second), UpdatedAt: t0.Add(2 * time.Second)}); err != nil {
		t.Fatalf("SaveMember(carol): %v", err)
	}
	if err := projects.SaveMember(acme, model.ProjectMember{ProjectID: "p1", Username: "ada", AddedBy: "ada", Active: true, CreatedAt: t0, UpdatedAt: t0}); err != nil {
		t.Fatalf("SaveMember(ada): %v", err)
	}
	if err := projects.SaveMember(acme, model.ProjectMember{ProjectID: "p1", Username: "bob", AddedBy: "ada", Active: true, CreatedAt: t0.Add(time.Second), UpdatedAt: t0.Add(time.Second)}); err != nil {
		t.Fatalf("SaveMember(bob active): %v", err)
	}
	if err := projects.SaveMember(acme, model.ProjectMember{ProjectID: "p1", Username: "bob", AddedBy: "ada", Active: false, CreatedAt: t0.Add(time.Second), UpdatedAt: t0.Add(3 * time.Second)}); err != nil {
		t.Fatalf("SaveMember(bob leave): %v", err)
	}
	members, err := projects.Members(acme, "p1")
	if err != nil || len(members) != 2 || members[0].Username != "ada" || members[1].Username != "carol" {
		t.Fatalf("Members(p1) = (%+v, %v), want [ada, carol]", members, err)
	}
	if projs, err := projects.ProjectsOf(acme, "bob"); err != nil || len(projs) != 0 {
		t.Fatalf("ProjectsOf(bob) = (%v, %v), want empty", projs, err)
	}
	if projs, err := projects.ProjectsOf(acme, "ada"); err != nil || !slices.Equal(projs, []string{"p1"}) {
		t.Fatalf("ProjectsOf(ada) = (%v, %v), want [p1]", projs, err)
	}

	// ProjectItemStore: exclusive assignment, kind isolation, unassign.
	if pid, ok, err := items.ProjectOf(acme, model.ProjectItemAgent, "a1"); err != nil || ok || pid != "" {
		t.Fatalf("ProjectOf(missing) = (%q, %v, %v), want ('', false, nil)", pid, ok, err)
	}
	if err := items.Assign(acme, model.ProjectItemAgent, "a1", "p1"); err != nil {
		t.Fatalf("Assign(a1->p1): %v", err)
	}
	if err := items.Assign(acme, model.ProjectItemAgent, "a1", "p2"); err != nil {
		t.Fatalf("Assign(a1->p2): %v", err)
	}
	if pid, ok, err := items.ProjectOf(acme, model.ProjectItemAgent, "a1"); err != nil || !ok || pid != "p2" {
		t.Fatalf("ProjectOf(a1) = (%q, %v, %v), want ('p2', true, nil)", pid, ok, err)
	}
	if got, err := items.Items(acme, model.ProjectItemAgent, "p1"); err != nil || len(got) != 0 {
		t.Fatalf("Items(p1) = (%v, %v), want empty", got, err)
	}
	if err := items.Unassign(acme, model.ProjectItemAgent, "a1"); err != nil {
		t.Fatalf("Unassign(a1): %v", err)
	}
	if pid, ok, err := items.ProjectOf(acme, model.ProjectItemAgent, "a1"); err != nil || ok || pid != "" {
		t.Fatalf("ProjectOf(a1 after unassign) = (%q, %v, %v), want ('', false, nil)", pid, ok, err)
	}

	if err := items.Assign(acme, model.ProjectItemTask, "t1", "p1"); err != nil {
		t.Fatalf("Assign(task t1): %v", err)
	}
	if err := items.Assign(acme, model.ProjectItemFile, "t1", "p2"); err != nil {
		t.Fatalf("Assign(file t1): %v", err)
	}
	if got, err := items.Items(acme, model.ProjectItemTask, "p1"); err != nil || !slices.Equal(got, []string{"t1"}) {
		t.Fatalf("Items(task, p1) = (%v, %v), want [t1]", got, err)
	}
	if pid, ok, err := items.ProjectOf(acme, model.ProjectItemFile, "t1"); err != nil || !ok || pid != "p2" {
		t.Fatalf("ProjectOf(file, t1) = (%q, %v, %v), want ('p2', true, nil)", pid, ok, err)
	}

	// Cross-tenant isolation with identical IDs.
	if got, err := projects.Find(beta, "p1"); err != nil || got != nil {
		t.Fatalf("beta Find(p1) = (%+v, %v), want nil", got, err)
	}
	if got, err := items.Items(beta, model.ProjectItemTask, "p1"); err != nil || len(got) != 0 {
		t.Fatalf("beta Items(p1) = (%v, %v), want empty", got, err)
	}
	if err := projects.Save(beta, model.Project{ID: "p1", Name: "别家", Owner: "eve", Status: model.ProjectStatusActive, CreatedAt: t0, UpdatedAt: t0}); err != nil {
		t.Fatalf("beta Save(p1): %v", err)
	}
	if err := items.Assign(beta, model.ProjectItemTask, "t1", "p9"); err != nil {
		t.Fatalf("beta Assign(t1): %v", err)
	}
	if got, err := projects.Find(acme, "p1"); err != nil || got == nil || got.Name != "看板" {
		t.Fatalf("acme Find(p1) after beta write = (%+v, %v)", got, err)
	}
	if pid, ok, err := items.ProjectOf(acme, model.ProjectItemTask, "t1"); err != nil || !ok || pid != "p1" {
		t.Fatalf("acme ProjectOf(t1) after beta write = (%q, %v, %v)", pid, ok, err)
	}
}

func TestWorkFileStoreConcurrentLinkAndVisibility(t *testing.T) {
	t.Parallel()

	d := db.NewTestSchemaDB(t, MigrationsFS, "migrations")
	files := NewWorkFileStore(d.Pool())

	// Fail-closed checks (including empty-slice short-circuits).
	assertTenantFailClosed(t, "WorkFileStore.Save", func(ctx context.Context) error { return files.Save(ctx, model.WorkFile{ID: "f1"}) })
	assertTenantFailClosed(t, "WorkFileStore.Find", func(ctx context.Context) error { _, err := files.Find(ctx, "f1"); return err })
	assertTenantFailClosed(t, "WorkFileStore.ListFor", func(ctx context.Context) error { _, err := files.ListFor(ctx, "", nil); return err })
	assertTenantFailClosed(t, "WorkFileStore.Untagged", func(ctx context.Context) error { _, err := files.Untagged(ctx, 10); return err })
	assertTenantFailClosed(t, "WorkFileStore.Link", func(ctx context.Context) error { return files.Link(ctx, "f1", "s1", "m1") })
	assertTenantFailClosed(t, "WorkFileStore.Messages(nil)", func(ctx context.Context) error { _, err := files.Messages(ctx, nil); return err })
	assertTenantFailClosed(t, "WorkFileStore.CountByStorage", func(ctx context.Context) error { _, err := files.CountByStorage(ctx); return err })

	acme := companyCtx(t, "acme")
	beta := companyCtx(t, "beta")
	t0 := time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)

	mkFile := func(id, owner, agentID, taskID, storage string, at time.Time) model.WorkFile {
		return model.WorkFile{
			ID:        id,
			Name:      id + ".md",
			Kind:      model.WorkFileDocument,
			MimeType:  "text/markdown",
			Size:      42,
			Storage:   storage,
			Location:  "loc/" + id,
			Owner:     owner,
			AgentID:   agentID,
			TaskID:    taskID,
			Origin:    model.WorkFileOriginChat,
			CreatedAt: at,
			UpdatedAt: at,
			TagState:  model.TagStatePending,
		}
	}

	if got, err := files.Find(acme, "missing"); err != nil || got != nil {
		t.Fatalf("Find(missing) = (%+v, %v), want (nil, nil)", got, err)
	}

	// Save files: a (ada, deleted), b (bob, shared agent), c (bob, private), d (empty owner, unowned).
	if err := files.Save(acme, mkFile("a", "ada", "", "", model.WorkFileStorageInternal, t0)); err != nil {
		t.Fatalf("Save(a): %v", err)
	}
	if err := files.Save(acme, mkFile("b", "bob", "shared", "", model.WorkFileStorageInternal, t0.Add(time.Second))); err != nil {
		t.Fatalf("Save(b): %v", err)
	}
	if err := files.Save(acme, mkFile("c", "bob", "", "t1", model.WorkFileStorageLink, t0.Add(2*time.Second))); err != nil {
		t.Fatalf("Save(c): %v", err)
	}
	if err := files.Save(acme, mkFile("d", "", "", "", model.WorkFileStorageInternal, t0.Add(3*time.Second))); err != nil {
		t.Fatalf("Save(d): %v", err)
	}

	// Soft delete 'a'.
	fa, err := files.Find(acme, "a")
	if err != nil || fa == nil {
		t.Fatalf("Find(a) = (%+v, %v)", fa, err)
	}
	if err := files.Save(acme, fa.MarkDeleted(t0.Add(4*time.Second))); err != nil {
		t.Fatalf("Save(a deleted): %v", err)
	}

	// Find still returns soft-deleted row; ListFor excludes it.
	if got, err := files.Find(acme, "a"); err != nil || got == nil || !got.Deleted {
		t.Fatalf("Find(a deleted) = (%+v, %v)", got, err)
	}

	// ListFor visibility checks.
	gotAda, err := files.ListFor(acme, "ada", []string{"shared"})
	if err != nil || len(gotAda) != 1 || gotAda[0].ID != "b" {
		t.Fatalf("ListFor(ada, [shared]) = (%+v, %v), want [b]", gotAda, err)
	}
	gotBob, err := files.ListFor(acme, "bob", nil)
	if err != nil || len(gotBob) != 2 || gotBob[0].ID != "c" || gotBob[1].ID != "b" {
		t.Fatalf("ListFor(bob, nil) = (%+v, %v), want [c, b]", gotBob, err)
	}
	// Approved Option A Java parity: owner=="" lists ONLY agentIDs' files, NOT empty-owner row 'd'.
	gotAgentOnly, err := files.ListFor(acme, "", []string{"shared"})
	if err != nil || len(gotAgentOnly) != 1 || gotAgentOnly[0].ID != "b" {
		t.Fatalf("ListFor('', [shared]) = (%+v, %v), want [b] only (must not match owner='' row d)", gotAgentOnly, err)
	}
	gotEmpty, err := files.ListFor(acme, "", nil)
	if err != nil || len(gotEmpty) != 0 {
		t.Fatalf("ListFor('', nil) = (%+v, %v), want empty slice", gotEmpty, err)
	}

	// Tags round-trip & Untagged queue (created_at ASC, limit < 1 clamped to 1).
	fb, err := files.Find(acme, "b")
	if err != nil || fb == nil {
		t.Fatalf("Find(b) = (%+v, %v)", fb, err)
	}
	if err := files.Save(acme, fb.WithTags([]string{"周报", " #方案 ", "周报"}, model.TagStateAgent)); err != nil {
		t.Fatalf("Save(b tagged): %v", err)
	}
	fbAfter, err := files.Find(acme, "b")
	if err != nil || fbAfter == nil || !slices.Equal(fbAfter.Tags, []string{"周报", "方案"}) || fbAfter.TagState != model.TagStateAgent {
		t.Fatalf("Find(b tagged) = (%+v, %v)", fbAfter, err)
	}
	untaggedOne, err := files.Untagged(acme, 0)
	if err != nil || len(untaggedOne) != 1 || untaggedOne[0].ID != "c" {
		t.Fatalf("Untagged(0) = (%+v, %v), want [c] (clamped to 1, oldest first)", untaggedOne, err)
	}
	untaggedAll, err := files.Untagged(acme, 10)
	if err != nil || len(untaggedAll) != 2 || untaggedAll[0].ID != "c" || untaggedAll[1].ID != "d" {
		t.Fatalf("Untagged(10) = (%+v, %v), want [c, d]", untaggedAll, err)
	}

	// CountByStorage excludes soft-deleted 'a'.
	counts, err := files.CountByStorage(acme)
	if err != nil || counts[model.WorkFileStorageInternal] != 2 || counts[model.WorkFileStorageLink] != 1 {
		t.Fatalf("CountByStorage = (%v, %v), want internal=2, link=1", counts, err)
	}

	// Concurrent 16-goroutine Link idempotency + Messages ordering + empty slice short-circuit.
	if msgs, err := files.Messages(acme, nil); err != nil || len(msgs) != 0 {
		t.Fatalf("Messages(nil) = (%v, %v), want empty map", msgs, err)
	}
	const workers = 16
	var wg sync.WaitGroup
	errCh := make(chan error, workers)
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := files.Link(acme, "b", "s1", "m1"); err != nil {
				errCh <- err
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent Link returned error: %v", err)
	}
	time.Sleep(5 * time.Millisecond)
	if err := files.Link(acme, "b", "s1", "m2"); err != nil {
		t.Fatalf("Link(m2): %v", err)
	}
	msgs, err := files.Messages(acme, []string{"b", "c"})
	if err != nil {
		t.Fatalf("Messages: %v", err)
	}
	if len(msgs) != 1 || !slices.Equal(msgs["b"], []string{"m1", "m2"}) {
		t.Fatalf("Messages([b, c]) = %v, want map[b:[m1 m2]]", msgs)
	}

	// Cross-tenant isolation.
	if got, err := files.Find(beta, "b"); err != nil || got != nil {
		t.Fatalf("beta Find(b) = (%+v, %v), want nil", got, err)
	}
	if got, err := files.ListFor(beta, "bob", []string{"shared"}); err != nil || len(got) != 0 {
		t.Fatalf("beta ListFor = (%+v, %v), want empty", got, err)
	}
	if err := files.Save(beta, mkFile("b", "carol", "", "", model.WorkFileStorageInternal, t0)); err != nil {
		t.Fatalf("beta Save(b): %v", err)
	}
	if err := files.Link(beta, "b", "s9", "m9"); err != nil {
		t.Fatalf("beta Link(b): %v", err)
	}
	if got, err := files.Find(acme, "b"); err != nil || got == nil || got.Owner != "bob" {
		t.Fatalf("acme Find(b) after beta write = (%+v, %v)", got, err)
	}
	if got, err := files.Messages(acme, []string{"b"}); err != nil || !slices.Equal(got["b"], []string{"m1", "m2"}) {
		t.Fatalf("acme Messages(b) after beta write = (%v, %v)", got, err)
	}
}

func TestFileFolderAndSkillStores(t *testing.T) {
	t.Parallel()

	d := db.NewTestSchemaDB(t, MigrationsFS, "migrations")
	folders := NewFileFolderStore(d.Pool())
	skills := NewSkillStore(d.Pool())
	deletions := NewSkillDeletionStore(d.Pool())

	// Fail-closed checks across all 3 stores.
	assertTenantFailClosed(t, "FileFolderStore.Save", func(ctx context.Context) error { return folders.Save(ctx, model.FileFolder{ID: "d1"}) })
	assertTenantFailClosed(t, "FileFolderStore.Find", func(ctx context.Context) error { _, err := folders.Find(ctx, "d1"); return err })
	assertTenantFailClosed(t, "FileFolderStore.List", func(ctx context.Context) error { _, err := folders.List(ctx, "ada"); return err })
	assertTenantFailClosed(t, "FileFolderStore.Owners", func(ctx context.Context) error { _, err := folders.Owners(ctx); return err })
	assertTenantFailClosed(t, "FileFolderStore.Placements", func(ctx context.Context) error { _, err := folders.Placements(ctx, "ada"); return err })
	assertTenantFailClosed(t, "FileFolderStore.Place", func(ctx context.Context) error { return folders.Place(ctx, "ada", "f1", "d1", "user") })
	assertTenantFailClosed(t, "SkillStore.List", func(ctx context.Context) error { _, err := skills.List(ctx); return err })
	assertTenantFailClosed(t, "SkillStore.Find", func(ctx context.Context) error { _, err := skills.Find(ctx, "s1"); return err })
	assertTenantFailClosed(t, "SkillStore.Save", func(ctx context.Context) error { return skills.Save(ctx, model.Skill{ID: "s1"}) })
	assertTenantFailClosed(t, "SkillStore.Binding", func(ctx context.Context) error { _, _, err := skills.Binding(ctx, "agent", "a1"); return err })
	assertTenantFailClosed(t, "SkillStore.Bind", func(ctx context.Context) error { return skills.Bind(ctx, "agent", "a1", nil) })
	assertTenantFailClosed(t, "SkillDeletionStore.Save", func(ctx context.Context) error { return deletions.Save(ctx, model.SkillDeletion{ID: "sd1"}) })
	assertTenantFailClosed(t, "SkillDeletionStore.Find", func(ctx context.Context) error { _, err := deletions.Find(ctx, "sd1"); return err })
	assertTenantFailClosed(t, "SkillDeletionStore.ForAgent", func(ctx context.Context) error { _, err := deletions.ForAgent(ctx, "a1"); return err })

	acme := companyCtx(t, "acme")
	beta := companyCtx(t, "beta")
	t0 := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)

	// 1. FileFolderStore: soft-delete filtering & placement overwrite (including root '').
	top := model.FileFolder{ID: "d1", Owner: "ada", Name: "项目", ParentID: "", Deleted: false, CreatedAt: t0, UpdatedAt: t0}
	child := model.FileFolder{ID: "d2", Owner: "ada", Name: "Q4", ParentID: "d1", Deleted: false, CreatedAt: t0, UpdatedAt: t0}
	bobDir := model.FileFolder{ID: "d3", Owner: "bob", Name: "其他", ParentID: "", Deleted: false, CreatedAt: t0, UpdatedAt: t0}
	for _, f := range []model.FileFolder{top, child, bobDir} {
		if err := folders.Save(acme, f); err != nil {
			t.Fatalf("folders.Save(%s): %v", f.ID, err)
		}
	}
	if list, err := folders.List(acme, "ada"); err != nil || len(list) != 2 || list[0].ID != "d2" || list[1].ID != "d1" {
		t.Fatalf("folders.List(ada) = (%+v, %v), want [d2(Q4), d1(项目)] by name ASC", list, err)
	}
	if owners, err := folders.Owners(acme); err != nil || len(owners) != 2 {
		t.Fatalf("folders.Owners(acme) = (%v, %v), want 2 owners", owners, err)
	}

	// Soft-delete d1 -> excluded from Find/List/Owners (bob's folder deleted too -> owners shrinks).
	top.Deleted = true
	top.UpdatedAt = t0.Add(time.Minute)
	if err := folders.Save(acme, top); err != nil {
		t.Fatalf("folders.Save(d1 deleted): %v", err)
	}
	if got, err := folders.Find(acme, "d1"); err != nil || got != nil {
		t.Fatalf("folders.Find(d1 deleted) = (%+v, %v), want (nil, nil)", got, err)
	}
	if list, err := folders.List(acme, "ada"); err != nil || len(list) != 1 || list[0].ID != "d2" {
		t.Fatalf("folders.List(ada after delete) = (%+v, %v), want [d2]", list, err)
	}

	if err := folders.Place(acme, "ada", "f1", "d2", "auto"); err != nil {
		t.Fatalf("folders.Place(f1->d2): %v", err)
	}
	if err := folders.Place(acme, "ada", "f1", "", "user"); err != nil {
		t.Fatalf("folders.Place(f1->root): %v", err)
	}
	if err := folders.Place(acme, "bob", "f1", "d3", "user"); err != nil {
		t.Fatalf("folders.Place(bob): %v", err)
	}
	adaPlaced, err := folders.Placements(acme, "ada")
	if err != nil || len(adaPlaced) != 1 || adaPlaced["f1"] != "" {
		t.Fatalf("Placements(ada) = (%v, %v), want map[f1:'']", adaPlaced, err)
	}
	bobPlaced, err := folders.Placements(acme, "bob")
	if err != nil || bobPlaced["f1"] != "d3" {
		t.Fatalf("Placements(bob) = (%v, %v), want map[f1:d3]", bobPlaced, err)
	}

	// 2. SkillStore: upsert preserving created_by, List order, and three-state Binding.
	if got, err := skills.Find(acme, "missing"); err != nil || got != nil {
		t.Fatalf("skills.Find(missing) = (%+v, %v), want (nil, nil)", got, err)
	}
	s1 := model.Skill{
		ID: "s1", Name: "写作", Description: "desc", Category: "cat", Content: "body1",
		Space: "team:eng", Enabled: true, Deleted: false, CreatedBy: "ada", UpdatedBy: "ada",
		CreatedAt: t0, UpdatedAt: t0,
	}
	s2 := model.Skill{
		ID: "s2", Name: "代码评审", Content: "body2", Space: "company", Enabled: true, Deleted: true,
		CreatedBy: "ada", UpdatedBy: "ada", CreatedAt: t0, UpdatedAt: t0,
	}
	if err := skills.Save(acme, s1); err != nil {
		t.Fatalf("skills.Save(s1): %v", err)
	}
	if err := skills.Save(acme, s2); err != nil {
		t.Fatalf("skills.Save(s2): %v", err)
	}
	// Upsert s1 with different CreatedBy; original CreatedBy must remain preserved.
	s1.Name = "写作规范"
	s1.Enabled = false
	s1.CreatedBy = "should-not-overwrite"
	s1.UpdatedBy = "bob"
	s1.UpdatedAt = t0.Add(time.Minute)
	if err := skills.Save(acme, s1); err != nil {
		t.Fatalf("skills.Save(s1 update): %v", err)
	}
	gotS1, err := skills.Find(acme, "s1")
	if err != nil || gotS1 == nil || gotS1.Name != "写作规范" || gotS1.Enabled || gotS1.CreatedBy != "ada" || gotS1.UpdatedBy != "bob" {
		t.Fatalf("skills.Find(s1) = (%+v, %v)", gotS1, err)
	}
	skillList, err := skills.List(acme)
	if err != nil || len(skillList) != 2 || skillList[0].ID != "s2" || skillList[1].ID != "s1" {
		t.Fatalf("skills.List(acme) = (%+v, %v), want [s2, s1] ordered by name ASC (including soft-deleted)", skillList, err)
	}

	// Binding three-state check:
	// State 1: never bound -> (nil, false, nil)
	if ids, ok, err := skills.Binding(acme, "agent", "a1"); err != nil || ok || ids != nil {
		t.Fatalf("Binding(absent) = (%v, %v, %v), want (nil, false, nil)", ids, ok, err)
	}
	// State 2: explicitly bound to empty slice -> ([]string{}, true, nil)
	if err := skills.Bind(acme, "task", "t1", []string{}); err != nil {
		t.Fatalf("Bind(empty): %v", err)
	}
	if ids, ok, err := skills.Binding(acme, "task", "t1"); err != nil || !ok || ids == nil || len(ids) != 0 {
		t.Fatalf("Binding(explicit empty) = (%#v, %v, %v), want ([]string{}, true, nil)", ids, ok, err)
	}
	// State 3: ordered UUID list preserved exactly
	if err := skills.Bind(acme, "agent", "a1", []string{"s2", "s1"}); err != nil {
		t.Fatalf("Bind([s2, s1]): %v", err)
	}
	if ids, ok, err := skills.Binding(acme, "agent", "a1"); err != nil || !ok || !slices.Equal(ids, []string{"s2", "s1"}) {
		t.Fatalf("Binding(ordered) = (%v, %v, %v), want ([s2 s1], true, nil)", ids, ok, err)
	}

	// 3. SkillDeletionStore: upsert, Find, ForAgent DESC.
	if got, err := deletions.Find(acme, "missing"); err != nil || got != nil {
		t.Fatalf("deletions.Find(missing) = (%+v, %v), want (nil, nil)", got, err)
	}
	sd1 := model.SkillDeletion{
		ID: "sd1", SkillID: "s1", SkillName: "写作规范", AgentID: "a1", Requester: "ada",
		SessionID: "cs1", MessageID: "m1", Status: model.SkillDeletionPending, CreatedAt: t0, UpdatedAt: t0,
	}
	sd2 := model.SkillDeletion{
		ID: "sd2", SkillID: "s2", SkillName: "代码评审", AgentID: "a1", Requester: "ada",
		SessionID: "cs1", MessageID: "m2", Status: model.SkillDeletionConfirmed, CreatedAt: t0.Add(time.Minute), UpdatedAt: t0.Add(time.Minute),
	}
	if err := deletions.Save(acme, sd1); err != nil {
		t.Fatalf("deletions.Save(sd1): %v", err)
	}
	if err := deletions.Save(acme, sd2); err != nil {
		t.Fatalf("deletions.Save(sd2): %v", err)
	}
	sd1.Status = model.SkillDeletionCancelled
	sd1.UpdatedAt = t0.Add(2 * time.Minute)
	if err := deletions.Save(acme, sd1); err != nil {
		t.Fatalf("deletions.Save(sd1 cancel): %v", err)
	}
	if got, err := deletions.Find(acme, "sd1"); err != nil || got == nil || got.Status != model.SkillDeletionCancelled {
		t.Fatalf("deletions.Find(sd1) = (%+v, %v)", got, err)
	}
	cards, err := deletions.ForAgent(acme, "a1")
	if err != nil || len(cards) != 2 || cards[0].ID != "sd2" || cards[1].ID != "sd1" {
		t.Fatalf("deletions.ForAgent(a1) = (%+v, %v), want [sd2, sd1] by created_at DESC", cards, err)
	}

	// Cross-tenant isolation across folders, skills, bindings, and deletions.
	if got, err := folders.Find(beta, "d2"); err != nil || got != nil {
		t.Fatalf("beta folders.Find(d2) = (%+v, %v), want nil", got, err)
	}
	if got, err := skills.List(beta); err != nil || len(got) != 0 {
		t.Fatalf("beta skills.List = (%+v, %v), want empty", got, err)
	}
	if ids, ok, err := skills.Binding(beta, "agent", "a1"); err != nil || ok || ids != nil {
		t.Fatalf("beta skills.Binding = (%v, %v, %v), want (nil, false, nil)", ids, ok, err)
	}
	if got, err := deletions.ForAgent(beta, "a1"); err != nil || len(got) != 0 {
		t.Fatalf("beta deletions.ForAgent = (%+v, %v), want empty", got, err)
	}
	if err := skills.Bind(beta, "agent", "a1", []string{"s9"}); err != nil {
		t.Fatalf("beta Bind: %v", err)
	}
	if ids, ok, err := skills.Binding(acme, "agent", "a1"); err != nil || !ok || !slices.Equal(ids, []string{"s2", "s1"}) {
		t.Fatalf("acme Binding after beta write = (%v, %v, %v)", ids, ok, err)
	}
}
