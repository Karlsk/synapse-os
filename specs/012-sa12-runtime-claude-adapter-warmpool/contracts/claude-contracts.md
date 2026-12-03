# Frozen Contracts: SA-12 Runtime Claude Adapter & WarmPool

Verbatim alignment with `docs/SuperAgent-Go/DDD/L1/spec_12_runtime_claude_adapter_warmpool.md` §4.

## 1. Package `internal/runtime/claude`

```go
package claude

const (
	DefaultCommand      = "claude"
	DefaultTimeout      = 600 * time.Second
	DefaultWarmIdle     = 10 * time.Minute
	DefaultWarmMax      = 20
	DefaultReapInterval = 30 * time.Second
	DefaultCloseGrace   = 2 * time.Second
)

type Config struct {
	Command      string
	Timeout      time.Duration
	WarmEnabled  bool
	WarmIdle     time.Duration
	WarmMax      int
	ReapInterval time.Duration
	CloseGrace   time.Duration
}

type ClaudeRunner struct { /* cfg, launcher, grants, envPrep, logger, metrics, warm */ }

func NewClaudeRunner(
	cfg Config,
	l spi.ProcessLauncher,
	grants *mcp.McpGrants,
	envPrep *gateway.EnvAssembler,
	logger *slog.Logger,
	metrics *obs.Metrics,
	bgGroup *lifecycle.BackgroundGroup,
) *ClaudeRunner

func (r *ClaudeRunner) Type() model.AgentType
func (r *ClaudeRunner) Capabilities() spi.RunnerCapabilities
func (r *ClaudeRunner) Run(ctx context.Context, req model.AgentRunRequest, sink spi.EventSink) error
func (r *ClaudeRunner) RunChat(ctx context.Context, req model.AgentRunRequest, sink spi.EventSink) error
func (r *ClaudeRunner) WarmPool() *ClaudeWarmPool
func (r *ClaudeRunner) Close() error

type ParsedEvent struct {
	Type              model.AgentEventType
	Payload           string
	CostUSD           *decimal.Decimal
	PermissionDenials []string
	Tokens            []model.TokenUsage
}

type StreamParser struct { /* messageUsage, messageModel, messageOrder, resultSeen, lastTokens, lastCost */ }

func NewStreamParser() *StreamParser
func (p *StreamParser) Parse(line []byte) (*ParsedEvent, bool)
func (p *StreamParser) ParseLine(line []byte) ([]model.AgentEvent, error)
func (p *StreamParser) Finish() []model.AgentEvent
func (p *StreamParser) Usage(fallbackModel string) ([]model.TokenUsage, *decimal.Decimal)
func (p *StreamParser) UnreportedTokens() []model.TokenUsage

type WarmPoolStats struct {
	IdleCount int
	InFlight  int
	MaxSize   int
}

type ClaudeWarmPool struct { /* ... */ }

func NewWarmPool(r *ClaudeRunner, grants *mcp.McpGrants, cfg Config, logger *slog.Logger, metrics *obs.Metrics) *ClaudeWarmPool
func (p *ClaudeWarmPool) RegisterLifecycle(bgGroup *lifecycle.BackgroundGroup)
func (p *ClaudeWarmPool) RegisterShutdown(sm *lifecycle.ShutdownManager)
func (p *ClaudeWarmPool) Warmup(ctx context.Context, req model.AgentRunRequest) error
func (p *ClaudeWarmPool) Run(ctx context.Context, req model.AgentRunRequest, sink spi.EventSink) bool
func (p *ClaudeWarmPool) EvictSession(companyID, sessionID string)
func (p *ClaudeWarmPool) CloseAll()
func (p *ClaudeWarmPool) Stats() WarmPoolStats
```

## 2. Exact Error & Notice Strings (`spec_12` §4.3)

| Scenario | Event / Return | Exact String |
|---|---|---|
| Image file unreadable | `EventError` | `"Cannot read attached image: <err>"` |
| Settings JSON error | `EventError` (abort) | `"Cannot prepare the run's settings: <err>"` |
| Process start failure | `EventError` | `"Failed to start agent: <err>"` |
| Turn timeout | `EventError` + kill | `"Agent timed out after <N>s"` |
| Resume missing conversation | `EventThinking` + retry new | `"Previous conversation for this session was not found; continuing in a new conversation (same session id, same workspace — earlier context is not available)."` |
| Cold non-zero exit | `EventError` | `"claude exited with code <code>[: <stderrTail>]"` |
| Warm mid-turn exit (`outcomeBroken`) | `EventError` | `"claude exited before finishing[: <stderrTail>]"` |
| Permission denial | `EventToolResult` | `"Permission denied: <denial>"` |
| `Warmup` after pool closed | `apperror.Conflict` | `"claude warm pool is closed"` |
