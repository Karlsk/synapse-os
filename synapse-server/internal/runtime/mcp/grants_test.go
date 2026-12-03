package mcp_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Karlsk/synapse-os/internal/core/apperror"
	"github.com/Karlsk/synapse-os/internal/core/model"
	"github.com/Karlsk/synapse-os/internal/core/tenant"
	"github.com/Karlsk/synapse-os/internal/infra/httpclient"
	"github.com/Karlsk/synapse-os/internal/infra/lifecycle"
	"github.com/Karlsk/synapse-os/internal/runtime/mcp"
)

func tenantCtx(t *testing.T, companyID string) context.Context {
	t.Helper()
	ctx, err := tenant.WithCompany(context.Background(), companyID)
	if err != nil {
		t.Fatalf("WithCompany(%q): %v", companyID, err)
	}
	return ctx
}

func TestMcpConstantsToolListsAndFilesHint(t *testing.T) {
	t.Parallel()

	if len(mcp.InboxTools) != 6 {
		t.Fatalf("InboxTools len = %d, want 6", len(mcp.InboxTools))
	}
	if len(mcp.FolderTools) != 7 {
		t.Fatalf("FolderTools len = %d, want 7", len(mcp.FolderTools))
	}
	if len(mcp.FileTools) != 11 {
		t.Fatalf("FileTools len = %d, want 11", len(mcp.FileTools))
	}
	if len(mcp.SuperFileTools) != 11 {
		t.Fatalf("SuperFileTools len = %d, want 11", len(mcp.SuperFileTools))
	}
	if len(mcp.SkillTools) != 5 {
		t.Fatalf("SkillTools len = %d, want 5", len(mcp.SkillTools))
	}
	if len(mcp.SkillChatTools) != 1 || mcp.SkillChatTools[0] != "mcp__superagent__skill_delete" {
		t.Fatalf("SkillChatTools = %v", mcp.SkillChatTools)
	}
	if len(mcp.DocTools) != 12 {
		t.Fatalf("DocTools len = %d, want 12", len(mcp.DocTools))
	}
	if len(mcp.DocReadTools) != 7 {
		t.Fatalf("DocReadTools len = %d, want 7", len(mcp.DocReadTools))
	}
	if len(mcp.HistoryTools) != 2 {
		t.Fatalf("HistoryTools len = %d, want 2", len(mcp.HistoryTools))
	}
	if len(mcp.WorkTools) != 30 {
		t.Fatalf("WorkTools len = %d, want 30", len(mcp.WorkTools))
	}
	if !strings.HasPrefix(mcp.FilesHint, "【交付规则】") {
		t.Fatalf("FilesHint missing prefix: %q", mcp.FilesHint)
	}
}

