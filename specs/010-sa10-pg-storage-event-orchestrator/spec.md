# Feature Specification: SA-10 L1 PG17 Storage (Part 4) — Event Sources, Inbox, SuperAgent Orchestration & 47-Table / 38-Store Closure

**Feature Branch**: `010-sa10-pg-storage-event-orchestrator`

**Created**: 2026-12-02

**Status**: Approved (Zero Spec-vs-Java conflicts)

**Input**: `docs/SuperAgent-Go/DDD/L1/spec_10_pg_storage_event_orchestrator.md` (SA-10)

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Final 7-Table Migration & Full 47-Table Schema Conservation (Priority: P1)

As an enterprise platform operator running a single-database PostgreSQL 17 deployment, I need the final migration (`00006_event_orchestrator.sql`, 7 tenant tables) that removes legacy `superagent_state.tracked_json` and the 6 legacy `event_source` columns (`secret_cipher`, `vip_names`, `urgent_keywords`, `status`, `last_error`, `secretary_agent_id`), upgrades `plan_json` to native `JSONB`, uses native nullable `last_hourly_at`, and locks the entire L1 schema to an exact 47 tables (2 global + 45 tenant).

**Why this priority**: Completes the entire V1 database schema (47 tables across 6 migrations) and locks static schema guards against accidental drift.

**Independent Test**: Run `TestMigrationTenantScopeGuard` (exact 47 tables = 2 global + 45 tenant, zero `DROP TABLE` in Up, zero physical FKs) and run full 6-migration `Up -> idempotent Up -> 48 tables (47 + goose_db_version) -> Down x 6 (0 residual tables) -> Up` E2E test in an isolated temporary PG17 schema.

**Acceptance Scenarios**:

1. **Given** an empty PG17 schema, **When** `postgres.Migrate` executes `00001`–`00006`, **Then** `information_schema.tables` reports exactly 48 tables (47 business/global tables + `goose_db_version`), repeating `Migrate` is idempotent, 6 consecutive `MigrateDownOne` calls leave 0 business tables, and re-running `Migrate` cleanly restores all 47 tables.
2. **Given** `00006_event_orchestrator.sql` is applied, **When** inspecting `information_schema.columns`, **Then** `superagent_state.tracked_json` and the 6 purged `event_source` columns do not exist.

---

### User Story 2 - SuperAgent Orchestration, IM Inbox Deduplication & Notice Persistence (Priority: P1)

As downstream L4 IM event ingestion, triage, personal SuperAgent orchestration, and homepage notice services, I need tenant-isolated persistence for SuperAgent states/work ledgers/timelines, race-free deduplicated inbox events, extracted inbox todos, employee IM bindings, and logic-keyed notices excluding internal `TRACK` rows.

**Why this priority**: Required by all L4 IM/SuperAgent services (`SA-33`–`SA-37`) and L2 notice service (`SA-17`).

**Independent Test**: Exercise all 6 stores in isolated PG17 schemas verifying JSONB `plan_json` round-trip & invalid JSON `InvalidArgument`, 16-goroutine concurrent `InboxEventStore.InsertIfAbsent` deduplication (exactly 1 `true`), `Pending`/`Recent`/`DeleteBefore` (preserving zero cutoff via `utcExact`), nullable `EventSource.LastHourlyAt`, `NoticeStore.Save` idempotent overwrite on `(company_id, owner, notice_key)` without `23505` and `List` excluding `kind = 'TRACK'`, fail-closed tenant checks, and cross-tenant isolation.

**Acceptance Scenarios**:

1. **Given** `SuperAgentStateStore.Save` with `nil` `PlanJSON`, nested JSON bytes, and malformed JSON bytes, **Then** `nil` and nested JSON round-trip losslessly, malformed JSON returns `apperror.CodeInvalidArgument`, and `List` orders by `updated_at DESC`.
2. **Given** 16 goroutines concurrently invoking `InboxEventStore.InsertIfAbsent` with the same `(company_id, id)`, **Then** exactly 1 call returns `(true, nil)` and 15 return `(false, nil)` with zero errors; `Pending` returns `processed=FALSE` ordered by `received_at ASC`, `Recent` orders by `received_at DESC`, and `DeleteBefore(cutoff)` deletes only tenant-scoped rows older than `cutoff`.
3. **Given** two `NoticeStore.Save` calls with the same `(owner, notice_key)` and different `id` values, **Then** the second call updates in place via `ON CONFLICT (company_id, owner, notice_key) DO UPDATE` preserving the original `id` and `created_at` without raising `23505`, while `List` excludes `kind = 'TRACK'` and orders by `updated_at DESC LIMIT $n`.

---

### User Story 3 - Unified 38-Store Wiring & Terminal Static/E2E Guard Lock (Priority: P1)

As `SA-41` (`cmd/synapse-server/wire.go`), I need a single explicit, reflection-free `Stores` aggregate struct and `NewStores(pool, tx)` constructor assembling all 38 persistence stores plus `TxManager`, guarded by terminal static AST/SQL conservation assertions (exact 47 tables, exact 38 stores) and live multi-tenant transaction smoke tests.

**Why this priority**: Provides the exact wiring surface for L6 bootstrap and guarantees zero missing or unguarded stores before moving to L1 runtime / L2 services.

**Independent Test**: Run `TestMigrationTenantScopeGuard` (47 tables), `TestStoreMethodTenantGuard` (38 stores = 2 global + 36 tenant), `TestStoresAggregateWiring` (reflect-checking all 39 fields non-nil and panic on nil `pool`/`tx`), and E2E dual-tenant transaction commit/rollback smoke test.

