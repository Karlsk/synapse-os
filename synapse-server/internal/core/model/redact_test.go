package model_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/Karlsk/synapse-os/internal/core/model"
)

func TestSensitiveModelsRedactAcrossJSONFmtAndSlog(t *testing.T) {
	t.Parallel()

	secret := "SUPER_SECRET_VALUE_987654"
	cases := []struct {
		name string
		val  any
	}{
		{"Company", model.Company{ID: "acme", DataKeyCipher: secret}},
		{"UserSession", model.UserSession{ID: secret, CompanyID: "acme", UserID: "u1"}},
		{"User", model.User{ID: "u1", Username: "alice", PasswordHash: secret}},
		{"ProviderCredential", model.ProviderCredential{ID: "c1", KeyCipher: secret}},
		{"ConnectorCredential", model.ConnectorCredential{ConnectorID: "k1", SecretCipher: secret, RefreshCipher: secret}},
		{"MCPServerSpec", model.MCPServerSpec{Name: "s1", Headers: map[string]string{"Authorization": "Bearer " + secret}, Env: map[string]string{"TOK": secret}}},
		{"AgentRunRequest", model.AgentRunRequest{SessionID: "s1", MCPConfig: secret}},
		{"Automation", model.Automation{ID: "a1", APITokenHash: secret}},
		{"EventSource", model.EventSource{Owner: "u1", BindCode: secret}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if s := fmt.Sprintf("%+v %#v", tc.val, tc.val); strings.Contains(s, secret) {
				t.Fatalf("%s leaked secret via fmt: %s", tc.name, s)
			}
			rawJSON, err := json.Marshal(tc.val)
			if err != nil {
				t.Fatalf("json.Marshal(%s): %v", tc.name, err)
			}
			if strings.Contains(string(rawJSON), secret) {
				t.Fatalf("%s leaked secret via json.Marshal: %s", tc.name, string(rawJSON))
			}
			var buf bytes.Buffer
			slog.New(slog.NewJSONHandler(&buf, nil)).Info("check", "obj", tc.val)
			if strings.Contains(buf.String(), secret) {
				t.Fatalf("%s leaked secret via slog JSON: %s", tc.name, buf.String())
			}
		})
	}
}
