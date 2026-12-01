package postgres

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/Karlsk/synapse-os/internal/core/apperror"
	"github.com/Karlsk/synapse-os/internal/core/model"
	"github.com/Karlsk/synapse-os/internal/infra/db"
)

func TestPlatformStoresIsolationJSONBConflictAndSoftDelete(t *testing.T) {
	t.Parallel()

	d := db.NewTestSchemaDB(t, MigrationsFS, "migrations")
	settings := NewSystemSettingStore(d.Pool())
	connectors := NewConnectorStore(d.Pool())
	connCreds := NewConnectorCredentialStore(d.Pool())
	providers := NewModelProviderStore(d.Pool())
	provCreds := NewProviderCredentialStore(d.Pool())

	// Fail-closed checks without tenant context across all 5 tenant stores
	assertTenantFailClosed(t, "SystemSettingStore.All", func(ctx context.Context) error { _, err := settings.All(ctx); return err })
	assertTenantFailClosed(t, "SystemSettingStore.Put", func(ctx context.Context) error { return settings.Put(ctx, "k", "v") })
	assertTenantFailClosed(t, "ConnectorStore.ListConnectors", func(ctx context.Context) error { _, err := connectors.ListConnectors(ctx); return err })
	assertTenantFailClosed(t, "ConnectorStore.FindConnector", func(ctx context.Context) error { _, err := connectors.FindConnector(ctx, "c-1"); return err })
	assertTenantFailClosed(t, "ConnectorStore.Save", func(ctx context.Context) error {
		_, err := connectors.Save(ctx, model.Connector{ID: "c-1"})
		return err
	})
	assertTenantFailClosed(t, "ConnectorStore.Delete", func(ctx context.Context) error { return connectors.Delete(ctx, "c-1") })
	assertTenantFailClosed(t, "ConnectorCredentialStore.Find", func(ctx context.Context) error { _, err := connCreds.Find(ctx, "c-1", ""); return err })
	assertTenantFailClosed(t, "ConnectorCredentialStore.List", func(ctx context.Context) error { _, err := connCreds.List(ctx, "c-1"); return err })
	assertTenantFailClosed(t, "ConnectorCredentialStore.Save", func(ctx context.Context) error {
		_, err := connCreds.Save(ctx, model.ConnectorCredential{ConnectorID: "c-1"})
		return err
	})
	assertTenantFailClosed(t, "ConnectorCredentialStore.Delete", func(ctx context.Context) error { return connCreds.Delete(ctx, "c-1", "") })
	assertTenantFailClosed(t, "ConnectorCredentialStore.DeleteAll", func(ctx context.Context) error { return connCreds.DeleteAll(ctx, "c-1") })
	assertTenantFailClosed(t, "ModelProviderStore.List", func(ctx context.Context) error { _, err := providers.List(ctx); return err })
	assertTenantFailClosed(t, "ModelProviderStore.FindByID", func(ctx context.Context) error { _, err := providers.FindByID(ctx, "p-1"); return err })
	assertTenantFailClosed(t, "ModelProviderStore.FindByKey", func(ctx context.Context) error { _, err := providers.FindByKey(ctx, "claude"); return err })
	assertTenantFailClosed(t, "ModelProviderStore.Save", func(ctx context.Context) error {
		_, err := providers.Save(ctx, model.ModelProvider{ID: "p-1"})
		return err
	})
	assertTenantFailClosed(t, "ModelProviderStore.Delete", func(ctx context.Context) error { return providers.Delete(ctx, "p-1") })
	assertTenantFailClosed(t, "ProviderCredentialStore.List", func(ctx context.Context) error { _, err := provCreds.List(ctx, "claude"); return err })
	assertTenantFailClosed(t, "ProviderCredentialStore.Find", func(ctx context.Context) error { _, err := provCreds.Find(ctx, "pc-1"); return err })
	assertTenantFailClosed(t, "ProviderCredentialStore.KnownKeyHashes", func(ctx context.Context) error { _, err := provCreds.KnownKeyHashes(ctx, "claude"); return err })
	assertTenantFailClosed(t, "ProviderCredentialStore.Save", func(ctx context.Context) error { return provCreds.Save(ctx, model.ProviderCredential{ID: "pc-1"}) })
	assertTenantFailClosed(t, "ProviderCredentialStore.Delete", func(ctx context.Context) error { return provCreds.Delete(ctx, "pc-1") })

	acme := companyCtx(t, "acme")
	beta := companyCtx(t, "beta")
	t0 := time.Date(2026, 11, 30, 3, 0, 0, 0, time.UTC)

	// 1. SystemSettingStore cross-tenant isolation
	if err := settings.Put(acme, "default.model", "claude-sonnet"); err != nil {
		t.Fatalf("settings.Put(acme): %v", err)
	}
	if err := settings.Put(acme, "default.model", "gpt-5"); err != nil {
		t.Fatalf("settings.Put(acme overwrite): %v", err)
	}
	if err := settings.Put(beta, "default.model", "claude-opus"); err != nil {
		t.Fatalf("settings.Put(beta): %v", err)
	}
	acmeSettings, err := settings.All(acme)
	if err != nil || acmeSettings["default.model"] != "gpt-5" {
		t.Fatalf("acme settings = (%v, %v)", acmeSettings, err)
	}
	betaSettings, err := settings.All(beta)
	if err != nil || betaSettings["default.model"] != "claude-opus" {
		t.Fatalf("beta settings = (%v, %v)", betaSettings, err)
	}

	// 2. ConnectorStore & ConnectorCredentialStore cross-tenant isolation + DeleteAll
	conn := model.Connector{
		ID:         "feishu-docs",
		Name:       "Feishu Docs",
		Kind:       model.ConnectorKindMCP,
		AuthMethod: model.ConnectorAuthOAuth,
		Enabled:    true,
		Transport:  model.ConnectorTransportHTTP,
		Endpoint:   "https://mcp.example.com",
		CreatedAt:  t0,
		UpdatedAt:  t0,
	}
	if _, err := connectors.Save(acme, conn); err != nil {
		t.Fatalf("connectors.Save(acme): %v", err)
	}
	if _, err := connectors.Save(beta, conn); err != nil {
		t.Fatalf("connectors.Save(beta): %v", err)
	}
	if got, err := connectors.FindConnector(acme, "missing"); err != nil || got != nil {
		t.Fatalf("FindConnector(missing) = (%+v, %v), want (nil, nil)", got, err)
	}
	if list, err := connectors.ListConnectors(acme); err != nil || len(list) != 1 || list[0].ID != "feishu-docs" {
		t.Fatalf("ListConnectors(acme) = (%+v, %v)", list, err)
	}

	exp := t0.Add(time.Hour)
	for _, owner := range []string{model.ConnectorCredentialCompanyOwner, "u-1"} {
		cred := model.ConnectorCredential{
			ConnectorID:   "feishu-docs",
			Owner:         owner,
			SecretCipher:  "v2:acme:secret",
			AccountLabel:  "acct-" + owner,
			UpdatedAt:     t0,
			RefreshCipher: "v2:acme:refresh",
			ExpiresAt:     &exp,
		}
		if _, err := connCreds.Save(acme, cred); err != nil {
			t.Fatalf("connCreds.Save(acme, %q): %v", owner, err)
		}
	}
	if _, err := connCreds.Save(beta, model.ConnectorCredential{
		ConnectorID: "feishu-docs", Owner: "", SecretCipher: "v2:beta:secret", UpdatedAt: t0,
	}); err != nil {
		t.Fatalf("connCreds.Save(beta): %v", err)
	}

	if list, err := connCreds.List(acme, "feishu-docs"); err != nil || len(list) != 2 || list[0].Owner != "" || list[1].Owner != "u-1" {
		t.Fatalf("connCreds.List(acme) = (%+v, %v)", list, err)
	}
	if err := connCreds.Delete(acme, "feishu-docs", "u-1"); err != nil {
		t.Fatalf("connCreds.Delete: %v", err)
	}
	if got, err := connCreds.Find(acme, "feishu-docs", "u-1"); err != nil || got != nil {
		t.Fatalf("deleted connCred should be nil: (%+v, %v)", got, err)
	}
	if err := connCreds.DeleteAll(acme, "feishu-docs"); err != nil {
		t.Fatalf("connCreds.DeleteAll: %v", err)
	}
	if list, err := connCreds.List(acme, "feishu-docs"); err != nil || len(list) != 0 {
		t.Fatalf("acme connCreds should be empty after DeleteAll: (%+v, %v)", list, err)
	}
	// Beta credential untouched
	if got, err := connCreds.Find(beta, "feishu-docs", ""); err != nil || got == nil {
		t.Fatalf("beta connCred was unexpectedly affected: (%+v, %v)", got, err)
	}
	if err := connectors.Delete(acme, "feishu-docs"); err != nil {
		t.Fatalf("connectors.Delete: %v", err)
	}

	// 3. ModelProviderStore JSONB roundtrip & uq_model_provider_key conflict
	modelsPayload := []byte(`[{"id":"claude-sonnet-4","name":"Claude Sonnet 4"}]`)
	mp1 := model.ModelProvider{
		ID:              "mp-1",
		ProviderKey:     "claude",
		Installed:       true,
		CanInfer:        true,
		CurrentVersion:  "1.2.3",
		Status:          model.ProviderStatusOK,
		LastCheckedAt:   &t0,
		ModelsJSON:      modelsPayload,
		ModelsCheckedAt: &t0,
		CreatedAt:       t0,
		UpdatedAt:       t0,
	}
	mp2 := model.ModelProvider{
		ID:          "mp-2",
		ProviderKey: "codex",
		Status:      model.ProviderStatusNotInstalled,
		ModelsJSON:  nil, // SQL NULL roundtrip
		CreatedAt:   t0.Add(time.Second),
		UpdatedAt:   t0.Add(time.Second),
	}
	if _, err := providers.Save(acme, mp1); err != nil {
		t.Fatalf("providers.Save(mp1): %v", err)
	}
	if _, err := providers.Save(acme, mp2); err != nil {
		t.Fatalf("providers.Save(mp2): %v", err)
	}
	gotMP1, err := providers.FindByKey(acme, "claude")
	if err != nil || gotMP1 == nil || !bytes.Contains(gotMP1.ModelsJSON, []byte("claude-sonnet-4")) {
		t.Fatalf("ModelProvider JSONB roundtrip failed: %+v, err=%v", gotMP1, err)
	}
	gotMP2, err := providers.FindByID(acme, "mp-2")
	if err != nil || gotMP2 == nil || len(gotMP2.ModelsJSON) != 0 {
		t.Fatalf("ModelProvider nil JSONB roundtrip failed: %+v, err=%v", gotMP2, err)
	}
	// Duplicate provider_key under different ID -> apperror.CodeConflict
	dupMP := mp1
	dupMP.ID = "mp-dup"
	if _, err := providers.Save(acme, dupMP); apperror.CodeOf(err) != apperror.CodeConflict {
		t.Fatalf("duplicate provider_key code = %q (err=%v), want conflict", apperror.CodeOf(err), err)
	}
	if list, err := providers.List(acme); err != nil || len(list) != 2 || list[0].ID != "mp-1" {
		t.Fatalf("providers.List = (%+v, %v)", list, err)
	}
	if got, err := providers.FindByID(acme, "missing"); err != nil || got != nil {
		t.Fatalf("providers.FindByID(missing) = (%+v, %v), want (nil, nil)", got, err)
	}
	if got, err := providers.FindByKey(acme, "missing"); err != nil || got != nil {
		t.Fatalf("providers.FindByKey(missing) = (%+v, %v), want (nil, nil)", got, err)
	}
	if err := providers.Delete(acme, "mp-2"); err != nil {
		t.Fatalf("providers.Delete: %v", err)
	}

	// 4. ProviderCredentialStore soft-delete preserves KnownKeyHashes & priority ordering
	pcLow := model.ProviderCredential{
		ID:          "pc-low",
		ProviderKey: "claude",
		Label:       "Backup",
		KeyCipher:   "v2:acme:k2",
		Priority:    20,
		Enabled:     true,
		// Leave Status & Source blank to verify defaults ("unknown", "console")
		KeyHash:   "hash-backup",
		CreatedAt: t0,
		UpdatedAt: t0,
	}
	pcHigh := model.ProviderCredential{
		ID:          "pc-high",
		ProviderKey: "claude",
		Label:       "Primary",
		KeyCipher:   "v2:acme:k1",
		Priority:    10,
		Enabled:     true,
		Status:      model.CredStatusOK,
		Source:      model.CredSourceMachine,
		KeyHash:     "hash-primary",
		CreatedAt:   t0.Add(time.Second),
		UpdatedAt:   t0.Add(time.Second),
	}
	if err := provCreds.Save(acme, pcLow); err != nil {
		t.Fatalf("provCreds.Save(low): %v", err)
	}
	if err := provCreds.Save(acme, pcHigh); err != nil {
		t.Fatalf("provCreds.Save(high): %v", err)
	}
	listPC, err := provCreds.List(acme, "claude")
	if err != nil || len(listPC) != 2 || listPC[0].ID != "pc-high" || listPC[1].ID != "pc-low" {
		t.Fatalf("provCreds.List ordering mismatch: %+v, err=%v", listPC, err)
	}

	// Soft-delete pc-high: invisible in Find/List, but STILL present in KnownKeyHashes!
	if err := provCreds.Delete(acme, "pc-high"); err != nil {
		t.Fatalf("provCreds.Delete: %v", err)
	}
	if got, err := provCreds.Find(acme, "pc-high"); err != nil || got != nil {
		t.Fatalf("soft-deleted cred Find = (%+v, %v), want (nil, nil)", got, err)
	}
	if listAfter, err := provCreds.List(acme, "claude"); err != nil || len(listAfter) != 1 || listAfter[0].ID != "pc-low" {
		t.Fatalf("provCreds.List after delete = (%+v, %v)", listAfter, err)
	}
	hashes, err := provCreds.KnownKeyHashes(acme, "claude")
	if err != nil {
		t.Fatalf("KnownKeyHashes: %v", err)
	}
	if _, ok := hashes["hash-primary"]; !ok {
		t.Fatalf("KnownKeyHashes must retain soft-deleted key_hash, got %v", hashes)
	}
	if _, ok := hashes["hash-backup"]; !ok {
		t.Fatalf("KnownKeyHashes missing active key_hash, got %v", hashes)
	}
}
