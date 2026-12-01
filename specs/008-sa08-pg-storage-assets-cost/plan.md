# Implementation Plan: SA-08 L1 PG17 Storage (Part 2) — Assets & Cost/Usage/Timing

**Branch**: `008-sa08-pg-storage-assets-cost` | **Date**: 2026-12-02 | **Spec**: [spec.md](./spec.md)

**Input**: Feature specification from `/specs/008-sa08-pg-storage-assets-cost/spec.md` and canonical PR Spec `docs/SuperAgent-Go/DDD/L1/spec_08_pg_storage_assets_cost.md` (with approved Option A Java parity erratum).

## Summary

Implement Part 2 of the L1 PostgreSQL 17 storage layer (`internal/storage/postgres`) covering 13 tenant-isolated tables in `migrations/00003_assets_cost.sql` and 9 PG17 Store implementations (`store_assets.go` + `store_cost_analytics.go`) for enterprise knowledge assets (projects, project items, work files & provenance links, virtual folders/placements, skills & bindings, skill deletion cards) and cost/usage/timing analytics (task model routing choices, 6-decimal fixed-point token usage, and JSONB turn timings). All stores reuse L0 `internal/infra/db` (`db.QuerierFromCtx`, `db.MapError`, `db.NewTestSchemaDB`) via `SA-07` `baseStore` and pass full static AST/SQL tenant guards and live PG17 integration tests.

## Technical Context

**Language/Version**: Go 1.26.1 (`synapse-server/`, `module github.com/Karlsk/synapse-os`, Go Modules, `CGO_ENABLED=0` single static binary)

**Primary Dependencies**: `github.com/jackc/pgx/v5` (`pgxpool`), `github.com/pressly/goose/v3` (`//go:embed`), `github.com/shopspring/decimal` (already in `go.mod`); zero new third-party dependencies

**Storage**: PostgreSQL 17 single database (zero Redis, zero ClickHouse, zero GORM/ORM; hand-written parameterized SQL in `internal/storage/postgres`)

**Testing**: Colocated Go `*_test.go` with table-driven tests + `t.Parallel()`; static SQL/AST guards in `guard_test.go`; L0–L6 AST rules in `internal/arch_test.go`; live PG17 integration tests isolated via `db.NewTestSchemaDB(t, MigrationsFS, "migrations")` (auto-skips when `TEST_POSTGRES_DSN` unset)

**Target Platform**: Linux/macOS server (single static Go binary + PostgreSQL 17)

**Project Type**: Backend Go storage layer package (`L1`)

**Performance Goals**: Atomic single-statement `ON CONFLICT` upserts/dedup (eliminating TOCTOU races), tenant-prefixed composite indexes for O(log N) lookups, zero-query short-circuits for empty slice inputs

**Constraints**: Strict L0–L6 unidirectional layering (`L1 storage` imports only L0 `internal/core/*` and `internal/infra/db`, never `L1 runtime` or `L2+`), Fail-Closed `tenant.Require(ctx)` on every exported method, zero physical foreign keys, forward-only migrations (zero `DROP TABLE` in Up), UTC `TIMESTAMPTZ`, `NUMERIC(16,6)` fixed-point currency, `JSONB` tool timings, coverage >= 80%

**Scale/Scope**: 13 new tenant tables (cumulative 23 tables: 2 global + 21 tenant), 9 new Store implementations (cumulative 18 Stores), 5 deliverables per `spec_08 §2`

## Constitution Check

*GATE: Checked before design and re-verified after Phase 1 design against `.specify/memory/constitution.md` (v1.0.1) and `AGENTS.md`.*

- [x] **V1 Scope & Zero Redundant Infra**: Single Go binary + PG17 only; zero ClickHouse DDL for `token_usage`/`turn_timing`; zero Redis; zero GORM/reflection DI; zero new dependencies in `go.mod`.
- [x] **L0–L6 Layering & Explicit Wiring**: `internal/storage/postgres` (`L1`) imports only L0 (`internal/core/model`, `internal/core/store`, `internal/core/tenant`, `internal/infra/db`) and stdlib/`pgx`/`decimal`; zero imports of L1 `runtime` or L2–L6 packages; verified by `internal/arch_test.go`.
- [x] **Multi-Tenant Fail-Closed & Crypto**: All 13 tables are tenant-scoped with `company_id VARCHAR(64) NOT NULL` leading every PK/index; all 9 stores call `s.company(ctx)` (`tenant.Require(ctx)`) on every exported method including empty-slice short-circuits; verified by `guard_test.go`.
- [x] **Infrastructure Isolation**: `pgx` usage strictly confined to `internal/storage/postgres`; zero `os/exec` or `http.Client` usage.
- [x] **PG17 Schema & Migrations**: Forward-only `00003_assets_cost.sql` (zero `DROP TABLE` in `-- +goose Up`), zero physical FKs, UTC `TIMESTAMPTZ`, `NUMERIC(16,6)` fixed-point currency, `JSONB` for `turn_timing.tools`, idempotent `ON CONFLICT` writes.
- [x] **Resilience & Concurrency**: Atomic `ON CONFLICT DO NOTHING` in `WorkFileStore.Link` eliminates Java TOCTOU race under 16-goroutine concurrency; no unmanaged goroutines; no I/O under locks.
- [x] **API, MCP & Go Quality Gates**: No HTTP routes in L1; idiomatic Go naming/error wrapping (`db.MapError` + `%w`); `gofmt`, `go vet ./...`, `go build ./...`, `go test -race ./...` (including `arch_test` + `guard_test`) and live PG17 coverage >= 80%.

## Project Structure

### Documentation (this feature)

```text
specs/008-sa08-pg-storage-assets-cost/
├── spec.md                              # Feature specification (with Option A parity)
├── checklists/
│   └── requirements.md                  # Spec quality checklist
├── plan.md                              # This file
├── research.md                          # Technical decisions & Java parity rationale
├── data-model.md                        # 13-table schema & index design
├── quickstart.md                        # Offline + live PG17 validation guide
├── contracts/
│   └── postgres-assets-cost.md          # Frozen constructors & behavioral contracts
└── tasks.md                             # Dependency-ordered TDD task list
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
            │   └── 00003_assets_cost.sql            # [SA-08 NEW] 13 tenant tables + indexes
            ├── migrations.go                        # [SA-07 existing] //go:embed migrations/*.sql
            ├── helpers.go                           # [SA-07 existing] baseStore, utc, csv/lines helpers
            ├── guard_test.go                        # [SA-07 existing] auto-scans all migrations & store_*.go
            ├── store_assets.go                      # [SA-08 NEW] 6 asset stores
            ├── store_assets_test.go                 # [SA-08 NEW] 6 asset store tests + 00003 Up->Down->Up
            ├── store_cost_analytics.go              # [SA-08 NEW] 3 cost/usage/timing stores
            └── store_cost_analytics_test.go         # [SA-08 NEW] 3 cost/usage/timing store tests
```

**Structure Decision**: Strictly adheres to `spec_08 §2` (5 new files under `synapse-server/internal/storage/postgres/`) with zero modifications to L0 or `SA-07` exported contracts. `migrations.go` (`//go:embed migrations/*.sql`) and `guard_test.go` automatically discover and enforce all guards on the newly added `00003_assets_cost.sql`, `store_assets.go`, and `store_cost_analytics.go`.

## Complexity Tracking

> No Constitution Check violations. Zero exceptions required.
