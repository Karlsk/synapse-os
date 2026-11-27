# Data Model & Store Conservation Ledger: SA-06

## 1. Domain Models (`internal/core/model`)
- `agent.go`: `AgentStatus`, `AgentKind`, `Agent` (`IsSuper()`), `AgentMember`, `AgentInviteStatus`, `AgentInvite`, `AgentMemoryState`, `AgentLogEntry`.
- `chat.go`: `AgentType` (`CLIName()`, `ParseAgentType`), `SessionStatus`, `SessionReason*`, `MessageRole`, `AgentEventType`, `ChatSession`, `ChatMessage`, `AgentEvent` (`ID int64`), `ImageAttachment`, `AgentRunRequest` (`IsFirstTurn()`, `SystemPromptWithMemory()`).
- `task.go`: `TaskSource`, `TaskStatus` (8 states), `TaskKind` (`ParseTaskKind`), `TaskPhaseStatus`, `Task`, `TaskPhase`, `TaskRunState`, `TaskOrigin`, `TaskLink`, `AutomationType`, `OverlapPolicy`, `Automation`, `AutomationRun`, `LoadZone`, `NormalizeCron`, `NextCron`, `UpcomingCron`, `ParseLocalTime`.
- `orchestrator.go`: `PlanStatus*`, `SuperAgentState`, `WorkStatus*`, `SuperAgentWork`, `SuperAgentWorkEvent`, `EventPriority`, `EventSourceFeishu`/`EventSourceDingTalk`, `EventSource` (`LinkedTo`), `InboxEvent`, `InboxTodoStatus`, `InboxTodo`.
- `helpers_runtime.go`: `ExtractLinkURLs`, `TurnTimer` (`NewTurnTimer`, `AttemptStarted`, `AttemptEnded`, `OnEvent`, `Tap`, `TapTools`, `Finish`).

## 2. Full 38-Store & 9-Event Conservation
- `SA-05` (19 Stores + 4 Events) + `SA-06` (19 Tenant Stores + 5 Events) = **38 Stores (2 Global + 36 Tenant) + 9 Events**.
