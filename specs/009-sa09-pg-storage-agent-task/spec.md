# Feature Specification: SA-09 L1 PG17 Storage (Part 3) — Agent, Chat/Events, Memory & Task/Automation

**Feature Branch**: `009-sa09-pg-storage-agent-task`

**Created**: 2026-12-02

**Status**: Approved (Options 1A + 2A Java parity confirmed)

**Input**: `docs/SuperAgent-Go/DDD/L1/spec_09_pg_storage_agent_task.md` (SA-09)

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Purified 17-Table Agent/Chat & Task/Automation Schema Evolution (Priority: P1)

As an enterprise platform operator running single-binary + PostgreSQL 17 private deployments, I need forward-only schema migrations (`00004_agent_chat_memory.sql` for 9 tables and `00005_task_automation.sql` for 8 tables) that remove legacy deprecated columns (`agent.character_key`, `agent.tier`, `task.tier`, `automation.tier`), add a monotonic `BIGSERIAL` primary key to `agent_event`, enforce `NUMERIC(16,6)` task spend and `JSONB` task phases, and isolate 100% of tables by `company_id`.

**Why this priority**: All 14 agent/chat and task/automation stores depend on these 17 tables passing static schema guards and clean `Up -> Down -> Up` round-trips.

**Independent Test**: Run `TestMigrationTenantScopeGuard` across all 40 cumulative tables (2 global + 38 tenant) and verify `00004`–`00005` cleanly complete `Up -> Down -> Up` in an isolated temporary schema.

**Acceptance Scenarios**:

1. **Given** a schema migrated through `00003`, **When** `00004_agent_chat_memory.sql` and `00005_task_automation.sql` are applied, **Then** all 17 tenant tables and their indexes are created cleanly with zero physical FKs, zero `character_key`/`*.tier` columns, and `agent_event.id BIGSERIAL` in `PRIMARY KEY (company_id, id)`.
2. **Given** `00004` and `00005` are applied, **When** rolled back 2 steps and re-applied, **Then** `Up -> Down -> Up` succeeds cleanly with zero residual objects.

---

### User Story 2 - Agent Collaboration, Memory, Windowed Log Pruning & Cursor-Indexed Chat Streaming (Priority: P1)

As downstream L3 agent and live-chat services, I need tenant-isolated persistence for agents, collaborators, invite confirmation cards, parent hierarchy, long-term memory/session health, atomic per-agent log retention, and chat sessions/messages/cursor-indexed streaming events so SSE reconnection never drops or duplicates events and log pruning runs without N+1 queries.

**Why this priority**: Powers all interactive employee-to-agent conversations, SSE `Last-Event-ID` recovery, agent sharing, and long-term memory distillation.

**Independent Test**: Exercise all 7 agent/chat stores in isolated schemas verifying duplicate agent conflict detection, collaborator active filtering, parent link deletion on empty `parentID`, nullable `summarized_until`, single-SQL `ROW_NUMBER()` log pruning across tenants, 16-goroutine concurrent `AppendEvent` `BIGSERIAL` cursor replay, `UpdateSession` 6-column preservation, fail-closed missing-tenant checks, and cross-tenant isolation.

**Acceptance Scenarios**:

1. **Given** an existing agent ID in the same company, **When** `AgentStore.Create` is called again with the same ID, **Then** a conflict error (`apperror.CodeConflict`) is returned; `Update` upserts cleanly, and `List` orders by `updated_at DESC`.
2. **Given** active and deactivated agent collaborators, invites, and parent links, **When** calling `Members`/`AgentsOf`, `ForAgent`, and `AgentParentStore.Set(id, "")`, **Then** deactivated members are excluded, invites order by `created_at DESC`, and empty `parentID` removes the parent link.
3. **Given** logs spanning 2 companies × 2 agents with old and recent timestamps, **When** calling `AgentLogStore.Prune(cutoff, 3)` in company A, **Then** entries older than `cutoff` are removed, each agent in company A retains at most its 3 newest logs, and company B's logs remain completely untouched.
4. **Given** 16 goroutines concurrently calling `ChatStore.AppendEvent`, **When** all complete and `ListEventsAfter(sid, lastID, 50)` paginates through events, **Then** every returned `id` is strictly unique and monotonic, zero events are lost or duplicated, and `UpdateMessage` only mutates matching `(company_id, session_id, id)`.

