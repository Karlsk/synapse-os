package postgres

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/Karlsk/synapse-os/internal/core/apperror"
	"github.com/Karlsk/synapse-os/internal/core/model"
	"github.com/Karlsk/synapse-os/internal/infra/db"
)

func TestMigrationsUpDownUpIdempotent(t *testing.T) {
	t.Parallel()

	d := db.NewTestSchemaDB(t, nil, "")
	ctx := context.Background()

	if err := Migrate(ctx, d.Pool()); err != nil {
		t.Fatalf("first Migrate: %v", err)
	}
	// Idempotent re-run
	if err := Migrate(ctx, d.Pool()); err != nil {
		t.Fatalf("second Migrate (idempotent): %v", err)
	}

	// Revert 2 migrations one by one
	if err := MigrateDownOne(ctx, d.Pool()); err != nil {
		t.Fatalf("MigrateDownOne #1: %v", err)
	}
	if err := MigrateDownOne(ctx, d.Pool()); err != nil {
		t.Fatalf("MigrateDownOne #2: %v", err)
	}

	// Re-apply and test MigrateDown full revert + Migrate back up
	if err := Migrate(ctx, d.Pool()); err != nil {
		t.Fatalf("re-Migrate: %v", err)
	}
	if err := MigrateDown(ctx, d.Pool()); err != nil {
		t.Fatalf("MigrateDown: %v", err)
	}
	if err := Migrate(ctx, d.Pool()); err != nil {
		t.Fatalf("final Migrate: %v", err)
	}
}

