# Tasks: SA-11 Runtime Launcher & Runner Framework

**Input**: Design documents from `/specs/011-sa11-runtime-launcher-runner-framework/`  
**Prerequisites**: `plan.md`, `spec.md`, `research.md`, `data-model.md`, `contracts/runtime-contracts.md`  
**PR Spec**: `docs/SuperAgent-Go/DDD/L1/spec_11_runtime_launcher_runner_framework.md`

**Organization**: Tasks follow strict TDD (`RED -> GREEN -> REFACTOR`) grouped by User Story and mapped 1:1 to `spec_11` §2 Deliverables, §6 TDD Checklist, and §8 Test Checklist.

## Phase 1: Setup & Directory Readiness

**Purpose**: Prepare target L1 runtime package directories (`internal/runtime/launcher`, `internal/runtime/runner`) without altering any prior SA-01–SA-10 contracts.

- [x] T001 Verify prerequisite directories and create `synapse-server/internal/runtime/launcher/` and `synapse-server/internal/runtime/runner/`

---

## Phase 2: User Story 1 - Isolated Subprocess Launching & Process-Group Teardown (Priority: P1) 🎯 MVP

**Goal**: Deliver `LocalLauncher` (Unix `Setpgid: true` process-group management, `0600` temp mount files, `${mount:<Key>}` replacement, Windows fallback) and stream pipeline (`NewLineScanner` 16 MiB, `RollingTail` 2048 B, `DrainStderr`).

**Independent Test**: `cd synapse-server && go test -race -cover -count=1 ./internal/runtime/launcher/...`

### Tests for User Story 1 (TDD RED FIRST) ⚠️

- [x] T002 [P] [US1] Write failing unit tests in `synapse-server/internal/runtime/launcher/local_test.go` covering: pre-canceled context (no files/process), Unix `Setpgid` grandchild `sleep 60` group kill (`kill(pid, 0) == ESRCH`), `Terminate(grace)` graceful `SIGTERM` exit and `SIGKILL` fallback on trapped `SIGTERM`, `${mount:settings}` placeholder substitution with strict `0600` mode enforcement and rollback on start failure / idempotent `Close()`, `MergeStderr`/`DiscardStderr` modes, and idempotent concurrent `Wait()`/`Close()`
- [x] T003 [P] [US1] Write failing unit tests in `synapse-server/internal/runtime/launcher/stream_test.go` covering: `NewLineScanner` reading a 4 MiB single JSON line intact without `ErrTooLong`, `RollingTail` keeping strictly trailing 2048 bytes under concurrent appends, and `DrainStderr` nil-reader safety, `NODE_TLS_REJECT_UNAUTHORIZED`/`--trace-warnings` filtering, and redacted `slog` debug logging via L0 `obs.NewRedactingHandler`

### Implementation for User Story 1 (TDD GREEN + REFACTOR)

- [x] T004 [P] [US1] Implement Unix and Windows process-group helpers in `synapse-server/internal/runtime/launcher/proc_unix.go` (`//go:build !windows`, `Setpgid: true`, `syscall.Kill(-pid, sig)` ignoring `ESRCH`) and `synapse-server/internal/runtime/launcher/proc_windows.go` (`//go:build windows`, `os.FindProcess` + `Kill` fallback)
- [x] T005 [US1] Implement `ModeLocal`, `PathResolver`, `LocalLauncher`, `localHandle` (race-free immutable `pid`, `exited atomic.Bool`, `waitOnce`, `stdinOnce`, `closeOnce`, `ctxWatcher`), `${mount:<Key>}` substitution, enforced `0600` mount files, and `mergeEnv` fallback in `synapse-server/internal/runtime/launcher/local.go`
- [x] T006 [US1] Implement `DefaultScannerInitBuf`, `DefaultScannerMaxLine`, `DefaultStderrTailBytes`, `NewLineScanner`, `RollingTail`, `DrainOptions`, and `DrainStderr` in `synapse-server/internal/runtime/launcher/stream.go`
- [x] T007 [US1] Verify US1 gate: `cd synapse-server && go build ./... && GOOS=windows GOARCH=amd64 go build ./internal/runtime/launcher/... && go test -race -cover -count=1 ./internal/runtime/launcher/...`

**Checkpoint**: `internal/runtime/launcher` builds across Unix/Windows, passes `-race` with ≥ 80% coverage, and has zero imports of `internal/runtime/runner`.

