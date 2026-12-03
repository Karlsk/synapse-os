# Tasks: SA-12 Runtime Claude Adapter & WarmPool

**Input**: Design documents from `/specs/012-sa12-runtime-claude-adapter-warmpool/`  
**Prerequisites**: `plan.md`, `spec.md`, `research.md`, `data-model.md`, `contracts/claude-contracts.md`  
**PR Spec**: `docs/SuperAgent-Go/DDD/L1/spec_12_runtime_claude_adapter_warmpool.md`

**Organization**: Strict TDD (`RED -> GREEN -> REFACTOR`) grouped by User Story and mapped 1:1 to `spec_12` §2 Deliverables, §6 TDD Checklist, and §8 Test Checklist.

## Phase 1: Setup & Directory Readiness

- [x] T001 Create `synapse-server/internal/runtime/claude/` directory

---

## Phase 2: User Story 1 - Claude Code `stream-json` Parser & Unreported Token Accounting (Priority: P1) 🎯 MVP

**Goal**: Deliver `ParsedEvent` and `StreamParser` implementing `spi.StreamParser`, `Parse(line)`, and `UnreportedTokens()`.

**Independent Test**: `cd synapse-server && go test -race -cover -count=1 -run 'TestStreamParser' ./internal/runtime/claude/...`

### Tests for User Story 1 (TDD RED FIRST) ⚠️

- [x] T002 [US1] Write failing unit tests in `synapse-server/internal/runtime/claude/parser_test.go` covering: `system/init` → `SYSTEM`, `stream_event` (`text_delta`→`TEXT`, `thinking_delta`→`THINKING`, `tool_use`→`TOOL_USE`), `user` (`tool_result` plain string & text-block array concatenation), malformed/bookkeeping frame skip, `result` (`is_error=true` with empty `result` joining `errors[]` & `subtype` fallback, fixed-point `*decimal.Decimal` `total_cost_usd`, `permission_denials` >120 chars truncated to `117 + "..."`), `modelUsage` precedence over `usage`, `ParseLine`/`Finish`/`Usage` (`spi.StreamParser` compliance), and `assistant` per-`message.id` deduplication in `UnreportedTokens()` (returning empty once `result` is seen)

### Implementation for User Story 1 (TDD GREEN + REFACTOR)

- [x] T003 [US1] Implement `ParsedEvent` and `StreamParser` (`NewStreamParser`, `Parse`, `ParseLine`, `Finish`, `Usage`, `UnreportedTokens`, compile-time `var _ spi.StreamParser`) in `synapse-server/internal/runtime/claude/parser.go`
- [x] T004 [US1] Verify US1 gate: `cd synapse-server && go test -race -cover -count=1 ./internal/runtime/claude/...`

**Checkpoint**: `StreamParser` passes all frame parsing, denial truncation, and unreported token tests cleanly.

---

## Phase 3: User Story 2 - Claude Code Cold Runner, Dual Credential Isolation & Self-Healing Retries (Priority: P1)

**Goal**: Deliver `Config` and `ClaudeRunner` implementing `spi.AgentRunner` over `spi.ProcessLauncher` + `gateway.EnvAssembler` with dual self-healing retries and multimodal stdin framing.

**Independent Test**: `cd synapse-server && go test -race -cover -count=1 -run 'TestClaudeRunner' ./internal/runtime/claude/...`

### Tests for User Story 2 (TDD RED FIRST) ⚠️

- [x] T005 [US2] Write failing unit tests in `synapse-server/internal/runtime/claude/runner_test.go` using a Fake `spi.ProcessLauncher` covering: `Type()`/`Capabilities()`, exact 8-step argv assembly order, `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`, `--strict-mcp-config`, `--` flag-injection guard against `-evil-flag` prompts, `0600` `--settings` JSON dual credential override (opposite Anthropic key blanked to `""`, `enableArtifact: false` with images), `--input-format stream-json` + Base64 image stdin encoding, unreadable image error (`"Cannot read attached image: ..."`), `retryResume` on first-turn stderr `"is already in use"`, `retryNewConversation` on resumed `"No conversation found with session ID"` (suppressing error, emitting `THINKING` notice, clearing `AgentSessionID`, re-injecting `Memory`), timeout (`"Agent timed out after <N>s"`) + mid-stream `UnreportedTokens` emission, and non-zero exit with stderr tail

### Implementation for User Story 2 (TDD GREEN + REFACTOR)

