# Feature Specification: SA-12 Runtime Claude Adapter & WarmPool

**Feature Branch**: `012-sa12-runtime-claude-adapter-warmpool`  
**Created**: 2026-12-03  
**Status**: Draft  
**Input**: `docs/SuperAgent-Go/DDD/L1/spec_12_runtime_claude_adapter_warmpool.md` — SA-12（spec 12）Runtime Claude Adapter & WarmPool：Claude Code 执行器、stream-json 解析与进程内热池。

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Claude Code `stream-json` Parsing & Unreported Token Accounting (Priority: P1)

Both cold and warm Claude Code turns need a stateful NDJSON stream parser that translates every Claude CLI `stream-json` frame into normalized `AgentEvent`s, surfaces silent non-interactive permission denials with 120-character detail truncation, prioritizes multi-model `modelUsage` over main-loop `usage`, and retains per-`message.id` deduplicated usage from `assistant` frames so canceled, timed-out, or crashed turns still accurately bill API calls made before termination.

**Why this priority**: Foundation for both `ClaudeRunner` and `ClaudeWarmPool`; accurate token accounting and error extraction directly govern billing accuracy and self-healing retry decisions.

**Independent Test**: Can be fully tested in isolation by feeding synthetic and real-format Claude `stream-json` NDJSON frames into `StreamParser` and verifying all 5 frame mappings, array/string `tool_result` concatenation, `errors[]` fallback, `permission_denials` truncation, `modelUsage` precedence, and `UnreportedTokens()` deduplication.

**Acceptance Scenarios**:

1. **Given** a sequence of `stream-json` NDJSON frames (`system/init`, `text_delta`, `thinking_delta`, `tool_use`, `user/tool_result` as string or text-block array, and `result`), **When** parsed incrementally via `Parse` or `ParseLine`, **Then** each frame maps to the exact normalized `AgentEventType` and payload, and malformed or bookkeeping frames are safely ignored.
2. **Given** an error `result` frame with `is_error: true`, empty `result` string, populated `errors[]`, and `permission_denials[]` containing a command > 120 characters, **When** parsed, **Then** the error text joins `errors[]` with `"; "` (falling back to `subtype` or `"error"`), and each denial formats as `<tool>: <117-chars>...`.
3. **Given** `assistant` frames reporting repeated `message.id` usage blocks followed by no `result` frame (simulating timeout/cancel/crash), **When** `UnreportedTokens()` is queried, **Then** each unique `message.id` retains only its latest usage snapshot aggregated by model; once a `result` frame is seen, `UnreportedTokens()` returns empty and `result` uses `modelUsage` in preference to `usage`.

---

### User Story 2 - Claude Code Cold Runner, Dual Credential Isolation & Self-Healing Retries (Priority: P1)

Task executions (`Run`) and cold-fallback chat turns (`RunChat`) need a hardened `ClaudeRunner` implementing `spi.AgentRunner` that launches Claude CLI exclusively through `spi.ProcessLauncher`, enforces dual credential isolation (`env` + `0600` `--settings` JSON with the unused Anthropic key blanked out and `enableArtifact: false` for image turns), prevents argv flag injection via `--`, reads/encodes attached images over stdin `stream-json`, automatically heals `"is already in use"` and `"No conversation found with session ID"` session errors, and bills unreported tokens on early exit.

**Why this priority**: Delivers the V1 primary GA execution engine for tasks and fallback chats while closing credential-override, flag-injection, and lost-billing gaps.

**Independent Test**: Can be independently tested with a Fake `spi.ProcessLauncher` verifying exact argv order, `0600` mounted settings & MCP config contents, `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`, Base64 image stdin encoding, both self-healing retry branches, timeout killing, and deferred `UnreportedTokens` emission.

**Acceptance Scenarios**:

