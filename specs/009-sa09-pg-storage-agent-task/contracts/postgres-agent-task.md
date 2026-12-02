# Frozen Contract: `internal/storage/postgres` (SA-09)

Aligned verbatim with `docs/SuperAgent-Go/DDD/L1/spec_09_pg_storage_agent_task.md` §4 (including approved Options 1A + 2A Java parity errata).

## Exported Constructors (`package postgres`)

```go
// Agent & Chat domain (7 stores)
func NewAgentStore(pool *pgxpool.Pool) store.AgentStore
func NewAgentMemberStore(pool *pgxpool.Pool) store.AgentMemberStore
func NewAgentInviteStore(pool *pgxpool.Pool) store.AgentInviteStore
func NewAgentParentStore(pool *pgxpool.Pool) store.AgentParentStore
func NewAgentMemoryStateStore(pool *pgxpool.Pool) store.AgentMemoryStateStore
func NewAgentLogStore(pool *pgxpool.Pool) store.AgentLogStore
func NewChatStore(pool *pgxpool.Pool) store.ChatStore

// Task & Automation domain (7 stores)
func NewTaskStore(pool *pgxpool.Pool) store.TaskStore
func NewTaskPhaseStore(pool *pgxpool.Pool) store.TaskPhaseStore
func NewTaskRunStateStore(pool *pgxpool.Pool) store.TaskRunStateStore
func NewTaskAgentStore(pool *pgxpool.Pool) store.TaskAgentStore
func NewTaskLinkStore(pool *pgxpool.Pool) store.TaskLinkStore
func NewTaskTagStore(pool *pgxpool.Pool) store.TaskTagStore
func NewAutomationStore(pool *pgxpool.Pool) store.AutomationStore
```

## Compile-Time Interface Assertions

```go
var (
	_ store.AgentStore            = (*agentStore)(nil)
	_ store.AgentMemberStore      = (*agentMemberStore)(nil)
	_ store.AgentInviteStore      = (*agentInviteStore)(nil)
	_ store.AgentParentStore      = (*agentParentStore)(nil)
	_ store.AgentMemoryStateStore = (*agentMemoryStateStore)(nil)
	_ store.AgentLogStore         = (*agentLogStore)(nil)
	_ store.ChatStore             = (*chatStore)(nil)
	_ store.TaskStore             = (*taskStore)(nil)
	_ store.TaskPhaseStore        = (*taskPhaseStore)(nil)
	_ store.TaskRunStateStore     = (*taskRunStateStore)(nil)
	_ store.TaskAgentStore        = (*taskAgentStore)(nil)
	_ store.TaskLinkStore         = (*taskLinkStore)(nil)
	_ store.TaskTagStore          = (*taskTagStore)(nil)
	_ store.AutomationStore       = (*automationStore)(nil)
)
```

## Error & Boundary Semantics

- All 14 stores call `s.company(ctx)` (`tenant.Require(ctx)`) first on every exported method (including no-op / empty-arg short-circuits).
- Single-row lookups map `pgx.ErrNoRows` to `(nil, nil)` or zero-value `(_, false, nil)`.
- `AgentStore.Create` duplicate `(company_id, id)` maps PG `23505` → `apperror.CodeConflict`.
- `ChatStore.UpdateSession` updates only `(title, agent_type, agent_session_id, status, updated_at, cli_restarts)`.
- `ChatStore.AppendEvent` returns database-generated `BIGSERIAL` `id` via `RETURNING id`; `ListEventsAfter` defaults `limit <= 0 || limit > 1000` to `500`.
- `AgentLogStore.List` defaults `limit <= 0` to `100`; `Prune` uses a single PG17 `ROW_NUMBER()` window function scoped by `company_id`.
- `TaskPhaseStore.Save` normalizes empty slices to `[]byte("[]")` and maps PG `22P02` invalid JSON → `apperror.CodeInvalidArg`.
- `TaskAgentStore.Link` no-ops on empty `taskID`/`agentID` (after tenant check) and updates `created_at = EXCLUDED.created_at` on conflict (Option 1A).
- `TaskLinkStore.Save` uses `ON CONFLICT (company_id, task_id) DO NOTHING`; `Children("")` / `FollowUps("")` short-circuit to `[]string{}, nil` (Option 2A).
- `AutomationStore.Delete` deletes only `automation` (never `automation_run`); `FindRunByTask("")` short-circuits to `(nil, nil)` (Option 2A); `ListRuns` defaults `limit <= 0` to `50`.