func TestCompanyAndSessionStores(t *testing.T) {
	t.Parallel()

	d := db.NewTestSchemaDB(t, MigrationsFS, "migrations")
	ctx := context.Background()
	cs := NewCompanyStore(d.Pool())
	ss := NewSessionStore(d.Pool())

	// Missing company returns (nil, nil)
	if got, err := cs.Find(ctx, "ghost"); err != nil || got != nil {
		t.Fatalf("Find(ghost) = (%+v, %v), want (nil, nil)", got, err)
	}

	zero := 0
	maxU := 50
	monthly := int64(5_000_000)
	t1 := time.Date(2026, 11, 30, 1, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Minute)

	c1 := model.Company{
		ID:            "acme",
		Name:          "Acme Corp",
		Enabled:       true,
		DataKeyCipher: "v1:sealed-dek",
		MaxUsers:      &maxU,
		MonthlyTokens: &monthly,
		CreatedAt:     t1,
		UpdatedAt:     t1,
	}
	c2 := model.Company{
		ID:              "beta",
		Name:            "Beta Ltd",
		Enabled:         false,
		MaxUsers:        nil,   // inherit default
		MaxRunningTasks: &zero, // 0 = unlimited
		CreatedAt:       t2,
		UpdatedAt:       t2,
	}
	if _, err := cs.Save(ctx, c2); err != nil {
		t.Fatalf("Save(beta): %v", err)
	}
	if _, err := cs.Save(ctx, c1); err != nil {
		t.Fatalf("Save(acme): %v", err)
	}

	// List must order by created_at ASC -> acme before beta
	list, err := cs.List(ctx)
	if err != nil || len(list) != 2 || list[0].ID != "acme" || list[1].ID != "beta" {
		t.Fatalf("CompanyStore.List = (%+v, %v), want [acme, beta]", list, err)
	}
	gotBeta, err := cs.Find(ctx, "beta")
	if err != nil || gotBeta == nil || gotBeta.MaxUsers != nil || gotBeta.MaxRunningTasks == nil || *gotBeta.MaxRunningTasks != 0 {
		t.Fatalf("nullable quota roundtrip failed: %+v, err=%v", gotBeta, err)
	}

	// SessionStore: Create, Find, expired filter, Touch, Delete, DeleteByUser, DeleteExpired
	now := time.Now().UTC().Truncate(time.Millisecond)
	live := model.UserSession{
		ID:         "sess-live-1",
		CompanyID:  "acme",
		UserID:     "u-1",
		PasswordOK: false,
		ExpiresAt:  now.Add(time.Hour),
		CreatedAt:  now,
		UpdatedAt:  now,
	}
	expired := model.UserSession{
		ID:         "sess-expired-1",
		CompanyID:  "acme",
		UserID:     "u-1",
		PasswordOK: true,
		ExpiresAt:  now.Add(-time.Minute),
		CreatedAt:  now.Add(-2 * time.Hour),
		UpdatedAt:  now.Add(-2 * time.Hour),
	}
	otherTenant := model.UserSession{
		ID:         "sess-beta-1",
		CompanyID:  "beta",
		UserID:     "u-1",
		PasswordOK: true,
		ExpiresAt:  now.Add(time.Hour),
		CreatedAt:  now,
		UpdatedAt:  now,
	}
	for _, s := range []model.UserSession{live, expired, otherTenant} {
		if err := ss.Create(ctx, s); err != nil {
			t.Fatalf("SessionStore.Create(%s): %v", s.ID, err)
		}
	}

	if got, err := ss.Find(ctx, ""); err != nil || got != nil {
		t.Fatalf("SessionStore.Find('') = (%+v, %v), want (nil, nil)", got, err)
	}
	if got, err := ss.Find(ctx, expired.ID); err != nil || got != nil {
		t.Fatalf("expired session Find = (%+v, %v), want (nil, nil)", got, err)
	}
	newExp := now.Add(2 * time.Hour)
	if err := ss.Touch(ctx, live.ID, true, newExp); err != nil {
		t.Fatalf("SessionStore.Touch: %v", err)
	}
	gotLive, err := ss.Find(ctx, live.ID)
	if err != nil || gotLive == nil || !gotLive.PasswordOK || !gotLive.ExpiresAt.Equal(newExp) {
		t.Fatalf("SessionStore after Touch = (%+v, %v)", gotLive, err)
	}

	deletedExp, err := ss.DeleteExpired(ctx, now)
	if err != nil || deletedExp != 1 {
		t.Fatalf("DeleteExpired = (%d, %v), want (1, nil)", deletedExp, err)
	}
	// DeleteByUser only deletes specified company+user, leaving beta/u-1 untouched
	if err := ss.DeleteByUser(ctx, "acme", "u-1"); err != nil {
		t.Fatalf("DeleteByUser: %v", err)
	}
	if got, err := ss.Find(ctx, live.ID); err != nil || got != nil {
		t.Fatalf("acme session should be revoked: (%+v, %v)", got, err)
	}
	if got, err := ss.Find(ctx, otherTenant.ID); err != nil || got == nil {
		t.Fatalf("beta session should remain alive: (%+v, %v)", got, err)
	}
	if err := ss.Delete(ctx, otherTenant.ID); err != nil {
		t.Fatalf("SessionStore.Delete: %v", err)
	}
}