1. **Given** a text or multimodal `AgentRunRequest` with credentials, tools, system prompt, memory, and MCP config, **When** `ClaudeRunner.Run` builds the launch spec, **Then** arguments follow exact Claude CLI flag order (`--strict-mcp-config`, `--session-id`/`--resume`, `--allowedTools` or `--dangerously-skip-permissions`, `0600` `--settings` with opposite credential key blanked and `enableArtifact: false` when images are present, `--input-format stream-json` for images or `-- <prompt>` for text), host secrets are stripped via `EnvAssembler`, and `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1` is set.
2. **Given** a first turn whose process exits non-zero with `"is already in use"` in stderr, **When** `Run` handles the exit, **Then** no error event is surfaced and the runner automatically retries once using `--resume <SessionID>`.
3. **Given** a resumed turn that receives an `ERROR` frame containing `"No conversation found with session ID"`, **When** `Run` handles the frame, **Then** the raw error is suppressed, a `THINKING` notice is emitted, `AgentSessionID` is cleared, and the runner automatically retries as a fresh conversation with long-term `Memory` re-injected.
4. **Given** a turn interrupted by timeout or mid-stream crash after receiving `assistant` usage frames, **When** `Run` exits, **Then** the process group is terminated, the exact timeout/exit error is emitted, and `UnreportedTokens()` is emitted via `EventTokens`.

---

### User Story 3 - Multi-Tenant In-Memory `ClaudeWarmPool` with LRU, StandIn & Differential Billing (Priority: P1)

Multi-turn interactive chat (`RunChat`) needs an in-memory, tenant-partitioned warm CLI process pool (`ClaudeWarmPool`) that keeps Claude processes alive between turns via `--input-format stream-json`, isolates tenants via `(companyID, sessionID)` keys and 9-dimensional SHA-256 environment fingerprints, binds per-turn MCP tokens strictly during active turns via `McpGrants.StandIn`/`Release`, emits only per-turn incremental cost and token deltas from cumulative process totals, falls back seamlessly to cold `Run()` on `outcomeNothing`, never closes processes while holding locks, and integrates cleanly with L0 `lifecycle.BackgroundGroup`, `lifecycle.ShutdownManager`, and `obs.Metrics`.

**Why this priority**: Compresses multi-turn chat time-to-first-token from 3–5s down to sub-second while preserving strict multi-tenant isolation, zero Redis infrastructure, accurate incremental billing, and graceful shutdown.

**Independent Test**: Can be independently tested with a Fake `spi.ProcessLauncher`, real `McpGrants`, `lifecycle.BackgroundGroup`, `lifecycle.ShutdownManager`, and `obs.Metrics` covering cross-tenant non-collision, 9-dim fingerprint rebuild vs unchanged per-turn MCP token reuse, `StandIn`/`Release` window, multi-turn `USAGE`/`TOKENS` delta subtraction, LRU eviction, idle reaping, `outcomeNothing` cold fallback, `outcomeBroken` billing, `Warmup`, and graceful `CloseAll()`.

**Acceptance Scenarios**:

