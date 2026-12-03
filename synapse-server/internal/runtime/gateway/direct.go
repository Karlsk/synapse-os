package gateway

import (
	"context"

	"github.com/Karlsk/synapse-os/internal/core/apperror"
	"github.com/Karlsk/synapse-os/internal/core/crypto"
	"github.com/Karlsk/synapse-os/internal/core/model"
	"github.com/Karlsk/synapse-os/internal/core/spi"
	"github.com/Karlsk/synapse-os/internal/core/tenant"
)

// CredentialResolver is the L1 dependency-inversion port implemented by L2
// CredentialService and wired at L6 cmd/synapse-server/wire.go.
type CredentialResolver interface {
	ResolveCurrent(ctx context.Context, providerKey string, excludeCredID string) (*model.RunCredential, error)
	Failover(ctx context.Context, providerKey string, used *model.RunCredential, errMsg string) (*model.RunCredential, bool, error)
}

// DirectCredentialGateway is the V1 spi.ModelGateway implementation backed by
// per-tenant encrypted credentials via CredentialResolver (ProxyMode == false).
type DirectCredentialGateway struct {
	resolver CredentialResolver
	cipher   *crypto.SecretCipher
}

var _ spi.ModelGateway = (*DirectCredentialGateway)(nil)

// NewDirectCredentialGateway creates a DirectCredentialGateway with resolver
// and an optional SecretCipher for direct tenant-bound secret decryption.
func NewDirectCredentialGateway(resolver CredentialResolver, cipher *crypto.SecretCipher) *DirectCredentialGateway {
	return &DirectCredentialGateway{
		resolver: resolver,
		cipher:   cipher,
	}
}

// Resolve selects the current enabled tenant credential for providerKey, failing
// closed when tenant context is missing and never falling back to host env vars.
func (g *DirectCredentialGateway) Resolve(ctx context.Context, providerKey string, excludeCredID string) (*spi.ResolvedEndpoint, error) {
	if _, err := tenant.Require(ctx); err != nil {
		return nil, err
	}
	if g == nil || g.resolver == nil {
		return nil, apperror.ServiceUnavailable("credential resolver is not configured", nil)
	}
	cred, err := g.resolver.ResolveCurrent(ctx, providerKey, excludeCredID)
	if err != nil {
		return nil, err
	}
	if cred == nil {
		return nil, nil
	}
	return toResolvedEndpoint(cred), nil
}

// ReportEndpointFailure reports a zero-output failure for ep and returns the
// next failover endpoint when reason qualifies as an endpoint failure.
func (g *DirectCredentialGateway) ReportEndpointFailure(ctx context.Context, providerKey string, ep *spi.ResolvedEndpoint, reason string) (*spi.ResolvedEndpoint, error) {
	if _, err := tenant.Require(ctx); err != nil {
		return nil, err
	}
	if g == nil || g.resolver == nil || ep == nil || !IsEndpointFailure(reason) {
		return nil, nil
	}
	next, ok, err := g.resolver.Failover(ctx, providerKey, ep.ToRunCredential(), reason)
	if err != nil || !ok || next == nil {
		return nil, err
	}
	return toResolvedEndpoint(next), nil
}

// DecryptSecret decrypts a tenant-bound SecretCipher payload under ctx, failing
// closed on missing or mismatched tenant contexts.
func (g *DirectCredentialGateway) DecryptSecret(ctx context.Context, storedCipher string) (string, error) {
	if _, err := tenant.Require(ctx); err != nil {
		return "", err
	}
	if g == nil || g.cipher == nil {
		return "", apperror.ServiceUnavailable("secret cipher is not configured", nil)
	}
	return g.cipher.Decrypt(ctx, storedCipher)
}

func toResolvedEndpoint(cred *model.RunCredential) *spi.ResolvedEndpoint {
	return &spi.ResolvedEndpoint{
		CredentialID: cred.ID,
		BaseURL:      cred.BaseURL,
		APIKey:       cred.APIKey,
		Bearer:       cred.Bearer,
		ProxyMode:    false,
	}
}