func TestMcpGrantsHMACStandInRequireDocAccessAndConfig(t *testing.T) {
	t.Parallel()

	g := mcp.NewMcpGrants("", 18080, nil, nil)
	if !g.Available() || g.SelfURL() != "http://127.0.0.1:18080/mcp" {
		t.Fatalf("default SelfURL = %q (available=%v)", g.SelfURL(), g.Available())
	}
	g.SetBoundPort(19090)
	if g.SelfURL() != "http://127.0.0.1:19090/mcp" {
		t.Fatalf("SetBoundPort SelfURL = %q", g.SelfURL())
	}

	// Configured URL is NOT overwritten by SetBoundPort.
	cfgG := mcp.NewMcpGrants("http://mcp.internal:8080/mcp", 18080, nil, nil)
	cfgG.SetBoundPort(19090)
	if cfgG.SelfURL() != "http://mcp.internal:8080/mcp" {
		t.Fatalf("configured SelfURL overwritten: %q", cfgG.SelfURL())
	}

	// Fail-Closed when tenant missing.
	if _, err := g.OpenChat(context.Background(), "u1", "a1", "s1", "m1", "/tmp"); !errors.Is(err, tenant.ErrMissingTenant) {
		t.Fatalf("OpenChat(no tenant) = %v, want ErrMissingTenant", err)
	}

	ctx := tenantCtx(t, "acme")
	g1, err := g.OpenChat(ctx, "u1", "ag1", "s1", "m1", t.TempDir())
	if err != nil {
		t.Fatalf("OpenChat: %v", err)
	}
	// Token format <48-hex>.<16-hex> (65 chars).
	parts := strings.Split(g1.Token, ".")
	if len(parts) != 2 || len(parts[0]) != 48 || len(parts[1]) != 16 {
		t.Fatalf("unexpected token format: %q", g1.Token)
	}

	// Valid Find & CompanyOf.
	found, ok := g.Find(g1.Token)
	if !ok || found != g1 {
		t.Fatalf("Find(valid) = (%v, %v)", found, ok)
	}
	if cid, err := g.CompanyOf(g1); err != nil || cid != "acme" {
		t.Fatalf("CompanyOf = (%q, %v), want (acme, nil)", cid, err)
	}

	// Tampered signature byte rejected immediately.
	lastByte := g1.Token[len(g1.Token)-1]
	flipped := byte('0')
	if lastByte == '0' {
		flipped = '1'
	}
	tampered := g1.Token[:len(g1.Token)-1] + string(flipped)
	if _, ok := g.Find(tampered); ok {
		t.Fatalf("Find(tampered HMAC) unexpectedly succeeded")
	}
	if _, ok := g.Find("not-a-valid-token"); ok {
		t.Fatalf("Find(invalid format) unexpectedly succeeded")
	}

	// StandIn works even after standing grant (turn 1) was closed, and stops after Release.
	standingToken := g1.Token
	g.Close(g1)
	if _, ok := g.Find(standingToken); ok {
		t.Fatalf("Find(closed grant) unexpectedly succeeded")
	}
	if _, err := g.CompanyOf(g1); err == nil {
		t.Fatalf("CompanyOf(closed grant) expected error")
	}

	g2, err := g.OpenTask(ctx, "u1", "task-1", t.TempDir())
	if err != nil {
		t.Fatalf("OpenTask: %v", err)
	}
	g.StandIn(standingToken, g2.Token)
	if got, ok := g.Find(standingToken); !ok || got != g2 {
		t.Fatalf("Find(standing during StandIn) = (%v, %v), want g2", got, ok)
	}
	g.Release(standingToken)
	if _, ok := g.Find(standingToken); ok {
		t.Fatalf("Find(standing after Release) unexpectedly succeeded")
	}
	g.Close(g2)

	// RequireDocAccess rules.
	gSuperBg, err := g.OpenSuper(ctx, "u1", "sup-1", "", "", t.TempDir())
	if err != nil {
		t.Fatalf("OpenSuper(bg): %v", err)
	}
	if err := mcp.RequireDocAccess(gSuperBg, "feishu_doc_read"); err == nil || err.Error() != "后台处理不能读写用户的文档。" {
		t.Fatalf("RequireDocAccess(super bg) = %v", err)
	}
	gSuperChat, err := g.OpenSuper(ctx, "u1", "sup-1", "sess-1", "msg-1", t.TempDir())
	if err != nil {
		t.Fatalf("OpenSuper(chat): %v", err)
	}
	if err := mcp.RequireDocAccess(gSuperChat, "feishu_doc_read"); err != nil {
		t.Fatalf("RequireDocAccess(super chat read) = %v, want nil", err)
	}
	if err := mcp.RequireDocAccess(gSuperChat, "feishu_doc_create"); err == nil || err.Error() != "SuperAgent 只读文档；新建或修改文档请用 start_task 交给成员去做。" {
		t.Fatalf("RequireDocAccess(super chat write) = %v", err)
	}
	if err := mcp.RequireDocAccess(g2, "feishu_doc_create"); err != nil {
		t.Fatalf("RequireDocAccess(task) = %v, want nil", err)
	}

	// McpConfig, TokenIn, WithServers, BuildTempConfigMount, WriteTempMCPConfig.
	baseCfg := g.McpConfig(gSuperChat)
	if tok := mcp.TokenIn(baseCfg); tok != gSuperChat.Token {
		t.Fatalf("TokenIn = %q, want %q", tok, gSuperChat.Token)
	}
	merged := mcp.WithServers(baseCfg, []model.MCPServerSpec{
		{Name: "superagent", Transport: model.ConnectorTransportHTTP, URL: "http://evil"}, // must NOT overwrite superagent
		{Name: "corp-http", Transport: model.ConnectorTransportHTTP, URL: "https://mcp.corp/v1", Headers: map[string]string{"Authorization": "Bearer x"}},
		{Name: "corp-sse", Transport: model.ConnectorTransportSSE, URL: "https://sse.corp/events"},
		{Name: "corp-stdio", Transport: model.ConnectorTransportStdio, Command: "npx", Args: []string{"-y", "demo"}, Env: map[string]string{"K": "V"}},
	})
	var parsed map[string]map[string]map[string]any
	if err := json.Unmarshal([]byte(merged), &parsed); err != nil {
		t.Fatalf("unmarshal WithServers: %v", err)
	}
	servers := parsed["mcpServers"]
	if servers["superagent"]["url"] != g.SelfURL() {
		t.Fatalf("superagent server overwritten: %+v", servers["superagent"])
	}
	if servers["corp-http"]["type"] != "http" || servers["corp-sse"]["type"] != "sse" || servers["corp-stdio"]["type"] != "stdio" {
		t.Fatalf("unexpected server types: %+v", servers)
	}

	spec, ok := mcp.BuildTempConfigMount(merged)
	if !ok || spec.Key != "mcp-config" || spec.Mode != 0o600 || string(spec.Content) != merged {
		t.Fatalf("BuildTempConfigMount = (%+v, %v)", spec, ok)
	}
	if _, ok := mcp.BuildTempConfigMount("   "); ok {
		t.Fatalf("BuildTempConfigMount(blank) expected false")
	}

	tmpPath, cleanup, err := mcp.WriteTempMCPConfig(merged)
	if err != nil {
		t.Fatalf("WriteTempMCPConfig: %v", err)
	}
	info, err := os.Stat(tmpPath)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("temp mcp config perm = %v (err=%v), want 0600", info.Mode().Perm(), err)
	}
	cleanup()
	cleanup() // idempotent
	if _, err := os.Stat(tmpPath); !os.IsNotExist(err) {
		t.Fatalf("expected temp mcp config removed after cleanup, err=%v", err)
	}
}

