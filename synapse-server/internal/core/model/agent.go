package model

import "time"

// AgentStatus represents the lifecycle state of an Agent.
type AgentStatus string

const (
	AgentStatusActive  AgentStatus = "ACTIVE"
	AgentStatusDeleted AgentStatus = "DELETED"
)

// AgentKind distinguishes standard employee agents from a personal SuperAgent.
type AgentKind string

const (
	AgentKindStandard AgentKind = "STANDARD"
	AgentKindSuper    AgentKind = "SUPER"
)

// Agent represents an enterprise AI agent owned by an employee and optionally
// shared with team members or managed by a personal SuperAgent.
// V1 removes legacy Character/CharacterKey and Tier fields.
type Agent struct {
	ID        string
	Name      string
	Avatar    string
	Persona   string
	Model     string
	Status    AgentStatus
	Owner     string
	Kind      AgentKind
	ManagedBy string // SuperAgent agent.id when hired by SuperAgent; empty when user-created
	CreatedAt time.Time
	UpdatedAt time.Time
}

// IsSuper reports whether a is a personal SuperAgent orchestrator.
func (a Agent) IsSuper() bool {
	return a.Kind == AgentKindSuper
}

// AgentMember records a collaborator granted access to a shared Agent.
type AgentMember struct {
	AgentID   string
	Username  string // stores immutable app_user.id
	AddedBy   string
	Active    bool
	CreatedAt time.Time
	UpdatedAt time.Time
}

// AgentInviteStatus tracks the confirmation state of an Agent share invite card.
type AgentInviteStatus string

const (
	AgentInvitePending   AgentInviteStatus = "PENDING"
	AgentInviteConfirmed AgentInviteStatus = "CONFIRMED"
	AgentInviteCancelled AgentInviteStatus = "CANCELLED"
)

// AgentInvite records a pending or resolved invitation to add collaborators to an Agent.
type AgentInvite struct {
	ID        string
	AgentID   string
	Owner     string
	Usernames []string
	SessionID string
	MessageID string
	Status    AgentInviteStatus
	CreatedAt time.Time
	UpdatedAt time.Time
}

// AgentMemoryState stores distilled long-term memory and session health counters.
type AgentMemoryState struct {
	AgentID         string
	Owner           string
	SummarizedUntil *time.Time
	LastModel       string
	SessionFailures int
	Memory          string
	UpdatedAt       time.Time
}

// AgentLogEntry records an auditable operational log entry for an Agent.
type AgentLogEntry struct {
	ID       string
	AgentID  string
	Owner    string
	At       time.Time
	Level    string // info | warn | error
	Category string // session | turn | memory | superagent | settings
	Summary  string
	Detail   string
}
