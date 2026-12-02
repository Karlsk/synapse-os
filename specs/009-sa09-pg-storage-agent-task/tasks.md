# Tasks: SA-09 L1 PG17 Storage (Part 3) — Agent, Chat/Events, Memory & Task/Automation

**Input**: Design documents from `/specs/009-sa09-pg-storage-agent-task/` and `docs/SuperAgent-Go/DDD/L1/spec_09_pg_storage_agent_task.md`

**Prerequisites**: `plan.md`, `spec.md`, `research.md`, `data-model.md`, `contracts/postgres-agent-task.md`, `quickstart.md`

**Tests**: Strictly TDD (`RED -> GREEN -> REFACTOR`) per `spec_09 §6` & `§8`.

## Format: `[ID] [P?] [Story] Description`

---

## Phase 1: Setup & Baseline Verification

- [x] T001 Verify `SA-06`/`SA-07`/`SA-08` baseline (`internal/core/store/{agent_store,task_store}.go`, `internal/storage/postgres/{helpers.go,guard_test.go}`)

---

## Phase 2: User Story 1 — Purified 17-Table Migrations (Priority: P1) 🎯 Foundation

**Goal**: Deliver `00004_agent_chat_memory.sql` (9 tables) and `00005_task_automation.sql` (8 tables) removing `character_key`/`*.tier`, adding `agent_event.id BIGSERIAL`, and passing static migration guards across all 40 cumulative tables.

**Independent Test**: `cd synapse-server && go test -race -v ./internal/storage/postgres -run TestMigrationTenantScopeGuard` passes.

- [x] T002 [P] [US1] Create forward-only PG17 migration (9 tenant tables + indexes + reversible Down) in `synapse-server/internal/storage/postgres/migrations/00004_agent_chat_memory.sql` matching `spec_09 §3.1` verbatim
- [x] T003 [P] [US1] Create forward-only PG17 migration (8 tenant tables + indexes + reversible Down) in `synapse-server/internal/storage/postgres/migrations/00005_task_automation.sql` matching `spec_09 §3.2` verbatim
- [x] T004 [US1] Run `TestMigrationTenantScopeGuard` in `synapse-server/internal/storage/postgres/guard_test.go` and verify zero `character_key`/`*.tier` columns and presence of `agent_event.id BIGSERIAL`

**Checkpoint**: 17 new tenant tables embedded via `MigrationsFS` and verified by static guards.

---

## Phase 3: User Story 2 — Agent Collaboration, Memory, Log Pruning & Cursor Chat Streaming (Priority: P1) 🎯 MVP

**Goal**: Implement and verify 7 tenant-scoped agent/chat stores (`AgentStore`, `AgentMemberStore`, `AgentInviteStore`, `AgentParentStore`, `AgentMemoryStateStore`, `AgentLogStore`, `ChatStore`).

**Independent Test**: `store_agent_chat_test.go` (including `00004`–`00005` `Up -> Down -> Up`, duplicate agent conflict, active member filter, empty `parentID` deletion, nullable `summarized_until`, windowed `Prune` across 2 tenants × 2 agents, 16-goroutine concurrent `AppendEvent` + `ListEventsAfter` cursor replay, 6-col `UpdateSession`, fail-closed + cross-tenant isolation) + `TestStoreMethodTenantGuard` pass under `-race`.

### Tests for User Story 2 (TDD RED) ⚠️

- [x] T005 [US2] Write failing TDD integration and fail-closed tests for all 7 agent/chat stores (plus `00004`–`00005` `Up -> Down -> Up` round-trip and deprecated-column absence check) in `synapse-server/internal/storage/postgres/store_agent_chat_test.go` covering `spec_09 §8` #2, #3, #4, #5, #10

### Implementation for User Story 2 (TDD GREEN)

- [x] T006 [US2] Implement `NewAgentStore`, `NewAgentMemberStore`, `NewAgentInviteStore`, `NewAgentParentStore`, `NewAgentMemoryStateStore`, `NewAgentLogStore` (single-SQL `ROW_NUMBER()` `Prune`), and `NewChatStore` (`BIGSERIAL RETURNING id`, `ListEventsAfter`, 6-col `UpdateSession`) with compile-time interface assertions in `synapse-server/internal/storage/postgres/store_agent_chat.go`
- [x] T007 [US2] Run `go build ./... && go test -race -count=1 ./internal/storage/postgres/...` (offline guards) to verify US2 compiles and passes AST guards

