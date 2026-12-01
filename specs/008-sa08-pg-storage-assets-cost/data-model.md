# Data Model: SA-08 PG17 Storage (Assets & Cost/Usage/Timing)

All 13 tables live in `synapse-server/internal/storage/postgres/migrations/00003_assets_cost.sql`, are 100% tenant-scoped (`company_id VARCHAR(64) NOT NULL` leading every PK and index), use zero physical foreign keys, store all timestamps as UTC `TIMESTAMPTZ`, and avoid non-portable PG features (`ENUM`, stored procedures, array columns).

## 1. Knowledge Assets Domain (10 Tables)

| # | Table | Primary Key | Indexes | Key Columns & Semantics |
|---|---|---|---|---|
| 11 | `project` | `(company_id, id)` | `idx_project_updated (company_id, updated_at DESC)` | `status`: `ACTIVE` \| `ARCHIVED`; `archived_at` nullable `TIMESTAMPTZ` |
| 12 | `project_member` | `(company_id, project_id, username)` | `idx_project_member_user (company_id, username) WHERE active = TRUE` | `active` soft-removal flag; `Members`/`ProjectsOf` filter `active = TRUE` |
| 13 | `project_item` | `(company_id, kind, item_id)` | `idx_project_item_project (company_id, project_id, kind)` | `kind`: `AGENT` \| `TASK` \| `FILE`; exclusive project assignment; `Unassign` deletes row |
| 14 | `work_file` | `(company_id, id)` | `idx_work_file_owner`, `idx_work_file_agent (WHERE agent_id <> '')`, `idx_work_file_task (WHERE task_id <> '')` | `kind`: `document`\|`image`\|`video`\|`link`\|`other`; `tags` newline-separated; `tag_state`: `''`\|`agent`\|`auto`\|`user`; `deleted` soft-delete |
| 15 | `work_file_ref` | `(company_id, file_id, message_id)` | — | Atomic idempotent insert via `ON CONFLICT (company_id, file_id, message_id) DO NOTHING` |
| 16 | `file_folder` | `(company_id, id)` | `idx_file_folder_owner (company_id, owner, deleted)` | `parent_id` `''` for root; `Find`/`List`/`Owners` filter `deleted = FALSE` |
| 17 | `file_placement` | `(company_id, owner, file_id)` | — | `folder_id` `''` means explicitly placed at root; `placed_by`: `user`\|`agent`\|`auto` |
| 18 | `skill` | `(company_id, id)` | — | `space`: `personal:<uid>`\|`team:<path>`\|`company`; `List` returns all including soft-deleted (`ORDER BY name ASC`) |
| 19 | `skill_binding` | `(company_id, owner_type, owner_id)` | — | `owner_type`: `agent`\|`task`; `skill_ids` comma-separated ordered UUIDs; distinguishes absent row from `""` |
| 20 | `skill_deletion` | `(company_id, id)` | `idx_skill_deletion_agent (company_id, agent_id, created_at DESC)` | `status`: `PENDING`\|`CONFIRMED`\|`CANCELLED` |

## 2. Cost Routing, Usage & Turn Timing Domain (3 Tables)

| # | Table | Primary Key | Indexes | Key Columns & Semantics |
|---|---|---|---|---|
| 21 | `task_model_choice` | `(company_id, task_id, seq)` | — | Immutable append-only audit rows; duplicate PK maps to `apperror.CodeConflict`; `List` orders `seq ASC` |
| 22 | `token_usage` | `(company_id, id)` | `idx_token_usage_task (WHERE task_id <> '')`, `idx_token_usage_user_at`, `idx_token_usage_at` | `cost_usd` & `cli_cost_usd` nullable `NUMERIC(16,6)` mapped to `*decimal.Decimal`; `Between` uses `[from, to)` |
| 23 | `turn_timing` | `(company_id, message_id)` | `idx_turn_timing_session (company_id, session_id, started_at)` | 7 stage durations (`prep_ms`..`save_ms`) + `tools JSONB NOT NULL DEFAULT '[]'::jsonb` |
