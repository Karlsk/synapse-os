package model

import (
	"fmt"
	"log/slog"
	"time"
)

// Model provider protocol families.
const (
	ProtocolAnthropic = "anthropic"
	ProtocolOpenAI    = "openai"
	ProtocolOther     = "other"
)

// Enterprise integration keys retained in commercial V1 (Feishu & DingTalk only).
const (
	IntegrationKeyFeishu   = "feishu"
	IntegrationKeyDingTalk = "dingtalk"
)

// ProviderAccessSpec describes protocol and environment injection for a provider.
type ProviderAccessSpec struct {
	Protocol       string // anthropic | openai | other
	DefaultBaseURL string
	KeyEnv         string
	BaseURLEnv     string
}

// ProviderCatalogEntry describes a supported runtime CLI provider in the static catalog.
type ProviderCatalogEntry struct {
	Key            string
	Name           string
	CLI            string
	Supported      bool
	InstallCommand string
	UpgradeCommand string
	VersionArgs    []string
	NPMPackage     string
	AuthFiles      []string
	AuthEnvVars    []string
	MinNode        string
	Preview        bool
	Access         ProviderAccessSpec
}

// Installable reports whether the provider defines an automated install command.
func (e ProviderCatalogEntry) Installable() bool {
	return e.InstallCommand != ""
}

// ModelProvider status constants.
const (
	ProviderStatusUnsupported  = "unsupported"
	ProviderStatusNotInstalled = "not_installed"
	ProviderStatusNoAuth       = "no_auth"
	ProviderStatusOK           = "ok"
	ProviderStatusNeedsUpgrade = "needs_upgrade"
)

// ModelProvider tracks CLI installation health and probed models for a tenant.
type ModelProvider struct {
	ID              string
	ProviderKey     string
	Installed       bool
	CanInfer        bool
	CurrentVersion  string
	LatestVersion   string
	Status          string // unsupported | not_installed | no_auth | ok | needs_upgrade
	LastCheckedAt   *time.Time
	ModelsJSON      []byte // PG17 JSONB
	ModelsError     string
	ModelsCheckedAt *time.Time
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// InstallJobMaxLines caps the rolling log lines kept in InstallJobSnapshot.
const InstallJobMaxLines = 400

// InstallJobSnapshot is a read-only progress snapshot of a CLI or Node install/upgrade job.
type InstallJobSnapshot struct {
	Action     string
	Step       string
	StartedAt  time.Time
	FinishedAt *time.Time
	Running    bool
	Error      string
	Lines      []string
}

// ProviderCredential source and probe status constants.
const (
	CredSourceConsole = "console"
	CredSourceMachine = "machine"
	CredStatusOK      = "ok"
	CredStatusError   = "error"
	CredStatusUnknown = "unknown"
)

// ProviderCredential represents an encrypted API key entry in a tenant's failover pool.
type ProviderCredential struct {
	ID          string
	ProviderKey string
	Label       string
	BaseURL     string
	KeyCipher   string `json:"-"` // SecretCipher v2:<companyID>:... ciphertext
	Bearer      bool
	Priority    int
	Enabled     bool
	Status      string // ok | error | unknown
	LastError   string
	CheckedAt   *time.Time
	Deleted     bool // soft-deleted rows retain KeyHash to block re-importing machine keys
	CreatedAt   time.Time
	UpdatedAt   time.Time
	Source      string // console | machine
	KeyHash     string // SHA-256 hex for deduplication
}

// RunCredential holds short-lived decrypted credentials for a single CLI execution.
// APIKey MUST NEVER be logged or serialized.
type RunCredential struct {
	ID      string
	BaseURL string
	APIKey  string `json:"-"`
	Bearer  bool
}

// String redacts APIKey so %v and %+v never leak tenant secrets.
func (r RunCredential) String() string {
	return fmt.Sprintf("RunCredential{id=%q, baseURL=%q, bearer=%v, apiKey=<redacted>}", r.ID, r.BaseURL, r.Bearer)
}

// GoString redacts APIKey so %#v never leaks tenant secrets.
func (r RunCredential) GoString() string {
	return r.String()
}

// LogValue redacts APIKey for structured slog handlers (both Text and JSON).
func (r RunCredential) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("id", r.ID),
		slog.String("base_url", r.BaseURL),
		slog.Bool("bearer", r.Bearer),
		slog.String("api_key", "<redacted>"),
	)
}

// ConnectorKind classifies external connector types.
type ConnectorKind string

const ConnectorKindMCP ConnectorKind = "MCP"

// ConnectorAuthMethod defines how a connector authenticates.
type ConnectorAuthMethod string

const (
	ConnectorAuthNone          ConnectorAuthMethod = "NONE"
	ConnectorAuthSharedToken   ConnectorAuthMethod = "SHARED_TOKEN"
	ConnectorAuthPersonalToken ConnectorAuthMethod = "PERSONAL_TOKEN"
	ConnectorAuthOAuth         ConnectorAuthMethod = "OAUTH"
)

// ConnectorTransport defines the MCP transport protocol.
type ConnectorTransport string

const (
	ConnectorTransportStdio ConnectorTransport = "STDIO"
	ConnectorTransportHTTP  ConnectorTransport = "HTTP"
	ConnectorTransportSSE   ConnectorTransport = "SSE"
)

// Connector represents a tenant-configured MCP connector.
type Connector struct {
	ID          string
	Name        string
	Description string
	Kind        ConnectorKind
	AuthMethod  ConnectorAuthMethod
	Enabled     bool
	Transport   ConnectorTransport
	Endpoint    string
	TokenEnv    string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// ConnectorCredentialCompanyOwner denotes a company-wide shared connector credential.
const ConnectorCredentialCompanyOwner = ""

// ConnectorCredential stores encrypted shared or per-user credentials for a connector.
type ConnectorCredential struct {
	ConnectorID   string
	Owner         string // "" for company-shared credential, otherwise app_user.id
	SecretCipher  string `json:"-"`
	AccountLabel  string
	UpdatedAt     time.Time
	RefreshCipher string `json:"-"`
	ExpiresAt     *time.Time
}

// MCPServerSpec is the resolved connection specification passed to MCP clients/runtimes.
type MCPServerSpec struct {
	Name      string
	Transport ConnectorTransport
	URL       string
	Headers   map[string]string `json:"-"`
	Command   string
	Args      []string
	Env       map[string]string `json:"-"`
}
