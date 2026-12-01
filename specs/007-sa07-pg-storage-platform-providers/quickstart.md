# Quickstart Verification: SA-07

```bash
# Offline static/AST guards & full unit suite
cd synapse-server
gofmt -l .
go vet ./...
go build ./...
go test -race -v ./internal/storage/postgres -run Test.*Guard
go test -race ./...

# Real PostgreSQL 17 integration suite (from repo root)
POSTGRES_PORT=15432 docker compose -f docker-compose.dev.yml up -d --wait
cd synapse-server
TEST_POSTGRES_DSN="postgres://synapse:synapse@127.0.0.1:15432/synapse?sslmode=disable&TimeZone=UTC" \
  go test -race -count=1 -cover ./internal/storage/postgres/... ./internal/infra/db/...
cd ..
docker compose -f docker-compose.dev.yml down -v
```
