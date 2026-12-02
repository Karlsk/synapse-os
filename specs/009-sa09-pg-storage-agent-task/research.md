# Research & Technical Decisions: SA-09 PG17 Storage (Agent & Task/Automation)

## Decision 1: `ChatStore.UpdateSession` Column Set (Java Parity)
- **Decision**: `UpdateSession` updates only `(title, agent_type, agent_session_id, status, updated_at, cli_restarts)` where `company_id = $1 AND id = $2`.
- **Rationale**: Verified in `MysqlChatStore.java:L89-L99` and `SuperAgentService.java:L373-L374` — `SuperAgentService` passes `agentId = null`, `model = null`, `reason = null` when updating session progress. Keeping `workspace_dir`, `agent_id`, `model`, `reason`, `created_at` untouched prevents accidental erasure while matching `ChatStoreTest.java:L50-L64`.
- **Alternatives considered**: Overwriting all columns on `UpdateSession` — rejected because it would break `SuperAgentService`'s update pattern.

## Decision 2: `TaskAgentStore.Link` Re-Link Refreshes `created_at` (Approved Option 1A)
- **Decision**: `ON CONFLICT (company_id, task_id) DO UPDATE SET agent_id=EXCLUDED.agent_id, session_id=EXCLUDED.session_id, message_id=EXCLUDED.message_id, created_at=EXCLUDED.created_at`.
- **Rationale**: Matches Java `MysqlTaskAgentStore.java:L38` (`REPLACE INTO`) and `TaskAgentStoreTest.java:L21-L23` ("re-link: still one row, moved to the front").
- **Alternatives considered**: Keeping original `created_at` on conflict — rejected by user (Option 1B).

## Decision 3: Empty-String Short-Circuit for `NOT NULL DEFAULT ''` Sentinel Lookups (Approved Option 2A)
- **Decision**: After calling `s.company(ctx)`, return empty results without querying when `parentID == ""` (`TaskLinkStore.Children`), `taskID == ""` (`TaskLinkStore.FollowUps`), or `taskID == ""` (`AutomationStore.FindRunByTask`).
- **Rationale**: Unlike Java's nullable columns, PG17 DDL uses `VARCHAR(64) NOT NULL DEFAULT ''` paired with partial indexes (`WHERE parent_id <> ''`, `WHERE continues_from <> ''`, `WHERE task_id <> ''`). Short-circuiting prevents empty-string queries from matching default sentinel rows and preserves Java `NULL` semantics.
- **Alternatives considered**: Querying `= ''` directly — rejected by user (Option 2B).

## Decision 4: Single-SQL Windowed `AgentLogStore.Prune`
- **Decision**: Execute `DELETE FROM agent_log WHERE company_id = $1 AND at_time < $2`, followed (when `keepPerAgent > 0`) by single-statement `DELETE FROM agent_log a USING (SELECT id FROM (SELECT id, ROW_NUMBER() OVER (PARTITION BY agent_id ORDER BY at_time DESC, id DESC) AS rn FROM agent_log WHERE company_id = $1) ranked WHERE rn > $2) victim WHERE a.company_id = $1 AND a.id = victim.id`.
- **Rationale**: Directly implements `spec_09 §5.2`, eliminating Java's N+1 per-agent loop (`AbstractJdbcAgentLogStore.java:L70-L84`) while ensuring deterministic tie-breaking via `(at_time DESC, id DESC)`.

## Decision 5: `TaskStore.Spend` Fixed-Point Encoding & `TaskPhaseStore` JSONB
- **Decision**: Bind `t.Spend.StringFixed(6)` on `TaskStore.Save` and scan `spend::text` via `decimal.NewFromString` on read; normalize empty `phasesJSON` to `[]byte("[]")` and bind as `$3::jsonb` so invalid JSON triggers PG `22P02` → `db.MapError` → `apperror.CodeInvalidArg`.
- **Rationale**: Aligns verbatim with `spec_09 §4.3 & §5.3` and reuses zero new dependencies.
