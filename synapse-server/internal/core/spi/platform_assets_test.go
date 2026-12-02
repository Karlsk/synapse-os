package spi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Karlsk/synapse-os/internal/core/eventbus"
	"github.com/Karlsk/synapse-os/internal/core/model"
	"github.com/Karlsk/synapse-os/internal/core/spi"
	"github.com/Karlsk/synapse-os/internal/core/store"
	"github.com/Karlsk/synapse-os/internal/core/tenant"
)

func TestResolvedEndpointToRunCredentialAndFileStorageAlias(t *testing.T) {
	t.Parallel()

	// Nil-safe conversion
	var nilEp *spi.ResolvedEndpoint
	if got := nilEp.ToRunCredential(); got != nil {
		t.Fatalf("nil ResolvedEndpoint.ToRunCredential() = %+v, want nil", got)
	}

	ep := &spi.ResolvedEndpoint{
		CredentialID: "cred-99",
		BaseURL:      "https://api.openai.com/v1",
		APIKey:       "sk-secret-token-xyz",
		Bearer:       true,
		ProxyMode:    false,
	}
	rc := ep.ToRunCredential()
	if rc == nil || rc.ID != ep.CredentialID || rc.BaseURL != ep.BaseURL || rc.APIKey != ep.APIKey || rc.Bearer != ep.Bearer {
		t.Fatalf("ToRunCredential() mismatch: got=%+v", rc)
	}
	if strings.Contains(rc.String(), ep.APIKey) {
		t.Fatalf("RunCredential.String() leaked APIKey: %s", rc.String())
	}

	// ResolvedEndpoint and Credentials MUST redact secrets across fmt, slog JSON, and json.Marshal.
	for i, out := range []string{
		ep.String(), ep.GoString(), fmt.Sprintf("%v", *ep), fmt.Sprintf("%+v", *ep), fmt.Sprintf("%#v", *ep),
	} {
		if strings.Contains(out, ep.APIKey) || !strings.Contains(out, "<redacted>") {
			t.Fatalf("ResolvedEndpoint format #%d leaked or unredacted: %s", i, out)
		}
	}
	var epLog bytes.Buffer
	slog.New(slog.NewJSONHandler(&epLog, nil)).Info("resolved", "ep", *ep)
	if strings.Contains(epLog.String(), ep.APIKey) || !strings.Contains(epLog.String(), "<redacted>") {
		t.Fatalf("ResolvedEndpoint slog JSON leaked: %s", epLog.String())
	}
	if b, err := json.Marshal(ep); err != nil || strings.Contains(string(b), ep.APIKey) {
		t.Fatalf("ResolvedEndpoint json.Marshal leaked: %s (err=%v)", string(b), err)
	}

	authCreds := spi.Credentials{
		Kind:     "local",
		Org:      "acme",
		Username: "ada",
		Password: "super-secret-password-999",
		Token:    "oidc-secret-token-888",
	}
	for i, out := range []string{
		authCreds.String(), authCreds.GoString(),
		fmt.Sprintf("%v", authCreds), fmt.Sprintf("%+v", authCreds), fmt.Sprintf("%#v", authCreds),
	} {
		if strings.Contains(out, authCreds.Password) || strings.Contains(out, authCreds.Token) || !strings.Contains(out, "<redacted>") {
			t.Fatalf("Credentials format #%d leaked or unredacted: %s", i, out)
		}
	}
	var authLog bytes.Buffer
	slog.New(slog.NewJSONHandler(&authLog, nil)).Info("login", "creds", authCreds)
	if strings.Contains(authLog.String(), authCreds.Password) || strings.Contains(authLog.String(), authCreds.Token) {
		t.Fatalf("Credentials slog JSON leaked: %s", authLog.String())
	}
	if b, err := json.Marshal(authCreds); err != nil || strings.Contains(string(b), authCreds.Password) || strings.Contains(string(b), authCreds.Token) {
		t.Fatalf("Credentials json.Marshal leaked: %s (err=%v)", string(b), err)
	}

	// Compile-time equivalence check between FileStorage and FileStore
	var fs spi.FileStore
	var fstorage spi.FileStorage = fs
	fs = fstorage
	_ = fs

	// Compile-time check that all 19 Store interfaces + TxManager and 9 SPI groups exist
	var (
		_ store.TxManager
		_ store.CompanyStore
		_ store.SessionStore
		_ store.UserStore
		_ store.OrgStore
		_ store.SystemSettingStore
		_ store.NoticeStore
		_ store.ConnectorStore
		_ store.ConnectorCredentialStore
		_ store.ModelProviderStore
		_ store.ProviderCredentialStore
		_ store.ProjectStore
		_ store.ProjectItemStore
		_ store.WorkFileStore
		_ store.FileFolderStore
		_ store.SkillStore
		_ store.SkillDeletionStore
		_ store.TaskModelChoiceStore
		_ store.UsageStore
		_ store.TurnTimingStore

		_ spi.Authenticator
		_ spi.OwnerTransferHook
		_ spi.LicenseQuotaHook
		_ spi.ModelGateway
		_ spi.ModelCaller
		_ spi.ModelChecker
		_ spi.FileStore
		_ spi.FileStoreProvider
		_ spi.ProjectAccess
		_ spi.ModelRouter
		_ spi.UsageRecorder
		_ model.Company
	)
}

