package spi

import (
	"context"

	"github.com/Karlsk/synapse-os/internal/core/model"
)

// TaskDoer carries the minimal agent profile and memory context needed by a task runner.
type TaskDoer struct {
	Name      string
	Character string // V1 maps from Agent.Persona summary
	Memory    string
}

// TaskDoers decouples L3 internal/task from internal/agent, preventing sibling imports.
type TaskDoers interface {
	Doer(ctx context.Context, agentID string) (*TaskDoer, error)
	Name(ctx context.Context, agentID string) (string, bool, error)
}

// TaskModelSelector chooses and escalates models for asynchronous tasks.
type TaskModelSelector interface {
	Enabled(ctx context.Context) bool
	Choose(ctx context.Context, task model.Task) (*model.TaskModelChoice, error)
	Escalate(ctx context.Context, task model.Task, failure string) (*model.TaskModelChoice, error)
	Strongest(ctx context.Context, task model.Task) (*model.TaskModelChoice, error)
}

// LinkContent holds extracted text from a public or authorized enterprise URL.
type LinkContent struct {
	URL      string
	Title    string
	Text     string
	Via      string // "public" | "authorized"
	Complete bool
}

// LinkReader fetches and extracts readable content from external or enterprise document URLs.
type LinkReader interface {
	Read(ctx context.Context, rawURL, userID string) (*LinkContent, error)
}
