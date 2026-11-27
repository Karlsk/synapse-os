package eventbus

import "github.com/Karlsk/synapse-os/internal/core/model"

// TaskStatusChanged is published when a task transitions to a notable status
// (confirmation needed, done, error, stopped).
type TaskStatusChanged struct {
	TaskID  string
	Owner   string
	Title   string
	Source  model.TaskSource
	Status  model.TaskStatus
	Error   string
	AgentID string
	Result  string
}

// PlanChanged is published when a personal SuperAgent proposes or resolves a plan.
type PlanChanged struct {
	Owner   string
	PlanID  string
	Summary string
	Open    bool
}

// InboxTodoChanged is published when an IM inbox to-do is created or changes status.
type InboxTodoChanged struct {
	TodoID    string
	Owner     string
	Title     string
	Detail    string
	Requester string
	Due       string
	Source    string
	Status    model.InboxTodoStatus
	TaskID    string
}

// AgentShared is published when an agent is shared with a collaborator.
type AgentShared struct {
	AgentID   string
	AgentName string
	Username  string
	ByName    string
}

// InboxNotifyRequested requests an IM notification message be delivered to Owner.
type InboxNotifyRequested struct {
	Owner string
	Text  string
}
