# Tasks: SA-06 Runtime, Agent Chat, Task Automation, IM Inbox & Orchestrator Contracts

**Input**: Design documents from `/specs/006-sa06-core-domain-runtime-agent-task/` and frozen PR Spec `docs/SuperAgent-Go/DDD/L1/spec_06_core_domain_runtime_agent_task_contracts.md`

**Tests**: Strict TDD (RED -> GREEN -> REFACTOR) under `-race -cover` (≥ 85% coverage) + `internal/arch_test.go`.

---

## Phase 1: Setup & Baseline

- [X] T001 Verify `synapse-server/go.mod` pins `github.com/robfig/cron/v3` and `github.com/shopspring/decimal` with zero Redis/ClickHouse/GORM entries

---

## Phase 2: User Story 1 - Agent & Chat/Runtime Models (`§6 T1`)

### Tests (TDD RED First) ⚠️

- [X] T002 [P] [US1] Write TDD RED unit tests for `Agent`/`Agent.IsSuper()`, `AgentType`/`CLIName()`/`ParseAgentType`, `AgentRunRequest.IsFirstTurn()`/`SystemPromptWithMemory()` (verbatim Java prompt), and reflection checks verifying zero deprecated `Character`/`CharacterKey`/`Tier` fields in `synapse-server/internal/core/model/agent_test.go` and `synapse-server/internal/core/model/chat_test.go`

### Implementation (GREEN → REFACTOR)

- [X] T003 [P] [US1] Implement `AgentStatus`, `AgentKind`, `Agent`, `AgentMember`, `AgentInviteStatus`, `AgentInvite`, `AgentMemoryState`, and `AgentLogEntry` in `synapse-server/internal/core/model/agent.go`
- [X] T004 [P] [US1] Implement `AgentType`, `ParseAgentType`, `SessionStatus`, `SessionReason*`, `MessageRole`, `AgentEventType`, `ChatSession`, `ChatMessage`, `AgentEvent` (with `ID int64`), `ImageAttachment`, and `AgentRunRequest` (`IsFirstTurn`, verbatim Java `SystemPromptWithMemory`) in `synapse-server/internal/core/model/chat.go`

---

## Phase 3: User Story 2 - Task, Automation & DST-Safe 5-Field Cron (`§6 T2`)

### Tests (TDD RED First) ⚠️

- [X] T005 [P] [US2] Write TDD RED unit tests for `ParseTaskKind`, 8 `TaskStatus` constants, zero `Tier` reflection check on `Task`/`Automation`, 5-field `NormalizeCron` (rejecting 6-field/invalid), `LoadZone` (default `Asia/Shanghai` + invalid error), `America/New_York` DST transitions, strictly increasing `UpcomingCron`, and `ParseLocalTime` (local + RFC3339) in `synapse-server/internal/core/model/task_test.go`

### Implementation (GREEN → REFACTOR)

- [X] T006 [US2] Implement `TaskSource`, `TaskStatus`, `TaskKind`, `ParseTaskKind`, `TaskPhaseStatus`, `Task`, `TaskPhase`, `TaskRunState`, `TaskOrigin`, `TaskLink`, `AutomationType`, `OverlapPolicy`, `Automation`, `AutomationRun`, `LoadZone`, `NormalizeCron`, `NextCron`, `UpcomingCron`, and `ParseLocalTime` in `synapse-server/internal/core/model/task.go`

---

## Phase 4: User Story 3 - Orchestrator/Inbox Models, `ExtractLinkURLs` & `TurnTimer` (`§6 T3`)

### Tests (TDD RED First) ⚠️

- [X] T007 [P] [US3] Write TDD RED unit tests for `EventSource.LinkedTo`, purged legacy field reflection checks on `SuperAgentState`/`EventSource`, `ExtractLinkURLs` (Wikipedia balanced parens, trailing punctuation strip, CJK stop, dedup), and `TurnTimer` (1:1 `TurnTimerTest.java` 2-attempt retry 700ms + `Bash` aggregation sorted by `Ms DESC` + 7-stage exact sum identity + 0-attempt all-prep + concurrent `-race` safety) in `synapse-server/internal/core/model/orchestrator_test.go` and `synapse-server/internal/core/model/helpers_runtime_test.go`

### Implementation (GREEN → REFACTOR)

- [X] T008 [P] [US3] Implement `PlanStatus*`, `SuperAgentState`, `WorkStatus*`, `SuperAgentWork`, `SuperAgentWorkEvent`, `EventPriority`, `EventSourceFeishu`/`EventSourceDingTalk`, `EventSource` (`LinkedTo`), `InboxEvent`, `InboxTodoStatus`, and `InboxTodo` in `synapse-server/internal/core/model/orchestrator.go`
- [X] T009 [P] [US3] Implement `ExtractLinkURLs` (matching `LinkUrls.java`) and thread-safe `TurnTimer` (`NewTurnTimer`, `AttemptStarted`, `AttemptEnded`, `OnEvent`, `Tap`, `TapTools`, `Finish` matching `TurnTimer.java` & `TurnTimerTest.java`) in `synapse-server/internal/core/model/helpers_runtime.go`

---

## Phase 5: User Story 4 - Remaining 19 Store Interfaces, Runtime/MCP/IM SPIs & 5 Runtime Events (`§6 T4, T5`)

### Tests (TDD RED First) ⚠️

- [X] T010 [P] [US4] Write TDD RED unit tests verifying `spi.TapUsage` intercepts `EventTokens` without calling `next` while passing non-token events through, compile-time assertions for all 19 Store interfaces & all SPI interfaces, and `eventbus.Bus` sync/async roundtrips for all 5 runtime events in `synapse-server/internal/core/spi/runtime_event_test.go`

### Implementation (GREEN → REFACTOR)

- [X] T011 [P] [US4] Implement the remaining 19 tenant-scoped Store interfaces verbatim from `spec_06 §5.2` across `synapse-server/internal/core/store/{agent_store,task_store,event_orchestrator_store}.go`
- [X] T012 [P] [US4] Implement runtime, agent/task, IM, and MCP SPIs + `TapUsage` verbatim from `spec_06 §5.3` across `synapse-server/internal/core/spi/{runtime,agent_task,event_mcp}.go`
- [X] T013 [P] [US4] Implement the 5 runtime domain events (`TaskStatusChanged`, `PlanChanged`, `InboxTodoChanged`, `AgentShared`, `InboxNotifyRequested`) in `synapse-server/internal/core/eventbus/events_runtime.go`

---

## Phase 6: Documentation Sync & Hard Verification Gates (`§6 T6`, `§7`, `§9`)

- [X] T014 [P] Update `docs/SuperAgent-Go/DDD/README.md` board row for `SA-06` to `已实施（待提交）` and update `synapse-server/README.md` if needed
- [X] T015 Run full hard quality gates in `synapse-server/`: `gofmt -l .` (zero output), `go vet ./...`, `go build ./...`, `go test -race -count=1 -cover ./internal/core/... ./internal` (verify ≥ 85% coverage + `arch_test.go` pass), and `go test -race -count=1 ./...` (full regression)
