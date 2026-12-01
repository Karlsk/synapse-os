# Tasks: SA-08 L1 PG17 Storage (Part 2) — Assets & Cost/Usage/Timing

**Input**: Design documents from `/specs/008-sa08-pg-storage-assets-cost/` and `docs/SuperAgent-Go/DDD/L1/spec_08_pg_storage_assets_cost.md`

**Prerequisites**: `plan.md`, `spec.md`, `research.md`, `data-model.md`, `contracts/postgres-assets-cost.md`, `quickstart.md`

**Tests**: Strictly TDD (`RED -> GREEN -> REFACTOR`) per `spec_08 §6` & `§8`.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: Can run in parallel (different files, no dependencies)
- **[Story]**: Which user story this task belongs to (`US1`, `US2`, `US3`)
- Exact file paths relative to repository root

---

## Phase 1: Setup & Baseline Verification

**Purpose**: Confirm clean prerequisites (`SA-02`, `SA-05`, `SA-07`) and zero-drift starting state.

- [x] T001 Verify `SA-07` baseline and existing `internal/storage/postgres` helpers/guards in `synapse-server/internal/storage/postgres/helpers.go` and `synapse-server/internal/storage/postgres/guard_test.go`

---

## Phase 2: User Story 1 — Tenant-Partitioned 13-Table Migration (Priority: P1) 🎯 Foundation

**Goal**: Deliver `00003_assets_cost.sql` with all 13 tenant-isolated tables and tenant-prefixed indexes passing static schema guards.

**Independent Test**: `cd synapse-server && go test -race -v ./internal/storage/postgres -run TestMigrationTenantScopeGuard` passes across all 23 cumulative tables (2 global + 21 tenant).

- [x] T002 [US1] Create forward-only PG17 migration (13 tenant tables + indexes + reversible Down) in `synapse-server/internal/storage/postgres/migrations/00003_assets_cost.sql` matching `spec_08 §3.1` verbatim
- [x] T003 [US1] Run `TestMigrationTenantScopeGuard` in `synapse-server/internal/storage/postgres/guard_test.go` to verify zero `DROP TABLE` in Up, zero physical FKs, and `company_id VARCHAR(64) NOT NULL` leading all 13 PKs and indexes

**Checkpoint**: `00003_assets_cost.sql` embedded via `MigrationsFS` and verified by static migration guards.

---

## Phase 3: User Story 2 — Enterprise Knowledge Assets Persistence (Priority: P1) 🎯 MVP

**Goal**: Implement and verify 6 tenant-isolated asset stores (`ProjectStore`, `ProjectItemStore`, `WorkFileStore`, `FileFolderStore`, `SkillStore`, `SkillDeletionStore`) with atomic concurrent `Link`, Option A Java-parity `ListFor`, soft-delete filtering, and three-state skill binding.

**Independent Test**: `store_assets_test.go` (including `00003` `Up -> Down -> Up` round-trip, 16-goroutine `WorkFileStore.Link`, empty-owner `ListFor`, three-state `SkillStore.Binding`, fail-closed missing-tenant checks, and cross-tenant isolation) + `TestStoreMethodTenantGuard` pass under `-race`.

### Tests for User Story 2 (TDD RED) ⚠️

- [x] T004 [US2] Write failing TDD integration and fail-closed tests for all 6 asset stores (and `00003` `Up -> Down -> Up` migration round-trip) in `synapse-server/internal/storage/postgres/store_assets_test.go` covering `spec_08 §8` #2, #3, #4, #5, #6, #10 and Option A empty-owner `ListFor` cases

### Implementation for User Story 2 (TDD GREEN)

- [x] T005 [US2] Implement `NewProjectStore`, `NewProjectItemStore`, `NewWorkFileStore` (with atomic `ON CONFLICT DO NOTHING` `Link` and Option A `($2 <> '' AND owner = $2) OR agent_id = ANY($3::text[])` `ListFor`), `NewFileFolderStore`, `NewSkillStore` (three-state `Binding`), and `NewSkillDeletionStore` with compile-time interface assertions in `synapse-server/internal/storage/postgres/store_assets.go`
- [x] T006 [US2] Run `go build ./... && go test -race -count=1 ./internal/storage/postgres/...` (offline guards + live PG17) to verify US2 GREEN

