# Feature Specification: SA-06 Runtime, Agent Chat, Task Automation, IM Inbox & Orchestrator Contracts

**Feature Branch**: `006-sa06-core-domain-runtime-agent-task`  
**Created**: 2026-11-27  
**Status**: Clarified  
**Input**: `docs/SuperAgent-Go/DDD/L1/spec_06_core_domain_runtime_agent_task_contracts.md` (`SA-06`, PR 06 — closing the 38-Store / 9-Event / Phase-2 SPI core contract layer)

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Agent, Chat Session/Event & Memory Injection Contracts (Priority: P1)

Downstream runtime adapters (`SA-11`–`SA-14`), chat pipelines (`SA-27`–`SA-29`), and PG17 storage (`SA-09`) require strongly typed Agent, membership, invitation, long-term memory, run log, chat session/message, cursor-indexed `AgentEvent` (`ID int64`), and `AgentRunRequest` contracts without deprecated legacy fields.

**Independent Test**: `cd synapse-server && go test -race -cover ./internal/core/model/...` validates `Agent.IsSuper()`, `ParseAgentType`/`CLIName()`, `AgentRunRequest.IsFirstTurn()` & `SystemPromptWithMemory()` (verbatim Java memory grounding prompt), and reflection checks confirming zero deprecated fields.

### User Story 2 - 8-State Task, Automation & DST-Safe 5-Field Cron Contracts (Priority: P1)

Task execution (`SA-30`–`SA-32`) and PG17 storage (`SA-09`) require 8-state `Task` (with exact `decimal.Decimal` `Spend`), phases, run states, origins, lineage links, automation definitions/runs, and DST-safe 5-field Cron scheduling utilities (`LoadZone`, `NormalizeCron`, `NextCron`, `UpcomingCron`, `ParseLocalTime`).

**Independent Test**: `internal/core/model/task_test.go` verifies `ParseTaskKind`, 5-field Cron rejection of 6-field/invalid expressions, default `Asia/Shanghai` timezone, `America/New_York` DST spring-forward/fall-back transitions, strictly increasing `UpcomingCron`, and `ParseLocalTime` (local + RFC3339).

### User Story 3 - SuperAgent Orchestrator, IM Inbox, Balanced Link Extraction & 7-Stage TurnTimer (Priority: P1)

IM connectors (`SA-33`–`SA-35`), SuperAgent dual-half orchestration (`SA-36`–`SA-37`), and chat/task runners require purified `SuperAgentState`/`SuperAgentWork`/`EventSource`/`InboxEvent`/`InboxTodo` contracts plus pure runtime helpers `ExtractLinkURLs` (balanced Wikipedia parens + CJK punctuation stop) and `TurnTimer` (7-stage timing identity + tool FIFO aggregation matching Java `TurnTimerTest.java`).

**Independent Test**: `internal/core/model/{orchestrator,helpers_runtime}_test.go` verifies `EventSource.LinkedTo`, `ExtractLinkURLs` balanced parens/dedup/CJK truncation, and `TurnTimer` 7-stage exact sum identity under retries, multiple tool calls, 0 attempts, and concurrent `-race` access.

### User Story 4 - Remaining 19 Tenant Store Interfaces, Runtime/MCP/IM SPIs & 5 Runtime Events (Priority: P1)

Closing the 38-Store / 5 Phase-2 SPI / 9-Event contract surface requires freezing the remaining 19 tenant-scoped Store interfaces (`agent_store.go` 7, `task_store.go` 7, `event_orchestrator_store.go` 5), runtime/cross-module/MCP/IM SPIs (`ProcessLauncher`, `AgentRunner`, `StreamParser`, `IMConnector`, `TaskDoers`, `TaskModelSelector`, `InboxProcessor`, `LinkReader`, `TapUsage`, `McpToolProvider`/`McpToolRegistry`), and 5 domain events (`TaskStatusChanged`, `PlanChanged`, `InboxTodoChanged`, `AgentShared`, `InboxNotifyRequested`).

**Independent Test**: `internal/core/spi/runtime_event_test.go` + `internal/arch_test.go` verify `TapUsage` intercepts `EventTokens` without leaking downstream while passing other events through, all 5 events roundtrip on `eventbus.Bus`, and zero upper-layer/DB/gin/os-exec/Redis imports exist across `internal/core/*`.

## Requirements *(mandatory)*

