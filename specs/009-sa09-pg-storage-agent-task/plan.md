# Implementation Plan: SA-09 L1 PG17 Storage (Part 3) — Agent, Chat/Events, Memory & Task/Automation

**Branch**: `009-sa09-pg-storage-agent-task` | **Date**: 2026-12-02 | **Spec**: [spec.md](./spec.md)

**Input**: Feature specification from `/specs/009-sa09-pg-storage-agent-task/spec.md` and canonical PR Spec `docs/SuperAgent-Go/DDD/L1/spec_09_pg_storage_agent_task.md` (with approved Options 1A + 2A Java parity errata).

## Summary

Implement Part 3 of the L1 PostgreSQL 17 storage layer (`internal/storage/postgres`) covering 2 forward-only migrations (`00004_agent_chat_memory.sql` with 9 tables and `00005_task_automation.sql` with 8 tables; total 17 tenant tables, cumulative 40 tables) and 14 tenant-scoped PG17 Store implementations (`store_agent_chat.go` + `store_task_automation.go`). Removes legacy `character_key` / `*.tier` columns, adds `agent_event.id BIGSERIAL` for cursor-based replay, upgrades `agent_log.Prune` to a single PG17 `ROW_NUMBER()` window function, stores `task.spend` as `NUMERIC(16,6)` and `task_phase.phases_json` as `JSONB`, and preserves `automation_run` history on automation deletion.

## Technical Context

**Language/Version**: Go 1.26.1 (`synapse-server/`, `module github.com/Karlsk/synapse-os`, Go Modules, `CGO_ENABLED=0` single static binary)

**Primary Dependencies**: `github.com/jackc/pgx/v5` (`pgxpool`), `github.com/pressly/goose/v3` (`//go:embed`), `github.com/shopspring/decimal` (all already in `go.mod`); zero new third-party dependencies

**Storage**: PostgreSQL 17 single database (zero Redis, zero ClickHouse, zero GORM/ORM; hand-written parameterized SQL in `internal/storage/postgres`)

**Testing**: Colocated Go `*_test.go` with table-driven tests + `t.Parallel()`; static SQL/AST guards in `guard_test.go`; L0–L6 AST rules in `internal/arch_test.go`; live PG17 integration tests isolated via `db.NewTestSchemaDB(t, MigrationsFS, "migrations")`

**Target Platform**: Linux/macOS server (single static Go binary + PostgreSQL 17)

**Project Type**: Backend Go storage layer package (`L1`)

**Performance Goals**: Single-SQL windowed `AgentLogStore.Prune` (zero N+1), `BIGSERIAL` index scan for `ListEventsAfter`, partial indexes for sparse columns (`agent_id`, `parent_id`, `continues_from`, `task_id`, `next_run_at`)

**Constraints**: Strict L0–L6 unidirectional layering (`L1 storage` imports only L0 `internal/core/*` and `internal/infra/db`, never `L1 runtime` or `L2+`), Fail-Closed `tenant.Require(ctx)` on every exported method, zero physical foreign keys, forward-only migrations (zero `DROP TABLE` in Up), UTC `TIMESTAMPTZ`, `NUMERIC(16,6)` fixed-point spend, `JSONB` task phases, coverage >= 80%

**Scale/Scope**: 17 new tenant tables (cumulative 40 tables: 2 global + 38 tenant), 14 new Store implementations (cumulative 32 Stores), 6 deliverables per `spec_09 §2`

## Constitution Check

*GATE: Checked before design and re-verified after Phase 1 design against `.specify/memory/constitution.md` (v1.0.1) and `AGENTS.md`.*

- [x] **V1 Scope & Zero Redundant Infra**: Single Go binary + PG17 only; `agent_log` unified in PG17 (zero ClickHouse); zero Redis; zero GORM/reflection DI; zero new deps; `character_key` and `*.tier` removed.
- [x] **L0–L6 Layering & Explicit Wiring**: `internal/storage/postgres` (`L1`) imports only L0 (`internal/core/model`, `internal/core/store`, `internal/core/tenant`, `internal/infra/db`) and stdlib/`pgx`/`decimal`; verified by `internal/arch_test.go`.
- [x] **Multi-Tenant Fail-Closed & Crypto**: All 17 tables declare `company_id VARCHAR(64) NOT NULL` leading every PK/index; all 14 stores call `s.company(ctx)` first on every exported method including short-circuits; verified by `guard_test.go`.
- [x] **Infrastructure Isolation**: `pgx` confined to `internal/storage/postgres`; zero `os/exec` or `http.Client`.
- [x] **PG17 Schema & Migrations**: Forward-only `00004`–`00005` (zero `DROP TABLE` in Up), zero physical FKs, UTC `TIMESTAMPTZ`, `NUMERIC(16,6)` spend, `JSONB` task phases, `BIGSERIAL` `agent_event.id`, idempotent `ON CONFLICT`.
- [x] **Resilience & Concurrency**: Concurrent 16-goroutine `AppendEvent` yields strictly monotonic unique `BIGSERIAL` IDs; atomic windowed `Prune`; no unmanaged goroutines or lock-held I/O.
- [x] **API, MCP & Go Quality Gates**: No HTTP routes in L1; idiomatic Go + `db.MapError`; `gofmt`, `go vet ./...`, `go build ./...`, `go test -race ./...`, and live PG17 coverage >= 80%.

## Project Structure

### Documentation (this feature)

```text
specs/009-sa09-pg-storage-agent-task/
├── spec.md
├── checklists/
│   └── requirements.md
├── plan.md
├── research.md
├── data-model.md
├── quickstart.md
├── contracts/
│   └── postgres-agent-task.md
└── tasks.md
```

### Source Code (repository root)

```text
synapse-server/
└── internal/
    └── storage/
        └── postgres/
            ├── migrations/
            │   ├── 00001_platform_core.sql          # [SA-07 existing]
            │   ├── 00002_providers_connectors.sql   # [SA-07 existing]
            │   ├── 00003_assets_cost.sql            # [SA-08 existing]
            │   ├── 00004_agent_chat_memory.sql      # [SA-09 NEW] 9 tenant tables + indexes
            │   └── 00005_task_automation.sql        # [SA-09 NEW] 8 tenant tables + indexes
            ├── store_agent_chat.go                  # [SA-09 NEW] 7 agent/chat stores
            ├── store_agent_chat_test.go             # [SA-09 NEW] 7 agent/chat store tests + 00004-00005 Up->Down->Up
            ├── store_task_automation.go             # [SA-09 NEW] 7 task/automation stores
            └── store_task_automation_test.go        # [SA-09 NEW] 7 task/automation store tests
```

**Structure Decision**: Strictly adheres to `spec_09 §2` (6 new files under `synapse-server/internal/storage/postgres/`) with zero modifications to L0 or `SA-07`/`SA-08` code.

## Complexity Tracking

> No Constitution Check violations. Zero exceptions required.
