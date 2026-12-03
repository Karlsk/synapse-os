# Data Model & Runtime State: SA-12

SA-12 introduces **zero PostgreSQL tables or SQL migrations** and **zero Redis dependencies**.

## 1. `ClaudeWarmPool` In-Memory State

Protected by `sync.Mutex`:
- `lru *list.List`: doubly linked list of `*keptClaude` ordered MRU (front) → LRU (back).
- `byKey map[warmKey]*list.Element`: O(1) lookup by `warmKey{CompanyID, SessionID}`.
- `inFlight map[*keptClaude]struct{}`: active warm processes currently executing a turn (tracked so `CloseAll()` also tears down in-flight warm processes on shutdown).
- `closed bool`: blocks new checkouts/warmups after `CloseAll()`.

Per-process `*keptClaude` state:
- `key warmKey`, `fingerprint string` (64-hex SHA-256 of 9 dimensions; no plaintext keys retained), `standingToken string`
- `proc spi.ProcessHandle`, `lines <-chan scanLine`, `stderrTail *launcher.RollingTail`
- `conversation string` (cached Claude `session_id` emitted immediately on warm reuse)
- `reportedCost decimal.Decimal` and `reported map[string]model.TokenUsage` (cumulative totals for per-turn delta subtraction)
- `lastUsed time.Time`, `dead atomic.Bool`, `closeOnce sync.Once`

## 2. Mounted OS Temp Files (Managed by `spi.ProcessLauncher`)

- `superagent-settings-*.json` (`Mode: 0o600`): `{"enableArtifact": false, "env": {"ANTHROPIC_API_KEY": "...", "ANTHROPIC_AUTH_TOKEN": "...", "ANTHROPIC_BASE_URL": "..."}}`
- `superagent-mcp-*.json` (`Mode: 0o600`): per-turn or warm-standing `--mcp-config` JSON
- Lifecycle: automatically removed by `ProcessHandle.Close()` (cold turn end, warm eviction/idle reap/broken/shutdown).
