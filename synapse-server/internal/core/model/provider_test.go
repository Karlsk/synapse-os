package model

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"
)

func TestRunCredentialRedactsAPIKeyAndProviderContracts(t *testing.T) {
	t.Parallel()

	secret := "sk-ant-api03-very-secret-key-9876543210"
	cred := RunCredential{
		ID:      "cred-1",
		BaseURL: "https://api.anthropic.com",
		APIKey:  secret,
		Bearer:  true,
	}

	outputs := []string{
		cred.String(),
		cred.GoString(),
		fmt.Sprintf("%v", cred),
		fmt.Sprintf("%+v", cred),
		fmt.Sprintf("%#v", cred),
	}
	for i, out := range outputs {
		if strings.Contains(out, secret) {
			t.Fatalf("format #%d leaked APIKey: %s", i, out)
		}
		if !strings.Contains(out, "apiKey=<redacted>") {
			t.Fatalf("format #%d missing redaction marker: %s", i, out)
		}
	}

	// Structured slog JSON handler and json.Marshal must never leak APIKey or secret fields.
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))
	logger.Info("run", "cred", cred)
	if strings.Contains(logBuf.String(), secret) || !strings.Contains(logBuf.String(), "<redacted>") {
		t.Fatalf("slog JSONHandler leaked or failed to redact RunCredential: %s", logBuf.String())
	}
	rawJSON, err := json.Marshal(cred)
	if err != nil {
		t.Fatalf("json.Marshal(RunCredential): %v", err)
	}
	if strings.Contains(string(rawJSON), secret) {
		t.Fatalf("json.Marshal(RunCredential) leaked APIKey: %s", string(rawJSON))
	}

	// Defense-in-depth: json:"-" tags on secret/ciphertext fields across core models.
	for name, val := range map[string]any{
		"Company":             Company{ID: "acme", DataKeyCipher: secret},
		"User":                User{ID: "u1", PasswordHash: secret},
		"ProviderCredential":  ProviderCredential{ID: "c1", KeyCipher: secret},
		"ConnectorCredential": ConnectorCredential{ConnectorID: "feishu", SecretCipher: secret, RefreshCipher: secret},
		"Automation":          Automation{ID: "auto1", APITokenHash: secret},
	} {
		b, err := json.Marshal(val)
		if err != nil {
			t.Fatalf("json.Marshal(%s): %v", name, err)
		}
		if strings.Contains(string(b), secret) {
			t.Fatalf("json.Marshal(%s) leaked secret field: %s", name, string(b))
		}
	}

	installable := ProviderCatalogEntry{Key: "claude", InstallCommand: "npm install -g @anthropic-ai/claude-code"}
	notInstallable := ProviderCatalogEntry{Key: "custom", InstallCommand: ""}
	if !installable.Installable() || notInstallable.Installable() {
		t.Fatalf("ProviderCatalogEntry.Installable() mismatch")
	}

	if ProtocolAnthropic != "anthropic" || ProtocolOpenAI != "openai" || ProtocolOther != "other" {
		t.Fatalf("unexpected Protocol constants")
	}
	if IntegrationKeyFeishu != "feishu" || IntegrationKeyDingTalk != "dingtalk" {
		t.Fatalf("unexpected V1 integration keys")
	}
	if ProviderStatusUnsupported != "unsupported" || ProviderStatusNotInstalled != "not_installed" ||
		ProviderStatusNoAuth != "no_auth" || ProviderStatusOK != "ok" || ProviderStatusNeedsUpgrade != "needs_upgrade" {
		t.Fatalf("unexpected ProviderStatus constants")
	}
	if InstallJobMaxLines != 400 {
		t.Fatalf("InstallJobMaxLines = %d, want 400", InstallJobMaxLines)
	}
	if CredSourceConsole != "console" || CredSourceMachine != "machine" ||
		CredStatusOK != "ok" || CredStatusError != "error" || CredStatusUnknown != "unknown" {
		t.Fatalf("unexpected credential constants")
	}
	if ConnectorKindMCP != "MCP" ||
		ConnectorAuthNone != "NONE" || ConnectorAuthSharedToken != "SHARED_TOKEN" ||
		ConnectorAuthPersonalToken != "PERSONAL_TOKEN" || ConnectorAuthOAuth != "OAUTH" ||
		ConnectorTransportStdio != "STDIO" || ConnectorTransportHTTP != "HTTP" || ConnectorTransportSSE != "SSE" ||
		ConnectorCredentialCompanyOwner != "" {
		t.Fatalf("unexpected connector constants")
	}
}