---

## Phase 3: User Story 2 - Pluggable Runner Registry, NDJSON Runner Framework, Tokens & CliPaths (Priority: P1)

**Goal**: Deliver `Registry`, `Tokens`, `CliPaths` (satisfying `launcher.PathResolver`), and `JSONLineRunner` / `JSONLineAdapter` / `LoggedTokensHook` with strict TDD.

**Independent Test**: `cd synapse-server && go test -race -cover -count=1 -run 'Test(Registry|Tokens|CliPaths|JSONLine)' ./internal/runtime/runner/...`

### Tests & Implementation: Registry, Tokens, CliPaths (Spec §6 T3)

- [x] T008 [P] [US2] Write failing unit tests in `synapse-server/internal/runtime/runner/registry_test.go` covering: `Register` nil/empty type (`InvalidArg`), duplicate `AgentType` (`Conflict`), deterministic `Capabilities()` order, and concurrent `Get`/`Capabilities` under `-race`
- [x] T009 [P] [US2] Write failing unit tests in `synapse-server/internal/runtime/runner/tokens_test.go` covering: `NewEvent`, `FromTotalInput` (uncached split & clamp at 0 when `cacheRead+cacheWrite > totalInput`), `WithModel` (blank model filled with fallback or `"default"`), `EmitTokens` (filters zero-usage models, omits event when all zero, nil sink safety), and `ParseTokens` round-trip & invalid JSON error
- [x] T010 [P] [US2] Write failing unit tests in `synapse-server/internal/runtime/runner/clipaths_test.go` covering: `NodeRoot`/`PrivateNodeBin`/`SearchPath` ordering & deduplication, `<nodeRoot>/current/bin` precedence over host `PATH`, `Find` with bare name & path containing `/`, `NewCliPathsFromRuntime` with `config.NetworkRuntime`, and `BuildEnv` (`strip` removal, merged `PATH`, `HTTP_PROXY`/`HTTPS_PROXY`/`NO_PROXY`/`NODE_EXTRA_CA_CERTS`/`NPM_CONFIG_REGISTRY`, highest-priority `extra` overrides)
- [x] T011 [P] [US2] Implement `Registry` in `synapse-server/internal/runtime/runner/registry.go`
- [x] T012 [P] [US2] Implement `NewEvent`, `EmitTokens`, `ParseTokens`, `FromTotalInput`, and `WithModel` in `synapse-server/internal/runtime/runner/tokens.go`
- [x] T013 [P] [US2] Implement `NetworkOptions`, `CliPaths`, `NewCliPaths`, `NewCliPathsFromRuntime`, `NodeRoot`, `PrivateNodeBin`, `SearchPath`, `Find`, and `BuildEnv` (plus compile-time check `var _ launcher.PathResolver = (*CliPaths)(nil)`) in `synapse-server/internal/runtime/runner/clipaths.go`

### Tests & Implementation: JSONLineRunner (Spec §6 T4)

- [x] T014 [US2] Write failing unit tests in `synapse-server/internal/runtime/runner/jsonline_test.go` using a Fake `spi.ProcessLauncher` and `StubAdapter` covering: missing-credential localized Chinese `EventError`, custom `Precondition` error, first-turn `EventSystem` persisting `.superagent/<cli>-session-<sessionId>` (`0600`) & follow-up turn passing `resumeID`, `CanWrite` / `BuildPromptWithMemory` / `ModelOrDefault`, stderr Node-warning filtering & non-zero exit error with tail, line > 16 MiB buffer-limit error + kill, `adapter.Timeout()` timeout error + kill, caller `ctx` cancellation suppressing bogus `EventResult`/`EventError`, monotonic `Seq`, `RunChat` delegation, and `LoggedTokensHook` combined deferred `EventTokens`
- [x] T015 [US2] Implement `JSONLineAdapter`, `LoggedTokensHook`, `JSONLineRunner`, `NewJSONLineRunner`, `CanWrite`, `BuildPromptWithMemory`, and `ModelOrDefault` in `synapse-server/internal/runtime/runner/jsonline.go`
- [x] T016 [US2] Verify US2 gate: `cd synapse-server && go build ./... && go test -race -cover -count=1 ./internal/runtime/runner/...`

**Checkpoint**: Registry, Tokens, CliPaths, and JSONLineRunner pass all unit and concurrency tests cleanly.

