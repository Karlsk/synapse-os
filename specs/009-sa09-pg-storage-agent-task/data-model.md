# Data Model: SA-09 PG17 Storage (Agent/Chat & Task/Automation)

All 17 tables are 100% tenant-scoped (`company_id VARCHAR(64) NOT NULL` leading every PK and index), use zero physical foreign keys, store timestamps in UTC `TIMESTAMPTZ`, and contain zero legacy `character_key` or `*.tier` columns.

## 1. `00004_agent_chat_memory.sql` (9 Tenant Tables)

| # | Table | Primary Key | Indexes | V1 Notes |
|---|---|---|---|---|
| 24 | `agent` | `(company_id, id)` | `idx_agent_updated (company_id, updated_at DESC)` | Removed `character_key` & `tier`; `kind`: `STANDARD`\|`SUPER` |
| 25 | `agent_member` | `(company_id, agent_id, username)` | `idx_agent_member_user (company_id, username) WHERE active = TRUE` | Soft deactivation via `active` |
| 26 | `agent_invite` | `(company_id, id)` | `idx_agent_invite_agent (company_id, agent_id, created_at DESC)` | `usernames` comma-separated |
| 27 | `agent_parent` | `(company_id, agent_id)` | — | Empty `parentID` deletes row |
| 28 | `agent_memory` | `(company_id, agent_id)` | — | `summarized_until` nullable `TIMESTAMPTZ` |
| 29 | `agent_log` | `(company_id, id)` | `idx_agent_log_agent_at`, `idx_agent_log_at` | Unified in PG17 (zero ClickHouse); windowed `Prune` |
| 30 | `chat_session` | `(company_id, id)` | `idx_chat_session_updated`, `idx_chat_session_agent (WHERE agent_id <> '')` | 6-col `UpdateSession` preserves `agent_id`/`model`/`reason` |
| 31 | `chat_message` | `(company_id, id)` | `idx_chat_message_session (company_id, session_id, created_at)` | `role`: `USER`\|`ASSISTANT`\|`SYSTEM` |
| 32 | `agent_event` | `(company_id, id)` | `idx_agent_event_session (company_id, session_id, created_at, seq, id)` | **V1 Fix**: `id BIGSERIAL NOT NULL` for cursor replay |

## 2. `00005_task_automation.sql` (8 Tenant Tables)

| # | Table | Primary Key | Indexes | V1 Notes |
|---|---|---|---|---|
| 33 | `task` | `(company_id, id)` | `idx_task_created`, `idx_task_status` | Removed `tier`; `spend NUMERIC(16,6)` |
| 34 | `task_phase` | `(company_id, task_id)` | — | `phases_json JSONB NOT NULL DEFAULT '[]'::jsonb` |
| 35 | `task_run_state` | `(company_id, task_id)` | — | CLI resume & failure/attempt counters |
| 36 | `task_agent` | `(company_id, task_id)` | `idx_task_agent_agent (company_id, agent_id, created_at DESC)` | Re-link refreshes `created_at` (Option 1A) |
| 37 | `task_link` | `(company_id, task_id)` | `idx_task_link_parent (WHERE parent_id <> '')`, `idx_task_link_from (WHERE continues_from <> '')` | `ON CONFLICT DO NOTHING`; empty input short-circuit (Option 2A) |
| 38 | `task_tag` | `(company_id, task_id)` | — | Newline-separated tags; `All` filters `tags <> ''` |
| 39 | `automation` | `(company_id, id)` | `idx_automation_next (WHERE enabled = TRUE AND next_run_at IS NOT NULL)` | Removed `tier`; `Delete` preserves `automation_run` |
| 40 | `automation_run` | `(company_id, id)` | `idx_automation_run_auto`, `idx_automation_run_task (WHERE task_id <> '')` | `FindRunByTask("")` short-circuits to `(nil, nil)` (Option 2A) |