1. **Given** two tenants using the same `SessionID`, **When** both execute chat turns on `ClaudeWarmPool`, **Then** each gets an isolated warm process keyed by `(companyID, sessionID)` with zero cross-tenant reuse; changing `model`, `credential`, `systemPrompt`, `allowedTools`, `skipPermissions`, `hasImages`, or external MCP servers invalidates and replaces the warm process, whereas rotating only Synapse-OS's own per-turn MCP Bearer token reuses the warm process.
2. **Given** a reused warm process executing turn 1 (cost `0.10`, 100 input tokens) and turn 2 (cumulative cost `0.35`, cumulative 260 input tokens), **When** turn 2 finishes, **Then** `McpGrants.Find(standing)` resolves to turn 2's grant strictly during turn 2 and returns `false` immediately after, turn 2 emits `USAGE` `"0.25"` (fixed-point decimal, zero float drift) and only the incremental 160 input tokens, and models with zero incremental usage are omitted.
3. **Given** `WarmMax = 2`, **When** 3 sessions are parked in the pool, **Then** the least-recently-used process is evicted and gracefully closed outside the pool mutex while `CLIWarmPoolSize` gauge reflects exact idle count.
4. **Given** a warm process that produces no user-visible output (`outcomeNothing`, e.g., `"No conversation found"` or immediate EOF before any non-`SYSTEM` event), **When** `WarmPool.Run` finishes, **Then** it closes the warm process and returns `false` so `ClaudeRunner.RunChat` seamlessly falls back to cold `Run()`; if it breaks after producing output (`outcomeBroken`), it emits the exact error, bills `UnreportedTokens()`, and returns `true` to prevent duplicate replies.
5. **Given** `RegisterLifecycle(bgGroup)` and `RegisterShutdown(sm)`, **When** idle TTL elapses or `bgGroup`/`sm` shuts down, **Then** idle processes are reaped, `CloseAll()` gracefully terminates all idle and in-flight processes concurrently outside locks, `CLIWarmPoolSize` resets to `0`, and subsequent `Warmup` calls return `apperror.Conflict("claude warm pool is closed")`.

---

### Edge Cases

