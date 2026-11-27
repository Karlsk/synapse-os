package store

import (
	"context"
	"time"

	"github.com/Karlsk/synapse-os/internal/core/model"
)

// AgentStore persists tenant-scoped AI agents (agent).
type AgentStore interface {
	Create(ctx context.Context, a model.Agent) (*model.Agent, error)
	Find(ctx context.Context, id string) (*model.Agent, error)
	List(ctx context.Context) ([]model.Agent, error)
	Update(ctx context.Context, a model.Agent) error
}

// AgentMemberStore persists shared agent collaborator memberships (agent_member).
type AgentMemberStore interface {
	Save(ctx context.Context, m model.AgentMember) error
	Members(ctx context.Context, agentID string) ([]model.AgentMember, error)
	AgentsOf(ctx context.Context, userID string) ([]string, error)
}

// AgentInviteStore persists interactive agent sharing confirmation cards (agent_invite).
type AgentInviteStore interface {
	Save(ctx context.Context, inv model.AgentInvite) error
	Find(ctx context.Context, id string) (*model.AgentInvite, error)
	ForAgent(ctx context.Context, agentID string) ([]model.AgentInvite, error)
}

// AgentParentStore persists parent-child agent hierarchy links (agent_parent).
type AgentParentStore interface {
	Set(ctx context.Context, agentID, parentID string) error // empty parentID deletes link
	ParentOf(ctx context.Context, agentID string) (string, bool, error)
	All(ctx context.Context) (map[string]string, error)
}

// AgentMemoryStateStore persists distilled long-term memory and session health (agent_memory).
type AgentMemoryStateStore interface {
	Find(ctx context.Context, agentID string) (*model.AgentMemoryState, error)
	Save(ctx context.Context, state model.AgentMemoryState) (*model.AgentMemoryState, error)
	Delete(ctx context.Context, agentID string) error
}

// AgentLogStore persists and prunes per-agent operational audit logs (agent_log).
type AgentLogStore interface {
	Append(ctx context.Context, entry model.AgentLogEntry) error
	List(ctx context.Context, agentID, category string, limit int) ([]model.AgentLogEntry, error)
	Prune(ctx context.Context, before time.Time, keepPerAgent int) error
	DeleteAgent(ctx context.Context, agentID string) error
}

// ChatStore persists chat sessions, messages, and BIGSERIAL-indexed events
// (chat_session, chat_message, agent_event).
type ChatStore interface {
	CreateSession(ctx context.Context, s model.ChatSession) (*model.ChatSession, error)
	FindSession(ctx context.Context, sessionID string) (*model.ChatSession, error)
	ListSessions(ctx context.Context) ([]model.ChatSession, error)
	ListSessionsByAgent(ctx context.Context, agentID string) ([]model.ChatSession, error)
	UpdateSession(ctx context.Context, s model.ChatSession) error
	AppendMessage(ctx context.Context, m model.ChatMessage) (*model.ChatMessage, error)
	ListMessages(ctx context.Context, sessionID string) ([]model.ChatMessage, error)
	UpdateMessage(ctx context.Context, sessionID, messageID, content string) error
	AppendEvent(ctx context.Context, e model.AgentEvent) (int64, error) // returns PG BIGSERIAL id
	ListEvents(ctx context.Context, sessionID string) ([]model.AgentEvent, error)
	ListEventsAfter(ctx context.Context, sessionID string, afterID int64, limit int) ([]model.AgentEvent, error)
}
