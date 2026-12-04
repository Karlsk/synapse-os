# Implementation Plan: SA-13 Runtime Codex Adapter

**Branch**: `013-sa13-runtime-codex-adapter` | **Date**: 2026-12-03 | **Spec**: [spec.md](./spec.md)  
**Source PR Spec**: `docs/SuperAgent-Go/DDD/L1/spec_13_runtime_codex_adapter.md`

## Summary

Deliver `internal/runtime/codex` (`SA-13`), the second V1 GA CLI execution adapter for Synapse-OS:
1. `StreamParser` (`parser.go`) implementing `spi.StreamParser` + `ThreadID()`/`Finished()`, decoding Codex JSONL events, deduplicating 4 tool categories with 120-char rune truncation, suppressing `item.type=error` config warnings to Debug log, and splitting OpenAI-style cumulative tokens into 5 non-overlapping dimensions via `runner.FromTotalInput` (never emitting `USAGE`).
2. `CodexRunner` (`runner.go`) implementing `spi.AgentRunner` via `spi.ProcessLauncher` + `gateway.EnvAssembler.ForCodex`, mapping sandbox/approval modes, enforcing `-`-prefix model injection & `ReasoningEffort` whitelist guards, translating HTTP MCP servers to TOML `-c` flags with `SUPERAGENT_MCP_TOKEN_<UPPER>` env isolation, persisting/validating 36-char UUID thread files under `<workspaceDir>/.superagent/codex-sessions/<sessionId>` (`0700`/`0600` + `tenant.SafeJoin`), passing `--image=<path>` before `-`, and prepending `<system>...</system>` (+ `Memory` on fresh threads) via stdin.
3. `adapter_contract_test.go` verifying all 8 pluggable CLI adapter contract invariants against both `CodexRunner` and a sample `runner.JSONLineRunner`-backed `stubVendorAdapter`.

## Technical Context

- **Language & Stack**: Go 1.26.1 (`synapse-server/`, `module github.com/Karlsk/synapse-os`, Go Modules, `CGO_ENABLED=0` static binary), Go standard library (`encoding/json`, `log/slog`, `os`, `path/filepath`, `regexp`, `slices`, `strings`, `time`) + existing repo packages (`internal/core/{apperror,model,spi,tenant}`, `internal/runtime/{gateway,launcher,runner}`, `github.com/shopspring/decimal`). Zero new external dependencies; zero Redis, zero ClickHouse, zero PG migrations.
- **Layer Placement**: L1 (`internal/runtime/codex`).
- **Import Boundaries**: MUST NOT import `os/exec`, `net/http`, `internal/runtime/claude`, `internal/storage/*`, or L2–L5 packages. Enforced mechanically by `internal/arch_test.go`.
- **Testing**: Table-driven unit tests with `t.Parallel()` and Fake `spi.ProcessLauncher` in `parser_test.go`, `runner_test.go`, and `adapter_contract_test.go`; target ≥ 80% statement coverage with `-race` clean.

## Constitution Check

| Principle | Status | Verification |
|---|---|---|
| I. Enterprise-First & V1 Scope | PASS | V1 GA Codex adapter only; zero Redis/ClickHouse; 8 non-GA adapters not ported |
| II. Strict L0–L6 Layering & Explicit Wiring | PASS | L1 `internal/runtime/codex` imports only L0 `core/*` + sibling runtime helpers `launcher`/`runner`/`gateway`; zero `internal/runtime/claude`, `internal/storage`, or L2–L5 imports |
| III. Fail-Closed Multi-Tenant Isolation | PASS | `CompanyID` extracted via `tenant.Require(ctx)`; workspace thread file validated with `tenant.SafeJoin` + 36-char UUID regex |
| IV. Infrastructure & Egress Isolation | PASS | Zero `os/exec` (all subprocesses via `spi.ProcessLauncher`); zero raw `http.Client`; secrets via `gateway.EnvAssembler.ForCodex` + `SUPERAGENT_MCP_TOKEN_*` env vars (never argv/logs) |
| V. PostgreSQL 17 Schema Discipline | PASS | No SQL tables or migrations |
| VI. Resilience & Bounded Concurrency | PASS | `context.WithTimeout` + concurrent `launcher.DrainStderr` (`RollingTail`) + 16 MiB `launcher.NewLineScanner` + immediate stdin EOF |
| VII. API Fidelity, Go Style & Verification | PASS | Frozen exports match `spec_13` §4 verbatim; `gofmt`/`go vet`/`go build`/`go test -race` + ≥ 80% coverage |

## Project Structure

```text
synapse-server/internal/runtime/codex/
├── parser.go                  # StreamParser (spi.StreamParser + ThreadID/Finished + 5D FromTotalInput)
├── parser_test.go             # Full JSONL frame mapping, 4-tool dedup/truncation, error silence, 5D split
├── runner.go                  # Config, ReasoningEffort, MCPServerSpec, ParseHTTPMCPServers, BuildPrompt, CodexRunner
├── runner_test.go             # Sandbox/model/effort/MCP TOML/UUID tamper/images/stdin/timeout/exit tests
└── adapter_contract_test.go   # Reusable verifyRunnerContract (8 invariants) tested on CodexRunner & stubVendorAdapter
```

## Complexity Tracking

None — zero constitution deviations.
