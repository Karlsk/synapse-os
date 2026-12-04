package mcp

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Karlsk/synapse-os/internal/core/apperror"
	"github.com/Karlsk/synapse-os/internal/core/model"
	"github.com/Karlsk/synapse-os/internal/core/tenant"
	"github.com/Karlsk/synapse-os/internal/infra/httpclient"
	"github.com/Karlsk/synapse-os/internal/infra/lifecycle"
)

// GrantKind identifies which built-in MCP toolset a turn grant unlocks.
type GrantKind string

const (
	GrantChat  GrantKind = "CHAT"
	GrantTask  GrantKind = "TASK"
	GrantSuper GrantKind = "SUPER"
)

// Grant describes an active per-turn built-in /mcp credential.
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

// SelfStatus reports the outcome of the startup /mcp ping self-check.
type SelfStatus struct {
	State     string     `json:"state"` // "unchecked" | "ok" | "error"
	Error     string     `json:"error,omitempty"`
	CheckedAt *time.Time `json:"checkedAt,omitempty"`
}

// McpGrants manages in-memory per-turn /mcp Bearer tokens with per-process
// HMAC-SHA256 authentication, tenant isolation, warm-process StandIn mapping,
// workspace file sandboxing, and startup self-check probing.
type McpGrants struct {
	mu          sync.RWMutex
	grants      map[string]*Grant
	companies   map[string]string
	standIns    map[string]string
	hmacKey     [32]byte
	selfURL     string
	configured  bool
	status      SelfStatus
	trustedHTTP *httpclient.Client
	logger      *slog.Logger
}

// NewMcpGrants constructs an in-memory McpGrants manager. When selfURL is empty,
// it defaults to http://127.0.0.1:<port>/mcp (default port 18080).
func NewMcpGrants(selfURL string, port int, trustedHTTP *httpclient.Client, logger *slog.Logger) *McpGrants {
	trimmed := strings.TrimSpace(selfURL)
	configured := trimmed != ""
	if !configured {
		if port <= 0 {
			port = 18080
		}
		trimmed = localSelfURL(port)
	}
	if logger == nil {
		logger = slog.Default()
	}
	g := &McpGrants{
		grants:      make(map[string]*Grant),
		companies:   make(map[string]string),
		standIns:    make(map[string]string),
		selfURL:     trimmed,
		configured:  configured,
		status:      SelfStatus{State: "unchecked"},
		trustedHTTP: trustedHTTP,
		logger:      logger,
	}
	if _, err := rand.Read(g.hmacKey[:]); err != nil {
		panic("mcp: crypto/rand failed initializing hmac key: " + err.Error())
	}
	return g
}

func localSelfURL(port int) string {
	return fmt.Sprintf("http://127.0.0.1:%d/mcp", port)
}

