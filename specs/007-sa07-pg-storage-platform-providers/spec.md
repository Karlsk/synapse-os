# Feature Specification: SA-07 L1 PostgreSQL 17 Storage — Platform Core, Providers/Connectors & Multi-Tenant Guards

**Feature Branch**: `007-sa07-pg-storage-platform-providers`  
**Created**: 2026-11-30  
**Status**: Clarified  
**Input**: `docs/SuperAgent-Go/DDD/L1/spec_07_pg_storage_platform_providers.md` (`SA-07`, PR 07 — First L1 PostgreSQL 17 storage PR)

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Embedded Forward-Only PG17 Migrations & Static/AST Multi-Tenant Guards (Priority: P1)

Platform operators and CI pipelines require versioned embedded SQL migrations (`00001_platform_core.sql`, `00002_providers_connectors.sql`, 10 tables: 2 global + 8 tenant) that strictly reuse L0 `internal/infra/db` goose runners, paired with zero-dependency static SQL + Go AST multi-tenant guards (`guard_test.go`) blocking any `-- +goose Up` `DROP TABLE`, missing `company_id` primary key/index prefix, or tenant Store method omitting `s.company(ctx)` / `company_id` SQL predicate.

**Independent Test**: `cd synapse-server && go test -race -v ./internal/storage/postgres -run Test.*Guard` runs offline in < 2s and passes 100% with zero external DB dependency.

### User Story 2 - Tenant, Session, User & Org PG17 Stores (`store_tenant_auth.go`) (Priority: P1)

Platform auth and user/org services (`SA-15`–`SA-16`) require PG17 implementations of `CompanyStore`, `SessionStore` (V1 persistent server-side session replacing JVM `HttpSession`, zero Redis), `UserStore` (strict `UPDATE`-then-`INSERT` preventing silent overwrite on duplicate `username`), and `OrgStore` (atomic `SetTeams` via `store.TxManager.WithinTx`), all isolating tenants Fail-Closed.

**Independent Test**: `TEST_POSTGRES_DSN=... go test -race -v ./internal/storage/postgres -run TestTenantAuth` verifies `Up/Down/Up` idempotency, nullable `Company` quota overrides, expired session filtering/sliding touch/user revocation, `UserStore` username conflict (`apperror.CodeConflict`) and empty phone/externalID short-circuits, and `OrgStore` transaction rollback + cross-tenant isolation.

### User Story 3 - Settings, Connector & Model Provider/Credential Pool PG17 Stores (`store_platform.go`) (Priority: P1)

Settings, integration/connector, and model provider services (`SA-17`–`SA-20`) require PG17 implementations of `SystemSettingStore`, `ConnectorStore`, `ConnectorCredentialStore`, `ModelProviderStore` (`models_json` PG17 `JSONB` + `uq_model_provider_key`), and `ProviderCredentialStore` (atomic soft-delete preserving `key_hash` in `KnownKeyHashes`).

**Independent Test**: `TEST_POSTGRES_DSN=... go test -race -v ./internal/storage/postgres -run TestPlatform` verifies cross-tenant isolation for identical IDs/keys, `ConnectorCredentialStore.DeleteAll`, `ModelProviderStore` JSONB roundtrip & conflict, and `ProviderCredentialStore` soft-delete + `KnownKeyHashes` retention + Fail-Closed missing-tenant rejection.

## Requirements *(mandatory)*

- **FR-001**: `internal/storage/postgres/migrations.go` MUST embed `migrations/*.sql` via `//go:embed` (`MigrationsFS`) and export `Migrate`, `MigrateDown`, and `MigrateDownOne` strictly delegating to L0 `internal/infra/db` (`db.MigrateUp`, `db.MigrateDownOne`, `db.MigrateVersion`) without creating duplicate pools or direct goose setups.
- **FR-002**: `internal/storage/postgres/helpers.go` MUST define `baseStore` delegating to `db.QuerierFromCtx(ctx, b.pool)`, `tenant.Require(ctx)`, and `db.MapError`, plus UTC millisecond truncation (`utc`, `utcPtr`), `nullableJSONB`, and CSV/line helpers.
- **FR-003**: `migrations/00001_platform_core.sql` (6 tables: `company`, `user_session`, `app_user`, `user_manager`, `user_team`, `system_setting`) and `migrations/00002_providers_connectors.sql` (4 tables: `connector`, `connector_credential`, `model_provider`, `provider_credential`) MUST match `spec_07 §3` verbatim: zero physical foreign keys, zero `DROP TABLE` in `-- +goose Up`, `company_id VARCHAR(64) NOT NULL` as first PK/unique/index column on all 8 tenant tables, `TIMESTAMPTZ`, `JSONB`, and full `-- +goose Down`.
- **FR-004**: `internal/storage/postgres/store_tenant_auth.go` MUST export `NewCompanyStore`, `NewSessionStore`, `NewUserStore`, `NewOrgStore` with compile-time interface assertions against `internal/core/store` and exact SQL/error/sort contracts from `spec_07 §4.3`–`§5.2`.
- **FR-005**: `internal/storage/postgres/store_platform.go` MUST export `NewSystemSettingStore`, `NewConnectorStore`, `NewConnectorCredentialStore`, `NewModelProviderStore`, `NewProviderCredentialStore` with compile-time interface assertions and exact SQL/soft-delete/JSONB/sort contracts from `spec_07 §4.3`–`§5.2`.
- **FR-006**: `internal/storage/postgres/guard_test.go` MUST statically enforce SQL migration compliance (`TestMigrationTenantScopeGuard`) and Go AST store tenant safety (`TestStoreMethodTenantGuard`), plus provide runtime Fail-Closed & cross-tenant isolation helpers (`assertTenantFailClosed`).
- **FR-007**: `store_tenant_auth_test.go` and `store_platform_test.go` MUST use `db.NewTestSchemaDB(t, MigrationsFS, "migrations")` for concurrent isolated PG17 testing (auto-skipping cleanly when `TEST_POSTGRES_DSN` is unset) and cover all 10 test points in `spec_07 §8`.

## Success Criteria *(mandatory)*

- **SC-001**: `gofmt -l .` zero output, `go vet ./...` zero warnings, `go build ./...` green, `internal/arch_test.go` green.
- **SC-002**: `go test -race ./internal/storage/postgres -run Test.*Guard` passes offline in < 2s.
- **SC-003**: Against real PostgreSQL 17 (`TEST_POSTGRES_DSN`), `go test -race -cover ./internal/storage/postgres/...` passes 100% with ≥ 80% statement coverage.
- **SC-004**: Zero duplicate `pgxpool` creation, zero custom `txManager`/`mapPgErr`, zero Redis dependencies.
