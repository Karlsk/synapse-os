package gateway_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/Karlsk/synapse-os/internal/core/model"
	"github.com/Karlsk/synapse-os/internal/core/spi"
	"github.com/Karlsk/synapse-os/internal/runtime/gateway"
)

func envMap(env []string) map[string]string {
	m := make(map[string]string, len(env))
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok {
			m[k] = v
		}
	}
	return m
}

func TestEnvAssemblerSanitizeHostEnvForClaudeCodexAndAuthHeaders(t *testing.T) {
	t.Parallel()

	asm := gateway.NewEnvAssembler(gateway.EnvPolicy{
		ExtraBlockedKeys: []string{"CUSTOM_INTERNAL_SECRET"},
		HTTPProxy:        "http://proxy.corp:8080",
		HTTPSProxy:       "http://proxy.corp:8443",
		NoProxy:          "localhost,127.0.0.1",
		CABundleFile:     "/etc/ssl/corp-ca.pem",
	})

	hostEnv := []string{
		"PATH=/usr/bin:/bin",
		"HOME=/home/synapse",
		"LANG=en_US.UTF-8",
		"LC_ALL=en_US.UTF-8",
		"XDG_CONFIG_HOME=/home/synapse/.config",
		"TZ=Asia/Shanghai",
		"SECRET_KEY=top-secret-kek",
		"SUPERAGENT_SECRET_KEY=alt-secret-kek",
		"DATABASE_URL=postgres://user:pass@db/synapse",
		"SYNAPSE_PG_DSN=postgres://synapse:pass@db/synapse",
		"PGPASSWORD=pg-secret",
		"PGUSER=postgres",
		"SUPER_ADMIN_TOKEN=admin-tok",
		"SYNAPSE_SUPER_ADMIN_TOKEN=synapse-admin-tok",
		"SYNAPSE_PROMETHEUS_TOKEN=prom-tok",
		"S3_SECRET_KEY=s3-secret",
		"AWS_SECRET_ACCESS_KEY=aws-secret",
		"FEISHU_APP_SECRET=feishu-secret",
		"DINGTALK_CLIENT_SECRET=dt-secret",
		"ANTHROPIC_API_KEY=host-anthropic-key",
		"OPENAI_API_KEY=host-openai-key",
		"CODEX_API_KEY=host-codex-key",
		"CUSTOM_INTERNAL_SECRET=must-be-stripped",
		"RANDOM_UNLISTED_VAR=should-not-pass",
	}

	sanitized := envMap(asm.SanitizeHostEnv(hostEnv, map[string]string{"ANTHROPIC_API_KEY": "turn-key"}, []string{"TZ"}))

	// Safe allowlisted keys preserved.
	for _, k := range []string{"PATH", "HOME", "LANG", "LC_ALL", "XDG_CONFIG_HOME"} {
		if sanitized[k] == "" {
			t.Errorf("expected allowlisted host key %q preserved", k)
		}
	}
	// extraStrip removes even an allowlisted key (TZ).
	if _, exists := sanitized["TZ"]; exists {
		t.Errorf("expected TZ removed by extraStrip")
	}
	// Platform secrets & unlisted keys completely stripped.
	for _, forbidden := range []string{
		"SECRET_KEY", "SUPERAGENT_SECRET_KEY", "DATABASE_URL", "SYNAPSE_PG_DSN",
		"PGPASSWORD", "PGUSER", "SUPER_ADMIN_TOKEN", "SYNAPSE_SUPER_ADMIN_TOKEN", "SYNAPSE_PROMETHEUS_TOKEN",
		"S3_SECRET_KEY", "AWS_SECRET_ACCESS_KEY", "FEISHU_APP_SECRET", "DINGTALK_CLIENT_SECRET",
		"OPENAI_API_KEY", "CODEX_API_KEY", "CUSTOM_INTERNAL_SECRET", "RANDOM_UNLISTED_VAR",
	} {
		if _, exists := sanitized[forbidden]; exists {
			t.Errorf("expected secret/unlisted key %q stripped from child env", forbidden)
		}
	}
	// Proxy, CA, and per-turn extra injected.
	if sanitized["HTTPS_PROXY"] != "http://proxy.corp:8443" || sanitized["NODE_EXTRA_CA_CERTS"] != "/etc/ssl/corp-ca.pem" {
		t.Fatalf("expected corporate proxy/CA injected, got %+v", sanitized)
	}
	if sanitized["ANTHROPIC_API_KEY"] != "turn-key" {
		t.Fatalf("expected per-turn ANTHROPIC_API_KEY=turn-key, got %q", sanitized["ANTHROPIC_API_KEY"])
	}

	// ForClaude (API key vs Bearer).
	envAPI, stripClaude := asm.ForClaude(&model.RunCredential{BaseURL: "https://relay.example", APIKey: "sk-ant", Bearer: false})
	if envAPI["ANTHROPIC_BASE_URL"] != "https://relay.example" || envAPI["ANTHROPIC_API_KEY"] != "sk-ant" || envAPI["ANTHROPIC_AUTH_TOKEN"] != "" {
		t.Fatalf("ForClaude(apiKey) = %+v", envAPI)
	}
	if !slices.Contains(stripClaude, "SECRET_KEY") ||
		!slices.Contains(stripClaude, "SUPERAGENT_SECRET_KEY") ||
		!slices.Contains(stripClaude, "SYNAPSE_PG_DSN") ||
		!slices.Contains(stripClaude, "SYNAPSE_SUPER_ADMIN_TOKEN") ||
		!slices.Contains(stripClaude, "SYNAPSE_PROMETHEUS_TOKEN") ||
		!slices.Contains(stripClaude, "ANTHROPIC_API_KEY") ||
		!slices.Contains(stripClaude, "CUSTOM_INTERNAL_SECRET") {
		t.Fatalf("ForClaude strip missing expected keys: %v", stripClaude)
	}

	envBearer, _ := asm.ForClaude(&model.RunCredential{APIKey: "tok-bearer", Bearer: true})
	if envBearer["ANTHROPIC_AUTH_TOKEN"] != "tok-bearer" || envBearer["ANTHROPIC_API_KEY"] != "" {
		t.Fatalf("ForClaude(bearer) = %+v", envBearer)
	}

	// ForCodex.
	envCodex, stripCodex := asm.ForCodex(&model.RunCredential{APIKey: "sk-codex"})
	if envCodex["CODEX_API_KEY"] != "sk-codex" || envCodex["HTTP_PROXY"] != "http://proxy.corp:8080" {
		t.Fatalf("ForCodex = %+v", envCodex)
	}
	if !slices.Contains(stripCodex, "OPENAI_API_KEY") || !slices.Contains(stripCodex, "DATABASE_URL") {
		t.Fatalf("ForCodex strip missing expected keys: %v", stripCodex)
	}

	// AuthHeaders (Bearer vs x-api-key vs nil).
	hBearer := asm.AuthHeaders(&spi.ResolvedEndpoint{APIKey: "tok-1", Bearer: true})
	if hBearer.Get("Authorization") != "Bearer tok-1" || hBearer.Get("x-api-key") != "" {
		t.Fatalf("AuthHeaders(bearer) = %+v", hBearer)
	}
	hKey := asm.AuthHeaders(&spi.ResolvedEndpoint{APIKey: "sk-1", Bearer: false})
	if hKey.Get("x-api-key") != "sk-1" || hKey.Get("Authorization") != "" {
		t.Fatalf("AuthHeaders(apiKey) = %+v", hKey)
	}
	if hNil := asm.AuthHeaders(nil); len(hNil) != 0 {
		t.Fatalf("AuthHeaders(nil) = %+v, want empty", hNil)
	}
}