---

## Phase 4: User Story 3 — Asynchronous Tasks, JSONB Phases, Lineage & Automations (Priority: P2)

**Goal**: Implement and verify 7 tenant-scoped task/automation stores (`TaskStore`, `TaskPhaseStore`, `TaskRunStateStore`, `TaskAgentStore`, `TaskLinkStore`, `TaskTagStore`, `AutomationStore`).

**Independent Test**: `store_task_automation_test.go` (including `NUMERIC(16,6)` spend round-trip, JSONB phases + empty normalization + invalid JSON `InvalidArg`, `TaskAgentStore.Link` empty-arg no-op and re-link timestamp refresh [Option 1A], `TaskLinkStore` first-write-wins + empty-arg short-circuit [Option 2A], `TaskTagStore.All` non-empty filtering, `AutomationStore.Delete` preserving `automation_run` + `FindRunByTask("")` short-circuit [Option 2A], fail-closed + cross-tenant isolation) passes under `-race`.

### Tests for User Story 3 (TDD RED) ⚠️

- [x] T008 [US3] Write failing TDD integration and fail-closed tests for all 7 task/automation stores in `synapse-server/internal/storage/postgres/store_task_automation_test.go` covering `spec_09 §8` #6, #7, #8, #9, #10 and Options 1A + 2A

### Implementation for User Story 3 (TDD GREEN)

- [x] T009 [US3] Implement `NewTaskStore` (`NUMERIC(16,6)` spend), `NewTaskPhaseStore` (JSONB + empty→`[]` + `22P02`→`InvalidArg`), `NewTaskRunStateStore`, `NewTaskAgentStore` (Option 1A re-link `created_at`), `NewTaskLinkStore` (`ON CONFLICT DO NOTHING` + Option 2A empty short-circuit), `NewTaskTagStore`, and `NewAutomationStore` (preserve `automation_run` on `Delete` + Option 2A `FindRunByTask("")` short-circuit) with compile-time interface assertions in `synapse-server/internal/storage/postgres/store_task_automation.go`
- [x] T010 [US3] Run `go build ./... && go test -race -count=1 ./internal/storage/postgres/...` to verify US3 compiles and passes AST guards

---

## Phase 5: Polish, Full Quality Gates & Doc Sync

- [x] T011 Run full offline gates in `synapse-server/`: `gofmt -l .`, `go vet ./...`, `go build ./...`, `go test -race -count=1 ./...` (verifying `internal/arch_test.go` and `internal/storage/postgres/guard_test.go`)
- [x] T012 Run live PostgreSQL 17 integration suite with temporary `postgres:17-alpine` container (`TEST_POSTGRES_DSN=... go test -race -count=1 -cover ./internal/infra/db/... ./internal/storage/postgres/...`), verify `internal/storage/postgres` coverage `>= 80%`, and cleanly destroy temporary container/volume from repo root via `docker compose -f docker-compose.dev.yml down -v`
- [x] T013 [P] Sync documentation per `spec_09 §7`: expand `00004` (9 tables) and `00005` (8 tables) table lists in `docs/SuperAgent-Go/02_PostgreSQL存储层与Store接口设计.md` §4 and update `docs/SuperAgent-Go/DDD/README.md` (`SA-09` → `已实施（待提交）`)

---

## Dependencies & Execution Order

- **Phase 1 (T001)** → **Phase 2 (T002–T004)** → **Phase 3 (T005–T007)** & **Phase 4 (T008–T010)** → **Phase 5 (T011–T013)**.
- Strictly TDD inside each story: write `*_test.go` (RED) before writing `store_*.go` (GREEN).

## Implementation Strategy

- **Commit 1 (Docs & Spec Kit)**: `docs(spec-09): add SA-09 Spec Kit artifacts, align TaskAgent/TaskLink/Automation Java parity, and sync docs`
- **Commit 2 (`spec_09 §10` #1)**: `feat(storage): add agent/chat/memory and task/automation PG17 migrations (00004-00005, 17 tables) (spec 09, SA-09)`
- **Commit 3 (`spec_09 §10` #2)**: `feat(storage): implement 14 PG17 stores for agent/chat/memory/task/automation with integration tests (spec 09, SA-09)`