---

## Phase 4: User Story 3 - Tenant-Isolated Multimodal Image Attachment Storage (Priority: P2)

**Goal**: Deliver `ImageAttachmentStore` with Fail-Closed tenant isolation, strict UUID validation, 4-format magic-byte sniffing, atomic writes, deletion, and temporary file cleanup.

**Independent Test**: `cd synapse-server && go test -race -cover -count=1 -run 'TestImage' ./internal/runtime/runner/...`

### Tests for User Story 3 (TDD RED FIRST) ⚠️

- [x] T017 [US3] Write failing unit tests in `synapse-server/internal/runtime/runner/image_store_test.go` covering: `SniffImage` & `ImageExtension` for PNG/JPEG/GIF/WebP, ignoring spoofed client `MediaType`, rejecting SVG/HTML/truncated payloads, rejecting >5 images (`"At most 5 images per message"`), invalid Base64 (`"Image is not valid base64"`), >5 MiB (`"Image exceeds 5 MB"`), atomic all-or-nothing rollback on mixed valid+invalid batch, path-traversal / non-UUID IDs (`"Invalid id"` on Save/DeleteMessage, empty on List, `"No image <idx> on message <id>"` NotFound on Read), Fail-Closed missing tenant context, cross-tenant read isolation (`NotFound`), `URLs` formatting, `DeleteMessage`, and `CleanupTempFiles(ctx, maxAge)`

### Implementation for User Story 3 (TDD GREEN + REFACTOR)

- [x] T018 [US3] Implement `MaxImages`, `MaxImageBytes`, `ImageOnlyPrompt`, `StoredImage`, `ImageAttachmentStore`, `NewImageAttachmentStore`, `Save`, `List`, `Read`, `URLs`, `DeleteMessage`, `CleanupTempFiles`, `SniffImage`, and `ImageExtension` in `synapse-server/internal/runtime/runner/image_store.go`
- [x] T019 [US3] Verify US3 gate: `cd synapse-server && go test -race -cover -count=1 ./internal/runtime/runner/...`

**Checkpoint**: All 3 user stories are independently implemented and passing under `-race`.

---

## Phase 5: Polish, Full Verification Gates & Doc Sync

**Purpose**: Run all Synapse-OS mandatory constitution/quality gates (`spec_11` §7, §9) and verify zero regressions across L0–L1.

- [x] T020 Run full hard gates in `synapse-server/`: `gofmt -l .`, `go vet ./...`, `go build ./...`, `GOOS=windows GOARCH=amd64 go build ./internal/runtime/launcher/... ./internal/runtime/runner/...`, `go test -race -count=1 ./...` (including `internal/arch_test.go` and `internal/storage/postgres/guard_test.go`), and `go test -race -cover -count=1 ./internal/runtime/launcher/... ./internal/runtime/runner/...` (both packages ≥ 80% coverage)
- [x] T021 Audit security & contract invariants: verify `0600` temp files, zero `sh -c`/`cmd /c` in `launcher`, `os/exec` strictly confined to `internal/runtime/launcher`, `DrainStderr` redacted logging compatibility, and exact error strings from `spec_11` §4.3
- [x] T022 Sync documentation per `spec_11` §7: verify `synapse-server/configs/config.example.yaml` keys (`runtime.node_dir`, `paths.attachments`, `network.{http_proxy,https_proxy,no_proxy,ca_bundle_file}`, `runtime.npm_registry`) and update `docs/SuperAgent-Go/DDD/README.md` (`SA-11` → `已实施（待提交）`)

---

## Dependencies & Execution Order

- **Phase 1 (T001)** → unlocks Phase 2 (US1).
- **Phase 2 (US1: T002–T007)** → implements `internal/runtime/launcher`; unlocks `CliPaths` `PathResolver` compile-time binding and `JSONLineRunner` stream/stderr usage in Phase 3 (US2).
- **Phase 3 (US2: T008–T016)** → `Registry` (T008/T011), `Tokens` (T009/T012), and `CliPaths` (T010/T013) are independent and parallelizable; `JSONLineRunner` (T014–T015) uses `Tokens` + `launcher`.
- **Phase 4 (US3: T017–T019)** → `ImageAttachmentStore` is independent of Phase 2/3 and can run sequentially right after US2.
- **Phase 5 (T020–T022)** → final verification gates and doc sync.
