# Quickstart & Verification Guide: SA-11

Run all commands from `synapse-server/`:

```bash
# 1. Formatting & static checks
gofmt -l .
go vet ./...

# 2. Full build & Windows cross-compile check for proc_windows.go
go build ./...
GOOS=windows GOARCH=amd64 go build ./internal/runtime/launcher/... ./internal/runtime/runner/...

# 3. Full race-checked test suite (includes internal/arch_test.go)
go test -race -count=1 ./...

# 4. Package coverage check (both packages must be >= 80%)
go test -race -cover -count=1 ./internal/runtime/launcher/... ./internal/runtime/runner/...
```
