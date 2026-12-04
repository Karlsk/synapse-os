# Tasks: SA-13 Runtime Codex Adapter

**Input**: Design documents from `/specs/013-sa13-runtime-codex-adapter/`  
**Prerequisites**: `plan.md`, `spec.md`, `research.md`, `data-model.md`, `contracts/codex-contracts.md`  
**PR Spec**: `docs/SuperAgent-Go/DDD/L1/spec_13_runtime_codex_adapter.md`

**Organization**: Strict TDD (`RED -> GREEN -> REFACTOR`) grouped by User Story and mapped 1:1 to `spec_13` §2 Deliverables, §6 TDD Checklist, and §8 Test Checklist.

## Phase 1: Setup & Directory Readiness

- [x] T001 Create `synapse-server/internal/runtime/codex/` directory

---

## Phase 2: User Story 1 - Codex JSONL Stream Parsing & Five-Dimensional Token Accounting (Priority: P1) 🎯 MVP

**Goal**: Deliver `StreamParser` implementing `spi.StreamParser` + `ThreadID()` / `Finished()` with 4-tool dedup/truncation, `item.type=error` silence, and 5-dimensional `FromTotalInput` splitting.

**Independent Test**: `cd synapse-server && go test -race -cover -count=1 -run 'TestStreamParser' ./internal/runtime/codex/...`

### Tests for User Story 1 (TDD RED FIRST) ⚠️

- [x] T002 [US1] Write failing unit tests in `synapse-server/internal/runtime/codex/parser_test.go` covering: `thread.started` → `SYSTEM` + `ThreadID()`; `item.started` & `item.completed` deduplication per `item.id` across `command_execution` (`Bash:`), `file_change` (`Edit:`), `mcp_tool_call` (`MCP:`), and `web_search` (`WebSearch:`) with 120-rune truncation (`117 + "..."`) and blank/dot-only bare-name fallback; `agent_message` → `TEXT`; `reasoning` → `THINKING` (skipping blank); `item.type=error` silent debug skip; `turn.completed` → `RESULT(lastMessage)` + `Finished()`; `turn.failed` → `ERROR` (custom & default `"Codex turn failed"`) + usage accumulation; top-level `error` → `ERROR` (custom & default `"Codex error"`); malformed/bookkeeping line skip; and `FromTotalInput` 5D split (`20588` total, `20224` cached → `364` uncached, `20224` cacheRead, nil `cliCostUSD`, zero `USAGE` events)

### Implementation for User Story 1 (TDD GREEN + REFACTOR)

- [x] T003 [US1] Implement `StreamParser` (`NewStreamParser`, `ParseLine`, `Finish`, `Usage`, `ThreadID`, `Finished`, compile-time `var _ spi.StreamParser`) in `synapse-server/internal/runtime/codex/parser.go`
- [x] T004 [US1] Verify US1 gate: `cd synapse-server && go test -race -cover -count=1 ./internal/runtime/codex/...`

**Checkpoint**: `StreamParser` passes all frame parsing, tool dedup/truncation, error suppression, and 5D token split tests cleanly.

---

## Phase 3: User Story 2 - Codex Runner Execution, Sandbox/MCP Translation & Anti-Injection Guards (Priority: P1)

**Goal**: Deliver `Config`, `ReasoningEffort`, `MCPServerSpec`, `ParseHTTPMCPServers`, `BuildPrompt`, and `CodexRunner` implementing `spi.AgentRunner` via `spi.ProcessLauncher` + `gateway.EnvAssembler`.

**Independent Test**: `cd synapse-server && go test -race -cover -count=1 -run 'TestCodexRunner|TestParseHTTPMCPServers|TestBuildPrompt' ./internal/runtime/codex/...`

### Tests for User Story 2 (TDD RED FIRST) ⚠️

