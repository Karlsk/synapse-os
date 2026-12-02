# Quickstart Validation Guide: SA-09 PG17 Storage (Agent & Task/Automation)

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
- Zero `gofmt` diffs, zero `go vet` warnings, clean `go build ./...`
- `internal/arch_test.go` passes all 6 L0–L6 architecture & zero-Redis rules
- `internal/storage/postgres/guard_test.go` passes across all 40 cumulative tables (2 global + 38 tenant) and all 30 tenant stores' exported methods

## 2. Live PostgreSQL 17 Integration & Coverage Verification

```bash
POSTGRES_PORT=15432 docker compose -f docker-compose.dev.yml up -d --wait
(
  cd synapse-server && \
  TEST_POSTGRES_DSN="postgres://synapse:synapse@127.0.0.1:15432/synapse?sslmode=disable&TimeZone=UTC" \
  go test -race -count=1 -cover ./internal/infra/db/... ./internal/storage/postgres/...
)
docker compose -f docker-compose.dev.yml down -v
```

**Expected outcome**:
- All tests in `store_agent_chat_test.go`, `store_task_automation_test.go`, `store_assets_test.go`, `store_cost_analytics_test.go`, `store_tenant_auth_test.go`, `store_platform_test.go`, and `guard_test.go` pass under `-race`
- `00004`–`00005` complete clean `Up -> Down -> Up` round-trip in isolated test schema
- `internal/storage/postgres` coverage `>= 80%`
