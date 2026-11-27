package store

import (
	"context"
	"time"

	"github.com/Karlsk/synapse-os/internal/core/model"
)

// SuperAgentStateStore persists per-employee SuperAgent cursors and active plans (superagent_state).
type SuperAgentStateStore interface {
	List(ctx context.Context) ([]model.SuperAgentState, error)
	Find(ctx context.Context, owner string) (*model.SuperAgentState, error)
	Save(ctx context.Context, s model.SuperAgentState) (*model.SuperAgentState, error)
}

// SuperAgentWorkStore persists delegated work ledgers and timeline events
// (superagent_work, superagent_work_event).
type SuperAgentWorkStore interface {
	List(ctx context.Context, owner string) ([]model.SuperAgentWork, error)
	Find(ctx context.Context, taskID string) (*model.SuperAgentWork, error)
	Save(ctx context.Context, w model.SuperAgentWork) (*model.SuperAgentWork, error)
	AppendEvent(ctx context.Context, e model.SuperAgentWorkEvent) error
	Events(ctx context.Context, taskID string) ([]model.SuperAgentWorkEvent, error)
}

// InboxEventStore persists deduplicated enterprise IM inbox events (inbox_event).
type InboxEventStore interface {
	InsertIfAbsent(ctx context.Context, e model.InboxEvent) (bool, error)
	Update(ctx context.Context, e model.InboxEvent) error
	Pending(ctx context.Context, owner string, priority model.EventPriority, limit int) ([]model.InboxEvent, error)
	Recent(ctx context.Context, owner string, limit int) ([]model.InboxEvent, error)
	FindEvent(ctx context.Context, id string) (*model.InboxEvent, error)
	DeleteBefore(ctx context.Context, cutoff time.Time) (int64, error)
}

// InboxTodoStore persists actionable to-dos extracted from IM inbox messages (inbox_todo).
type InboxTodoStore interface {
	Save(ctx context.Context, t model.InboxTodo) error
	Find(ctx context.Context, id string) (*model.InboxTodo, error)
	List(ctx context.Context, owner string) ([]model.InboxTodo, error)
}

// EventSourceStore persists employee IM bindings and digest schedules (event_source).
type EventSourceStore interface {
	Find(ctx context.Context, owner, typ string) (*model.EventSource, error)
	ListEnabled(ctx context.Context, typ string) ([]model.EventSource, error)
	List(ctx context.Context) ([]model.EventSource, error)
	Save(ctx context.Context, s model.EventSource) error
}
