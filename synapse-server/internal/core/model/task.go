package model

import (
	"strings"
	"time"

	"github.com/Karlsk/synapse-os/internal/core/apperror"
	"github.com/robfig/cron/v3"
	"github.com/shopspring/decimal"
)

// TaskSource records where a Task originated.
type TaskSource string

const (
	TaskSourceWebChat    TaskSource = "WEB_CHAT"
	TaskSourceTaskForm   TaskSource = "TASK_FORM"
	TaskSourceAutomation TaskSource = "AUTOMATION"
	TaskSourceInbox      TaskSource = "INBOX"
)

// TaskStatus represents the 8 lifecycle states of a Task.
type TaskStatus string

const (
	TaskStatusPending           TaskStatus = "PENDING"
	TaskStatusRunning           TaskStatus = "RUNNING"
	TaskStatusNeedsConfirmation TaskStatus = "NEEDS_CONFIRMATION"
	TaskStatusWaiting           TaskStatus = "WAITING"
	TaskStatusDone              TaskStatus = "DONE"
	TaskStatusError             TaskStatus = "ERROR"
	TaskStatusStopped           TaskStatus = "STOPPED"
	TaskStatusDeleted           TaskStatus = "DELETED"
)

// TaskKind selects the execution workflow for a Task.
type TaskKind string

const (
	TaskKindCoding  TaskKind = "coding"
	TaskKindGeneral TaskKind = "general"
	TaskKindComplex TaskKind = "complex"
)

// ParseTaskKind normalizes s into a TaskKind, defaulting to TaskKindGeneral.
func ParseTaskKind(s string) TaskKind {
	switch TaskKind(strings.ToLower(strings.TrimSpace(s))) {
	case TaskKindCoding:
		return TaskKindCoding
	case TaskKindComplex:
		return TaskKindComplex
	default:
		return TaskKindGeneral
	}
}

// TaskPhaseStatus tracks progress of an individual coding/complex task phase.
type TaskPhaseStatus string

const (
	TaskPhasePending TaskPhaseStatus = "PENDING"
	TaskPhaseRunning TaskPhaseStatus = "RUNNING"
	TaskPhaseDone    TaskPhaseStatus = "DONE"
)

// Task represents an asynchronous background task executed by an agent runner.
// V1 removes the deprecated Tier column and uses decimal.Decimal for Spend.
type Task struct {
	ID           string
	Title        string
	Brief        string
	Source       TaskSource
	Repo         string
	Branch       string
	Flow         TaskKind
	Status       TaskStatus
	Progress     int // 0..100
	Spend        decimal.Decimal
	Model        string
	AgentType    AgentType
	WorkspaceDir string
	CreatedBy    string
	Error        string
	CreatedAt    time.Time
	StartedAt    *time.Time
	FinishedAt   *time.Time
	UpdatedAt    time.Time
}

// TaskPhase represents one stage inside a structured task workflow (stored as JSONB).
type TaskPhase struct {
	Key      string          `json:"key"`
	Name     string          `json:"name"`
	Status   TaskPhaseStatus `json:"status"`
	Content  string          `json:"content,omitempty"`
	Evidence string          `json:"evidence,omitempty"`
}

// TaskRunState tracks CLI session resumption and failure/attempt counters for a Task.
type TaskRunState struct {
	TaskID         string
	AgentSessionID string
	FailureCount   int
	AttemptCount   int
	UpdatedAt      time.Time
}

// TaskOrigin links a Task back to the Agent, session, and message that spawned it.
type TaskOrigin struct {
	TaskID    string
	AgentID   string
	SessionID string
	MessageID string
}

// TaskLink records parent/child decomposition and follow-up continuation lineage.
type TaskLink struct {
	TaskID        string
	ParentID      string
	ContinuesFrom string
	CreatedAt     time.Time
}

// AutomationType classifies scheduled and webhook-triggered automations.
type AutomationType string

const (
	AutomationRecurring AutomationType = "RECURRING"
	AutomationOnce      AutomationType = "ONCE"
	AutomationAPI       AutomationType = "API"
)

