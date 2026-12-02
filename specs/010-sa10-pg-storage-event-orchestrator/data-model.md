# Data Model: SA-10 PG17 Storage (Part 4) & Complete 47-Table Ledger

## 1. `00006_event_orchestrator.sql` (7 Final Tenant Tables)

| # | Table | Primary Key | Unique / Indexes | V1 Notes |
|---|---|---|---|---|
| 41 | `superagent_state` | `(company_id, owner)` | — | Removed `tracked_json`; `plan_json JSONB` (nullable) |
| 42 | `superagent_work` | `(company_id, task_id)` | `idx_superagent_work_owner (company_id, owner, assigned_at DESC)` | Includes `message_id` in upsert |
| 43 | `superagent_work_event` | `(company_id, id)` | `idx_superagent_work_event_task (company_id, task_id, at_time)` | Append-only timeline |
| 44 | `inbox_event` | `(company_id, id)` | `idx_inbox_event_pending`, `idx_inbox_event_received` | `ON CONFLICT DO NOTHING` atomic dedupe |
| 45 | `inbox_todo` | `(company_id, id)` | `idx_inbox_todo_owner (company_id, owner, created_at DESC)` | Upsert by `(company_id, id)` |
| 46 | `event_source` | `(company_id, owner, type)` | — | Removed 5 empty cols + `secretary_agent_id`; native nullable `last_hourly_at` |
| 47 | `notice` | `(company_id, id)` | `uq_notice_owner_key (company_id, owner, notice_key)`, `idx_notice_owner` | Upsert on `(company_id, owner, notice_key)`; `List` filters `kind <> 'TRACK'` |

## 2. Full L1 PG17 Conservation Summary (`SA-07`–`SA-10`)

- **Migrations**: 6 files (`00001_platform_core.sql` through `00006_event_orchestrator.sql`)
- **Tables**: **47 exact** (`2` global: `company`, `user_session` + `45` tenant-scoped)
- **Stores**: **38 exact** (`2` global + `36` tenant-scoped), all wired in `postgres.Stores` via `postgres.NewStores(pool, tx)`
