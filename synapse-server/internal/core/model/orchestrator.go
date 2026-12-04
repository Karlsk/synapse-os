package model

import "time"

// SuperAgent plan approval status constants.
const (
	PlanStatusProposed = "proposed"
	PlanStatusApproved = "approved"
)

// SuperAgentState stores per-employee SuperAgent orchestration cursor and active plan.
// V1 removes the deprecated TrackedJSON column.
type SuperAgentState struct {
	Owner          string
	AgentID        string
	ProcessedUntil *time.Time
	PlanID         string
	PlanStatus     string
	PlanJSON       []byte // PG17 JSONB (nil when empty)
	UpdatedAt      time.Time
}

// SuperAgent work ledger status constants.
const (
	WorkStatusRunning           = "running"
	WorkStatusNeedsConfirmation = "needs_confirmation"
	WorkStatusDone              = "done"
	WorkStatusError             = "error"
	WorkStatusStopped           = "stopped"
	WorkStatusDeleted           = "deleted"
)

// SuperAgentWork tracks one task delegated by an employee's personal SuperAgent.
type SuperAgentWork struct {
	TaskID     string
	Owner      string
	PlanID     string
	Title      string
	MemberID   string
	MemberName string
	Status     string
	Summary    string
	AssignedAt time.Time
	FinishedAt *time.Time
	UpdatedAt  time.Time
	MessageID  string
}

// SuperAgentWorkEvent records one timeline transition for a SuperAgentWork entry.
type SuperAgentWorkEvent struct {
	ID     string
	TaskID string
	Owner  string
	Kind   string // assigned | needs_confirmation | replied | done | error | stopped | deleted
	Detail string
	At     time.Time
}

// EventPriority classifies triaged IM inbox messages.
type EventPriority string

const (
	PriorityP0     EventPriority = "P0"
	PriorityP1     EventPriority = "P1"
	PriorityP2     EventPriority = "P2"
	PriorityIgnore EventPriority = "IGNORE"
)

// Enterprise IM event source types supported in V1.
const (
	EventSourceFeishu   = "feishu"
	EventSourceDingTalk = "dingtalk"
)

// EventSource stores an employee's IM identity binding and digest schedule.
// V1 purges the 5 legacy unused columns and secretary_agent_id.
type EventSource struct {
	Owner           string
	Type            string // feishu | dingtalk
	AppID           string
	Enabled         bool
	OwnerExternalID string
	BindCode        string `json:"-"`
	DigestTime      string // HH:mm
	Timezone        string // IANA TZ
	LastDigestDate  string // YYYY-MM-DD (empty if never sent)
	LastHourlyAt    *time.Time
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// LinkedTo reports whether the employee's IM identity is bound under currentAppID.
func (s EventSource) LinkedTo(currentAppID string) bool {
	return s.OwnerExternalID != "" && currentAppID != "" && s.AppID == currentAppID
}

// InboxEvent stores a deduplicated IM event received for triage and processing.
type InboxEvent struct {
	ID           string
	Owner        string
	Source       string
	ExternalID   string
	ChatID       string
	ChatName     string
	ChatType     string // p2p | group
	ThreadID     string
	SenderID     string
	SenderName   string
	Text         string
	MentionsMe   bool
	Raw          string
	Priority     EventPriority
	TriageReason string
	Processed    bool
	Handling     string // delivered | notified | todo | task | read | ignored
	OccurredAt   *time.Time
	ReceivedAt   time.Time
	UpdatedAt    time.Time
}

// InboxTodoStatus tracks the lifecycle state of an extracted InboxTodo item.
type InboxTodoStatus string

const (
	TodoOpen      InboxTodoStatus = "OPEN"
	TodoTasked    InboxTodoStatus = "TASKED"
	TodoDone      InboxTodoStatus = "DONE"
	TodoDismissed InboxTodoStatus = "DISMISSED"
)

// InboxTodo represents an actionable item extracted from an employee's IM inbox.
type InboxTodo struct {
	ID        string
	Owner     string
	Title     string
	Detail    string
	Requester string
	Due       string
	EventIDs  string
	Source    string
	Status    InboxTodoStatus
	TaskID    string
	CreatedAt time.Time
	UpdatedAt time.Time
}