func TestUserAndOrgStoresIsolationConflictAndTx(t *testing.T) {
	t.Parallel()

	d := db.NewTestSchemaDB(t, MigrationsFS, "migrations")
	us := NewUserStore(d.Pool())
	os := NewOrgStore(d.Pool(), d)

	// Fail-closed checks without tenant context across all tenant UserStore & OrgStore methods
	assertTenantFailClosed(t, "UserStore.ListUsers", func(ctx context.Context) error { _, err := us.ListUsers(ctx); return err })
	assertTenantFailClosed(t, "UserStore.FindByID", func(ctx context.Context) error { _, err := us.FindByID(ctx, "u-1"); return err })
	assertTenantFailClosed(t, "UserStore.FindByUsername", func(ctx context.Context) error { _, err := us.FindByUsername(ctx, "a"); return err })
	assertTenantFailClosed(t, "UserStore.FindByPhone('')", func(ctx context.Context) error { _, err := us.FindByPhone(ctx, ""); return err })
	assertTenantFailClosed(t, "UserStore.FindByExternalID('')", func(ctx context.Context) error { _, err := us.FindByExternalID(ctx, ""); return err })
	assertTenantFailClosed(t, "UserStore.Save", func(ctx context.Context) error { _, err := us.Save(ctx, model.User{ID: "u-1"}); return err })
	assertTenantFailClosed(t, "UserStore.Delete", func(ctx context.Context) error { return us.Delete(ctx, "u-1") })
	assertTenantFailClosed(t, "OrgStore.Manager", func(ctx context.Context) error { _, _, err := os.Manager(ctx, "u-1"); return err })
	assertTenantFailClosed(t, "OrgStore.Managers", func(ctx context.Context) error { _, err := os.Managers(ctx); return err })
	assertTenantFailClosed(t, "OrgStore.SetManager", func(ctx context.Context) error { return os.SetManager(ctx, "u-1", "u-2") })
	assertTenantFailClosed(t, "OrgStore.Teams", func(ctx context.Context) error { _, err := os.Teams(ctx, "u-1"); return err })
	assertTenantFailClosed(t, "OrgStore.Memberships", func(ctx context.Context) error { _, err := os.Memberships(ctx); return err })
	assertTenantFailClosed(t, "OrgStore.SetTeams", func(ctx context.Context) error { return os.SetTeams(ctx, "u-1", []string{"eng"}) })

	acme := companyCtx(t, "acme")
	beta := companyCtx(t, "beta")
	t0 := time.Date(2026, 11, 30, 2, 0, 0, 0, time.UTC)

	alice := model.User{
		ID:                 "u-alice",
		Username:           "alice",
		DisplayName:        "Alice",
		Roles:              []string{"ADMIN"},
		Enabled:            true,
		PasswordHash:       "bcrypt-hash",
		Phone:              "13800001111",
		ExternalID:         "ou_alice",
		Source:             model.UserSourceLocal,
		CreatedAt:          t0,
		UpdatedAt:          t0,
		MustChangePassword: true,
	}
	if _, err := us.Save(acme, alice); err != nil {
		t.Fatalf("Save(alice): %v", err)
	}

	// Saving a DIFFERENT UUID with duplicate username "alice" MUST fail with Conflict and NOT overwrite alice
	impostor := alice
	impostor.ID = "u-impostor"
	impostor.DisplayName = "Impostor"
	if _, err := us.Save(acme, impostor); apperror.CodeOf(err) != apperror.CodeConflict {
		t.Fatalf("duplicate username Save code = %q (err=%v), want conflict", apperror.CodeOf(err), err)
	}
	checkAlice, err := us.FindByID(acme, "u-alice")
	if err != nil || checkAlice == nil || checkAlice.DisplayName != "Alice" {
		t.Fatalf("original alice damaged after conflict: %+v, err=%v", checkAlice, err)
	}

	// Multiple users with empty phone/external_id in same tenant must NOT conflict; empty lookups short-circuit
	bob := model.User{ID: "u-bob", Username: "bob", Source: model.UserSourceLocal, Enabled: true, CreatedAt: t0.Add(time.Second), UpdatedAt: t0.Add(time.Second)}
	carol := model.User{ID: "u-carol", Username: "carol", Source: model.UserSourceLocal, Enabled: true, CreatedAt: t0.Add(2 * time.Second), UpdatedAt: t0.Add(2 * time.Second)}
	if _, err := us.Save(acme, bob); err != nil {
		t.Fatalf("Save(bob): %v", err)
	}
	if _, err := us.Save(acme, carol); err != nil {
		t.Fatalf("Save(carol): %v", err)
	}
	if got, err := us.FindByPhone(acme, ""); err != nil || got != nil {
		t.Fatalf("FindByPhone('') = (%+v, %v), want (nil, nil)", got, err)
	}
	if got, err := us.FindByExternalID(acme, ""); err != nil || got != nil {
		t.Fatalf("FindByExternalID('') = (%+v, %v), want (nil, nil)", got, err)
	}
	if got, err := us.FindByPhone(acme, "13800001111"); err != nil || got == nil || got.ID != "u-alice" {
		t.Fatalf("FindByPhone(alice) = (%+v, %v)", got, err)
	}
	if got, err := us.FindByExternalID(acme, "ou_alice"); err != nil || got == nil || got.ID != "u-alice" {
		t.Fatalf("FindByExternalID(alice) = (%+v, %v)", got, err)
	}
	if got, err := us.FindByUsername(acme, "alice"); err != nil || got == nil || !got.IsAdmin() {
		t.Fatalf("FindByUsername(alice) = (%+v, %v)", got, err)
	}

	// Cross-tenant isolation: beta can reuse exact same ID & username without conflict
	if _, err := us.Save(beta, alice); err != nil {
		t.Fatalf("beta Save(same ID/username) failed: %v", err)
	}
	if list, err := us.ListUsers(acme); err != nil || len(list) != 3 || list[0].ID != "u-alice" || list[2].ID != "u-carol" {
		t.Fatalf("acme ListUsers = (%+v, %v)", list, err)
	}
	// Updating existing user succeeds (UPDATE RowsAffected==1), while renaming onto another user's username returns Conflict
	alice.DisplayName = "Alice Updated"
	if _, err := us.Save(acme, alice); err != nil {
		t.Fatalf("Save(alice update): %v", err)
	}
	bobConflict := bob
	bobConflict.Username = "alice"
	if _, err := us.Save(acme, bobConflict); apperror.CodeOf(err) != apperror.CodeConflict {
		t.Fatalf("rename to duplicate username code = %q, want conflict", apperror.CodeOf(err))
	}
	if got, err := us.FindByID(acme, "missing"); err != nil || got != nil {
		t.Fatalf("FindByID(missing) = (%+v, %v), want (nil, nil)", got, err)
	}
	if err := us.Delete(acme, "u-carol"); err != nil {
		t.Fatalf("Delete(carol): %v", err)
	}

	// OrgStore: SetManager, clear manager, SetTeams atomicity & outer tx rollback
	if err := os.SetManager(acme, "u-bob", "u-alice"); err != nil {
		t.Fatalf("SetManager: %v", err)
	}
	if mgr, ok, err := os.Manager(acme, "u-bob"); err != nil || !ok || mgr != "u-alice" {
		t.Fatalf("Manager(bob) = (%q, %v, %v), want (u-alice, true, nil)", mgr, ok, err)
	}
	if mgrs, err := os.Managers(acme); err != nil || mgrs["u-bob"] != "u-alice" {
		t.Fatalf("Managers = (%v, %v)", mgrs, err)
	}
	if err := os.SetManager(acme, "u-bob", "   "); err != nil {
		t.Fatalf("clear SetManager: %v", err)
	}
	if _, ok, err := os.Manager(acme, "u-bob"); err != nil || ok {
		t.Fatalf("expected cleared manager to return (_, false, nil), got ok=%v err=%v", ok, err)
	}

	if err := os.SetTeams(acme, "u-bob", []string{"研发/后端", "研发/平台", "研发/后端", ""}); err != nil {
		t.Fatalf("SetTeams: %v", err)
	}
	if teams, err := os.Teams(acme, "u-bob"); err != nil || !slices.Equal(teams, []string{"研发/后端", "研发/平台"}) {
		t.Fatalf("Teams(bob) = (%v, %v)", teams, err)
	}
	if mems, err := os.Memberships(acme); err != nil || len(mems["u-bob"]) != 2 {
		t.Fatalf("Memberships = (%v, %v)", mems, err)
	}

	// Outer transaction rollback reverts SetTeams cleanly (SAVEPOINT semantics)
	sentinelErr := errors.New("abort outer tx")
	_ = d.WithinTx(acme, func(txCtx context.Context) error {
		if err := os.SetTeams(txCtx, "u-bob", []string{"临时团队"}); err != nil {
			t.Fatalf("SetTeams inside tx: %v", err)
		}
		return sentinelErr
	})
	if teams, err := os.Teams(acme, "u-bob"); err != nil || !slices.Equal(teams, []string{"研发/后端", "研发/平台"}) {
		t.Fatalf("SetTeams was not rolled back with outer tx: got %v (err=%v)", teams, err)
	}
}
