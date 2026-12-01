# Quickstart Validation Guide: SA-08 PG17 Storage (Assets & Cost/Usage/Timing)

## Prerequisites

- Go `1.26.1` installed (`synapse-server/` module root)
- Optional (for live PG17 integration tests): Docker running locally to launch `postgres:17-alpine` via `docker-compose.dev.yml`

## 1. Fast Offline Verification (Zero External DB Required)

```bash
cd synapse-server
gofmt -l .
go vet ./...
go build ./...
go test -race ./...
go test -race -v ./internal/storage/postgres -run 'Test.*Guard'
```

**Expected outcome**:
- `gofmt -l .` produces zero output
- `go vet ./...` and `go build ./...` succeed with exit code 0
- `internal/arch_test.go` passes all 6 L0–L6 architecture & zero-Redis rules
- `internal/storage/postgres/guard_test.go` passes `TestMigrationTenantScopeGuard` (all 23 tables: 2 global + 21 tenant) and `TestStoreMethodTenantGuard` (all 16 tenant stores' exported methods)

## 2. Live PostgreSQL 17 Integration & Coverage Verification

```bash
# Start temporary PG17 container
POSTGRES_PORT=15432 docker compose -f docker-compose.dev.yml up -d --wait

# Run full PG17 integration tests with race detector and coverage gate (>= 80%)
(
  cd synapse-server && \
  TEST_POSTGRES_DSN="postgres://synapse:synapse@127.0.0.1:15432/synapse?sslmode=disable&TimeZone=UTC" \
  go test -race -count=1 -cover ./internal/infra/db/... ./internal/storage/postgres/...
)

# Clean up temporary PG17 container and volume
docker compose -f docker-compose.dev.yml down -v
```

**Expected outcome**:
- Every test in `store_assets_test.go`, `store_cost_analytics_test.go`, `store_tenant_auth_test.go`, `store_platform_test.go`, and `guard_test.go` passes with `-race`
- `00003_assets_cost.sql` completes clean `Up -> Down -> Up` in an isolated temporary schema
- `internal/storage/postgres` statement coverage `>= 80%`
