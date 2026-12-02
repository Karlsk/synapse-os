package spi

import (
	"context"
	"io"
	"os"
	"time"

	"github.com/Karlsk/synapse-os/internal/core/model"
	"github.com/shopspring/decimal"
)

// TempFileSpec describes a temporary file mounted with 0600 permissions for a
// launched process and referenced via ${mount:<Key>} in Args.
type TempFileSpec struct {
	Key     string
	Prefix  string
	Suffix  string
	Content []byte
	Mode    os.FileMode // enforced 0600
}

// ProcessSpec defines an isolated command invocation executed via ProcessLauncher.
type ProcessSpec struct {
	CompanyID     string
	OwnerUserID   string
	Command       string
	Args          []string
	WorkDir       string
	Env           map[string]string
	StripEnvKeys  []string
	MountFiles    []TempFileSpec
	MergeStderr   bool // merge child stderr into stdout pipe
	DiscardStderr bool // discard child stderr when MergeStderr is false
}

// ProcessHandle manages stdio streams and graceful/forced process-group teardown.
type ProcessHandle interface {
	Stdin() io.WriteCloser
	Stdout() io.ReadCloser
	Stderr() io.ReadCloser
	Wait() (exitCode int, err error)
	Terminate(grace time.Duration) error
	Kill() error
	Close() error
}

// ProcessLauncher abstracts subprocess and sandbox execution
// (V1: LocalLauncher; V2: Docker/gVisor/Kata/Worker).
type ProcessLauncher interface {
	Mode() string // "local" | "docker" | "gvisor" | "kata" | "worker"
	Start(ctx context.Context, spec ProcessSpec) (ProcessHandle, error)
}

// EventSink receives streaming agent events emitted during a runner turn.
type EventSink func(ev model.AgentEvent)

// RunnerCapabilities declares optional features supported by an AgentRunner.
type RunnerCapabilities struct {
	Type            model.AgentType
	SupportImages   bool
	SupportStdioMCP bool
	SupportWarmPool bool
	Maturity        string // "ga" | "beta" | "experimental"
}

// AgentRunner drives one CLI runtime engine (V1 GA: Claude Code, Codex).
type AgentRunner interface {
	Type() model.AgentType
	Capabilities() RunnerCapabilities
	Run(ctx context.Context, req model.AgentRunRequest, sink EventSink) error
	RunChat(ctx context.Context, req model.AgentRunRequest, sink EventSink) error
}

// StreamParser incrementally parses stdout JSONL lines emitted by a CLI runner.
type StreamParser interface {
	ParseLine(line []byte) ([]model.AgentEvent, error)
	Finish() []model.AgentEvent
	Usage(fallbackModel string) (tokens []model.TokenUsage, cliCostUSD *decimal.Decimal)
}

// TapUsage wraps next so EventTokens events are intercepted and recorded via
// rec without ever being forwarded downstream (matching UsageRecorder.java:L18-L28).
func TapUsage(ctx context.Context, rec UsageRecorder, uctx *model.UsageContext, next EventSink) EventSink {
	return func(ev model.AgentEvent) {
		if ev.Type == model.EventTokens {
			if rec != nil && uctx != nil {
				_, _ = rec.Record(ctx, *uctx, ev.Payload)
			}
			return
		}
		if next != nil {
			next(ev)
		}
	}
}