// SetBoundPort updates selfURL to the actual listening port unless an explicit
// selfURL was configured at startup.
func (g *McpGrants) SetBoundPort(port int) {
	if port <= 0 {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.configured {
		g.selfURL = localSelfURL(port)
	}
}

// Available reports whether a non-empty selfURL is available for built-in MCP.
func (g *McpGrants) Available() bool {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.selfURL != ""
}

// SelfURL returns the built-in /mcp endpoint URL handed to spawned CLI agents.
func (g *McpGrants) SelfURL() string {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.selfURL
}

// SelfStatus returns the latest startup /mcp self-check status snapshot.
func (g *McpGrants) SelfStatus() SelfStatus {
	g.mu.RLock()
	defer g.mu.RUnlock()
	st := g.status
	if st.CheckedAt != nil {
		t := *st.CheckedAt
		st.CheckedAt = &t
	}
	return st
}

// SelfCheckAsync schedules a one-shot ping probe against SelfURL on bgGroup,
// minting a temporary probe grant under tenant.DefaultSentinelID and closing it
// deterministically upon completion.
func (g *McpGrants) SelfCheckAsync(bgGroup *lifecycle.BackgroundGroup) {
	if bgGroup == nil {
		return
	}
	bgGroup.Go("mcp-selfcheck", func(ctx context.Context) error {
		g.runSelfCheck(ctx)
		return nil
	})
}

func (g *McpGrants) runSelfCheck(ctx context.Context) {
	selfURL := g.SelfURL()
	if selfURL == "" {
		g.setSelfError("未配置内置 MCP 地址，请检查 mcp.self_url")
		return
	}
	if g.trustedHTTP == nil {
		g.setSelfError("内置 MCP 自检 HTTP 客户端未初始化")
		return
	}

	probeCtx, err := tenant.WithCompany(ctx, tenant.DefaultSentinelID)
	if err != nil {
		g.setSelfError("无法初始化自检租户上下文：" + err.Error())
		return
	}
	probe, err := g.open(probeCtx, GrantChat, "__selfcheck__", "", "", "", "", "")
	if err != nil {
		g.setSelfError("无法签发自检令牌：" + err.Error())
		return
	}
	defer g.Close(probe)

	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	body := bytes.NewReader([]byte(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, selfURL, body)
	if err != nil {
		g.setSelfError(fmt.Sprintf("连不上 %s（%v），请检查 mcp.self_url", selfURL, err))
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+probe.Token)

	resp, err := g.trustedHTTP.Do(req)
	if err != nil {
		g.setSelfError(fmt.Sprintf("连不上 %s（%v），请检查 mcp.self_url", selfURL, err))
		return
	}
	defer func() { _ = resp.Body.Close() }()

	respBytes, readErr := httpclient.ReadLimited(resp.Body, 64*1024)
	if readErr != nil {
		g.setSelfError(fmt.Sprintf("读取 %s 响应失败（%v），请检查 mcp.self_url", selfURL, readErr))
		return
	}
	if resp.StatusCode == http.StatusOK && bytes.Contains(respBytes, []byte(`"result"`)) {
		now := time.Now().UTC()
		g.mu.Lock()
		g.status = SelfStatus{State: "ok", CheckedAt: &now}
		g.mu.Unlock()
		g.logger.InfoContext(ctx, "SuperAgent MCP reachable", slog.String("self_url", selfURL))
		return
	}
	g.setSelfError(fmt.Sprintf("HTTP %d — %s 不是本服务的 MCP（请检查 mcp.self_url）", resp.StatusCode, selfURL))
}

func (g *McpGrants) setSelfError(msg string) {
	now := time.Now().UTC()
	g.mu.Lock()
	g.status = SelfStatus{State: "error", Error: msg, CheckedAt: &now}
	g.mu.Unlock()
	g.logger.Error("SuperAgent MCP self-check failed", slog.String("err", msg))
}

// OpenChat issues a per-turn CHAT grant bound to ctx's tenant company.
func (g *McpGrants) OpenChat(ctx context.Context, owner, agentID, sessionID, messageID, workspaceDir string) (*Grant, error) {
	return g.open(ctx, GrantChat, owner, "", agentID, sessionID, messageID, workspaceDir)
}

// OpenTask issues a per-turn TASK grant bound to ctx's tenant company.
func (g *McpGrants) OpenTask(ctx context.Context, owner, taskID, workspaceDir string) (*Grant, error) {
	return g.open(ctx, GrantTask, owner, taskID, "", "", "", workspaceDir)
}

// OpenSuper issues a per-turn SUPER grant bound to ctx's tenant company.
func (g *McpGrants) OpenSuper(ctx context.Context, owner, agentID, sessionID, messageID, workspaceDir string) (*Grant, error) {
	return g.open(ctx, GrantSuper, owner, "", agentID, sessionID, messageID, workspaceDir)
}

func (g *McpGrants) open(ctx context.Context, kind GrantKind, owner, taskID, agentID, sessionID, messageID, workspaceDir string) (*Grant, error) {
	companyID, err := tenant.Require(ctx)
	if err != nil {
		return nil, err
	}
	var nonceBytes [24]byte
	if _, err := rand.Read(nonceBytes[:]); err != nil {
		return nil, fmt.Errorf("generate mcp grant token: %w", err)
	}
	nonceHex := hex.EncodeToString(nonceBytes[:])
	sigHex := g.computeSigHex(nonceHex, companyID)
	token := nonceHex + "." + sigHex

	grant := &Grant{
		Token:     token,
		Kind:      kind,
		Owner:     owner,
		TaskID:    taskID,
		AgentID:   agentID,
		SessionID: sessionID,
		MessageID: messageID,
		Workspace: workspaceDir,
	}

	g.mu.Lock()
	g.companies[token] = companyID
	g.grants[token] = grant
	g.mu.Unlock()
	return grant, nil
}

// Close revokes grant immediately. Safe to call with nil or repeatedly.
func (g *McpGrants) Close(grant *Grant) {
	if grant == nil {
		return
	}
	g.mu.Lock()
	delete(g.grants, grant.Token)
	delete(g.companies, grant.Token)
	g.mu.Unlock()
}

// Find validates token format & per-process HMAC in constant time, then resolves
// either an active direct grant or an active StandIn mapping.
func (g *McpGrants) Find(token string) (*Grant, bool) {
	nonceHex, sigHex, signed, validFmt := parseGrantToken(token)
	if !validFmt {
		return nil, false
	}

	g.mu.RLock()
	defer g.mu.RUnlock()

	if grant, ok := g.grants[token]; ok {
		companyID := g.companies[token]
		if !signed || g.verifySigHex(nonceHex, companyID, sigHex) {
			return grant, true
		}
		return nil, false
	}

	current, ok := g.standIns[token]
	if !ok {
		return nil, false
	}
	grant, ok := g.grants[current]
	if !ok {
		return nil, false
	}
	// Standing token was minted by this process for the same tenant as current.
	companyID := g.companies[current]
	if signed && !g.verifySigHex(nonceHex, companyID, sigHex) {
		return nil, false
	}
	return grant, true
}

// CompanyOf returns the tenant companyID associated with an open grant.
func (g *McpGrants) CompanyOf(grant *Grant) (string, error) {
	if grant == nil {
		return "", apperror.Unauthorized("MCP grant is nil")
	}
	g.mu.RLock()
	companyID, ok := g.companies[grant.Token]
	g.mu.RUnlock()
	if !ok || companyID == "" {
		return "", apperror.Unauthorized("MCP grant has no company: it was closed or not opened here")
	}
	return companyID, nil
}

// StandIn maps a warm CLI process's standing token to the active turn's current token.
func (g *McpGrants) StandIn(standing, current string) {
	if standing == "" || current == "" || standing == current {
		return
	}
	g.mu.Lock()
	g.standIns[standing] = current
	g.mu.Unlock()
}

// Release removes a warm CLI process's standing token mapping at turn end.
func (g *McpGrants) Release(standing string) {
	if standing == "" {
		return
	}
	g.mu.Lock()
	delete(g.standIns, standing)
	g.mu.Unlock()
}

// McpConfig renders the Claude-style --mcp-config JSON containing Synapse-OS's
// built-in "superagent" HTTP MCP server authenticated with grant.Token.
func (g *McpGrants) McpConfig(grant *Grant) string {
	if grant == nil {
		return ""
	}
	selfURL := g.SelfURL()
	if selfURL == "" {
		return ""
	}
	payload := map[string]any{
		"mcpServers": map[string]any{
			"superagent": map[string]any{
				"type": "http",
				"url":  selfURL,
				"headers": map[string]string{
					"Authorization": "Bearer " + grant.Token,
				},
			},
		},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return ""
	}
	return string(raw)
}

// WorkspaceFile resolves file inside grant.Workspace using double-sided
// filepath.EvalSymlinks and filepath.Rel so symlinks and sibling-prefix paths
// (such as /ws-evil/a.txt for /ws) can never escape the workspace.
func (g *McpGrants) WorkspaceFile(grant *Grant, file string) (string, error) {
	if grant == nil || strings.TrimSpace(grant.Workspace) == "" {
		return "", apperror.InvalidArg("This run has no workspace")
	}
	trimmed := strings.TrimSpace(file)
	if trimmed == "" {
		return "", apperror.InvalidArg("file is required")
	}

	wsReal, err := filepath.EvalSymlinks(grant.Workspace)
	if err != nil {
		return "", apperror.InvalidArg("Cannot read " + file + ": " + err.Error())
	}
	wsReal = filepath.Clean(wsReal)

	candidate := trimmed
	if !filepath.IsAbs(candidate) {
		candidate = filepath.Join(wsReal, candidate)
	}
	candidateClean := filepath.Clean(candidate)
	wsClean := filepath.Clean(grant.Workspace)
	if absWS, err := filepath.Abs(wsClean); err == nil {
		wsClean = filepath.Clean(absWS)
	}
	// Reject paths lexically outside the workspace BEFORE calling Lstat so
	// callers cannot use "No such file" vs "Not a file" as a host file existence oracle.
	if !isWithinLexical(wsReal, candidateClean) && !isWithinLexical(wsClean, candidateClean) {
		return "", apperror.InvalidArg("Not a file in the task workspace: " + file)
	}
	linfo, err := os.Lstat(candidateClean)
	if err != nil {
		if os.IsNotExist(err) {
			return "", apperror.InvalidArg("No such file in the task workspace: " + file)
		}
		return "", apperror.InvalidArg("Cannot read " + file + ": " + err.Error())
	}

	realPath, err := filepath.EvalSymlinks(candidateClean)
	if err != nil {
		// Uniformly reject unresolvable symlinks inside the workspace so planted
		// symlinks cannot probe host file existence or directory permissions.
		if linfo.Mode()&os.ModeSymlink != 0 {
			return "", apperror.InvalidArg("Not a file in the task workspace: " + file)
		}
		if os.IsNotExist(err) {
			return "", apperror.InvalidArg("No such file in the task workspace: " + file)
		}
		return "", apperror.InvalidArg("Cannot read " + file + ": " + err.Error())
	}
	realPath = filepath.Clean(realPath)

	if !isWithinLexical(wsReal, realPath) {
		return "", apperror.InvalidArg("Not a file in the task workspace: " + file)
	}
	info, err := os.Stat(realPath)
	if err != nil || !info.Mode().IsRegular() {
		return "", apperror.InvalidArg("Not a file in the task workspace: " + file)
	}
	return realPath, nil
}

func isWithinLexical(base, target string) bool {
	rel, err := filepath.Rel(base, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || filepath.IsAbs(rel) {
		return false
	}
	return true
}

// WithServers merges external MCP server specifications into baseConfig's
// "mcpServers" object without overwriting any already-registered server name.
func WithServers(baseConfig string, servers []model.MCPServerSpec) string {
	if len(servers) == 0 {
		return baseConfig
	}
	root := make(map[string]any)
	if strings.TrimSpace(baseConfig) != "" {
		_ = json.Unmarshal([]byte(baseConfig), &root)
	}
	all, ok := root["mcpServers"].(map[string]any)
	if !ok || all == nil {
		all = make(map[string]any)
		root["mcpServers"] = all
	}
	for _, s := range servers {
		if strings.TrimSpace(s.Name) == "" {
			continue
		}
		if _, exists := all[s.Name]; exists {
			continue
		}
		if s.Transport == model.ConnectorTransportStdio {
			args := s.Args
			if args == nil {
				args = []string{}
			}
			env := s.Env
			if env == nil {
				env = map[string]string{}
			}
			all[s.Name] = map[string]any{
				"type":    "stdio",
				"command": s.Command,
				"args":    args,
				"env":     env,
			}
			continue
		}
		typ := "http"
		if s.Transport == model.ConnectorTransportSSE {
			typ = "sse"
		}
		hdrs := s.Headers
		if hdrs == nil {
			hdrs = map[string]string{}
		}
		all[s.Name] = map[string]any{
			"type":    typ,
			"url":     s.URL,
			"headers": hdrs,
		}
	}
	raw, err := json.Marshal(root)
	if err != nil {
		return baseConfig
	}
	return string(raw)
}

// TokenIn extracts Synapse-OS's own Bearer token from an --mcp-config JSON payload.
func TokenIn(mcpConfig string) string {
	if strings.TrimSpace(mcpConfig) == "" {
		return ""
	}
	var parsed struct {
		MCPServers struct {
			SuperAgent struct {
				Headers struct {
					Authorization string `json:"Authorization"`
				} `json:"headers"`
			} `json:"superagent"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(mcpConfig), &parsed); err != nil {
		return ""
	}
	auth := parsed.MCPServers.SuperAgent.Headers.Authorization
	if strings.HasPrefix(auth, "Bearer ") {
		return strings.TrimSpace(auth[len("Bearer "):])
	}
	return ""
}

// RequireDocAccess enforces office-document read/write guardrails for SUPER grants
// (verbatim McpGrants.java:101-111).
func RequireDocAccess(grant *Grant, tool string) error {
	if grant == nil || grant.Kind != GrantSuper {
		return nil
	}
	if strings.TrimSpace(grant.SessionID) == "" {
		return NewToolError("后台处理不能读写用户的文档。")
	}
	if !slices.Contains(DocReadTools, "mcp__superagent__"+tool) {
		return NewToolError("SuperAgent 只读文档；新建或修改文档请用 start_task 交给成员去做。")
	}
	return nil
}

func (g *McpGrants) computeSigHex(nonceHex, companyID string) string {
	mac := hmac.New(sha256.New, g.hmacKey[:])
	_, _ = mac.Write([]byte(nonceHex))
	_, _ = mac.Write([]byte(":"))
	_, _ = mac.Write([]byte(companyID))
	sum := mac.Sum(nil)
	return hex.EncodeToString(sum[:8])
}

func (g *McpGrants) verifySigHex(nonceHex, companyID, gotSigHex string) bool {
	if companyID == "" {
		return false
	}
	expected := g.computeSigHex(nonceHex, companyID)
	return subtle.ConstantTimeCompare([]byte(expected), []byte(gotSigHex)) == 1
}

func parseGrantToken(token string) (nonceHex, sigHex string, signed, ok bool) {
	if token == "" {
		return "", "", false, false
	}
	if len(token) == 48 && isLowerHex(token) {
		return token, "", false, true
	}
	if len(token) == 65 && token[48] == '.' {
		nonce := token[:48]
		sig := token[49:]
		if isLowerHex(nonce) && isLowerHex(sig) {
			return nonce, sig, true, true
		}
	}
	return "", "", false, false
}

func isLowerHex(s string) bool {
	for i := range len(s) {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}
