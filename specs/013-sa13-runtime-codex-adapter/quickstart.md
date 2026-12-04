# Quickstart Verification: SA-13

Run from `synapse-server/`:

```bash
gofmt -l .
go vet ./...
go build ./...
go test -race -cover -count=1 ./internal/runtime/codex/...
go test -race -count=1 ./...
```

Expected:
- `gofmt -l .` outputs nothing
- `go vet ./...` & `go build ./...` succeed with 0 warnings/errors
- `internal/runtime/codex` passes all 6 test groups (including 8-invariant adapter contract suite) under `-race` with ≥ 80% statement coverage
- `internal/arch_test.go` and all prior PR packages (`SA-01`–`SA-12`, `SA-14`) pass cleanly
