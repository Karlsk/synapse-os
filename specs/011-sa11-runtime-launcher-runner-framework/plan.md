# Implementation Plan: SA-11 Runtime Launcher & Runner Framework

**Branch**: `011-sa11-runtime-launcher-runner-framework` | **Date**: 2026-12-02 | **Spec**: [spec.md](file:///Users/gaorenjie/Documents/Coding/aiops-workspace/synapse-os/specs/011-sa11-runtime-launcher-runner-framework/spec.md)  
**PR Spec Source**: [spec_11_runtime_launcher_runner_framework.md](file:///Users/gaorenjie/Documents/Coding/aiops-workspace/synapse-os/docs/SuperAgent-Go/DDD/L1/spec_11_runtime_launcher_runner_framework.md)

## Summary

Implement the L1 execution runtime foundation (`SA-11`) across two acyclic packages:
1. `internal/runtime/launcher`: `LocalLauncher` (implementing `spi.ProcessLauncher` with Unix `Setpgid: true` process-group `SIGTERM`/`SIGKILL` teardown, enforced `0600` temporary mount files with `${mount:<Key>}` argument substitution, and `PathResolver` narrow interface) plus `NewLineScanner` (16 MiB max line), `RollingTail` (2048 B thread-safe tail), and `DrainStderr` (redacted `slog` debug logging + noise filtering).
2. `internal/runtime/runner`: `Registry` (thread-safe, registration-ordered `AgentRunner` plugin registry), `JSONLineRunner` + `JSONLineAdapter` + `LoggedTokensHook` (reusable NDJSON CLI template runner with `.superagent/<cli>-session-<sessionId>` `0600` session tracking), `Tokens` utilities (`NewEvent`, `EmitTokens`, `ParseTokens`, `FromTotalInput`, `WithModel`), `CliPaths` (private-Node-first executable discovery and corporate proxy/CA/npm environment builder satisfying `launcher.PathResolver`), and `ImageAttachmentStore` (Fail-Closed tenant-isolated local attachment storage with strict 36-char UUID validation, 4-format magic-byte sniffing, 5-image / 5 MiB caps, atomic temp+rename writes, `DeleteMessage`, and `CleanupTempFiles`).

## Technical Context

**Language/Version**: Go 1.26.1 (`synapse-server/`, `module github.com/Karlsk/synapse-os`, Go Modules, `CGO_ENABLED=0` single static binary)  
**Primary Dependencies**: Go standard library (`os/exec` strictly confined to `internal/runtime/launcher`, `syscall`, `bufio`, `encoding/base64`, `encoding/json`, `log/slog`, `sync`, `sync/atomic`, `regexp`, `path/filepath`, `os`, `io`, `context`, `time`) + internal L0/L1 packages (`internal/core/{model,spi,tenant,apperror}`, `internal/infra/config`, `internal/infra/obs`). Zero new third-party dependencies. Zero Redis, zero ClickHouse, zero GORM, zero reflection DI.  
**Storage**: Local filesystem & in-memory structures only (no PostgreSQL tables or migrations): OS temp files (`0600`) for `LocalLauncher` mounts; `<workspaceDir>/.superagent/<cli>-session-<sessionId>` (`0700`/`0600`) for `JSONLineRunner`; `<attachments.dir>/<companyId>/<ownerId>/<messageId>/<n>.<ext>` (`0750`/`0640`) for `ImageAttachmentStore`; in-memory `sync.RWMutex` map+slice for `Registry`.  
**Testing**: Colocated `*_test.go` table-driven tests with `t.Parallel()`, real Unix subprocess & grandchild process-group tests for `LocalLauncher`, Fake `ProcessLauncher` + `StubAdapter` for `JSONLineRunner`, `t.TempDir()` isolation for `CliPaths` and `ImageAttachmentStore`, race detection (`go test -race ./...`), and AST architectural guard (`internal/arch_test.go`).  
**Target Platform**: Linux & macOS servers (Unix `Setpgid: true` / `-pgid` signals), with Windows fallback (`proc_windows.go`) verified via `GOOS=windows go build`.  
**Project Type**: Backend Go runtime library packages under `synapse-server/internal/runtime/`.  
**Performance Goals**: Single-line NDJSON scan up to 16 MiB (64 KiB initial allocation, zero premature `ErrTooLong` on 4 MiB frames); O(1) bounded memory `RollingTail` (2048 B); lock-free subprocess signaling / I/O; non-leaking `ctxWatcher` goroutines on `Wait()`.  
**Constraints**: `os/exec` strictly inside `internal/runtime/launcher`; `internal/runtime/launcher` MUST NOT import `internal/runtime/runner`; neither package may import `internal/storage`, L2–L5 packages, `pgx`/`goose`, raw `http.Client`, or Redis; both packages ≥ 80% statement coverage under `-race`.  
**Scale/Scope**: 2 packages, 8 deliverables (`spec_11` §2), 9 test groups (`spec_11` §8).

## Constitution Check

*GATE: Verified before research and re-checked against final design.*

Compliance with `.specify/memory/constitution.md` (v1.0.1) and `AGENTS.md`:

- [x] **V1 Scope & Zero Redundant Infra**: Pure Go stdlib + existing L0/L1 contracts; zero Redis, zero ClickHouse, zero ORM/DI; no legacy consumer presets or deprecated fields.
- [x] **L0–L6 Layering & Explicit Wiring**:
  - `internal/runtime/launcher` (L1) imports ONLY `internal/core/spi` (L0) and Go stdlib (note: `DrainOptions.Logger` accepts `*slog.Logger` supplied by callers wrapping L0 `internal/infra/obs`). **Zero** imports of `internal/runtime/runner` (acyclic via `PathResolver` narrow interface).
  - `internal/runtime/runner` (L1) imports ONLY `internal/core/{model,spi,tenant,apperror}` (L0), `internal/infra/config` (L0, for `NewCliPathsFromRuntime`), `internal/runtime/launcher` (L1 internal subpackage), and Go stdlib.
  - Zero imports of sibling L1 `internal/storage/postgres`, zero imports of L2–L5 packages. Mechanically enforced by `internal/arch_test.go`.
- [x] **Multi-Tenant Fail-Closed & Crypto**: `ImageAttachmentStore` invokes `tenant.Path(ctx, s.root)` (which calls `tenant.Require(ctx)` + `tenant.SafeJoin`) on every operation (`Save`, `List`, `Read`, `URLs`, `DeleteMessage`, `CleanupTempFiles`), failing closed when tenant context is missing. Mounted temp files enforce `0600` permissions; `JSONLineRunner` enforces missing-credential rejection and never logs secrets or env values.
- [x] **Infrastructure Isolation**: Zero `pgx`/`goose` imports; `os/exec` confined exclusively to `internal/runtime/launcher` (verified by `internal/arch_test.go` Rule 5); `JSONLineRunner` spawns processes strictly via `spi.ProcessLauncher`; zero outbound HTTP / `http.Client`.
- [x] **PG17 Schema & Migrations**: N/A for SA-11 (zero DB tables/migrations).
- [x] **Resilience & Concurrency**: Context-driven timeout and process-group teardown (`SIGTERM` → grace → `SIGKILL` `-pgid`); `RollingTail` capped at 2048 B; `LineScanner` capped at 16 MiB; `ImageAttachmentStore` capped at 5 images / 5 MiB; `sync.Once` idempotent `Wait()`/`Close()`/`stdin.Close()`; zero I/O or process teardown while holding `sync.Mutex`.
- [x] **API, MCP & Go Quality Gates**: No HTTP routes registered in SA-11; `ImageAttachmentStore` preserves exact L5 response contract & Java error messages; `gofmt`, `go vet ./...`, `go build ./...`, `go test -race ./...` (`arch_test` + `guard_test`), and ≥ 80% coverage verified.

## Project Structure

### Documentation (this feature)

```text
specs/011-sa11-runtime-launcher-runner-framework/
├── spec.md                       # Feature specification (WHAT/WHY)
├── plan.md                       # This file (architecture & design plan)
├── research.md                   # Java parity audit & Go concurrency/OS decisions
├── data-model.md                 # Local disk & in-memory runtime structures
├── quickstart.md                 # Local verification & cross-compile commands
├── checklists/
│   └── requirements.md           # Spec quality checklist
├── contracts/
│   └── runtime-contracts.md      # Frozen Go exported symbols & error contracts (aligned with spec_11 §4)
└── tasks.md                      # Actionable TDD task breakdown (/speckit-tasks)
```

### Source Code (repository root)

```text
synapse-server/internal/runtime/
├── launcher/
│   ├── local.go                  # ModeLocal, PathResolver, LocalLauncher, localHandle, mergeEnv
│   ├── proc_unix.go              # //go:build !windows — Setpgid, signalProcGroup(-pgid), killProcGroup
│   ├── proc_windows.go           # //go:build windows — fallback process kill
│   ├── stream.go                 # NewLineScanner (16 MiB), RollingTail (2 KiB), DrainOptions, DrainStderr
│   ├── local_test.go             # Process-group grandchild kill, Terminate grace/SIGKILL, 0600 mounts, stderr modes
│   └── stream_test.go            # 4 MiB line scan, 2048B RollingTail concurrency, DrainStderr noise filter & redaction
└── runner/
    ├── registry.go               # Registry (Register/Get/Capabilities)
    ├── registry_test.go          # Conflict/InvalidArg, concurrent Get/Capabilities, deterministic order
    ├── tokens.go                 # NewEvent, EmitTokens, ParseTokens, FromTotalInput, WithModel
    ├── tokens_test.go            # 5-dim split, negative clamp, zero-usage omission, WithModel default
    ├── clipaths.go               # NetworkOptions, CliPaths (NodeRoot/PrivateNodeBin/SearchPath/Find/BuildEnv)
    ├── clipaths_test.go          # Private Node priority, proxy/CA/npm/NetworkRuntime injection, extra/strip precedence
    ├── jsonline.go               # JSONLineAdapter, LoggedTokensHook, JSONLineRunner, CanWrite, BuildPromptWithMemory, ModelOrDefault
    ├── jsonline_test.go          # Precondition, first/resume session file, stderr filter, >16MiB error, timeout, non-zero exit, LoggedTokensHook
    ├── image_store.go            # ImageAttachmentStore, StoredImage, SniffImage, ImageExtension, DeleteMessage, CleanupTempFiles
    └── image_store_test.go       # 4-format magic sniff, spoofed mediaType, rejects SVG/HTML/>5/>5MiB/traversal, tenant isolation, delete & tmp cleanup
```

**Structure Decision**: Direct 1:1 match with `spec_11` §2 Deliverables Table (8 deliverables across `internal/runtime/launcher` and `internal/runtime/runner`), preserving strict acyclicity (`runner -> launcher`, never `launcher -> runner`) via `launcher.PathResolver`.

## Complexity Tracking

No constitution violations; table intentionally empty.
