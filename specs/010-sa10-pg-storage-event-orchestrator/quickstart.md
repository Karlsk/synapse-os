# Quickstart Validation Guide: SA-10 PG17 Storage Closure (47 Tables / 38 Stores)

## 1. Fast Offline Verification (Zero External DB Required)

```bash
cd synapse-server
gofmt -l .
go vet ./...
go build ./...
go test -race -count=1 ./...
go test -race -v ./internal/storage/postgres -run 'Test.*Guard'
```

**Expected outcome**:
- `internal/arch_test.go` passes all 6 L0–L6 architecture & zero-Redis rules
- `TestMigrationTenantScopeGuard` verifies exact **47 tables** (`2` global + `45` tenant), zero `DROP TABLE` in Up, zero physical FKs
- `TestStoreMethodTenantGuard` verifies exact **38 stores** (`2` global + `36` tenant) and 100% `s.company(ctx)` + `company_id` SQL coverage
- `TestStoresStructReflectionGuard` verifies `Stores` exposes all 39 fields (`Tx` + 38 stores)

## 2. Live PostgreSQL 17 Full E2E & Coverage Verification

```bash
POSTGRES_PORT=15432 docker compose -f docker-compose.dev.yml up -d --wait
(
  cd synapse-server && \
  TEST_POSTGRES_DSN="postgres://synapse:synapse@127.0.0.1:15432/synapse?sslmode=disable&TimeZone=UTC" \
  go test -race -count=1 -cover ./internal/infra/db/... ./internal/storage/postgres/... ./internal
)
docker compose -f docker-compose.dev.yml down -v
```

**Expected outcome**:
- `e2e_migration_test.go` proves full `00001`–`00006` `Up -> idempotent Up -> 48 tables (47 + goose_db_version) -> Down x 6 (0 residual) -> Up -> NewStores 38-store non-nil wiring + dual-tenant Tx commit/rollback`
- `internal/storage/postgres` coverage `>= 80%`
