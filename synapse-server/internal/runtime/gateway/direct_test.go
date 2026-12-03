package gateway_test

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/Karlsk/synapse-os/internal/core/apperror"
	"github.com/Karlsk/synapse-os/internal/core/crypto"
	"github.com/Karlsk/synapse-os/internal/core/model"
	"github.com/Karlsk/synapse-os/internal/core/spi"
	"github.com/Karlsk/synapse-os/internal/core/tenant"
	"github.com/Karlsk/synapse-os/internal/runtime/gateway"
)

type fakeResolver struct {
	resolveFn  func(ctx context.Context, providerKey, excludeCredID string) (*model.RunCredential, error)
	failoverFn func(ctx context.Context, providerKey string, used *model.RunCredential, errMsg string) (*model.RunCredential, bool, error)
	failCalls  int
}

func (f *fakeResolver) ResolveCurrent(ctx context.Context, providerKey, excludeCredID string) (*model.RunCredential, error) {
	return f.resolveFn(ctx, providerKey, excludeCredID)
}

func (f *fakeResolver) Failover(ctx context.Context, providerKey string, used *model.RunCredential, errMsg string) (*model.RunCredential, bool, error) {
	f.failCalls++
	return f.failoverFn(ctx, providerKey, used, errMsg)
}

type memKeyStore struct {
	mu   sync.Mutex
	keys map[string]string
}

func (s *memKeyStore) GetDataKeyCipher(_ context.Context, companyID string) (string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.keys[companyID]
	return v, ok, nil
}

func (s *memKeyStore) SaveDataKeyCipher(_ context.Context, companyID, cipher string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keys[companyID] = cipher
	return nil
}

func withTenant(t *testing.T, companyID string) context.Context {
	t.Helper()
	ctx, err := tenant.WithCompany(context.Background(), companyID)
	if err != nil {
		t.Fatalf("WithCompany(%q): %v", companyID, err)
	}
	return ctx
}

func TestDirectCredentialGatewayResolveFailoverAndTenantIsolation(t *testing.T) {
	// Not parallel: sets host ANTHROPIC_API_KEY via t.Setenv to assert zero host env fallback.
	t.Setenv("ANTHROPIC_API_KEY", "sk-host-must-never-leak")

	ctxAcme := withTenant(t, "acme")
	ctxGlobex := withTenant(t, "globex")

	res := &fakeResolver{
		resolveFn: func(_ context.Context, providerKey, excludeCredID string) (*model.RunCredential, error) {
			if providerKey == "unconfigured" {
				return nil, apperror.Forbidden("本公司还没有配置 " + providerKey + " 的 API Key：请管理员在「模型」里为它添加 Key")
			}
			if excludeCredID == "cred-1" {
				return &model.RunCredential{ID: "cred-2", BaseURL: "https://relay2.example", APIKey: "sk-2", Bearer: true}, nil
			}
			return &model.RunCredential{ID: "cred-1", BaseURL: "https://api.anthropic.com", APIKey: "sk-1", Bearer: false}, nil
		},
		failoverFn: func(_ context.Context, _ string, used *model.RunCredential, _ string) (*model.RunCredential, bool, error) {
			if used != nil && used.ID == "cred-1" {
				return &model.RunCredential{ID: "cred-2", BaseURL: "https://relay2.example", APIKey: "sk-2", Bearer: true}, true, nil
			}
			return nil, false, nil
		},
	}

	masterKey, err := crypto.GenerateKeyB64()
	if err != nil {
		t.Fatalf("GenerateKeyB64: %v", err)
	}
	ks := &memKeyStore{keys: map[string]string{"acme": "", "globex": ""}}
	cipher, err := crypto.NewSecretCipher(crypto.Options{MasterKeyB64: masterKey, Store: ks})
	if err != nil {
		t.Fatalf("NewSecretCipher: %v", err)
	}

	gw := gateway.NewDirectCredentialGateway(res, cipher)
	var _ spi.ModelGateway = gw

	// 1. Missing tenant context fails closed.
	if _, err := gw.Resolve(context.Background(), "claude", ""); !errors.Is(err, tenant.ErrMissingTenant) {
		t.Fatalf("Resolve(no tenant) = %v, want ErrMissingTenant", err)
	}
	if _, err := gw.ReportEndpointFailure(context.Background(), "claude", &spi.ResolvedEndpoint{CredentialID: "cred-1"}, "HTTP 429"); !errors.Is(err, tenant.ErrMissingTenant) {
		t.Fatalf("ReportEndpointFailure(no tenant) = %v, want ErrMissingTenant", err)
	}

	// 2. Missing company key passes through 403 Forbidden (never falls back to host ANTHROPIC_API_KEY).
	ep, err := gw.Resolve(ctxAcme, "unconfigured", "")
	if ep != nil || apperror.CodeOf(err) != apperror.CodeForbidden {
		t.Fatalf("Resolve(unconfigured) = (%v, %v), want (nil, Forbidden)", ep, err)
	}

	// 3. Normal resolve sets ProxyMode=false.
	ep, err = gw.Resolve(ctxAcme, "claude", "")
	if err != nil || ep == nil || ep.CredentialID != "cred-1" || ep.APIKey != "sk-1" || ep.ProxyMode {
		t.Fatalf("Resolve(claude) = (%+v, %v)", ep, err)
	}

	// 4. Non-endpoint failure does NOT trigger Failover.
	next, err := gw.ReportEndpointFailure(ctxAcme, "claude", ep, "syntax error in tool args")
	if err != nil || next != nil || res.failCalls != 0 {
		t.Fatalf("ReportEndpointFailure(non-endpoint) = (%+v, %v, calls=%d), want (nil, nil, 0)", next, err, res.failCalls)
	}

	// 5. Endpoint failure (429/401) triggers Failover and returns next endpoint.
	next, err = gw.ReportEndpointFailure(ctxAcme, "claude", ep, "API Error: 429 rate limit")
	if err != nil || next == nil || next.CredentialID != "cred-2" || !next.Bearer || next.ProxyMode || res.failCalls != 1 {
		t.Fatalf("ReportEndpointFailure(429) = (%+v, %v, calls=%d)", next, err, res.failCalls)
	}

	// 6. DecryptSecret succeeds for owning tenant and rejects cross-tenant ciphertext.
	sealed, err := cipher.Encrypt(ctxAcme, "tenant-acme-secret")
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	plain, err := gw.DecryptSecret(ctxAcme, sealed)
	if err != nil || plain != "tenant-acme-secret" {
		t.Fatalf("DecryptSecret(acme) = (%q, %v)", plain, err)
	}
	if _, err := gw.DecryptSecret(ctxGlobex, sealed); !errors.Is(err, crypto.ErrCrossTenantSecret) {
		t.Fatalf("DecryptSecret(globex) = %v, want ErrCrossTenantSecret", err)
	}
	if _, err := gw.DecryptSecret(context.Background(), sealed); !errors.Is(err, tenant.ErrMissingTenant) {
		t.Fatalf("DecryptSecret(no tenant) = %v, want ErrMissingTenant", err)
	}
}