- [x] T006 [US2] Implement `Config`, defaults, `ClaudeRunner`, `NewClaudeRunner`, `Type`, `Capabilities`, `Run`, `RunChat`, `WarmPool`, `Close`, `buildSettingsJSON`, `buildProcessSpec`, `stdinMessage`, and dual self-healing retry loop in `synapse-server/internal/runtime/claude/runner.go`
- [x] T007 [US2] Verify US2 gate: `cd synapse-server && go build ./... && go test -race -cover -count=1 ./internal/runtime/claude/...`

**Checkpoint**: `ClaudeRunner` passes all command assembly, security, self-healing, and interrupt-billing tests under `-race`.

---

## Phase 4: User Story 3 - Multi-Tenant In-Memory `ClaudeWarmPool` with LRU, StandIn & Differential Billing (Priority: P1)

**Goal**: Deliver pure in-memory `ClaudeWarmPool` with `(companyID, sessionID)` tenant keying, 9-dim SHA-256 fingerprint, O(1) LRU eviction outside lock, `StandIn`/`Release`, fixed-point decimal differential billing, 3-state `Outcome` cold fallback, `Warmup`, `EvictSession`, `CloseAll`, `obs.Metrics.CLIWarmPoolSize`, and `lifecycle.BackgroundGroup` / `ShutdownManager` wiring.

**Independent Test**: `cd synapse-server && go test -race -cover -count=1 -run 'TestClaudeWarmPool' ./internal/runtime/claude/...`

### Tests for User Story 3 (TDD RED FIRST) ⚠️

- [x] T008 [US3] Write failing unit tests in `synapse-server/internal/runtime/claude/warm_pool_test.go` covering: cross-tenant `(companyID, sessionID)` non-collision & missing-tenant Fail-Closed rejection, 9-dim SHA-256 fingerprint rebuild on `model`/`credential`/`systemPrompt`/`hasImages` changes vs warm reuse when only Synapse-OS's per-turn MCP Bearer token rotates, `McpGrants.StandIn`/`Release` strict active-turn window, fixed-point decimal cumulative delta (`0.35 - 0.10 == "0.25"` USAGE) & per-model incremental `TOKENS` (omitting zero-usage models), `WarmMax=2` LRU eviction outside lock + `CLIWarmPoolSize` gauge tracking, idle TTL reaping via `reapIdle`, `outcomeNothing` returning `false` & seamless `RunChat` cold fallback, `outcomeBroken` emitting error + `UnreportedTokens()` & returning `true`, `Warmup` idempotent reuse & closed-pool `apperror.Conflict("claude warm pool is closed")`, `EvictSession`, and `BackgroundGroup` / `ShutdownManager` (`PhaseConnections`) graceful `CloseAll()` zeroing `CLIWarmPoolSize`

### Implementation for User Story 3 (TDD GREEN + REFACTOR)

- [x] T009 [US3] Implement `WarmPoolStats`, `ClaudeWarmPool`, `NewWarmPool`, `RegisterLifecycle`, `RegisterShutdown`, `Warmup`, `Run`, `EvictSession`, `CloseAll`, `Stats`, 9-dim SHA-256 fingerprint, persistent stdout line reader goroutine, `StandIn`/`Release`, and fixed-point decimal differential billing in `synapse-server/internal/runtime/claude/warm_pool.go`
- [x] T010 [US3] Verify US3 gate: `cd synapse-server && go build ./... && go test -race -cover -count=1 ./internal/runtime/claude/...`

**Checkpoint**: All 3 user stories are implemented and passing under `-race`.

---

## Phase 5: Polish, Full Verification Gates & Doc Sync

- [x] T011 Run full hard gates in `synapse-server/`: `gofmt -l .`, `go vet ./...`, `go build ./...`, `go test -race -count=1 ./...` (including `internal/arch_test.go` and `SA-11`/`SA-14` regressions), and `go test -race -cover -count=1 ./internal/runtime/claude/...` (≥ 80% coverage)
- [x] T012 Audit security & architecture red lines: zero `os/exec`, zero raw `http.Client`, zero Redis, zero `internal/storage`/L2–L5 imports, `0600` mounted settings/MCP files, zero API key/Bearer/prompt log leakage, lock-free process teardown
- [x] T013 Sync documentation per `spec_12` §7: update `docs/SuperAgent-Go/03_核心抽象与插件化引擎_Runtime_MCP与ModelGateway.md` §2.1 (`warmKey{CompanyID, SessionID}` + `BackgroundGroup`/`ShutdownManager`), verify `configs/config.example.yaml` `agent.claude.*` keys, and update `docs/SuperAgent-Go/DDD/README.md` (`SA-12` → `已实施（待提交）`)