- **FR-001**: `internal/core/model/agent.go` MUST define `AgentStatus`, `AgentKind`, `Agent` (`IsSuper()`), `AgentMember`, `AgentInviteStatus`, `AgentInvite`, `AgentMemoryState`, `AgentLogEntry` with zero `Character`/`CharacterKey`/`Tier` fields.
- **FR-002**: `internal/core/model/chat.go` MUST define `AgentType` (`CLIName()`, `ParseAgentType`), `SessionStatus`, `SessionReason*`, `MessageRole`, `AgentEventType`, `ChatSession`, `ChatMessage`, `AgentEvent` (with `ID int64`), `ImageAttachment`, `AgentRunRequest` (`IsFirstTurn()`, `SystemPromptWithMemory()` matching Java `AgentRunRequest.java:L81-L89` verbatim).
- **FR-003**: `internal/core/model/task.go` MUST define `TaskSource`, `TaskStatus` (8 states), `TaskKind` (`ParseTaskKind`), `TaskPhaseStatus`, `Task` (`Spend decimal.Decimal`, no `Tier`), `TaskPhase`, `TaskRunState`, `TaskOrigin`, `TaskLink`, `AutomationType`, `OverlapPolicy`, `Automation` (no `Tier`), `AutomationRun`, and `LoadZone`/`NormalizeCron`/`NextCron`/`UpcomingCron`/`ParseLocalTime` (`robfig/cron/v3` 5-field + RFC3339 superset + Chinese `apperror.InvalidArg` messages).
- **FR-004**: `internal/core/model/orchestrator.go` MUST define `PlanStatus*`, `SuperAgentState` (`PlanJSON []byte`, no `TrackedJSON`), `WorkStatus*`, `SuperAgentWork`, `SuperAgentWorkEvent`, `EventPriority`, `EventSourceFeishu`/`EventSourceDingTalk`, `EventSource` (`LinkedTo`, purged of 5 legacy columns & `secretary_agent_id`), `InboxEvent`, `InboxTodoStatus`, `InboxTodo`.
- **FR-005**: `internal/core/model/helpers_runtime.go` MUST define `ExtractLinkURLs` (matching `LinkUrls.java:L11-L44`) and thread-safe `TurnTimer` (`NewTurnTimer`, `AttemptStarted`, `AttemptEnded`, `OnEvent`, `Tap`, `TapTools`, `Finish` matching `TurnTimer.java:L19-L134` & `TurnTimerTest.java` with exact 7-stage sum identity).
- **FR-006**: `internal/core/store/{agent,task,event_orchestrator}_store.go` MUST define the remaining 19 tenant-scoped Store interfaces matching `spec_06 §5.2` and `spec_09`/`spec_10` 100% verbatim.
- **FR-007**: `internal/core/spi/{runtime,agent_task,event_mcp}.go` MUST define all runtime, cross-module, IM, and MCP SPIs plus `TapUsage` matching `spec_06 §5.3`.
- **FR-008**: `internal/core/eventbus/events_runtime.go` MUST define the remaining 5 runtime domain event structs matching `spec_06 §5.4`.

## Clarifications Recorded (User Confirmed 2026-11-27)

1. `AgentRunRequest.SystemPromptWithMemory()` follows Java `AgentRunRequest.java:L81-L89` verbatim (`## 你与用户之前的会话\n<mem>\n\n（以上来自你与用户之前的会话：...）`); `spec_06` synced.
2. `TurnTimer` follows Java `TurnTimer.java` / `TurnTimerTest.java` semantics (`firstEvent` captures any event including `SYSTEM`; `firstOutput` includes `TEXT`/`THINKING`/`TOOL_USE`/`RESULT`) and exposes `NewTurnTimer`, `AttemptStarted`, `AttemptEnded`, `OnEvent`, `Tap`, `TapTools`, `Finish`; `spec_06` synced.
3. `AutomationSchedule` retains `spec_06` `ParseLocalTime` (local + RFC3339 superset) and Chinese `apperror.InvalidArg` messages.

## Success Criteria *(mandatory)*

- **SC-001**: `gofmt -l .` zero output, `go vet ./...` zero warnings, `go build ./...` green.
- **SC-002**: `go test -race -cover ./internal/core/... ./internal` passes 100% with ≥ 85% statement coverage across `internal/core/{model,spi,eventbus}` and `internal/arch_test.go` green.
- **SC-003**: Combined with `SA-05`, exact conservation of 38 Store interfaces, 5 Phase-2 SPIs, and 9 domain events with zero deprecated fields and zero Redis/DB/gin/os-exec imports.
