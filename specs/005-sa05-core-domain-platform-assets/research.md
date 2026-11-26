# Research & Cross-Check Notes: SA-05

## 1. Dependency Verification
- Verified `synapse-server/go.mod` already pins `github.com/shopspring/decimal v1.6.0` on Go `1.26.1` with zero Redis, ClickHouse, or GORM dependencies.
- `internal/core/model` only imports stdlib + `github.com/shopspring/decimal` + `internal/core/apperror`.
- `internal/core/store` only imports stdlib + `internal/core/model`.
- `internal/core/spi` only imports stdlib + `github.com/shopspring/decimal` + `internal/core/model`.
- `internal/core/eventbus/events_platform.go` has zero imports (pure structs in `package eventbus`).

## 2. Java Reference Parity Checks
- **`TeamPaths.java:L7-L59`**: `MaxTeamSegmentLen = 64`, `MaxTeamDepth = 8`. Tolerates leading/trailing `/` and empty segments (`a//b`). Rejects empty/blank input, segments starting with `.`, containing `›`, `\`, control chars `< 0x20` or `0x7f`, >64 runes, or >8 segments, returning `apperror.InvalidArg`.
- **`User.java:L19-L52`**: `IsAdmin()` checks whether `Roles` contains `"ADMIN"` (bare role name).
- **`WorkFile.java:L51-L98` & `WorkFileKind.java:L9-L28`**: Go `CleanWorkFileTags` improves on Java `substring(0, 20)` by truncating by `[]rune` length (`MaxWorkFileTagLen = 20`) so CJK tags never split mid-UTF-8 sequence. `WorkFile.With*` and `MarkDeleted` return copied values without mutating the receiver (`WithTags` sanitizes via `CleanWorkFileTags` and sets `TagState`).
- **`RunCredential`**: Implements both `String() string` and `GoString() string` outputting `RunCredential{id=%q, baseURL=%q, bearer=%v, apiKey=<redacted>}` so `%v`, `%+v`, `%#v`, and `slog` never print `APIKey`.

## 3. Downstream Compatibility Verification (`SA-02`, `SA-07`, `SA-08`, `SA-10`)
- Verified `internal/infra/db/tx.go` defines `TxManager` with exact methods `WithinTx(ctx context.Context, fn func(ctx context.Context) error) error` and `WithinReadOnlyTx(ctx context.Context, fn func(ctx context.Context) error) error`, 100% identical to `store.TxManager`.
- Verified all 9 Platform/Provider Store interfaces against `spec_07 §4.1`/`§4.4` and all 9 Asset/Cost Store interfaces against `spec_08 §4.1`/`§4.4`, plus `NoticeStore` for `SA-10`. Zero signature discrepancies.
- Verified `docs/SuperAgent-Go/01_Go工程架构_目录结构与核心底座设计.md` §1 line 22 still lists `domain/` and must be updated to `model/` per `spec_05 §7`.
