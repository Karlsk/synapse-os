# Implementation Plan: SA-10 L1 PG17 Storage (Part 4) — Event, Inbox, SuperAgent & 47-Table / 38-Store Closure

**Branch**: `010-sa10-pg-storage-event-orchestrator` | **Date**: 2026-12-02 | **Spec**: [spec.md](./spec.md)

**Input**: Feature specification from `/specs/010-sa10-pg-storage-event-orchestrator/spec.md` and canonical PR Spec `docs/SuperAgent-Go/DDD/L1/spec_10_pg_storage_event_orchestrator.md`.

## Summary

Complete the L1 PostgreSQL 17 storage layer (`internal/storage/postgres`) by delivering the final 7-table migration (`00006_event_orchestrator.sql`), final 6 tenant-scoped Store implementations (`store_event_orchestrator.go`), unified 38-Store aggregate wiring (`stores.go`), terminal 47-table / 38-store conservation locks in `guard_test.go`, and full 6-migration E2E `Up -> Down -> Up` + multi-tenant `NewStores` smoke tests (`e2e_migration_test.go`).

## Technical Context

**Language/Version**: Go 1.26.1 (`synapse-server/`, `module github.com/Karlsk/synapse-os`, Go Modules, `CGO_ENABLED=0`)

**Primary Dependencies**: `github.com/jackc/pgx/v5` (`pgxpool`), `github.com/pressly/goose/v3` (`//go:embed`), stdlib; zero new dependencies

**Storage**: PostgreSQL 17 single database (exact 47 tables across 6 migrations, 38 stores, zero Redis, zero ClickHouse, zero GORM)

**Testing**: Colocated Go `*_test.go` with table-driven tests + `t.Parallel()`; terminal static SQL/AST guards in `guard_test.go`; L0–L6 AST rules in `internal/arch_test.go`; live PG17 E2E + store integration tests via `db.NewTestSchemaDB(t, MigrationsFS, "migrations")`

**Target Platform**: Linux/macOS server (single static Go binary + PostgreSQL 17)

**Project Type**: Backend Go storage layer package (`L1` closure)

**Performance Goals**: Atomic `ON CONFLICT DO NOTHING` inbox dedupe, `ON CONFLICT (company_id, owner, notice_key)` notice upsert, zero-reflection explicit 38-store assembly

**Constraints**: Strict L0–L6 unidirectional layering, Fail-Closed `tenant.Require(ctx)` on every exported tenant store method, exact 47 tables (2 global + 45 tenant) and exact 38 stores (2 global + 36 tenant), zero physical FKs, forward-only migrations (zero `DROP TABLE` in Up), coverage >= 80%

**Scale/Scope**: 7 final tenant tables (cumulative 47 exact), 6 final stores (cumulative 38 exact), 6 deliverables per `spec_10 §2`

## Constitution Check

*GATE: Checked before design and re-verified after Phase 1 design against `.specify/memory/constitution.md` (v1.0.1) and `AGENTS.md`.*

- [x] **V1 Scope & Zero Redundant Infra**: Single Go binary + PG17 only; zero Redis/ClickHouse/GORM; purged `tracked_json`, 5 unused `event_source` cols, and `secretary_agent_id`.
- [x] **L0–L6 Layering & Explicit Wiring**: `internal/storage/postgres` (`L1`) imports only L0 (`internal/core/*`, `internal/infra/db`), stdlib, `pgx/v5`, `shopspring/decimal`; `NewStores` performs explicit zero-reflection wiring.
- [x] **Multi-Tenant Fail-Closed & Crypto**: All 7 new tables lead PK/unique/index with `company_id VARCHAR(64) NOT NULL`; all 36 tenant stores verified by AST guard in `guard_test.go`.
- [x] **Infrastructure Isolation**: `pgx`/`goose` strictly confined to `internal/storage/postgres` + L0 `internal/infra/db`.
- [x] **PG17 Schema & Migrations**: Forward-only `00006_event_orchestrator.sql`, zero physical FKs, UTC `TIMESTAMPTZ`, `JSONB`, idempotent `ON CONFLICT`, full 6-migration `Up -> Down -> Up` E2E verified.
- [x] **Resilience & Concurrency**: 16-goroutine concurrent `InboxEventStore.InsertIfAbsent` race-free deduplication; `utcExact` prevents zero-cutoff bugs.
- [x] **API, MCP & Go Quality Gates**: No HTTP routes in L1; `gofmt`, `go vet ./...`, `go build ./...`, `go test -race ./...`, and live PG17 coverage >= 80%.

## Project Structure

### Documentation (this feature)

```text
specs/010-sa10-pg-storage-event-orchestrator/
├── spec.md
├── checklists/
│   └── requirements.md
├── plan.md
├── research.md
├── data-model.md
├── quickstart.md
├── contracts/
│   └── postgres-event-orchestrator.md
└── tasks.md
```

### Source Code (repository root)

```text
synapse-server/
└── internal/
    └── storage/
        └── postgres/
            ├── migrations/
            │   └── 00006_event_orchestrator.sql      # [SA-10 NEW] 7 tenant tables + indexes
            ├── store_event_orchestrator.go           # [SA-10 NEW] 6 stores
            ├── store_event_orchestrator_test.go      # [SA-10 NEW] 6 store integration tests
            ├── stores.go                             # [SA-10 NEW] Stores aggregate + NewStores (38 stores)
            ├── guard_test.go                         # [SA-10 MOD] Lock exact 47 tables & 38 stores + Stores reflection
            └── e2e_migration_test.go                 # [SA-10 NEW] 6-migration Up/Down/Up + 38-store wiring E2E
```

**Structure Decision**: Strictly matches `spec_10 §2` (5 new files + 1 modified `guard_test.go` under `synapse-server/internal/storage/postgres/`).

## Complexity Tracking

> No Constitution Check violations. Zero exceptions required.