**Acceptance Scenarios**:

1. **Given** a valid `pgxpool.Pool` and `store.TxManager`, **When** calling `NewStores(pool, tx)`, **Then** all 39 fields (`Tx` + 38 `store.*` interfaces) are non-nil, and calling `NewStores(nil, tx)` or `NewStores(pool, nil)` fails fast with panic.
2. **Given** `Stores` wired against a migrated PG17 schema, **When** executing committed and rolled-back `Tx.WithinTx` writes across `acme` and `beta` tenants, **Then** committed writes stay strictly isolated per company and rolled-back writes leave zero trace.

---

### Edge Cases

- Missing tenant context (`context.Background()`) on every exported method of all 6 new stores MUST fail closed with `tenant.ErrMissingTenant`.
- `InboxEventStore.DeleteBefore(ctx, time.Time{})` MUST use `utcExact` so a zero cutoff does NOT silently turn into `time.Now()` and wipe live events.
- `InboxEventStore.Pending` / `Recent` and `NoticeStore.List` MUST default `limit <= 0` safely (e.g., `100` / `50`).
- `SuperAgentStateStore.Save` with empty/whitespace `PlanJSON` MUST store SQL `NULL` (not invalid empty JSONB); invalid JSON MUST map PG `22P02` → `apperror.CodeInvalidArgument`.
- Dual tenants (`acme` vs `beta`) writing identical primary keys or `(owner, notice_key)` MUST never collide or leak across companies.

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: System MUST provide forward-only migration `00006_event_orchestrator.sql` defining 7 tenant-isolated tables (`superagent_state`, `superagent_work`, `superagent_work_event`, `inbox_event`, `inbox_todo`, `event_source`, `notice`) with `company_id VARCHAR(64) NOT NULL` leading every PK/unique/index, zero physical FKs, zero `DROP TABLE` in Up, and zero legacy purged columns (`tracked_json`, `secret_cipher`, `vip_names`, `urgent_keywords`, `status`, `last_error`, `secretary_agent_id`).
- **FR-002**: System MUST implement `NewSuperAgentStateStore`, `NewSuperAgentWorkStore`, `NewInboxEventStore`, `NewInboxTodoStore`, `NewEventSourceStore`, and `NewNoticeStore` in `internal/storage/postgres/store_event_orchestrator.go`.
- **FR-003**: `InboxEventStore.InsertIfAbsent` MUST deduplicate atomically via `ON CONFLICT (company_id, id) DO NOTHING` returning `RowsAffected() == 1`; `DeleteBefore` MUST use `utcExact(cutoff)` and return exact affected row count.
- **FR-004**: `NoticeStore.Save` MUST upsert via `ON CONFLICT (company_id, owner, notice_key) DO UPDATE` preserving original `id`/`created_at`; `NoticeStore.List` MUST filter `kind <> 'TRACK'`.
- **FR-005**: System MUST export `Stores` and `NewStores(pool *pgxpool.Pool, tx store.TxManager) *Stores` in `internal/storage/postgres/stores.go` assembling all 38 Store interfaces + `TxManager` with fail-fast nil checks.
- **FR-006**: System MUST lock terminal conservation guards in `internal/storage/postgres/guard_test.go` to exact **47 tables** (2 global + 45 tenant) and exact **38 stores** (2 global + 36 tenant), plus reflection check of all 39 `Stores` fields.
- **FR-007**: System MUST provide `internal/storage/postgres/e2e_migration_test.go` proving full `00001`–`00006` `Up -> idempotent Up -> 48 tables -> Down x 6 (0 residual) -> Up -> NewStores 38-store non-nil wiring + dual-tenant Tx commit/rollback smoke`.

### Key Entities

- **SuperAgentState, SuperAgentWork, SuperAgentWorkEvent**: Personal SuperAgent orchestration cursor, JSONB plan, delegated work ledger, and timeline transitions.
- **InboxEvent, InboxTodo, EventSource**: Deduplicated enterprise IM messages, extracted todos, and cleaned employee Feishu/DingTalk binding & digest schedules.
- **Notice**: Logic-keyed employee inbox notice with internal `TRACK` sentinel excluded from list views.
- **Stores**: Complete 38-store + `TxManager` persistence bundle for L6 explicit wiring.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: `guard_test.go` passes offline asserting exact 47 tables (2 global + 45 tenant), exact 38 stores (2 global + 36 tenant), and zero SQL/AST violations.
- **SC-002**: `e2e_migration_test.go` proves exact 48 tables (`47 + goose_db_version`) after `Migrate`, 0 business tables after 6 `MigrateDownOne` steps, clean re-`Migrate`, and all 39 `Stores` fields non-nil.
- **SC-003**: 16-goroutine concurrent `InboxEventStore.InsertIfAbsent` returns `true` exactly once with zero errors.
- **SC-004**: Full PG17 suite (`internal/infra/db/...`, `internal/storage/postgres/...`, `internal`) passes under `-race` with `internal/storage/postgres` coverage `>= 80%`.

## Assumptions

- Prerequisites `SA-02`, `SA-06`, `SA-07`, `SA-08`, and `SA-09` (40 tables + 32 stores) are implemented and green on `main`.
- `helpers.go` already provides `utcExact`, `utcPtr`, `nullableJSONB`, and `baseStore`.
- Zero Spec-vs-Java conflicts exist across the 6 stores of `SA-10`.
