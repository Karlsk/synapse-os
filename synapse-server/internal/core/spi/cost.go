package spi

import (
	"context"

	"github.com/Karlsk/synapse-os/internal/core/model"
	"github.com/shopspring/decimal"
)

// ModelChoice identifies a selected model and its runtime CLI adapter.
type ModelChoice struct {
	Model string
	CLI   string
}

// ModelRouter provides cheapest/chat model selection and failure cooldown reporting.
type ModelRouter interface {
	Cheapest(ctx context.Context) (*ModelChoice, error)
	ChatModels(ctx context.Context) ([]string, error)
	ReportFailure(ctx context.Context, modelID, errMsg string)
}

// UsageRecorder persists five-dimensional token usage and returns computed USD cost.
type UsageRecorder interface {
	Record(ctx context.Context, uctx model.UsageContext, tokensJSON string) (*decimal.Decimal, error)
}
