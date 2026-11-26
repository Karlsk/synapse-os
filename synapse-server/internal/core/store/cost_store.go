package store

import (
	"context"
	"time"

	"github.com/Karlsk/synapse-os/internal/core/model"
)

// TaskModelChoiceStore persists immutable task model routing audit entries (task_model_choice).
type TaskModelChoiceStore interface {
	Save(ctx context.Context, c model.TaskModelChoice) error
	List(ctx context.Context, taskID string) ([]model.TaskModelChoice, error)
}

// UsageStore persists five-dimensional token usage and USD billing rows (token_usage).
type UsageStore interface {
	Save(ctx context.Context, r model.UsageRecord) error
	ForTask(ctx context.Context, taskID string) ([]model.UsageRecord, error)
	Between(ctx context.Context, userID string, from, to time.Time) ([]model.UsageRecord, error) // half-open [from, to)
}

// TurnTimingStore persists 7-stage turn timing and tool latency records (turn_timing).
type TurnTimingStore interface {
	Save(ctx context.Context, t model.TurnTiming) error
	ForSessions(ctx context.Context, sessionIDs []string) ([]model.TurnTiming, error)
}
