# Frozen Contracts: SA-13 (`internal/runtime/codex`)

Exact alignment with `docs/SuperAgent-Go/DDD/L1/spec_13_runtime_codex_adapter.md` §4:

## Exported Symbols (`package codex`)

- Constants:
  - `DefaultCommand = "codex"`
  - `DefaultTimeout = 600 * time.Second`
  - `ReasoningDefault ReasoningEffort = ""`
  - `ReasoningLow ReasoningEffort = "low"`
  - `ReasoningMedium ReasoningEffort = "medium"`
  - `ReasoningHigh ReasoningEffort = "high"`
  - `ReasoningXHigh ReasoningEffort = "xhigh"`
- Types & Constructors:
  - `type ReasoningEffort string`
  - `type Config struct { Command string; Timeout time.Duration; DefaultReasoningEffort ReasoningEffort }`
  - `type CodexRunner struct { ... }` (compile-time `var _ spi.AgentRunner = (*CodexRunner)(nil)`)
  - `func NewCodexRunner(cfg Config, l spi.ProcessLauncher, envPrep *gateway.EnvAssembler, logger *slog.Logger) *CodexRunner`
  - `func (r *CodexRunner) Type() model.AgentType`
  - `func (r *CodexRunner) Capabilities() spi.RunnerCapabilities`
  - `func (r *CodexRunner) Run(ctx context.Context, req model.AgentRunRequest, sink spi.EventSink) error`
  - `func (r *CodexRunner) RunChat(ctx context.Context, req model.AgentRunRequest, sink spi.EventSink) error`
  - `type MCPServerSpec struct { Name, URL, Token string }`
  - `func (s MCPServerSpec) TokenEnvVar() string`
  - `func ParseHTTPMCPServers(mcpConfig string) []MCPServerSpec`
  - `func BuildPrompt(req model.AgentRunRequest, freshThread bool) string`
  - `type StreamParser struct { ... }` (compile-time `var _ spi.StreamParser = (*StreamParser)(nil)`)
  - `func NewStreamParser() *StreamParser`
  - `func (p *StreamParser) ParseLine(line []byte) ([]model.AgentEvent, error)`
  - `func (p *StreamParser) Finish() []model.AgentEvent`
  - `func (p *StreamParser) Usage(fallbackModel string) ([]model.TokenUsage, *decimal.Decimal)`
  - `func (p *StreamParser) ThreadID() string`
  - `func (p *StreamParser) Finished() bool`

## Error Messages (Exact Verbatim)

- Invalid model (`-` prefix): `"Invalid model name: <model>"`
- Invalid reasoning effort: `"Invalid reasoning effort: <value>"`
- Start failure: `"Failed to start codex: <err>"`
- Turn timeout: `"Codex timed out after <N>s"`
- Non-zero exit without finish/cancel: `"codex exited with code <code>: <stderrTail<=400>"`
- `turn.failed` default: `"Codex turn failed"`
- Top-level `error` default: `"Codex error"`