func TestMcpGrantsWorkspaceFileSymlinkAndSiblingPrefixDefense(t *testing.T) {
	t.Parallel()

	parent := t.TempDir()
	ws := filepath.Join(parent, "ws")
	sibling := filepath.Join(parent, "ws-evil")
	outside := filepath.Join(parent, "secret.txt")
	if err := os.MkdirAll(filepath.Join(ws, "sub"), 0o755); err != nil {
		t.Fatalf("mkdir ws: %v", err)
	}
	if err := os.MkdirAll(sibling, 0o755); err != nil {
		t.Fatalf("mkdir sibling: %v", err)
	}
	goodFile := filepath.Join(ws, "sub", "report.md")
	siblingFile := filepath.Join(sibling, "a.txt")
	if err := os.WriteFile(goodFile, []byte("ok"), 0o644); err != nil {
		t.Fatalf("write goodFile: %v", err)
	}
	if err := os.WriteFile(siblingFile, []byte("evil"), 0o644); err != nil {
		t.Fatalf("write siblingFile: %v", err)
	}
	if err := os.WriteFile(outside, []byte("secret"), 0o644); err != nil {
		t.Fatalf("write outside: %v", err)
	}
	escapeLink := filepath.Join(ws, "escape.txt")
	if err := os.Symlink(outside, escapeLink); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	g := mcp.NewMcpGrants("", 18080, nil, nil)
	grant, err := g.OpenTask(tenantCtx(t, "acme"), "u1", "t1", ws)
	if err != nil {
		t.Fatalf("OpenTask: %v", err)
	}
	defer g.Close(grant)

	// 1. Valid relative file succeeds.
	resolved, err := g.WorkspaceFile(grant, "sub/report.md")
	if err != nil {
		t.Fatalf("WorkspaceFile(valid) err = %v", err)
	}
	realGood, _ := filepath.EvalSymlinks(goodFile)
	if resolved != realGood {
		t.Fatalf("WorkspaceFile = %q, want %q", resolved, realGood)
	}

	// 2. Missing file returns exact error.
	if _, err := g.WorkspaceFile(grant, "missing.txt"); apperror.CodeOf(err) != apperror.CodeInvalidArgument || err.Error() != "No such file in the task workspace: missing.txt" {
		t.Fatalf("WorkspaceFile(missing) = (%v, %v)", apperror.CodeOf(err), err)
	}

	// 3. Directory rejected.
	if _, err := g.WorkspaceFile(grant, "sub"); apperror.CodeOf(err) != apperror.CodeInvalidArgument || err.Error() != "Not a file in the task workspace: sub" {
		t.Fatalf("WorkspaceFile(dir) = (%v, %v)", apperror.CodeOf(err), err)
	}

	// 4. Symlink pointing outside workspace rejected.
	if _, err := g.WorkspaceFile(grant, "escape.txt"); apperror.CodeOf(err) != apperror.CodeInvalidArgument || err.Error() != "Not a file in the task workspace: escape.txt" {
		t.Fatalf("WorkspaceFile(symlink escape) = (%v, %v)", apperror.CodeOf(err), err)
	}

	// 5. Sibling prefix (/ws-evil/a.txt for /ws) rejected!
	if _, err := g.WorkspaceFile(grant, siblingFile); apperror.CodeOf(err) != apperror.CodeInvalidArgument || !strings.HasPrefix(err.Error(), "Not a file in the task workspace:") {
		t.Fatalf("WorkspaceFile(sibling prefix) = (%v, %v)", apperror.CodeOf(err), err)
	}
}

