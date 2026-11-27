package store

import (
	"context"

	"github.com/Karlsk/synapse-os/internal/core/model"
)

// TaskStore persists tenant-scoped asynchronous tasks (task).
type TaskStore interface {
	ListTasks(ctx context.Context) ([]model.Task, error)
	FindTask(ctx context.Context, id string) (*model.Task, error)
	Save(ctx context.Context, t model.Task) (*model.Task, error)
	Delete(ctx context.Context, id string) error
}

// TaskPhaseStore persists JSONB workflow phase arrays for structured tasks (task_phase).
type TaskPhaseStore interface {
	FindPhasesJSON(ctx context.Context, taskID string) ([]byte, bool, error)
	Save(ctx context.Context, taskID string, phasesJSON []byte) error
	Delete(ctx context.Context, taskID string) error
}

// TaskRunStateStore persists CLI resumption and retry state for tasks (task_run_state).
type TaskRunStateStore interface {
	Find(ctx context.Context, taskID string) (*model.TaskRunState, error)
	Save(ctx context.Context, s model.TaskRunState) (*model.TaskRunState, error)
	Delete(ctx context.Context, taskID string) error
}

// TaskAgentStore persists task-to-agent and chat-message provenance links (task_agent).
type TaskAgentStore interface {
	Link(ctx context.Context, taskID, agentID, sessionID, messageID string) error
	TasksForAgent(ctx context.Context, agentID string) ([]string, error)
	AgentOf(ctx context.Context, taskID string) (string, bool, error)
	Origin(ctx context.Context, taskID string) (*model.TaskOrigin, error)
	OriginsForAgent(ctx context.Context, agentID string) ([]model.TaskOrigin, error)
}

// TaskLinkStore persists parent/child and follow-up task lineage (task_link).
type TaskLinkStore interface {
	Save(ctx context.Context, l model.TaskLink) error
	Find(ctx context.Context, taskID string) (*model.TaskLink, error)
	All(ctx context.Context) ([]model.TaskLink, error)
	Children(ctx context.Context, parentID string) ([]string, error)
	FollowUps(ctx context.Context, taskID string) ([]string, error)
}

// TaskTagStore persists topic tags assigned to tasks (task_tag).
type TaskTagStore interface {
	Set(ctx context.Context, taskID string, tags []string) error
	Tags(ctx context.Context, taskID string) ([]string, error)
	All(ctx context.Context) (map[string][]string, error)
}

// AutomationStore persists automation rules and trigger history (automation, automation_run).
type AutomationStore interface {
	List(ctx context.Context) ([]model.Automation, error)
	Find(ctx context.Context, id string) (*model.Automation, error)
	Save(ctx context.Context, a model.Automation) (*model.Automation, error)
	Delete(ctx context.Context, id string) error
	AppendRun(ctx context.Context, r model.AutomationRun) error
	ListRuns(ctx context.Context, automationID string, limit int) ([]model.AutomationRun, error)
	FindRunByTask(ctx context.Context, taskID string) (*model.AutomationRun, error)
}
