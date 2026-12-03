# Implementation Plan: SA-12 Runtime Claude Adapter & WarmPool

**Branch**: `012-sa12-runtime-claude-adapter-warmpool` | **Date**: 2026-12-03 | **Spec**: [spec.md](file:///Users/gaorenjie/Documents/Coding/aiops-workspace/synapse-os/specs/012-sa12-runtime-claude-adapter-warmpool/spec.md)  
**PR Spec Source**: [spec_12_runtime_claude_adapter_warmpool.md](file:///Users/gaorenjie/Documents/Coding/aiops-workspace/synapse-os/docs/SuperAgent-Go/DDD/L1/spec_12_runtime_claude_adapter_warmpool.md)

## Summary

Implement Synapse-OS V1's primary GA Claude Code runtime adapter (`SA-12`) in `synapse-server/internal/runtime/claude/`:
1. `parser.go`: `StreamParser` + `ParsedEvent` implementing `spi.StreamParser` and fine-grained `Parse(line)` with 100% Java wire-format fidelity (`system/init`, `stream_event`, `user/tool_result` string & array, `assistant` per-`message.id` usage deduplication, `result` `is_error`/`errors[]`/`subtype`, fixed-point `*decimal.Decimal` `total_cost_usd`, `permission_denials` 120-char truncation, `modelUsage` precedence, and `UnreportedTokens()`).
2. `runner.go`: `Config` + `ClaudeRunner` implementing `spi.AgentRunner` over `spi.ProcessLauncher` + `gateway.EnvAssembler`, assembling exact Claude CLI arguments (`--strict-mcp-config`, `--session-id`/`--resume`, `--allowedTools`/`--dangerously-skip-permissions`, `0600` `--settings` with opposite Anthropic key blanked & `enableArtifact: false` for images, `--input-format stream-json` Base64 stdin or `-- <prompt>`), dual self-healing retries (`retryResume` / `retryNewConversation`), and deferred `UnreportedTokens` emission.
3. `warm_pool.go`: pure in-memory `ClaudeWarmPool` (zero Redis) keyed by `warmKey{CompanyID, SessionID}` (Fail-Closed `tenant.Require(ctx)`), 9-dimensional SHA-256 fingerprint (stripping Synapse-OS's own MCP Bearer token via `mcp.TokenIn`), O(1) `container/list` + `map` LRU with lock-free graceful teardown (`Terminate(closeGrace)` + `Close()`), per-turn `McpGrants.StandIn`/`Release`, fixed-point `decimal.Decimal` cost & per-model token delta subtraction, 3-state `Outcome` (`DONE`/`NOTHING`/`BROKEN`), `Warmup`, `EvictSession`, `CloseAll`, `obs.Metrics.CLIWarmPoolSize` gauge reporting, and L0 `lifecycle.BackgroundGroup` + `lifecycle.ShutdownManager` (`PhaseConnections`) integration.

## Technical Context

**Language/Version**: Go 1.26.1 (`synapse-server/`, `module github.com/Karlsk/synapse-os`, Go Modules, `CGO_ENABLED=0`)  
**Primary Dependencies**: Go standard library (`container/list`, `crypto/sha256`, `encoding/base64`, `encoding/hex`, `encoding/json`, `log/slog`, `os`, `strings`, `sync`, `sync/atomic`, `time`, `context`) + `github.com/shopspring/decimal` + internal L0/L1 packages (`internal/core/{model,spi,tenant,apperror}`, `internal/infra/{lifecycle,obs}`, `internal/runtime/{launcher,runner,gateway,mcp}`). Zero new third-party dependencies. Zero Redis, zero `os/exec`, zero raw `http.Client`.  
**Storage**: Pure in-memory LRU pool + OS `0600` temp mount files delegated to `spi.ProcessLauncher` (`LocalLauncher`). Zero PostgreSQL tables or SQL migrations.  
**Testing**: Colocated `*_test.go` (`parser_test.go`, `runner_test.go`, `warm_pool_test.go`) with Fake `spi.ProcessLauncher`, real `mcp.McpGrants`, `gateway.EnvAssembler`, `lifecycle.BackgroundGroup`, `lifecycle.ShutdownManager`, and `obs.NewMetrics`, verified under `go test -race -cover -count=1 ./...` and `internal/arch_test.go`.  
**Target Platform**: Linux & macOS servers (cross-platform Go).  
**Project Type**: Backend Go L1 runtime adapter package under `synapse-server/internal/runtime/claude/`.  
**Performance Goals**: O(1) LRU lookup/insert/eviction; persistent single stdout reader goroutine per warm process (zero byte loss between turns, instant `select` unblock on turn timeout); lock-free process teardown.  
**Constraints**: Zero `import internal/storage`, `internal/platform`, `internal/agent`, `internal/task`, `internal/web`, `os/exec`, raw `http.Client`, or Redis; ≥ 80% statement coverage under `-race`; zero goroutine leaks; zero API key/Bearer/prompt log leakage.  
**Scale/Scope**: 1 package (`internal/runtime/claude`), 4 deliverables (`spec_12` §2), 6 test groups (`spec_12` §8).

## Constitution Check

Compliance with `.specify/memory/constitution.md` (v1.0.1) and `AGENTS.md`:

- [x] **V1 Scope & Zero Redundant Infra**: V1 GA Claude Code adapter + pure in-memory WarmPool; zero Redis, zero ClickHouse, zero new third-party dependencies.
- [x] **L0–L6 Layering & Explicit Wiring**: `internal/runtime/claude` (L1) imports ONLY L0 (`core/{model,spi,tenant,apperror}`, `infra/{lifecycle,obs}`) and sibling subpackages within the SAME L1 top-level `runtime` module (`runtime/{launcher,runner,gateway,mcp}`) + stdlib + `decimal`. Zero `internal/storage` (same-layer sibling module isolation), zero L2–L5 imports. Mechanically enforced by `internal/arch_test.go`.
- [x] **Multi-Tenant Fail-Closed & Crypto**: `ClaudeWarmPool` enforces `tenant.Require(ctx)` for `warmKey{CompanyID, SessionID}` (failing closed on missing tenant) and hashes 9 fingerprint dimensions via SHA-256 (never retaining plaintext API keys in pool metadata). `ClaudeRunner` uses dual `env` + `0600` `--settings` credential isolation with the unused key blanked out.
- [x] **Infrastructure Isolation**: Zero `os/exec` (strictly via `spi.ProcessLauncher`); zero `pgx`/`goose`; zero raw `http.Client`.
- [x] **PG17 Schema & Migrations**: N/A (zero DB tables/migrations).
- [x] **Resilience & Concurrency**: 16 MiB `launcher.NewLineScanner`, `launcher.DrainStderr` + `RollingTail`, O(1) LRU (`WarmMax=20`, `WarmIdle=10m`, `ReapInterval=30s`), lock-free `Terminate(2s)` + `Close()`, `BackgroundGroup` reaper + `ShutdownManager` `PhaseConnections` (≤5s) hook, fixed-point `decimal.Decimal` billing math (zero `float64` drift).
- [x] **API, MCP & Go Quality Gates**: `gofmt`, `go vet ./...`, `go build ./...`, `go test -race ./...` (`arch_test` + `guard_test`), ≥ 80% coverage on `internal/runtime/claude`.

## Project Structure

### Documentation (this feature)

```text
specs/012-sa12-runtime-claude-adapter-warmpool/
├── spec.md                              # Feature specification
├── plan.md                              # This file
├── research.md                          # Java parity audit & Go concurrency/decimal design notes
├── data-model.md                        # In-memory WarmPool & mounted 0600 temp file model
├── quickstart.md                        # Verification commands
├── checklists/
│   └── requirements.md                  # Spec quality checklist
├── contracts/
│   └── claude-contracts.md              # Frozen Go exported symbols & error contracts (spec_12 §4)
└── tasks.md                             # Actionable TDD task breakdown (/speckit-tasks)
```

### Source Code (repository root)

```text
synapse-server/internal/runtime/claude/
├── parser.go                            # ParsedEvent, StreamParser (Parse, ParseLine, Finish, Usage, UnreportedTokens)
├── parser_test.go                       # All 5 frame types, tool_result string/array, errors[], 120-char denials, modelUsage vs usage, UnreportedTokens dedupe
├── runner.go                            # Config, ClaudeRunner (NewClaudeRunner, Type, Capabilities, Run, RunChat, WarmPool, Close, dual self-healing retries, buildProcessSpec, stdinMessage)
├── runner_test.go                       # Exact argv order, -- flag-injection guard, --settings 0600 & enableArtifact:false, Base64 image stdin, retryResume, retryNewConversation, timeout & UnreportedTokens
├── warm_pool.go                         # WarmPoolStats, ClaudeWarmPool (NewWarmPool, RegisterLifecycle, RegisterShutdown, Warmup, Run, EvictSession, CloseAll, Stats, 9-dim SHA-256 fingerprint, StandIn, fixed-point decimal delta)
└── warm_pool_test.go                    # Cross-tenant isolation, 9-dim fingerprint rebuild vs MCP token rotation reuse, StandIn/Release window, decimal USAGE & per-model TOKENS delta, LRU eviction outside lock, idle reaper, outcomeNothing fallback, outcomeBroken billing, Warmup, BackgroundGroup & ShutdownManager teardown
```

**Structure Decision**: Direct 1:1 alignment with `spec_12` §2 Deliverables Table (4 deliverables inside `internal/runtime/claude/`).

## Complexity Tracking

No constitution violations; table intentionally empty.
