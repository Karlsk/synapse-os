# Research & Conflict Resolution Notes: SA-06

## 1. Dependencies Verified
- `github.com/robfig/cron/v3 v3.0.1` and `github.com/shopspring/decimal v1.6.0` are already pinned in `synapse-server/go.mod`. Zero new dependencies required.

## 2. Java Reference Audit & Approved Resolutions
- Audited `AgentRunRequest.java`, `AgentType.java`, `AutomationSchedule.java`, `LinkUrls.java`, `TurnTimer.java`, `TurnTimerTest.java`, `EventSource.java`, `UsageRecorder.java`.
- Resolved 3 Spec-vs-Java conflicts with explicit user confirmation:
  1. `AgentRunRequest.SystemPromptWithMemory()` uses verbatim Java `AgentRunRequest.java:L81-L89` prompt heading and grounding disclaimer (`spec_06` updated).
  2. `TurnTimer` matches Java `TurnTimer.java` & `TurnTimerTest.java` (`firstEvent` includes `SYSTEM`, `firstOutput` includes `RESULT`) and exposes `NewTurnTimer`, `AttemptStarted`, `AttemptEnded`, `OnEvent`, `Tap`, `TapTools`, `Finish` (`spec_06` updated).
  3. `AutomationSchedule` keeps `spec_06`'s RFC3339 superset and Chinese `apperror.InvalidArg` messages.
- Verified all 19 Store interfaces match `spec_09` (14 Stores) and `spec_10` (5 Stores) verbatim.