- [x] T005 [US2] Write failing unit tests in `synapse-server/internal/runtime/codex/runner_test.go` using a Fake `spi.ProcessLauncher` covering: `Type()`/`Capabilities()` (`SupportImages: true, SupportStdioMCP: false, SupportWarmPool: false, Maturity: "ga"`) & `RunChat` delegation; sandbox mapping (`SkipPermissions` → `--dangerously-bypass-approvals-and-sandbox`, `Edit`/`Write`/`MultiEdit`/`NotebookEdit`/`Bash` → `-s workspace-write`, read-only tools → `-s read-only`); `model_provider="openai"` + `openai_base_url` TOML overrides; `-evil` model injection rejection (`"Invalid model name: -evil"`); `DefaultReasoningEffort` whitelist (`high` → `-c model_reasoning_effort="high"`, invalid → `"Invalid reasoning effort: ..."`); `ParseHTTPMCPServers` + `TokenEnvVar()` TOML `-c` injection, `SUPERAGENT_MCP_TOKEN_<UPPER>` env isolation (zero tokens in argv), STDIO/invalid-name/bad-JSON silent skip; workspace `.superagent/codex-sessions/<sessionId>` UUID read/write (`0700`/`0600`), path-traversal rejection, tampered-file (`--dangerously-bypass-approvals-and-sandbox`) rejection falling back to fresh thread, and valid UUID triggering `codex exec ... resume ... <uuid> -`; `--image=<path>` placement before `-`; `BuildPrompt` `<system>...</system>` with `Memory` on fresh thread only; start failure (`"Failed to start codex: ..."`), timeout (`"Codex timed out after <N>s"`), non-zero exit (`"codex exited with code <code>: <tail<=400>"`), and `TOKENS` emitted in `defer` (never `USAGE`)

### Implementation for User Story 2 (TDD GREEN + REFACTOR)

- [x] T006 [US2] Implement `DefaultCommand`, `DefaultTimeout`, `ReasoningEffort`, `Config`, `MCPServerSpec`, `ParseHTTPMCPServers`, `BuildPrompt`, `CodexRunner`, `NewCodexRunner`, `Type`, `Capabilities`, `Run`, `RunChat`, `buildProcessSpec`, and UUID-guarded thread file read/write in `synapse-server/internal/runtime/codex/runner.go`
- [x] T007 [US2] Verify US2 gate: `cd synapse-server && go build ./... && go test -race -cover -count=1 ./internal/runtime/codex/...`

**Checkpoint**: `CodexRunner` passes all command assembly, MCP TOML translation, anti-injection, thread persistence, and error/timeout tests under `-race`.

---

## Phase 4: User Story 3 - Pluggable CLI Adapter Extension Contract & Verification Suite (Priority: P2)

**Goal**: Deliver reusable 8-invariant adapter contract verification suite testing both `CodexRunner` and a sample `runner.JSONLineRunner`-based `stubVendorAdapter`.

**Independent Test**: `cd synapse-server && go test -race -count=1 -run 'TestAdapterContract' ./internal/runtime/codex/...`

### Tests for User Story 3

- [x] T008 [US3] Implement `verifyRunnerContract(t, factory)` and `stubVendorAdapter` (backed by `runner.JSONLineRunner`) in `synapse-server/internal/runtime/codex/adapter_contract_test.go`, asserting all 8 invariants from `spec_13` §5.3 on both `CodexRunner` and `stubVendorAdapter` (capability self-description, launcher-only execution, zero secret leakage in argv, immediate ctx cancellation without fake `RESULT`, strictly monotonic `Seq` & matching `SessionID`, explicit `EventError` on non-zero exit without terminal event, non-negative 5D tokens & zero-usage suppression, and interface-only invocation via `runner.Registry`)
- [x] T009 [US3] Verify US3 gate: `cd synapse-server && go test -race -cover -count=1 ./internal/runtime/codex/...`

**Checkpoint**: All 3 user stories and 8 extension contract invariants pass under `-race`.

---

## Phase 5: Polish, Full Verification Gates & Doc Sync

- [x] T010 Run full hard gates in `synapse-server/`: `gofmt -l .`, `go vet ./...`, `go build ./...`, `go test -race -count=1 ./...` (including `internal/arch_test.go` and `SA-11`/`SA-14` regressions), and `go test -race -cover -count=1 ./internal/runtime/codex/...` (≥ 80% coverage)
- [x] T011 Audit security & architecture red lines: zero `os/exec`, zero `net/http`, zero `internal/runtime/claude`, zero `internal/storage`/L2–L5, zero Redis; zero `CODEX_API_KEY` / `SUPERAGENT_MCP_TOKEN_*` in argv or logs; 36-char UUID thread-file guard on read & write
- [x] T012 Sync documentation per `spec_13` §7: update `docs/SuperAgent-Go/03_核心抽象与插件化引擎_Runtime_MCP与ModelGateway.md` §2.2 (`DefaultReasoningEffort` whitelist + 8-invariant extension contract), verify `configs/config.example.yaml` `agent.codex.{command,timeout_seconds}`, and update `docs/SuperAgent-Go/DDD/README.md` (`SA-13` → `已实施（待提交）`)
