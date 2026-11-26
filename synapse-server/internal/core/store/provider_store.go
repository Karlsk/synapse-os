package store

import (
	"context"

	"github.com/Karlsk/synapse-os/internal/core/model"
)

// ConnectorStore persists tenant-scoped MCP connector definitions (connector).
type ConnectorStore interface {
	ListConnectors(ctx context.Context) ([]model.Connector, error)
	FindConnector(ctx context.Context, id string) (*model.Connector, error)
	Save(ctx context.Context, c model.Connector) (*model.Connector, error)
	Delete(ctx context.Context, id string) error
}

// ConnectorCredentialStore persists encrypted connector credentials (connector_credential).
type ConnectorCredentialStore interface {
	Find(ctx context.Context, connectorID, owner string) (*model.ConnectorCredential, error)
	List(ctx context.Context, connectorID string) ([]model.ConnectorCredential, error)
	Save(ctx context.Context, c model.ConnectorCredential) (*model.ConnectorCredential, error)
	Delete(ctx context.Context, connectorID, owner string) error
	DeleteAll(ctx context.Context, connectorID string) error
}

// ModelProviderStore persists tenant-scoped CLI provider status and model catalogs (model_provider).
type ModelProviderStore interface {
	List(ctx context.Context) ([]model.ModelProvider, error)
	FindByID(ctx context.Context, id string) (*model.ModelProvider, error)
	FindByKey(ctx context.Context, providerKey string) (*model.ModelProvider, error)
	Save(ctx context.Context, p model.ModelProvider) (*model.ModelProvider, error)
	Delete(ctx context.Context, id string) error
}

// ProviderCredentialStore persists a tenant's encrypted multi-key failover pool (provider_credential).
type ProviderCredentialStore interface {
	List(ctx context.Context, providerKey string) ([]model.ProviderCredential, error)
	Find(ctx context.Context, id string) (*model.ProviderCredential, error)
	KnownKeyHashes(ctx context.Context, providerKey string) (map[string]struct{}, error) // must include soft-deleted rows
	Save(ctx context.Context, c model.ProviderCredential) error
	Delete(ctx context.Context, id string) error // soft delete preserving key_hash
}
