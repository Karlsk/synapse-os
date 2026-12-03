# Frozen Contracts: SA-14 Runtime ModelGateway & MCP Client

Verbatim alignment with `docs/SuperAgent-Go/DDD/L1/spec_14_runtime_model_gateway_mcp_client.md` §4 (including approved decisions `1A` and `2A`).

## 1. Package `internal/runtime/gateway`

```go
package gateway

type CredentialResolver interface {
	ResolveCurrent(ctx context.Context, providerKey string, excludeCredID string) (*model.RunCredential, error)
	Failover(ctx context.Context, providerKey string, used *model.RunCredential, errMsg string) (*model.RunCredential, bool, error)
}

type DirectCredentialGateway struct { /* resolver CredentialResolver; cipher *crypto.SecretCipher */ }

func NewDirectCredentialGateway(resolver CredentialResolver, cipher *crypto.SecretCipher) *DirectCredentialGateway
func (g *DirectCredentialGateway) Resolve(ctx context.Context, providerKey string, excludeCredID string) (*spi.ResolvedEndpoint, error)
func (g *DirectCredentialGateway) ReportEndpointFailure(ctx context.Context, providerKey string, ep *spi.ResolvedEndpoint, reason string) (*spi.ResolvedEndpoint, error)
func (g *DirectCredentialGateway) DecryptSecret(ctx context.Context, storedCipher string) (string, error)

func IsEndpointFailure(errMsg string) bool
func IsModelFailure(errMsg string) bool

type EnvPolicy struct {
	AllowedHostKeys  []string
	ExtraBlockedKeys []string
	HTTPProxy        string
	HTTPSProxy       string
	NoProxy          string
	CABundleFile     string
}

type EnvAssembler struct { /* policy EnvPolicy */ }

func NewEnvAssembler(policy EnvPolicy) *EnvAssembler
func (a *EnvAssembler) ForClaude(cred *model.RunCredential) (env map[string]string, strip []string)
func (a *EnvAssembler) ForCodex(cred *model.RunCredential) (env map[string]string, strip []string)
func (a *EnvAssembler) SanitizeHostEnv(hostEnv []string, extra map[string]string, extraStrip []string) []string
func (a *EnvAssembler) AuthHeaders(ep *spi.ResolvedEndpoint) http.Header
```

## 2. Package `internal/runtime/mcp`

```go
package mcp

const (
	ServerProtocolVersion = "2024-11-05"
	ClientProtocolVersion = "2025-06-18"
	ClientMaxPages        = 20
)

type GrantKind string

const (
	GrantChat  GrantKind = "CHAT"
	GrantTask  GrantKind = "TASK"
	GrantSuper GrantKind = "SUPER"
)

type Grant struct {
	Token     string
	Kind      GrantKind
	Owner     string
	TaskID    string
	AgentID   string
	SessionID string
	MessageID string
	Workspace string
}

type SelfStatus struct {
	State     string     `json:"state"`
	Error     string     `json:"error,omitempty"`
	CheckedAt *time.Time `json:"checkedAt,omitempty"`
}

var (
	InboxTools     []string // 6
	FolderTools    []string // 7
	FileTools      []string // 11
	SuperFileTools []string // 11
	SkillTools     []string // 5
	SkillChatTools []string // 1
	DocTools       []string // 12
	DocReadTools   []string // 7
	HistoryTools   []string // 2
	WorkTools      []string // 30
)

const FilesHint = "【交付规则】..." // verbatim McpGrants.java:125-132

type McpGrants struct { /* ... */ }

func NewMcpGrants(selfURL string, port int, trustedHTTP *httpclient.Client, logger *slog.Logger) *McpGrants
func (g *McpGrants) SetBoundPort(port int)
func (g *McpGrants) Available() bool
func (g *McpGrants) SelfURL() string
func (g *McpGrants) SelfStatus() SelfStatus
func (g *McpGrants) SelfCheckAsync(bgGroup *lifecycle.BackgroundGroup)
func (g *McpGrants) OpenChat(ctx context.Context, owner, agentID, sessionID, messageID, workspaceDir string) (*Grant, error)
func (g *McpGrants) OpenTask(ctx context.Context, owner, taskID, workspaceDir string) (*Grant, error)
func (g *McpGrants) OpenSuper(ctx context.Context, owner, agentID, sessionID, messageID, workspaceDir string) (*Grant, error)
func (g *McpGrants) Close(grant *Grant)
func (g *McpGrants) Find(token string) (*Grant, bool)
func (g *McpGrants) CompanyOf(grant *Grant) (string, error)
func (g *McpGrants) StandIn(standing, current string)
func (g *McpGrants) Release(standing string)
func (g *McpGrants) McpConfig(grant *Grant) string
func (g *McpGrants) WorkspaceFile(grant *Grant, file string) (string, error)

func WithServers(baseConfig string, servers []model.MCPServerSpec) string
func TokenIn(mcpConfig string) string
func RequireDocAccess(grant *Grant, tool string) error
func BuildTempConfigMount(mcpConfig string) (spi.TempFileSpec, bool)
func WriteTempMCPConfig(mcpConfig string) (path string, cleanup func(), err error)

type McpToolResult struct {
	Text  string
	Error bool
}
func OKResult(text string) McpToolResult

type McpToolError struct { Message string }
func (e *McpToolError) Error() string
func NewToolError(msg string) *McpToolError

type ToolDef map[string]any

// Approved 2A helpers (1:1 McpTools.java:16-83)
type PropField struct {
	Name   string
	Schema map[string]any
}
func Tool(name, description string, properties map[string]any, required ...string) ToolDef
func Req(name, typ, desc string) PropField
func Opt(name, typ, desc string) PropField
func Props(fields ...PropField) map[string]any
func Str(args map[string]any, key string) string
func StrPtr(args map[string]any, key string) *string
func RequireArg(args map[string]any, key string) (string, error)
func RequireOwner(grant *Grant, what string) (string, error)

type McpToolProvider interface {
	Kinds() []GrantKind
	Tools() []ToolDef
	Handles(name string) bool
	Call(ctx context.Context, grant *Grant, name string, args map[string]any) (McpToolResult, error)
}

type McpDispatcher struct { /* ... */ }
func NewMcpDispatcher(grants *McpGrants, logger *slog.Logger, providers ...McpToolProvider) *McpDispatcher
func (d *McpDispatcher) HandleRPC(ctx context.Context, authHeader string, rawBody []byte) (statusCode int, respBody []byte)

type TrustPolicy int

const (
	TrustUntrusted TrustPolicy = iota
	TrustInternalAdmin
)

type McpClient struct { /* ... */ }
func NewMcpClient(l spi.ProcessLauncher, trusted, untrusted *httpclient.Client, logger *slog.Logger) (*McpClient, error)
func (c *McpClient) ListTools(ctx context.Context, spec model.MCPServerSpec, timeout time.Duration, policy TrustPolicy) ([]map[string]any, error)
```
