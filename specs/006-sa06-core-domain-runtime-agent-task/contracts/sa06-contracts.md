# Frozen Contracts Reference: SA-06

Source of truth: [spec_06_core_domain_runtime_agent_task_contracts.md](../../../docs/SuperAgent-Go/DDD/L1/spec_06_core_domain_runtime_agent_task_contracts.md) `§4.1`, `§5.1`–`§5.4` (with user-approved Java parity errata applied).

1. `internal/core/model`: `agent.go`, `chat.go`, `task.go`, `orchestrator.go`, `helpers_runtime.go` (including `TurnTimer` with `NewTurnTimer`/`AttemptStarted`/`AttemptEnded`/`OnEvent`/`Tap`/`TapTools`/`Finish` and `ExtractLinkURLs`).
2. `internal/core/store`: `agent_store.go` (7 Stores), `task_store.go` (7 Stores), `event_orchestrator_store.go` (5 Stores).
3. `internal/core/spi`: `runtime.go` (`ProcessLauncher`/`ProcessHandle`/`ProcessSpec`/`TempFileSpec`, `EventSink`, `RunnerCapabilities`, `AgentRunner`, `StreamParser`, `TapUsage`), `agent_task.go` (`TaskDoer`, `TaskDoers`, `TaskModelSelector`, `LinkContent`, `LinkReader`), `event_mcp.go` (`IMConnector`, `InboxProcessResult`, `InboxProcessor`, `McpToolDef`, `McpToolContext`, `McpCallResult`, `McpToolProvider`, `McpToolRegistry`).
4. `internal/core/eventbus`: `events_runtime.go` (`TaskStatusChanged`, `PlanChanged`, `InboxTodoChanged`, `AgentShared`, `InboxNotifyRequested`).
