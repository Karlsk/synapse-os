package spi

import (
	"context"
	"time"

	"github.com/Karlsk/synapse-os/internal/core/model"
)

// ResolvedEndpoint holds the selected upstream model endpoint and credential
// (or short-lived proxy token when ProxyMode is true in V2).
type ResolvedEndpoint struct {
	CredentialID string
	BaseURL      string
	APIKey       string
	Bearer       bool
	ProxyMode    bool // V1: false; V2 centralized proxy gateway: true
}

// ToRunCredential safely converts e into a redacted-by-default model.RunCredential.
func (e *ResolvedEndpoint) ToRunCredential() *model.RunCredential {
	if e == nil {
		return nil
	}
	return &model.RunCredential{
		ID:      e.CredentialID,
		BaseURL: e.BaseURL,
		APIKey:  e.APIKey,
		Bearer:  e.Bearer,
	}
}

// ModelGateway resolves tenant model credentials and handles failover
// (V1: DirectCredentialGateway; V2: ProxyModelGateway).
type ModelGateway interface {
	Resolve(ctx context.Context, providerKey, excludeCredID string) (*ResolvedEndpoint, error)
	ReportEndpointFailure(ctx context.Context, providerKey string, ep *ResolvedEndpoint, reason string) (*ResolvedEndpoint, error)
}

// ModelCaller performs lightweight single-turn tool-free model calls used by
// cost routing judges, memory distillers, and file/task taggers.
type ModelCaller interface {
	Ask(ctx context.Context, modelID, prompt string, timeout time.Duration, uctx *model.UsageContext) (string, error)
}

// ModelChecker checks whether modelID has passed inference health probing,
// decoupling settings from provider at L2.
type ModelChecker interface {
	HasRunnableModel(ctx context.Context, modelID string) bool
}
