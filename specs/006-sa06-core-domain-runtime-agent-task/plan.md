# Implementation Plan: SA-06 Runtime, Agent Chat, Task Automation, IM Inbox & Orchestrator Contracts

**Branch**: `006-sa06-core-domain-runtime-agent-task` | **Date**: 2026-11-27 | **Spec**: [spec.md](./spec.md)  
**Input**: Frozen PR Spec `docs/SuperAgent-Go/DDD/L1/spec_06_core_domain_runtime_agent_task_contracts.md` (`SA-06`)

## Summary

Complete the L0/L1 core contract layer (`internal/core/{model,store,spi,eventbus}`) by adding Agent, Chat/Runtime, Task/Automation (with 5-field DST-safe Cron), SuperAgent Orchestrator/IM Inbox models, pure runtime helpers (`ExtractLinkURLs`, `TurnTimer`), the remaining 19 tenant-scoped Store interfaces (completing all 38 Stores), runtime/MCP/IM/cross-module SPIs (including `ProcessLauncher`, `IMConnector`, `TapUsage`, `McpToolProvider`/`McpToolRegistry`), and the remaining 5 domain events (completing all 9 events).

## Technical Context

- **Language & Module**: Go `1.26.1` (`synapse-server/`, `module github.com/Karlsk/synapse-os`, `CGO_ENABLED=0`)
- **Dependencies**: Go standard library + `github.com/shopspring/decimal v1.6.0` + `github.com/robfig/cron/v3 v3.0.1` (both already pinned in `synapse-server/go.mod`) + internal L0 `internal/core/apperror`
- **Prohibited Imports**: `pgx/v5`, `goose/v3`, `database/sql`, `gin-gonic/gin`, `os/exec`, Redis/ClickHouse/GORM, any L1–L5 upper-layer package
- **Testing & Coverage Gate**: Table-driven `*_test.go` with `t.Parallel()`, `-race`, ≥ 85% coverage across `internal/core/{model,spi,eventbus}`, `internal/arch_test.go` full green

## Constitution Check

*Verified against `.specify/memory/constitution.md` v1.0.1.*

1. **Principle I (Enterprise-First & V1 Scope)**: PASS — Zero Redis/ClickHouse/GORM; purged `Agent.Character`/`*.Tier`/`SuperAgentState.TrackedJSON`/`EventSource` legacy columns/`MaterialPrompt`; `EventSource` strictly scoped to `feishu`/`dingtalk`.
2. **Principle II (L0–L6 Unidirectional Layering & Same-Layer Isolation)**: PASS — Freezes `TaskDoers`, `TaskModelSelector`, `InboxProcessor`, `LinkReader`, `McpToolProvider` in L0 `spi` to decouple L3 `agent`↔`task` and L4 `event`↔`orchestrator`.
3. **Principle III (Fail-Closed Multi-Tenant)**: PASS — All 19 Stores are tenant-scoped with zero `companyID` arguments.
4. **Principle IV (Infrastructure Isolation)**: PASS — Freezes `ProcessLauncher` (no `os/exec` outside `launcher`), zero `pgx`/`database/sql`/`gin`/`http.Client` imports.
5. **Principle V (PG17 Schema Discipline)**: PASS — `AgentEvent.ID int64` (`BIGSERIAL`), `Task.Spend decimal.Decimal` (`NUMERIC(16,6)`), `PlanJSON []byte` (`JSONB`), UTC `time.Time`.
6. **Principle VI (Resilience & Concurrency)**: PASS — `TurnTimer` guarded by `sync.Mutex` with injectable clock for deterministic tests and zero data race.
7. **Principle VII (Go Style & Verification)**: PASS — Idiomatic Go naming, explicit error handling via `apperror.InvalidArg`, TDD with `-race` and ≥ 85% coverage.

## Project Structure

```text
synapse-server/internal/core/
├── model/
│   ├── agent.go / agent_test.go
│   ├── chat.go / chat_test.go
│   ├── task.go / task_test.go
│   ├── orchestrator.go / orchestrator_test.go
│   └── helpers_runtime.go / helpers_runtime_test.go
├── store/
│   ├── agent_store.go                # 7 Stores
│   ├── task_store.go                 # 7 Stores
│   └── event_orchestrator_store.go   # 5 Stores
├── spi/
│   ├── runtime.go                    # ProcessLauncher, AgentRunner, StreamParser, TapUsage
│   ├── agent_task.go                 # TaskDoers, TaskModelSelector, LinkReader
│   ├── event_mcp.go                  # IMConnector, InboxProcessor, McpToolProvider/Registry
│   └── runtime_event_test.go
└── eventbus/
    └── events_runtime.go             # 5 runtime domain events
```
