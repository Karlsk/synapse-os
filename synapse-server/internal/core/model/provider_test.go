package model

import (
	"fmt"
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