func TestPlatformEventsRoundtripOnEventBus(t *testing.T) {
	t.Parallel()

	bus := eventbus.New()
	var companyStartedCount atomic.Int32
	var integrationKey atomic.Value
	var defaultDown atomic.Bool
	var ignoredOwner atomic.Value

	eventbus.Subscribe[eventbus.CompanyStarted](bus, func(_ context.Context, ev eventbus.CompanyStarted) {
		if ev.CompanyID == "acme" {
			companyStartedCount.Add(1)
		}
	})
	eventbus.Subscribe[eventbus.IntegrationChanged](bus, func(ctx context.Context, ev eventbus.IntegrationChanged) {
		if cid, err := tenant.Require(ctx); err == nil && cid == "acme" {
			integrationKey.Store(ev.Key)
		}
	})
	eventbus.Subscribe[eventbus.DefaultModelChanged](bus, func(_ context.Context, ev eventbus.DefaultModelChanged) {
		defaultDown.Store(ev.Down)
	})
	eventbus.Subscribe[eventbus.NoticeIgnored](bus, func(_ context.Context, ev eventbus.NoticeIgnored) {
		ignoredOwner.Store(ev.Owner)
	})

	ctx, err := tenant.WithCompany(context.Background(), "acme")
	if err != nil {
		t.Fatalf("WithCompany: %v", err)
	}

	eventbus.Publish(ctx, bus, eventbus.CompanyStarted{CompanyID: "acme"})
	eventbus.PublishAsync(ctx, bus, eventbus.IntegrationChanged{Key: model.IntegrationKeyFeishu})
	eventbus.Publish(ctx, bus, eventbus.DefaultModelChanged{
		DefaultModel: "claude-sonnet",
		InUse:        "gpt-5",
		Down:         true,
		Reason:       "quota exceeded",
	})
	eventbus.PublishAsync(ctx, bus, eventbus.NoticeIgnored{
		Owner:    "user-1",
		LinkType: "task",
		LinkID:   "task-42",
	})

	drainCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := bus.Drain(drainCtx); err != nil {
		t.Fatalf("bus.Drain: %v", err)
	}

	if companyStartedCount.Load() != 1 {
		t.Fatalf("CompanyStarted count = %d, want 1", companyStartedCount.Load())
	}
	if integrationKey.Load() != model.IntegrationKeyFeishu {
		t.Fatalf("IntegrationChanged key = %v, want feishu", integrationKey.Load())
	}
	if !defaultDown.Load() {
		t.Fatalf("DefaultModelChanged Down = false, want true")
	}
	if ignoredOwner.Load() != "user-1" {
		t.Fatalf("NoticeIgnored Owner = %v, want user-1", ignoredOwner.Load())
	}
}
