# Tasks: SA-07 L1 PostgreSQL 17 Storage — Platform Core, Providers/Connectors & Multi-Tenant Guards

**Input**: Design documents from `/specs/007-sa07-pg-storage-platform-providers/` and frozen PR Spec `docs/SuperAgent-Go/DDD/L1/spec_07_pg_storage_platform_providers.md`

**Tests**: Strict TDD — static/AST guards (`guard_test.go`) and integration test suites written BEFORE store implementations, verified offline AND against live PostgreSQL 17 (`TEST_POSTGRES_DSN`) with `-race -cover` (≥ 80% coverage).

---

## Phase 1: Embedded Migrations & Base Helpers (`§6 T1`)

- [X] T001 [P] Create `synapse-server/internal/storage/postgres/migrations/00001_platform_core.sql` (6 tables: `company`, `user_session`, `app_user`, `user_manager`, `user_team`, `system_setting`) verbatim from `spec_07 §3.1`
- [X] T002 [P] Create `synapse-server/internal/storage/postgres/migrations/00002_providers_connectors.sql` (4 tables: `connector`, `connector_credential`, `model_provider`, `provider_credential`) verbatim from `spec_07 §3.2`
- [X] T003 [P] Implement `synapse-server/internal/storage/postgres/migrations.go` (`MigrationsFS`, `Migrate`, `MigrateDown`, `MigrateDownOne` delegating to L0 `internal/infra/db`)
- [X] T004 [P] Implement `synapse-server/internal/storage/postgres/helpers.go` (`baseStore` reusing `db.QuerierFromCtx` & `tenant.Require`, `utc`/`utcPtr`, `nullableJSONB`, `joinCSV`/`splitCSV`, `joinLines`/`splitLines`)

---

## Phase 2: Static SQL + Go AST Multi-Tenant Guards (`§6 T2`) ⚠️ Guard-First TDD

- [X] T005 Implement `synapse-server/internal/storage/postgres/guard_test.go` with `TestMigrationTenantScopeGuard` (zero `-- +goose Up` `DROP TABLE`, 10+ tables, `company_id VARCHAR(64) NOT NULL` as PK/unique/index first col on non-global tables), `TestStoreMethodTenantGuard` (AST check that all exported methods on non-global `*Store` receivers invoke `s.company(ctx)`/`tenant.Require(ctx)` and every SQL literal includes `company_id`), and runtime helper `assertTenantFailClosed`

---

## Phase 3: User Story 2 — Tenant, Session, User & Org PG17 Stores (`§6 T3, T4`)

### Tests (TDD RED First) ⚠️

- [X] T006 [US2] Write TDD RED integration tests in `synapse-server/internal/storage/postgres/store_tenant_auth_test.go` covering `goose Up/Down/Up` idempotency, `CompanyStore` nullable quotas & sort order, `SessionStore` expiry/touch/revoke/cleanup, `UserStore` `UPDATE`-then-`INSERT` conflict protection & empty phone/externalID short-circuits, `OrgStore` `SetTeams` transaction rollback, and Fail-Closed / cross-tenant isolation via `db.NewTestSchemaDB(t, MigrationsFS, "migrations")`

### Implementation (GREEN → REFACTOR)

- [X] T007 [US2] Implement `NewCompanyStore`, `NewSessionStore`, `NewUserStore`, and `NewOrgStore` (with compile-time `store.*` interface assertions) in `synapse-server/internal/storage/postgres/store_tenant_auth.go`

---

## Phase 4: User Story 3 — Settings, Connectors & Providers/Credentials PG17 Stores (`§6 T5, T6`)

### Tests (TDD RED First) ⚠️

- [X] T008 [US3] Write TDD RED integration tests in `synapse-server/internal/storage/postgres/store_platform_test.go` covering `SystemSettingStore`, `ConnectorStore`, `ConnectorCredentialStore` (`DeleteAll` incl. company-shared `owner=""`), `ModelProviderStore` (JSONB roundtrip + `uq_model_provider_key` conflict), `ProviderCredentialStore` (atomic soft-delete preserving `KnownKeyHashes` + `(priority ASC, created_at ASC)` sort), and Fail-Closed / cross-tenant isolation

### Implementation (GREEN → REFACTOR)

- [X] T009 [US3] Implement `NewSystemSettingStore`, `NewConnectorStore`, `NewConnectorCredentialStore`, `NewModelProviderStore`, and `NewProviderCredentialStore` (with compile-time `store.*` interface assertions) in `synapse-server/internal/storage/postgres/store_platform.go`

---

## Phase 5: Documentation Sync & Full Verification Gates (`§7`, `§9`)

- [X] T010 [P] Sync documentation per `spec_07 §7`: update `docs/SuperAgent-Go/02_PostgreSQL存储层与Store接口设计.md` §4 migration naming & L0 `db` reuse, `synapse-server/README.md` (`TEST_POSTGRES_DSN` & forward-only migration rule), and `docs/SuperAgent-Go/DDD/README.md` (`SA-07` -> `已实施（待提交）`)
- [X] T011 Run full hard verification gates: `gofmt -l .`, `go vet ./...`, `go build ./...`, offline `go test -race -v ./internal/storage/postgres -run Test.*Guard`, `go test -race ./...` (incl. `internal/arch_test.go`), and live PG17 `TEST_POSTGRES_DSN=... go test -race -count=1 -cover ./internal/storage/postgres/...` (verifying ≥ 80% coverage, then tearing down temporary PG17 container cleanly)