---

### User Story 3 - Asynchronous Tasks, Structured JSONB Phases, Lineage & Audit-Preserving Automations (Priority: P2)

As downstream L3 task execution, watchdog recovery, and cron/webhook automation services, I need tenant-isolated persistence for 8-state tasks with 6-decimal fixed-point spend, JSONB phases, CLI resume state, agent-task provenance, immutable task lineage, task tags, and automation rules whose deletion preserves trigger history.

**Why this priority**: Enables reliable background coding/complex task execution, crash recovery, and auditable scheduled/webhook triggers.

**Independent Test**: Exercise all 7 task/automation stores verifying exact `NUMERIC(16,6)` spend round-trip, JSONB phase normalization and invalid-JSON rejection, `TaskAgentStore.Link` empty-arg no-op and re-link timestamp refresh (Option 1A), `TaskLinkStore.Save` first-write-wins immutability and empty-arg short-circuit (Option 2A), `TaskTagStore.All` empty-tag filtering, `AutomationStore.Delete` preserving `automation_run` history, and fail-closed cross-tenant isolation.

**Acceptance Scenarios**:

1. **Given** a task with `spend = 0.000123` and `12345.678901` and nullable `StartedAt`/`FinishedAt`, **When** saved and loaded, **Then** fixed-point precision and timestamps round-trip losslessly and `ListTasks` orders by `created_at DESC`.
2. **Given** `TaskPhaseStore.Save` with CJK/quoted JSON array, empty byte slice, and malformed JSON, **Then** valid JSONB round-trips losslessly, empty slice normalizes to `[]`, and malformed JSON returns `apperror.CodeInvalidArg`.
3. **Given** `TaskAgentStore.Link` called with blank `taskID` or `agentID`, **Then** it no-ops after tenant verification; re-linking an existing `taskID` refreshes `created_at` so it moves to the front of `TasksForAgent`/`OriginsForAgent` (`created_at DESC`).
4. **Given** `TaskLinkStore.Save` called twice for the same `taskID`, **Then** the first lineage row is preserved (`ON CONFLICT DO NOTHING`), `Children`/`FollowUps` order by `created_at ASC` and short-circuit on empty input `""`.
5. **Given** an automation with recorded runs (both executed and skipped with empty `task_id`), **When** `AutomationStore.Delete(id)` is called, **Then** `Find(id)` returns `(nil, nil)` while `ListRuns(id, 10)` and `FindRunByTask(taskID)` still return the historical runs, and `FindRunByTask("")` short-circuits to `(nil, nil)`.

---

### Edge Cases