**Checkpoint**: All 6 asset stores implemented, AST tenant-guarded, and passing live PG17 tests.

---

## Phase 4: User Story 3 — Cost Routing Audit, Fixed-Point Token Usage & JSONB Turn Timings (Priority: P2)

**Goal**: Implement and verify 3 tenant-isolated cost/analytics stores (`TaskModelChoiceStore`, `UsageStore`, `TurnTimingStore`) with immutable conflict detection, exact 6-decimal `NUMERIC(16,6)` round-trips over `[from, to)` windows, and lossless JSONB tool timings.

**Independent Test**: `store_cost_analytics_test.go` (sequence ordering + duplicate `apperror.CodeConflict`, `0.000123`/`nil` decimal round-trips, `[from, to)` boundaries, CJK/tab/newline/quote JSONB round-trip, `Tools == nil` -> `[]`, empty `ForSessions` short-circuit with tenant check, fail-closed + cross-tenant isolation) + `TestStoreMethodTenantGuard` pass under `-race`.

### Tests for User Story 3 (TDD RED) ⚠️

- [x] T007 [US3] Write failing TDD integration and fail-closed tests for all 3 cost/analytics stores (plus decimal/JSON helper edge cases) in `synapse-server/internal/storage/postgres/store_cost_analytics_test.go` covering `spec_08 §8` #7, #8, #9, #10

### Implementation for User Story 3 (TDD GREEN)

- [x] T008 [US3] Implement `NewTaskModelChoiceStore`, `NewUsageStore` (`NUMERIC(16,6)` `*decimal.Decimal` helpers + `[from, to)` `Between`), and `NewTurnTimingStore` (JSONB `Tools` normalization and strict error propagation) with compile-time interface assertions in `synapse-server/internal/storage/postgres/store_cost_analytics.go`
- [x] T009 [US3] Run `go build ./... && go test -race -count=1 ./internal/storage/postgres/...` (offline guards + live PG17) to verify US3 GREEN

**Checkpoint**: All 9 `SA-08` stores implemented and independently verified.

---

## Phase 5: Polish, Full Quality Gates & Doc Sync

**Purpose**: Execute all Synapse-OS constitution & `spec_08 §7 / §9` gates across the entire workspace.

- [x] T010 Run full offline gates in `synapse-server/`: `gofmt -l .`, `go vet ./...`, `go build ./...`, `go test -race ./...` (verifying `internal/arch_test.go` and `internal/storage/postgres/guard_test.go`)
- [x] T011 Run live PostgreSQL 17 integration suite with temporary `postgres:17-alpine` container (`TEST_POSTGRES_DSN=... go test -race -count=1 -cover ./internal/infra/db/... ./internal/storage/postgres/...`), verify `internal/storage/postgres` coverage `>= 80%`, and destroy temporary container/volume via `docker compose -f docker-compose.dev.yml down -v`
- [x] T012 [P] Sync documentation per `spec_08 §7`: update `docs/SuperAgent-Go/02_PostgreSQL存储层与Store接口设计.md` §4 (if needed) and `docs/SuperAgent-Go/DDD/README.md` (`SA-08` status to `已实施（待提交）`)

---

## Dependencies & Execution Order

- **Phase 1 (T001)** → **Phase 2 (T002–T003)** → **Phase 3 (T004–T006)** & **Phase 4 (T007–T009)** (US2 and US3 touch disjoint files and can execute sequentially or in parallel after Phase 2) → **Phase 5 (T010–T012)**.
- Strictly TDD inside each story: write `*_test.go` (RED) before writing `store_*.go` (GREEN).

## Implementation Strategy

- **Commit 1 (Docs & Spec Kit)**: `docs(spec-08): add SA-08 Spec Kit artifacts, align WorkFileStore.ListFor empty-owner parity, and sync dashboard`
- **Commit 2 (`spec_08 §10` #1)**: `feat(storage): add assets and cost PG17 migration (00003_assets_cost.sql, 13 tables) (spec 08, SA-08)`
- **Commit 3 (`spec_08 §10` #2)**: `feat(storage): implement 9 PG17 stores for projects/files/folders/skills/cost/usage/timing (spec 08, SA-08)`
