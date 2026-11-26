package model

import (
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

// Model routing decision attribution constants.
const (
	ChoiceByJudge      = "judge"
	ChoiceByUser       = "user"
	ChoiceByFallback   = "fallback"
	ChoiceByEscalation = "escalation"
	ChoiceByDefault    = "default"
	ChoiceByFixed      = "fixed"
)

var (
	decThree = decimal.NewFromInt(3)
	decFour  = decimal.NewFromInt(4)
)

// TaskModelChoice is an immutable audit row recording how a model was chosen for a task.
type TaskModelChoice struct {
	TaskID     string
	Seq        int
	By         string // judge | user | fallback | escalation | default | fixed
	Difficulty string // easy | medium | hard | ""
	Tier       string // audit-only routing tier label, never a task config column
	Model      string // empty only when By==ChoiceByFixed and all candidates exhausted
	CLI        string
	Judge      string
	Candidates string
	Reasoning  string
	CreatedAt  time.Time
}

// Refused reports whether fixed-model routing explicitly refused execution
// because every configured candidate was unavailable.
func (c TaskModelChoice) Refused() bool {
	return strings.TrimSpace(c.Model) == "" && c.By == ChoiceByFixed
}

// WithSeq returns a copy of c stamped with sequence number seq.
func (c TaskModelChoice) WithSeq(seq int) TaskModelChoice {
	c.Seq = seq
	return c
}

// ModelPriceFact captures USD / 1M token pricing facts from catalog or overrides.
type ModelPriceFact struct {
	Input      decimal.Decimal
	Output     decimal.Decimal
	Released   string // ISO date, e.g. "2026-05-01"
	Source     string // vendor slug or "manual"
	CacheRead  *decimal.Decimal
	CacheWrite *decimal.Decimal
}

// Blended computes the exact 3:1 input/output blended rate: (3*Input + Output) / 4.
func (f ModelPriceFact) Blended() decimal.Decimal {
	return f.Input.Mul(decThree).Add(f.Output).Div(decFour)
}

// ModelPrice represents effective per-1M-token pricing used for cost calculation.
type ModelPrice struct {
	Input      decimal.Decimal
	Output     decimal.Decimal
	CacheRead  *decimal.Decimal
	CacheWrite *decimal.Decimal
	Source     string
}

// ModelCandidate represents a routable model with optional pricing metadata.
type ModelCandidate struct {
	ID         string
	CLI        string
	Input      *decimal.Decimal
	Output     *decimal.Decimal
	CacheRead  *decimal.Decimal
	CacheWrite *decimal.Decimal
	Released   string
	Source     string
	Manual     bool
	ForTasks   bool
}

// Priced reports whether both input and output prices are known.
func (c ModelCandidate) Priced() bool {
	return c.Input != nil && c.Output != nil
}

// Blended returns the exact (3*Input + Output) / 4 rate when Priced() is true.
func (c ModelCandidate) Blended() (decimal.Decimal, bool) {
	if !c.Priced() {
		return decimal.Zero, false
	}
	return c.Input.Mul(decThree).Add(*c.Output).Div(decFour), true
}

// UsageSource identifies the subsystem responsible for token consumption.
const (
	UsageSourceTask        = "task"
	UsageSourceChat        = "chat"
	UsageSourceSuperAgent  = "superagent"
	UsageSourceBackground  = "superagent_background"
	UsageSourceModelChoice = "model_choice"
	UsageSourceMemory      = "memory"
	UsageSourceFileTags    = "file_tags"
	UsageSourceTaskTags    = "task_tags"
)

// TokenUsage captures five-dimensional non-overlapping token counts from a CLI/model turn.
type TokenUsage struct {
	Model        string           `json:"model"`
	Input        int64            `json:"input"`
	CacheRead    int64            `json:"cacheRead"`
	CacheWrite   int64            `json:"cacheWrite"`
	CacheWrite1h int64            `json:"cacheWrite1h"`
	Output       int64            `json:"output"`
	Reasoning    int64            `json:"reasoning"`
	CLICostUSD   *decimal.Decimal `json:"cliCostUsd,omitempty"`
}

// UsageContext attributes a single model call to a user, subsystem, and entity.
type UsageContext struct {
	User      string
	Source    string
	AgentID   string
	TaskID    string
	SessionID string
	CLI       string
}

// UsageRecord persists token usage and fixed-point USD billing (NUMERIC(16,6)).
type UsageRecord struct {
	ID           string
	At           time.Time
	User         string
	Source       string
	AgentID      string
	TaskID       string
	SessionID    string
	CLI          string
	Model        string
	Input        int64
	CacheRead    int64
	CacheWrite   int64
	CacheWrite1h int64
	Output       int64
	Reasoning    int64
	CostUSD      *decimal.Decimal
	CLICostUSD   *decimal.Decimal
}

// Total returns total billed tokens (Input + CacheRead + CacheWrite + Output).
// Reasoning and CacheWrite1h are observational sub-buckets already included in
// their parent buckets and are intentionally not double-counted.
func (r UsageRecord) Total() int64 {
	return r.Input + r.CacheRead + r.CacheWrite + r.Output
}

// ToolTime aggregates invocation count and latency for one tool inside a turn.
type ToolTime struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
	Ms    int64  `json:"ms"`
}

// TurnTiming records 7-stage execution timings and per-tool latency for a turn.
type TurnTiming struct {
	SessionID  string
	MessageID  string
	Label      string
	StartedAt  time.Time
	FinishedAt time.Time
	PrepMs     int64
	StartupMs  int64
	ModelMs    int64
	ToolsMs    int64
	OutputMs   int64
	RetryMs    int64
	SaveMs     int64
	Attempts   int
	Tools      []ToolTime
}

// TotalMs returns the elapsed wall-clock milliseconds of the turn.
func (t TurnTiming) TotalMs() int64 {
	return t.FinishedAt.Sub(t.StartedAt).Milliseconds()
}
