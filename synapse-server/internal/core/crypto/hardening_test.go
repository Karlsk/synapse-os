package crypto

import (
	"context"
	"errors"
	"testing"

	"github.com/Karlsk/synapse-os/internal/core/tenant"
)

func TestSecretCipherHardeningFailClosedAndDetachedDEKStore(t *testing.T) {
	t.Parallel()

	keyB64, err := GenerateKeyB64()
	if err != nil {
		t.Fatalf("GenerateKeyB64: %v", err)
	}

	// 1. Fail-closed when ctx carries a tenant but Store is nil.
	noStore, err := NewSecretCipher(Options{MasterKeyB64: keyB64})
	if err != nil {
		t.Fatalf("NewSecretCipher: %v", err)
	}
	acmeCtx, _ := tenant.WithCompany(context.Background(), "acme")
	if _, err := noStore.Encrypt(acmeCtx, "secret"); !errors.Is(err, ErrCrossTenantSecret) {
		t.Fatalf("Encrypt(tenantCtx, Store=nil) err = %v, want ErrCrossTenantSecret", err)
	}

	// 2. DEK store calls receive a detached context (stripping caller tx/cancel values).
	type txKey struct{}
	var sawTxValue bool
	spyStore := &ctxSpyKeyStore{
		mem: newMemCompanyKeyStore("acme"),
		onCall: func(ctx context.Context) {
			if ctx.Value(txKey{}) != nil {
				sawTxValue = true
			}
		},
	}
	sc, err := NewSecretCipher(Options{MasterKeyB64: keyB64, Store: spyStore})
	if err != nil {
		t.Fatalf("NewSecretCipher(spyStore): %v", err)
	}
	txCtx := context.WithValue(acmeCtx, txKey{}, "active-tx")
	if _, err := sc.Encrypt(txCtx, "secret"); err != nil {
		t.Fatalf("Encrypt(txCtx): %v", err)
	}
	if sawTxValue {
		t.Fatalf("expected DEK store call to use detached ctx without caller tx handle")
	}
}

type ctxSpyKeyStore struct {
	mem    *memCompanyKeyStore
	onCall func(ctx context.Context)
}

func (s *ctxSpyKeyStore) GetDataKeyCipher(ctx context.Context, companyID string) (string, bool, error) {
	s.onCall(ctx)
	return s.mem.GetDataKeyCipher(ctx, companyID)
}

func (s *ctxSpyKeyStore) SaveDataKeyCipher(ctx context.Context, companyID, cipher string) error {
	s.onCall(ctx)
	return s.mem.SaveDataKeyCipher(ctx, companyID, cipher)
}
