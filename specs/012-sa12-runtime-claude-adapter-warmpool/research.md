# Phase 0 Research: SA-12 Runtime Claude Adapter & WarmPool

## 1. Java Reference Audit & Exact Go Parity

All 3 Java reference sources (`ClaudeCliAgentRunner.java:1-479`, `ClaudeStreamParser.java:1-251`, `ClaudeWarmSessions.java:1-385`) were audited line-by-line against `spec_12` and existing Go L0/L1 code:

| Component | Java Reference | Go Alignment & Improvements |
|---|---|---|
| `StreamParser` | `ClaudeStreamParser.java:28-251` | Exact 5-frame switch (`system/init`, `stream_event`, `user/tool_result`, `assistant` per-`message.id` usage, `result`). Uses `*decimal.Decimal` for `CostUSD` and `TokenUsage.CLICostUSD` (exact match to `spi.StreamParser` and `model.TokenUsage`). Preserves insertion order for `messageUsage` and `modelUsage` aggregation. Truncates `permission_denials` detail > 120 runes to `117 + "..."`. |
| `ClaudeRunner` | `ClaudeCliAgentRunner.java:48-479` | Exact 8-step argv order (`-p`, `--output-format`, `stream-json`, `--include-partial-messages`, `--verbose`, `--model`, `--append-system-prompt`, `--mcp-config`/`--strict-mcp-config`, `--session-id`/`--resume`, `--dangerously-skip-permissions`/`--allowedTools`, `--settings`, `--input-format stream-json` or `-- <prompt>`). Dual credential isolation (`gateway.EnvAssembler.ForClaude` + `0600` `--settings` with opposite Anthropic key blanked out + `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`). Dual self-healing retries (`retryResume` on stderr `"is already in use"`, `retryNewConversation` on `"No conversation found with session ID"` with exact `THINKING` notice & `Memory` re-injection). |
| `ClaudeWarmPool` | `ClaudeWarmSessions.java:48-385` | Upgrades pool key to `warmKey{CompanyID, SessionID}` (Fail-Closed via `tenant.Require(ctx)`) and fingerprint to 9 dimensions (prepending `companyID`, stripping Synapse-OS's own MCP Bearer token via `mcp.TokenIn`). Uses `container/list` + `map[warmKey]*list.Element` O(1) LRU, lock-free `Terminate(closeGrace)` + `Close()`, fixed-point `decimal.Decimal` cost & per-model token delta subtraction (`0.35 - 0.10 == "0.25"`), `obs.Metrics.CLIWarmPoolSize` gauge, `lifecycle.BackgroundGroup` 30s reaper, and `lifecycle.ShutdownManager` `PhaseConnections` hook. |

## 2. Go Concurrency Design for Persistent Warm CLI Processes

1. **Persistent Stdout Reader Channel per `keptClaude`**:
   - Each warm process starts ONE background reader goroutine wrapping `launcher.NewLineScanner(proc.Stdout(), launcher.DefaultScannerMaxLine)` (16 MiB max line) and sending lines into a buffered channel `lines chan scanLine` (closed on EOF).
   - Multi-turn reads NEVER recreate `bufio.Scanner` (preventing cross-turn buffered-byte loss).
   - Inside `kept.turn(ctx, req, sink)`, a `select` on `<-k.lines` and `<-turnCtx.Done()` guarantees immediate unblocking on timeout or caller cancellation, calling `k.closeGraceful(closeGrace)` to kill the process group and drain goroutines cleanly.
2. **Race-Free Alive Tracking & Idempotent Teardown**:
   - A lightweight waiter goroutine invokes `proc.Wait()` once and flips `k.dead.Store(true)`, closing `k.exited` so `k.alive()` (`!k.dead.Load()`) is O(1) and data-race-free.
   - `k.closeGraceful(grace)` uses `sync.Once` to close stdin / `proc.Terminate(grace)` / `proc.Close()` / wait for stdout & stderr drainers outside `p.mu`.
3. **Never Close While Holding `p.mu`**:
   - `putBack`, `reapIdle`, `EvictSession`, and `CloseAll` collect processes to close into a local slice, release `p.mu`, and then run `closeGraceful` outside the mutex (`CloseAll` closes concurrently via `sync.WaitGroup`).
