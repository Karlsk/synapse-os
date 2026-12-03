# Quickstart & Verification Guide: SA-14

Run all commands from `synapse-server/`:

```bash
# 1. Formatting & static checks
gofmt -l .
go vet ./...

# 2. Full build
go build ./...

# 3. Full race-checked test suite (includes internal/arch_test.go and config_test.go)
go test -race -count=1 ./...

# 4. Package coverage check (both packages must be >= 80%)
go test -race -cover -count=1 ./internal/runtime/gateway/... ./internal/runtime/mcp/...
```
