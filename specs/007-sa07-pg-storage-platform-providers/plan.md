# Implementation Plan: SA-07 L1 PostgreSQL 17 Storage — Platform Core, Providers/Connectors & Multi-Tenant Guards

**Branch**: `007-sa07-pg-storage-platform-providers` | **Date**: 2026-11-30 | **Spec**: [spec.md](./spec.md)  
**Input**: Frozen PR Spec `docs/SuperAgent-Go/DDD/L1/spec_07_pg_storage_platform_providers.md` (`SA-07`)

## Summary

Establish the L1 PostgreSQL 17 storage layer (`internal/storage/postgres`) strictly on top of L0 `internal/infra/db` (`SA-02`) and `internal/core/{model,store,tenant,apperror}` (`SA-01`, `SA-04`, `SA-05`): embed forward-only migrations `00001_platform_core.sql` (6 tables) and `00002_providers_connectors.sql` (4 tables), implement `baseStore` helpers, implement static SQL + Go AST multi-tenant guards (`guard_test.go`), deliver the first 9 PostgreSQL 17 Store implementations (`store_tenant_auth.go` 4 + `store_platform.go` 5), and verify all 10 test scenarios under `-race -cover` against real PostgreSQL 17 (plus offline guard pass).

## Technical Context

- **Language & Module**: Go `1.26.1` (`synapse-server/`, `module github.com/Karlsk/synapse-os`, `CGO_ENABLED=0`)
- **Database & Driver**: PostgreSQL 17 + `github.com/jackc/pgx/v5` (`pgxpool`) + `internal/infra/db` (`db.QuerierFromCtx`, `db.MapError`, `db.MigrateUp`, `db.MigrateDownOne`, `db.MigrateVersion`, `db.NewTestSchemaDB`)
- **Layering**: L1 (`internal/storage/postgres`). Allowed imports: L0 `internal/core/*`, L0 `internal/infra/db`, `github.com/jackc/pgx/v5`, Go stdlib. FORBIDDEN: L1 `internal/runtime/*`, L2–L5 packages, Redis/GORM/ClickHouse.
- **L0 `internal/infra/db` Reconciliation**: `spec_07` prose refers to `db.Migrate`/`db.MigrateDown`/`db.MapPGError`/`db.NewTestSchema`; actual `SA-02` `internal/infra/db` exports `db.MigrateUp`, `db.MigrateDownOne`, `db.MigrateVersion`, `db.MapError`, `db.QuerierFromCtx`, and `db.NewTestSchemaDB`. `postgres.Migrate` delegates to `db.MigrateUp`, `postgres.MigrateDownOne` delegates to `db.MigrateDownOne`, and `postgres.MigrateDown` loops `db.MigrateVersion` + `db.MigrateDownOne` until version `0` — zero modification to `SA-02` and zero direct `goose` import in `internal/storage/postgres`.

## Constitution Check

*Verified against `.specify/memory/constitution.md` v1.0.1.*

1. **Principle I (Enterprise-First & V1 Scope)**: PASS — Single PG17 database (`user_session` persisted in PG), zero Redis/ClickHouse/GORM.
2. **Principle II (L0–L6 Layering & Same-Layer Isolation)**: PASS — `internal/storage/postgres` (L1) only imports L0 (`core/*`, `infra/db`) and `pgx/v5`; zero import of sibling L1 `runtime` or L2–L5. Verified by `internal/arch_test.go`.
3. **Principle III (Fail-Closed Multi-Tenant)**: PASS — All 7 tenant Stores call `s.company(ctx)` (`tenant.Require(ctx)`) as first action; statically enforced by `TestStoreMethodTenantGuard` and runtime-verified via `assertTenantFailClosed`.
4. **Principle IV (Infrastructure Isolation)**: PASS — `internal/storage/postgres` is an explicitly authorized `pgx/v5` package in `arch_test.go` Rule 4 and delegates pool/tx/migrations to `internal/infra/db`.
5. **Principle V (PG17 Schema Discipline)**: PASS — Zero physical FKs, zero `-- +goose Up` `DROP TABLE`, `company_id VARCHAR(64) NOT NULL` first PK/unique/index col on all 8 tenant tables, `TIMESTAMPTZ` UTC ms, `JSONB`, `UPDATE`-then-`INSERT` on `app_user` (never `ON CONFLICT (company_id, username)`), enforced by `TestMigrationTenantScopeGuard`.
6. **Principle VI (Resilience & Concurrency)**: PASS — Atomic `UPDATE` soft-delete on `provider_credential`, atomic `WithinTx` in `OrgStore.SetTeams`, concurrent `t.Parallel()` tests isolated via `db.NewTestSchemaDB`.
7. **Principle VII (Go Style & Verification)**: PASS — Explicit error handling via `db.MapError`, `pgx.ErrNoRows` normalized to `(nil, nil)` / `("", false, nil)`, ≥ 80% coverage under `-race`.

## Project Structure

```text
synapse-server/internal/storage/postgres/
├── migrations/
│   ├── 00001_platform_core.sql          # 6 tables (2 global + 4 tenant)
│   └── 00002_providers_connectors.sql   # 4 tables (4 tenant)
├── migrations.go                        # //go:embed MigrationsFS + Migrate/MigrateDown/MigrateDownOne
├── helpers.go                           # baseStore, utc/utcPtr, nullableJSONB, CSV/line helpers
├── store_tenant_auth.go                 # CompanyStore, SessionStore, UserStore, OrgStore
├── store_platform.go                    # SystemSettingStore, ConnectorStore, ConnectorCredentialStore, ModelProviderStore, ProviderCredentialStore
├── guard_test.go                        # TestMigrationTenantScopeGuard, TestStoreMethodTenantGuard, assertTenantFailClosed
├── store_tenant_auth_test.go            # PG17 integration tests (migrations + 4 stores)
└── store_platform_test.go               # PG17 integration tests (5 stores)
```
