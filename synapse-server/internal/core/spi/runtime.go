package spi

import (
	"context"
	"fmt"
	"io"
	"log/slog"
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
	Content []byte      `json:"-"`
	Mode    os.FileMode // enforced 0600
}

// String redacts Content so temp file secrets never leak in logs.
func (f TempFileSpec) String() string {
	return fmt.Sprintf("TempFileSpec{key=%q, prefix=%q, suffix=%q, content=<redacted>, mode=%04o}", f.Key, f.Prefix, f.Suffix, f.Mode)
}
func (f TempFileSpec) GoString() string { return f.String() }
func (f TempFileSpec) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("key", f.Key),
		slog.String("prefix", f.Prefix),
		slog.String("suffix", f.Suffix),
		slog.String("content", "<redacted>"),
	)
}

// ProcessSpec defines an isolated command invocation executed via ProcessLauncher.
type ProcessSpec struct {
	CompanyID     string
	OwnerUserID   string
	Command       string
	Args          []string
	WorkDir       string
	Env           map[string]string `json:"-"`
	StripEnvKeys  []string
	MountFiles    []TempFileSpec `json:"-"`
	MergeStderr   bool           // merge child stderr into stdout pipe
	DiscardStderr bool           // discard child stderr when MergeStderr is false
}

// String redacts Env and MountFiles so child credentials never leak in logs.
func (s ProcessSpec) String() string {
	return fmt.Sprintf("ProcessSpec{companyID=%q, ownerUserID=%q, command=%q, workDir=%q, env=<redacted>, mountFiles=%d}", s.CompanyID, s.OwnerUserID, s.Command, s.WorkDir, len(s.MountFiles))
}
func (s ProcessSpec) GoString() string { return s.String() }
func (s ProcessSpec) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("company_id", s.CompanyID),
		slog.String("owner_user_id", s.OwnerUserID),
		slog.String("command", s.Command),
		slog.String("work_dir", s.WorkDir),
		slog.String("env", "<redacted>"),
		slog.Int("mount_files", len(s.MountFiles)),
	)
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
// It snapshots uctx at wrap time, strips caller cancellation so final turn usage
// is persisted even on disconnect, and logs recording errors instead of dropping them.
func TapUsage(ctx context.Context, rec UsageRecorder, uctx *model.UsageContext, next EventSink) EventSink {
	var snapshot model.UsageContext
	hasCtx := uctx != nil
	if hasCtx {
		snapshot = *uctx
	}
	return func(ev model.AgentEvent) {
		if ev.Type == model.EventTokens {
			if rec != nil && hasCtx {
				recCtx := ctx
				if recCtx == nil {
					recCtx = context.Background()
				}
				recCtx = context.WithoutCancel(recCtx)
				if _, err := rec.Record(recCtx, snapshot, ev.Payload); err != nil {
					slog.WarnContext(recCtx, "usage record failed",
						"source", snapshot.Source,
						"session_id", snapshot.SessionID,
						"cli", snapshot.CLI,
						"err", err,
					)
				}
			}
			return
		}
		if next != nil {
			next(ev)
		}
	}
}