// OverlapPolicy controls behavior when an automation fires while a prior run is active.
type OverlapPolicy string

const (
	OverlapSkip     OverlapPolicy = "SKIP"
	OverlapParallel OverlapPolicy = "PARALLEL"
)

// Automation represents a recurring, one-time, or webhook-triggered automation rule.
// V1 removes the deprecated Tier field.
type Automation struct {
	ID           string
	Name         string
	Prompt       string
	Type         AutomationType
	Cron         string
	RunAt        *time.Time
	Timezone     string
	Model        string
	Overlap      OverlapPolicy
	Enabled      bool
	Source       string // manual | chat
	Owner        string
	APITokenHash string `json:"-"`
	NextRunAt    *time.Time
	LastRunAt    *time.Time
	LastTaskID   string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// AutomationRun records a single firing or skip event of an Automation.
type AutomationRun struct {
	ID            string
	AutomationID  string
	Trigger       string // schedule | api | manual
	TaskID        string
	SkippedReason string
	FiredAt       time.Time
}

var cronParser = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)

// LoadZone resolves an IANA timezone name, defaulting blank input to Asia/Shanghai.
func LoadZone(tz string) (*time.Location, error) {
	s := strings.TrimSpace(tz)
	if s == "" {
		s = "Asia/Shanghai"
	}
	loc, err := time.LoadLocation(s)
	if err != nil {
		return nil, apperror.InvalidArg("无效的时区: " + s)
	}
	return loc, nil
}

func parseFiveFieldCron(raw string) (string, cron.Schedule, error) {
	fields := strings.Fields(strings.TrimSpace(raw))
	if len(fields) != 5 {
		return "", nil, apperror.InvalidArg("Cron 表达式必须为 5 段（分 时 日 月 周）")
	}
	norm := strings.Join(fields, " ")
	sched, err := cronParser.Parse(norm)
	if err != nil {
		return "", nil, apperror.InvalidArg("无效的 Cron 表达式: " + err.Error())
	}
	return norm, sched, nil
}

// NormalizeCron validates a standard 5-field Cron expression (minute hour dom month dow)
// and returns it normalized with single spaces.
func NormalizeCron(raw string) (string, error) {
	norm, _, err := parseFiveFieldCron(raw)
	return norm, err
}

// NextCron computes the next firing instant strictly after after in timezone tz,
// preserving wall-clock time across DST transitions and returning UTC.
func NextCron(expr, tz string, after time.Time) (*time.Time, error) {
	_, sched, err := parseFiveFieldCron(expr)
	if err != nil {
		return nil, err
	}
	loc, err := LoadZone(tz)
	if err != nil {
		return nil, err
	}
	next := sched.Next(after.In(loc))
	if next.IsZero() {
		return nil, nil
	}
	u := next.UTC()
	return &u, nil
}

// UpcomingCron computes up to count consecutive future firing instants in UTC.
func UpcomingCron(expr, tz string, after time.Time, count int) ([]time.Time, error) {
	if count <= 0 {
		return []time.Time{}, nil
	}
	_, sched, err := parseFiveFieldCron(expr)
	if err != nil {
		return nil, err
	}
	loc, err := LoadZone(tz)
	if err != nil {
		return nil, err
	}
	out := make([]time.Time, 0, count)
	cur := after.In(loc)
	for range count {
		cur = sched.Next(cur)
		if cur.IsZero() {
			break
		}
		out = append(out, cur.UTC())
	}
	return out, nil
}

// ParseLocalTime parses a wall-clock timestamp in tz (or an explicit RFC3339 timestamp)
// and returns the instant in UTC.
func ParseLocalTime(raw, tz string) (time.Time, error) {
	loc, err := LoadZone(tz)
	if err != nil {
		return time.Time{}, err
	}
	s := strings.TrimSpace(raw)
	for _, layout := range []string{"2006-01-02T15:04:05", "2006-01-02T15:04", time.RFC3339} {
		if t, err := time.ParseInLocation(layout, s, loc); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, apperror.InvalidArg("无法解析执行时间: " + raw)
}