- Missing tenant context (`context.Background()`) on any exported method of all 14 stores MUST fail closed with `tenant.ErrMissingTenant` — including no-op and short-circuit paths (`TaskAgentStore.Link("", ...)`, `TaskLinkStore.Children("")`, `TaskLinkStore.FollowUps("")`, `AutomationStore.FindRunByTask("")`).
- `ChatStore.UpdateSession` MUST update only the 6 mutable columns (`title`, `agent_type`, `agent_session_id`, `status`, `updated_at`, `cli_restarts`) matching Java `MysqlChatStore.java:L89-L99` so callers like `SuperAgentService` do not clobber `agent_id`, `workspace_dir`, `model`, or `reason`.
- `ChatStore.ListEventsAfter` MUST default `limit <= 0 || limit > 1000` to `500`.
- `AgentLogStore.List` MUST default `limit <= 0` to `100` and omit the category filter when `category` is blank.
- `AutomationStore.ListRuns` MUST default `limit <= 0` to `50`.
- Dual tenants (`acme` vs `beta`) writing identical primary keys MUST never collide or leak across companies.

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: System MUST provide forward-only migrations `00004_agent_chat_memory.sql` (9 tables) and `00005_task_automation.sql` (8 tables) with `company_id VARCHAR(64) NOT NULL` leading every PK/index, zero physical FKs, zero `DROP TABLE` in Up, zero deprecated `character_key`/`*.tier` columns, and `agent_event.id BIGSERIAL` in `PRIMARY KEY (company_id, id)`.
- **FR-002**: System MUST implement `AgentStore`, `AgentMemberStore`, `AgentInviteStore`, `AgentParentStore`, `AgentMemoryStateStore`, `AgentLogStore`, and `ChatStore` in `internal/storage/postgres/store_agent_chat.go`.
- **FR-003**: System MUST implement `TaskStore`, `TaskPhaseStore`, `TaskRunStateStore`, `TaskAgentStore`, `TaskLinkStore`, `TaskTagStore`, and `AutomationStore` in `internal/storage/postgres/store_task_automation.go`.
- **FR-004**: `AgentLogStore.Prune` MUST delete expired entries and enforce per-agent cap atomically using a single PG17 `ROW_NUMBER() OVER (PARTITION BY agent_id ORDER BY at_time DESC, id DESC)` statement scoped to `company_id`.
- **FR-005**: `ChatStore.AppendEvent` MUST return the database-assigned `BIGSERIAL` `id` via `RETURNING id`, and `ListEventsAfter` MUST paginate strictly by `id > $3 ORDER BY id ASC LIMIT $4`.
- **FR-006**: `TaskAgentStore.Link` MUST refresh `created_at = EXCLUDED.created_at` on conflict (Option 1A); `TaskLinkStore.Children`/`FollowUps` and `AutomationStore.FindRunByTask` MUST short-circuit on empty string input after tenant verification (Option 2A).
- **FR-007**: `TaskStore.Save` MUST persist `Spend` via `NUMERIC(16,6)` <-> `decimal.Decimal`; `TaskPhaseStore.Save` MUST normalize empty slices to `[]` JSONB and map invalid JSON (`22P02`) to `apperror.CodeInvalidArg`; `AutomationStore.Delete` MUST preserve `automation_run` history.
- **FR-008**: All 14 stores MUST enforce fail-closed `s.company(ctx)` tenant isolation, pass all static AST/SQL guards (`arch_test.go`, `guard_test.go`), and participate transparently in `TxManager` transactions.

### Key Entities

- **Agent, AgentMember, AgentInvite, AgentParent, AgentMemoryState, AgentLogEntry**: Enterprise AI agent registry, sharing memberships/invites, reporting hierarchy, distilled memory/health, and audit logs.
- **ChatSession, ChatMessage, AgentEvent**: Multi-turn conversation threads, messages with author attribution, and `BIGSERIAL`-indexed streaming execution events.
- **Task, TaskPhase, TaskRunState, TaskOrigin (`task_agent`), TaskLink, TaskTag**: 8-state asynchronous task execution, JSONB workflow phases, CLI resume state, agent provenance, parent/follow-up lineage, and topic tags.
- **Automation, AutomationRun**: Cron/one-shot/webhook automation rules and immutable trigger audit history.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: 100% of static architecture (`arch_test.go`), migration schema (40 cumulative tables: 2 global + 38 tenant), and store AST tenant guards (32 cumulative stores) pass with zero violations.
- **SC-002**: 100% of unit and live PG17 integration tests (covering all 10 `spec_09 §8` test suites plus `SA-07`/`SA-08` regressions) pass under `-race` with `internal/storage/postgres` coverage `>= 80%`.
- **SC-003**: 16-goroutine concurrent `ChatStore.AppendEvent` test produces strictly unique monotonic `id`s with zero loss/duplication under `ListEventsAfter`.
- **SC-004**: Migrations `00004`–`00005` cleanly complete `Up -> Down -> Up` round-trip in an isolated test schema.

## Assumptions

- Prerequisites `SA-02`, `SA-06`, `SA-07`, and `SA-08` are implemented and green on `main`.
- Approved Java parity resolutions (Options 1A + 2A) are synced into `spec_09 §4.4 #11, #12, #14`.
- L3 business services (`LiveTurn`, `TaskSessionPool`, `AutomationScheduler`, etc.) are explicitly out of scope for `SA-09`.
