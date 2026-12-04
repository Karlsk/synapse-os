package model

import (
	"fmt"
	"log/slog"
)

const redactedPlaceholder = "<redacted>"

// String / GoString / LogValue methods ensure secrets, hashes, tokens, and
// ciphertexts can never leak via fmt (%v/%+v/%#v) or slog (Text/JSON).

func (c Company) String() string {
	return fmt.Sprintf("Company{id=%q, name=%q, enabled=%v, dataKeyCipher=%s}", c.ID, c.Name, c.Enabled, redactedPlaceholder)
}
func (c Company) GoString() string { return c.String() }
func (c Company) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("id", c.ID),
		slog.String("name", c.Name),
		slog.Bool("enabled", c.Enabled),
		slog.String("data_key_cipher", redactedPlaceholder),
	)
}

func (s UserSession) String() string {
	return fmt.Sprintf("UserSession{id=%s, companyID=%q, userID=%q, passwordOK=%v}", redactedPlaceholder, s.CompanyID, s.UserID, s.PasswordOK)
}
func (s UserSession) GoString() string { return s.String() }
func (s UserSession) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("id", redactedPlaceholder),
		slog.String("company_id", s.CompanyID),
		slog.String("user_id", s.UserID),
		slog.Bool("password_ok", s.PasswordOK),
	)
}

func (u User) String() string {
	return fmt.Sprintf("User{id=%q, username=%q, enabled=%v, passwordHash=%s}", u.ID, u.Username, u.Enabled, redactedPlaceholder)
}
func (u User) GoString() string { return u.String() }
func (u User) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("id", u.ID),
		slog.String("username", u.Username),
		slog.Bool("enabled", u.Enabled),
		slog.String("password_hash", redactedPlaceholder),
	)
}

func (p ProviderCredential) String() string {
	return fmt.Sprintf("ProviderCredential{id=%q, provider=%q, baseURL=%q, enabled=%v, keyCipher=%s}", p.ID, p.ProviderKey, p.BaseURL, p.Enabled, redactedPlaceholder)
}
func (p ProviderCredential) GoString() string { return p.String() }
func (p ProviderCredential) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("id", p.ID),
		slog.String("provider_key", p.ProviderKey),
		slog.String("base_url", p.BaseURL),
		slog.Bool("enabled", p.Enabled),
		slog.String("key_cipher", redactedPlaceholder),
	)
}

func (c ConnectorCredential) String() string {
	return fmt.Sprintf("ConnectorCredential{connectorID=%q, owner=%q, secretCipher=%s, refreshCipher=%s}", c.ConnectorID, c.Owner, redactedPlaceholder, redactedPlaceholder)
}
func (c ConnectorCredential) GoString() string { return c.String() }
func (c ConnectorCredential) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("connector_id", c.ConnectorID),
		slog.String("owner", c.Owner),
		slog.String("secret_cipher", redactedPlaceholder),
		slog.String("refresh_cipher", redactedPlaceholder),
	)
}

func (s MCPServerSpec) String() string {
	return fmt.Sprintf("MCPServerSpec{name=%q, transport=%q, url=%q, command=%q, headers=%s, env=%s}", s.Name, s.Transport, s.URL, s.Command, redactedPlaceholder, redactedPlaceholder)
}
func (s MCPServerSpec) GoString() string { return s.String() }
func (s MCPServerSpec) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("name", s.Name),
		slog.String("transport", string(s.Transport)),
		slog.String("url", s.URL),
		slog.String("command", s.Command),
		slog.String("headers", redactedPlaceholder),
		slog.String("env", redactedPlaceholder),
	)
}

func (r AgentRunRequest) String() string {
	return fmt.Sprintf("AgentRunRequest{sessionID=%q, agentSessionID=%q, model=%q, mcpConfig=%s, credential=%s}", r.SessionID, r.AgentSessionID, r.Model, redactedPlaceholder, redactedPlaceholder)
}
func (r AgentRunRequest) GoString() string { return r.String() }
func (r AgentRunRequest) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("session_id", r.SessionID),
		slog.String("agent_session_id", r.AgentSessionID),
		slog.String("model", r.Model),
		slog.String("mcp_config", redactedPlaceholder),
		slog.String("credential", redactedPlaceholder),
	)
}

func (a Automation) String() string {
	return fmt.Sprintf("Automation{id=%q, name=%q, type=%q, enabled=%v, apiTokenHash=%s}", a.ID, a.Name, a.Type, a.Enabled, redactedPlaceholder)
}
func (a Automation) GoString() string { return a.String() }
func (a Automation) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("id", a.ID),
		slog.String("name", a.Name),
		slog.String("type", string(a.Type)),
		slog.Bool("enabled", a.Enabled),
		slog.String("api_token_hash", redactedPlaceholder),
	)
}

func (s EventSource) String() string {
	return fmt.Sprintf("EventSource{owner=%q, type=%q, appID=%q, enabled=%v, bindCode=%s}", s.Owner, s.Type, s.AppID, s.Enabled, redactedPlaceholder)
}
func (s EventSource) GoString() string { return s.String() }
func (s EventSource) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("owner", s.Owner),
		slog.String("type", s.Type),
		slog.String("app_id", s.AppID),
		slog.Bool("enabled", s.Enabled),
		slog.String("bind_code", redactedPlaceholder),
	)
}