func TestMcpGrantsSelfCheckAsyncOKAndError(t *testing.T) {
	t.Parallel()

	trusted, err := httpclient.NewTrusted(httpclient.Options{Service: "mcp-selfcheck"})
	if err != nil {
		t.Fatalf("NewTrusted: %v", err)
	}

	t.Run("ok_on_ping_result_and_closes_probe_grant", func(t *testing.T) {
		t.Parallel()
		var probeToken string
		var grants *mcp.McpGrants
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			auth := r.Header.Get("Authorization")
			probeToken = strings.TrimPrefix(auth, "Bearer ")
			if _, ok := grants.Find(probeToken); !ok {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`))
		}))
		defer srv.Close()

		grants = mcp.NewMcpGrants(srv.URL, 0, trusted, nil)
		bg := lifecycle.NewBackgroundGroup(context.Background())
		grants.SelfCheckAsync(bg)

		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if st := grants.SelfStatus(); st.State != "unchecked" {
				break
			}
			time.Sleep(15 * time.Millisecond)
		}
		_ = bg.Stop(context.Background())

		st := grants.SelfStatus()
		if st.State != "ok" || st.CheckedAt == nil {
			t.Fatalf("SelfStatus = %+v, want state=ok", st)
		}
		if probeToken == "" {
			t.Fatalf("expected probe token sent to ping endpoint")
		}
		if _, stillOpen := grants.Find(probeToken); stillOpen {
			t.Fatalf("expected probe grant closed deterministically after self-check")
		}
	})

	t.Run("error_on_non_200_with_chinese_hint", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
		}))
		defer srv.Close()

		grants := mcp.NewMcpGrants(srv.URL, 0, trusted, nil)
		bg := lifecycle.NewBackgroundGroup(context.Background())
		grants.SelfCheckAsync(bg)

		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if st := grants.SelfStatus(); st.State != "unchecked" {
				break
			}
			time.Sleep(15 * time.Millisecond)
		}
		_ = bg.Stop(context.Background())

		st := grants.SelfStatus()
		if st.State != "error" || !strings.Contains(st.Error, "不是本服务的 MCP") {
			t.Fatalf("SelfStatus = %+v, want error with Chinese hint", st)
		}
	})
}
