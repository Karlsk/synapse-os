# Tasks: SA-10 L1 PG17 Storage (Part 4) — Event, Inbox, SuperAgent & 47-Table / 38-Store Closure

**Input**: Design documents from `/specs/010-sa10-pg-storage-event-orchestrator/` and `docs/SuperAgent-Go/DDD/L1/spec_10_pg_storage_event_orchestrator.md`

**Prerequisites**: `plan.md`, `spec.md`, `research.md`, `data-model.md`, `contracts/postgres-event-orchestrator.md`, `quickstart.md`

**Tests**: Strictly TDD (`RED -> GREEN -> REFACTOR`) per `spec_10 §6` & `§8`.

## Format: `[ID] [P?] [Story] Description`

---

## Phase 1: Setup & Baseline Verification

- [x] T001 Verify `SA-07`–`SA-09` baseline (40 tables, 32 stores, `utcExact` in `helpers.go`, `guard_test.go`)

---

## Phase 2: User Story 1 — Final 7-Table Migration (Priority: P1) 🎯 Foundation

**Goal**: Deliver `00006_event_orchestrator.sql` (7 tenant tables, zero `tracked_json`, zero 5 legacy `event_source` cols + `secretary_agent_id`) bringing total tables to exact 47.

**Independent Test**: `TestMigrationTenantScopeGuard` passes across all 47 tables (`2` global + `45` tenant).

- [x] T002 [US1] Create forward-only PG17 migration (7 tenant tables + unique/indexes + reversible Down) in `synapse-server/internal/storage/postgres/migrations/00006_event_orchestrator.sql` matching `spec_10 §3.1` verbatim

---

## Phase 3: User Story 2 — SuperAgent, Inbox & Notice 6 Stores (Priority: P1) 🎯 MVP

**Goal**: Implement and verify `SuperAgentStateStore`, `SuperAgentWorkStore`, `InboxEventStore`, `InboxTodoStore`, `EventSourceStore`, and `NoticeStore`.

**Independent Test**: `store_event_orchestrator_test.go` passes under `-race` covering JSONB `PlanJSON` & invalid JSON `InvalidArgument`, work timeline ordering, 16-goroutine `InsertIfAbsent` dedupe, `DeleteBefore` with `utcExact`, purged columns check, `NoticeStore` `(owner, notice_key)` upsert & `TRACK` exclusion, fail-closed + cross-tenant isolation.

### Tests for User Story 2 (TDD RED) ⚠️

- [x] T003 [US2] Write failing TDD integration and fail-closed tests for all 6 event/orchestrator/notice stores (including purged column assertions) in `synapse-server/internal/storage/postgres/store_event_orchestrator_test.go` covering `spec_10 §8` #2–#6

### Implementation for User Story 2 (TDD GREEN)

- [x] T004 [US2] Implement `NewSuperAgentStateStore`, `NewSuperAgentWorkStore`, `NewInboxEventStore` (`utcExact` in `DeleteBefore`), `NewInboxTodoStore`, `NewEventSourceStore`, and `NewNoticeStore` (`ON CONFLICT (company_id, owner, notice_key) DO UPDATE` & `kind <> 'TRACK'`) with compile-time interface assertions in `synapse-server/internal/storage/postgres/store_event_orchestrator.go`

---

## Phase 4: User Story 3 — 38-Store Wiring, Terminal 47-Table Guard Lock & Full E2E Test (Priority: P1)

**Goal**: Export `Stores` & `NewStores(pool, tx)` assembling all 38 stores, lock `guard_test.go` to exact 47 tables / 38 stores + `Stores` reflection guard, and prove full 6-migration `Up -> Down -> Up` + multi-tenant `NewStores` E2E test.

**Independent Test**: Offline `guard_test.go` (47 tables, 38 stores, 39 `Stores` fields) and live PG17 `e2e_migration_test.go` pass under `-race`.

- [x] T005 [US3] Write failing `e2e_migration_test.go` (6-migration `Up -> idempotent Up -> 48 tables -> Down x 6 -> Up`, `NewStores` 39-field non-nil reflection + nil-arg panics, dual-tenant `Tx.WithinTx` commit/rollback smoke) in `synapse-server/internal/storage/postgres/e2e_migration_test.go`
- [x] T006 [US3] Implement `Stores` struct and `NewStores(pool *pgxpool.Pool, tx store.TxManager) *Stores` (38 stores + `Tx`) in `synapse-server/internal/storage/postgres/stores.go`
- [x] T007 [US3] Lock terminal exact **47 tables** (`2` global + `45` tenant) and exact **38 stores** (`2` global + `36` tenant) assertions plus `TestStoresStructReflectionGuard` in `synapse-server/internal/storage/postgres/guard_test.go`

---

## Phase 5: Polish, Full Quality Gates & Doc Sync

- [x] T008 Run full offline gates in `synapse-server/`: `gofmt -l .`, `go vet ./...`, `go build ./...`, `go test -race -count=1 ./...`, `go test -race -v ./internal/storage/postgres -run 'Test.*Guard'`
- [x] T009 Run live PostgreSQL 17 integration & E2E suite with temporary `postgres:17-alpine` container (`TEST_POSTGRES_DSN=... go test -race -count=1 -cover ./internal/infra/db/... ./internal/storage/postgres/... ./internal`), verify `internal/storage/postgres` coverage `>= 80%`, and cleanly destroy temporary container/volume from repo root via `docker compose -f docker-compose.dev.yml down -v`
- [x] T010 [P] Sync documentation per `spec_10 §7`: fix historical "40 张核心表" typo to exact **47 张表（2 全局 + 45 租户）** and expand `00006` 7-table list in `docs/SuperAgent-Go/02_PostgreSQL存储层与Store接口设计.md` §1/§4, and update `docs/SuperAgent-Go/DDD/README.md` (`SA-10` → `已实施（待提交）`)

---

## Dependencies & Execution Order

- **Phase 1 (T001)** → **Phase 2 (T002)** → **Phase 3 (T003 RED → T004 GREEN)** → **Phase 4 (T005 RED → T006–T007 GREEN)** → **Phase 5 (T008–T010)**.

## Implementation Strategy

- **Commit 1 (Docs & Spec Kit)**: `docs(spec-10): add SA-10 Spec Kit artifacts, align 47-table/38-store docs, and sync dashboard`
- **Commit 2 (`spec_10 §10` #1)**: `feat(storage): add event/inbox/superagent/notice PG17 migration (00006_event_orchestrator.sql, 7 tables) and 6 stores (spec 10, SA-10)`
- **Commit 3 (`spec_10 §10` #2)**: `feat(storage): add NewStores 38-store wiring, lock 47-table guard and e2e goose up/down tests (spec 10, SA-10)`
