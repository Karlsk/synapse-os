# Quickstart Verification: SA-05

Run all verification gates from `synapse-server/`:

```bash
cd synapse-server
gofmt -l .
go vet ./...
go build ./...
go test -race -count=1 -cover ./internal/core/model/... ./internal/core/spi/... ./internal/core/store/... ./internal/core/eventbus/...
go test -race -v -count=1 ./internal
go test -race -count=1 ./...
```

Expected results:
- `gofmt -l .`: empty output
- `go vet ./...` & `go build ./...`: exit 0
- `internal/core/model` & `internal/core/spi` coverage: ≥ 85%
- `internal/arch_test.go`: PASS (zero DB/gin/exec/Redis imports across `internal/core/{model,store,spi,eventbus}`)
- Full regression `go test -race ./...`: 100% PASS