- What happens when `req.Images` references a missing/unreadable disk file? Emits `EventError("Cannot read attached image: <err>")` without starting the CLI.
- What happens when `--settings` JSON construction fails? Emits `EventError("Cannot prepare the run's settings: <err>")` and aborts immediately (never falls back to running without `--settings`).
- What happens when `WarmPool.Run` is called without tenant context in `ctx`? Fails closed (`tenant.Require(ctx)`) and returns `false` (or `Warmup` returns `tenant.ErrMissingTenant`), never entering the pool under an empty company key.
- What happens when `ClaudeRunner.RunChat` is called with `WarmEnabled: false` (so `WarmPool() == nil`)? Directly executes cold `Run()`, and `Capabilities().SupportWarmPool` reports `false`.
- What happens when a user's prompt begins with `"-p"` or `"--dangerously-skip-permissions"`? Placed strictly after the `"--"` end-of-options separator so Claude CLI treats it as positional prompt text, never as a flag.
- What happens when `CloseAll()` is called multiple times concurrently? Idempotent via `p.closed` guard under mutex; processes are closed once outside lock.

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: `internal/runtime/claude` MUST provide `StreamParser` implementing `spi.StreamParser` plus `Parse(line []byte) (*ParsedEvent, bool)` and `UnreportedTokens() []model.TokenUsage`, faithfully handling `system/init`, `stream_event` (`text_delta`, `thinking_delta`, `tool_use`), `user` (`tool_result` string or array), `assistant` (per-`message.id` deduplicated usage), and `result` (`is_error` with `errors[]`/`subtype` fallback, fixed-point `*decimal.Decimal` `total_cost_usd`, `permission_denials` 120-char truncation, `modelUsage` precedence over `usage`).
- **FR-002**: `internal/runtime/claude` MUST provide `Config` (with defaults `claude`, `600s`, `10m`, `20`, `30s`, `2s` and `WarmMax < 1` normalized to `1`) and `ClaudeRunner` implementing `spi.AgentRunner` (`Type`, `Capabilities`, `Run`, `RunChat`, `WarmPool`, `Close`), launching all subprocesses exclusively via `spi.ProcessLauncher` and assembling sanitized env via `SA-14` `gateway.EnvAssembler` plus `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`.
- **FR-003**: `ClaudeRunner` MUST enforce exact CLI argument order (`spec_12` §5.1), dual credential isolation (`env` + `0600` `--settings` JSON with opposite credential key set to `""`), `enableArtifact: false` + `--input-format stream-json` + Base64 stdin framing for image turns, `--` separator for text turns, `--strict-mcp-config` + `0600` `--mcp-config` mount, dual self-healing retries (`retryResume` on `"is already in use"` and `retryNewConversation` on `"No conversation found with session ID"` with `THINKING` notice & `Memory` re-injection), exact error messages (`spec_12` §4.3), and deferred `UnreportedTokens` emission.
- **FR-004**: `internal/runtime/claude` MUST provide pure in-memory `ClaudeWarmPool` (zero Redis) supporting `NewWarmPool`, `RegisterLifecycle(bgGroup)`, `RegisterShutdown(sm)` (`PhaseConnections`, ≤5s), `Warmup`, `Run`, `EvictSession`, `CloseAll`, and `Stats`, keyed by `warmKey{CompanyID, SessionID}` (Fail-Closed `tenant.Require(ctx)`), validated by a 9-dimensional SHA-256 fingerprint (stripping Synapse-OS's own per-turn MCP Bearer token via `mcp.TokenIn`), O(1) LRU eviction, periodic idle reaping, and lock-free process teardown (`Terminate(closeGrace)` + `Close()`).
- **FR-005**: `ClaudeWarmPool` MUST manage per-turn `McpGrants.StandIn`/`Release` strictly across the active turn, compute non-negative incremental fixed-point `decimal.Decimal` `USAGE` deltas and per-model `TokenUsage` deltas via `sinceLastResult` (omitting zero-usage models), implement 3-state `Outcome` (`DONE`/`NOTHING`/`BROKEN`) with seamless cold fallback on `outcomeNothing` and `UnreportedTokens` billing on `outcomeBroken`, and update `obs.Metrics.CLIWarmPoolSize` whenever idle pool size changes.
- **FR-006**: `internal/runtime/claude` MUST adhere to L0–L6 layering and L1 isolation: allowed imports are strictly `internal/core/{model,spi,tenant,apperror}`, `internal/infra/{lifecycle,obs}`, `internal/runtime/{launcher,runner,gateway,mcp}`, `shopspring/decimal`, and Go stdlib; zero `os/exec`, zero raw `http.Client`, zero `internal/storage`, zero L2–L5 imports, zero Redis.

### Key Entities

- **ClaudeRunner & Config**: V1 GA Claude Code `spi.AgentRunner` handling cold turns, self-healing retries, and optional delegation to `ClaudeWarmPool`.
- **StreamParser & ParsedEvent**: Stateful NDJSON `stream-json` parser tracking per-`message.id` usage for interrupt recovery and fixed-point decimal turn costs.
- **ClaudeWarmPool & WarmPoolStats**: Tenant-keyed in-memory O(1) LRU warm CLI process pool with 9-dim SHA-256 fingerprinting, `StandIn` token binding, incremental billing, and `BackgroundGroup`/`ShutdownManager` lifecycle integration.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: All 6 test groups from `spec_12` §8 pass cleanly under `go test -race -count=1 ./internal/runtime/claude/...` with zero data races, zero goroutine leaks, and ≥ 80% statement coverage.
- **SC-002**: Zero API keys, Bearer tokens, or user prompts appear in CLI `argv` (beyond `--` prompt) or redacted logs; all `--settings` and `--mcp-config` mounts enforce `0600`; warm pool never closes processes while holding `p.mu`.
- **SC-003**: Multi-turn differential billing produces exact fixed-point decimal deltas (`0.35 - 0.10 == "0.25"`) with zero floating-point drift and omits zero-usage models.
- **SC-004**: Full repository `gofmt`, `go vet`, `go build`, and `go test -race ./...` (including `internal/arch_test.go`, `SA-11`, and `SA-14` regressions) pass 100%.

## Assumptions

- **Prerequisites Ready**: `SA-01` (`obs`, `lifecycle`, `apperror`), `SA-04` (`tenant`, `arch_test.go`), `SA-06` (`model`, `spi`), `SA-11` (`launcher`, `runner`), and `SA-14` (`gateway.EnvAssembler`, `mcp.McpGrants`) are merged on `main` and green.
- **Out of Scope**: `CodexRunner` (`SA-13`), `ChatService` (`SA-28`), `TaskService` (`SA-31`), and `cmd/synapse-server/wire.go` (`SA-41`).
