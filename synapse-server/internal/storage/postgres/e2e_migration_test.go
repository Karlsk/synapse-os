package postgres

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/Karlsk/synapse-os/internal/core/model"
	"github.com/Karlsk/synapse-os/internal/infra/db"
)

func TestE2EMigrations47TablesUpDownUpAnd38StoreWiring(t *testing.T) {
	t.Parallel()

	d := db.NewTestSchemaDB(t, MigrationsFS, "migrations")
	ctx := context.Background()

	countSchemaTables := func() int {
		t.Helper()
		var cnt int
		err := d.Pool().QueryRow(ctx, `
			SELECT COUNT(*)
			  FROM information_schema.tables
			 WHERE table_schema = current_schema()
			   AND table_type = 'BASE TABLE'`).Scan(&cnt)
		if err != nil {
			t.Fatalf("count schema tables: %v", err)
		}
		return cnt
	}

	// 1. After initial Migrate (00001..00007): exact 48 tables (47 business/global + 1 goose_db_version).
	if got := countSchemaTables(); got != 48 {
		t.Fatalf("tables after initial Migrate = %d, want 48 (47 domain/global + goose_db_version)", got)
	}

	// 2. Idempotent repeat Migrate leaves table count unchanged and version == 7.
	if err := Migrate(ctx, d.Pool()); err != nil {
		t.Fatalf("idempotent Migrate: %v", err)
	}
	ver, err := db.MigrateVersion(ctx, d.Pool(), MigrationsFS, "migrations")
	if err != nil || ver != 7 {
		t.Fatalf("MigrateVersion = (%d, %v), want (7, nil)", ver, err)
	}
	if got := countSchemaTables(); got != 48 {
		t.Fatalf("tables after idempotent Migrate = %d, want 48", got)
	}

	// 3. Step down all 7 migrations one by one -> 0 business/global tables remaining (only goose_db_version == 1).
	for i := range 7 {
		if err := MigrateDownOne(ctx, d.Pool()); err != nil {
			t.Fatalf("MigrateDownOne step %d: %v", i+1, err)
		}
	}
	verDown, err := db.MigrateVersion(ctx, d.Pool(), MigrationsFS, "migrations")
	if err != nil || verDown != 0 {
		t.Fatalf("MigrateVersion after 7 downs = (%d, %v), want (0, nil)", verDown, err)
	}
	if got := countSchemaTables(); got != 1 {
		t.Fatalf("tables after 7 downs = %d, want 1 (goose_db_version only, 0 residual tables)", got)
	}

	// 4. Re-apply all 7 migrations cleanly -> exact 48 tables restored.
	if err := Migrate(ctx, d.Pool()); err != nil {
		t.Fatalf("Migrate re-apply: %v", err)
	}
	if got := countSchemaTables(); got != 48 {
		t.Fatalf("tables after re-apply Migrate = %d, want 48", got)
	}

	// 5. NewStores fail-fast panic checks on nil pool / nil tx.
	assertPanics(t, "NewStores(nil, tx)", func() { _ = NewStores(nil, d) })
	assertPanics(t, "NewStores(pool, nil)", func() { _ = NewStores(d.Pool(), nil) })

	// 6. NewStores wires all 39 fields (Tx + 38 stores) non-nil.
	stores := NewStores(d.Pool(), d)
	val := reflect.ValueOf(stores).Elem()
	typ := val.Type()
	if typ.NumField() != 39 {
		t.Fatalf("Stores struct has %d fields, want 39 (Tx + 38 stores)", typ.NumField())
	}
	for i := range typ.NumField() {
		if val.Field(i).IsNil() {
			t.Fatalf("Stores.%s is nil after NewStores", typ.Field(i).Name)
		}
	}

	// 7. End-to-end dual-tenant transaction commit, rollback, and cross-tenant isolation smoke test.
	acme := companyCtx(t, "acme")
	beta := companyCtx(t, "beta")
	now := time.Now().UTC().Truncate(time.Millisecond)

	if err := stores.Tx.WithinTx(acme, func(txCtx context.Context) error {
		if _, err := stores.Company.Save(txCtx, model.Company{ID: "acme", Name: "Acme Corp", Enabled: true, CreatedAt: now, UpdatedAt: now}); err != nil {
			return err
		}
		if _, err := stores.Agent.Create(txCtx, model.Agent{ID: "a-e2e", Name: "E2E Agent", Status: model.AgentStatusActive, CreatedAt: now, UpdatedAt: now}); err != nil {
			return err
		}
		return stores.Notice.Save(txCtx, model.Notice{
			ID: "n-e2e", Owner: "ada", Key: "e2e:1", Kind: model.NoticeKindNotice, State: model.NoticeStateOpen,
			Title: "Committed", CreatedAt: now, UpdatedAt: now,
		})
	}); err != nil {
		t.Fatalf("WithinTx(commit): %v", err)
	}

	// Rolled-back transaction must leave zero trace.
	sentinelErr := errors.New("force rollback")
	if err := stores.Tx.WithinTx(acme, func(txCtx context.Context) error {
		if err := stores.Notice.Save(txCtx, model.Notice{
			ID: "n-rb", Owner: "ada", Key: "e2e:rb", Kind: model.NoticeKindNotice, State: model.NoticeStateOpen,
			Title: "Rolled back", CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			return err
		}
		return sentinelErr
	}); !errors.Is(err, sentinelErr) {
		t.Fatalf("WithinTx(rollback) err = %v, want sentinelErr", err)
	}

	// Verify acme sees committed rows only, never rolled-back row; beta sees neither.
	if got, err := stores.Agent.Find(acme, "a-e2e"); err != nil || got == nil || got.Name != "E2E Agent" {
		t.Fatalf("acme Agent.Find = (%+v, %v)", got, err)
	}
	if got, err := stores.Notice.FindByKey(acme, "ada", "e2e:rb"); err != nil || got != nil {
		t.Fatalf("acme rolled-back notice = (%+v, %v), want nil", got, err)
	}
	if got, err := stores.Agent.Find(beta, "a-e2e"); err != nil || got != nil {
		t.Fatalf("beta Agent.Find = (%+v, %v), want nil", got, err)
	}
	if got, err := stores.Notice.List(beta, "ada", 10); err != nil || len(got) != 0 {
		t.Fatalf("beta Notice.List = (%+v, %v), want empty", got, err)
	}

	// 8. Hardening regressions: empty agentIDs in WorkFileStore.ListFor, zero time in DeleteExpired, empty taskID in Usage.ForTask.
	if err := stores.WorkFile.Save(acme, model.WorkFile{
		ID: "wf-human-1", Name: "secret.pdf", Kind: model.WorkFileOther, Storage: "local",
		Location: "acme/wf-human-1", Owner: "alice", AgentID: "", CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("WorkFile.Save: %v", err)
	}
	if leaked, err := stores.WorkFile.ListFor(acme, "", []string{""}); err != nil || len(leaked) != 0 {
		t.Fatalf("WorkFile.ListFor('', ['']) = (%d, %v), want 0 (must not leak human uploads)", len(leaked), err)
	}
	if leaked, err := stores.WorkFile.ListFor(acme, "bob", []string{""}); err != nil || len(leaked) != 0 {
		t.Fatalf("WorkFile.ListFor('bob', ['']) = (%d, %v), want 0 (must not leak alice's upload)", len(leaked), err)
	}
	if err := stores.Session.Create(ctx, model.UserSession{
		ID: "sess-live-zero", CompanyID: "acme", UserID: "alice", PasswordOK: true,
		ExpiresAt: now.Add(time.Hour), CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("Session.Create: %v", err)
	}
	if n, err := stores.Session.DeleteExpired(ctx, time.Time{}); err != nil || n != 0 {
		t.Fatalf("Session.DeleteExpired(zero) = (%d, %v), want (0, nil)", n, err)
	}
	if got, err := stores.Session.Find(ctx, "sess-live-zero"); err != nil || got == nil {
		t.Fatalf("Session.Find after DeleteExpired(zero) = (%+v, %v), want live session intact", got, err)
	}
	if got, err := stores.Usage.ForTask(acme, ""); err != nil || len(got) != 0 {
		t.Fatalf("Usage.ForTask('') = (%d, %v), want 0", len(got), err)
	}
}

func assertPanics(t *testing.T, name string, fn func()) {
	t.Helper()
	defer func() {
		if recover() == nil {
			t.Fatalf("%s: expected panic, did not panic", name)
		}
	}()
	fn()
}
