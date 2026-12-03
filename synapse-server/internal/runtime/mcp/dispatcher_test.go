package mcp_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/Karlsk/synapse-os/internal/core/apperror"
	"github.com/Karlsk/synapse-os/internal/core/tenant"
	"github.com/Karlsk/synapse-os/internal/infra/obs"
	"github.com/Karlsk/synapse-os/internal/runtime/mcp"
)

type stubToolProvider struct {
	kinds []mcp.GrantKind
	tools []mcp.ToolDef
	call  func(ctx context.Context, grant *mcp.Grant, name string, args map[string]any) (mcp.McpToolResult, error)
}

func (p *stubToolProvider) Kinds() []mcp.GrantKind { return p.kinds }
func (p *stubToolProvider) Tools() []mcp.ToolDef   { return p.tools }
func (p *stubToolProvider) Handles(name string) bool {
	for _, t := range p.tools {
		if n, _ := t["name"].(string); n == name {
			return true
		}
	}
	return false
}
func (p *stubToolProvider) Call(ctx context.Context, grant *mcp.Grant, name string, args map[string]any) (mcp.McpToolResult, error) {
	return p.call(ctx, grant, name, args)
}

func TestMcpToolsBuildersAndArgHelpers(t *testing.T) {
	t.Parallel()

	def := mcp.Tool(
		"file_write",
		"Write deliverable file",
		mcp.Props(
			mcp.Req("name", "string", "File name"),
			mcp.Opt("folder", "string", "Target folder"),
		),
		"name",
	)
	if def["name"] != "file_write" {
		t.Fatalf("Tool name = %v", def["name"])
	}
	schema := def["inputSchema"].(map[string]any)
	props := schema["properties"].(map[string]any)
	if _, ok := props["name"]; !ok {
		t.Fatalf("missing name property: %+v", props)
	}
	if _, ok := props["folder"]; !ok {
		t.Fatalf("missing folder property: %+v", props)
	}

	args := map[string]any{"name": "spec.md", "blank": "   "}
	if got := mcp.Str(args, "name"); got != "spec.md" {
		t.Fatalf("Str(name) = %q", got)
	}
	if got := mcp.Str(args, "missing"); got != "" {
		t.Fatalf("Str(missing) = %q, want empty", got)
	}
	if ptr := mcp.StrPtr(args, "blank"); ptr != nil {
		t.Fatalf("StrPtr(blank) = %v, want nil", *ptr)
	}
	if ptr := mcp.StrPtr(args, "name"); ptr == nil || *ptr != "spec.md" {
		t.Fatalf("StrPtr(name) = %v, want spec.md", ptr)
	}
	if v, err := mcp.RequireArg(args, "name"); err != nil || v != "spec.md" {
		t.Fatalf("RequireArg(name) = (%q, %v)", v, err)
	}
	if _, err := mcp.RequireArg(args, "blank"); err == nil || err.Error() != "缺少参数：blank" {
		t.Fatalf("RequireArg(blank) err = %v", err)
	}

	if owner, err := mcp.RequireOwner(&mcp.Grant{Owner: "u-1"}, "保存文件"); err != nil || owner != "u-1" {
		t.Fatalf("RequireOwner(u-1) = (%q, %v)", owner, err)
	}
	if _, err := mcp.RequireOwner(&mcp.Grant{Owner: ""}, "保存文件"); err == nil || err.Error() != "保存文件需要登录用户，本次运行没有关联用户。" {
		t.Fatalf("RequireOwner(empty) err = %v", err)
	}
}

func TestMcpDispatcherProtocolAndUnifiedDomainErrorMapping(t *testing.T) {
	t.Parallel()

	grants := mcp.NewMcpGrants("http://127.0.0.1:18080/mcp", 18080, nil, nil)
	ctx := tenantCtx(t, "acme")
	chatGrant, err := grants.OpenChat(ctx, "u-1", "ag-1", "s-1", "m-1", t.TempDir())
	if err != nil {
		t.Fatalf("OpenChat: %v", err)
	}
	defer grants.Close(chatGrant)

	var seenTenant string
	provider := &stubToolProvider{
		kinds: []mcp.GrantKind{mcp.GrantChat},
		tools: []mcp.ToolDef{
			mcp.Tool("echo", "echo", mcp.Props(mcp.Req("msg", "string", "message")), "msg"),
			mcp.Tool("err_tool", "err_tool", mcp.Props()),
			mcp.Tool("err_not_found", "err_not_found", mcp.Props()),
			mcp.Tool("err_busy", "err_busy", mcp.Props()),
			mcp.Tool("err_invalid", "err_invalid", mcp.Props()),
			mcp.Tool("err_forbidden", "err_forbidden", mcp.Props()),
			mcp.Tool("err_conflict", "err_conflict", mcp.Props()),
			mcp.Tool("err_internal", "err_internal", mcp.Props()),
			mcp.Tool("err_panic", "err_panic", mcp.Props()),
		},
		call: func(callCtx context.Context, _ *mcp.Grant, name string, args map[string]any) (mcp.McpToolResult, error) {
			seenTenant, _ = tenant.Require(callCtx)
			switch name {
			case "echo":
				return mcp.OKResult("echo:" + mcp.Str(args, "msg")), nil
			case "err_tool":
				return mcp.McpToolResult{}, mcp.NewToolError("tool failure")
			case "err_not_found":
				return mcp.McpToolResult{}, apperror.NotFound("task not found")
			case "err_busy":
				return mcp.McpToolResult{}, apperror.Busy("task already running")
			case "err_invalid":
				return mcp.McpToolResult{}, apperror.InvalidArg("bad input")
			case "err_forbidden":
				return mcp.McpToolResult{}, apperror.Forbidden("no permission")
			case "err_conflict":
				return mcp.McpToolResult{}, apperror.Conflict("already exists")
			case "err_internal":
				return mcp.McpToolResult{}, errors.New("Authorization: Bearer secret_leak_1234567890")
			case "err_panic":
				panic("unexpected provider crash")
			default:
				return mcp.McpToolResult{}, mcp.NewToolError("unexpected")
			}
		},
	}

	taskOnlyProvider := &stubToolProvider{
		kinds: []mcp.GrantKind{mcp.GrantTask},
		tools: []mcp.ToolDef{mcp.Tool("task_only", "task only", mcp.Props())},
	}

	var logBuf bytes.Buffer
	logger := slog.New(obs.NewContextHandler(obs.NewRedactingHandler(
		slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}),
	)))
	disp := mcp.NewMcpDispatcher(grants, logger, provider, taskOnlyProvider)
	auth := "Bearer " + chatGrant.Token

	// 1. Missing or invalid Bearer -> 401 empty body.
	if st, body := disp.HandleRPC(context.Background(), "", []byte(`{"jsonrpc":"2.0","id":1,"method":"ping"}`)); st != http.StatusUnauthorized || len(body) != 0 {
		t.Fatalf("unauth = (%d, %q), want (401, empty)", st, string(body))
	}
	if st, body := disp.HandleRPC(context.Background(), "Bearer invalid", []byte(`{"jsonrpc":"2.0","id":1,"method":"ping"}`)); st != http.StatusUnauthorized || len(body) != 0 {
		t.Fatalf("bad token = (%d, %q), want (401, empty)", st, string(body))
	}

	// 2. Malformed JSON -> 200 with -32700.
	st, body := disp.HandleRPC(context.Background(), auth, []byte(`{bad json`))
	if st != http.StatusOK || !strings.Contains(string(body), `-32700`) {
		t.Fatalf("bad json = (%d, %s)", st, string(body))
	}

	// 3. Notification (no id or id: null) -> 202 empty body.
	for _, raw := range []string{
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":null,"method":"notifications/initialized"}`,
	} {
		if st, body := disp.HandleRPC(context.Background(), auth, []byte(raw)); st != http.StatusAccepted || len(body) != 0 {
			t.Fatalf("notification(%s) = (%d, %q), want (202, empty)", raw, st, string(body))
		}
	}

	// 4. initialize -> 200 with protocolVersion 2024-11-05 & serverInfo.
	st, body = disp.HandleRPC(context.Background(), auth, []byte(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`))
	if st != http.StatusOK || !strings.Contains(string(body), `"protocolVersion":"2024-11-05"`) || !strings.Contains(string(body), `"name":"superagent"`) {
		t.Fatalf("initialize = (%d, %s)", st, string(body))
	}

	// 5. ping -> 200 with empty result.
	st, body = disp.HandleRPC(context.Background(), auth, []byte(`{"jsonrpc":"2.0","id":2,"method":"ping"}`))
	if st != http.StatusOK || !strings.Contains(string(body), `"result":{}`) {
		t.Fatalf("ping = (%d, %s)", st, string(body))
	}

	// 6. tools/list includes CHAT provider tools and excludes TASK-only provider tools.
	st, body = disp.HandleRPC(context.Background(), auth, []byte(`{"jsonrpc":"2.0","id":3,"method":"tools/list"}`))
	if st != http.StatusOK || !strings.Contains(string(body), `"echo"`) || strings.Contains(string(body), `"task_only"`) {
		t.Fatalf("tools/list = (%d, %s)", st, string(body))
	}

	// 7. tools/call OK restores tenant context and returns isError: false.
	st, body = disp.HandleRPC(context.Background(), auth, []byte(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"echo","arguments":{"msg":"hi"}}}`))
	if st != http.StatusOK || seenTenant != "acme" || !strings.Contains(string(body), `"text":"echo:hi"`) || !strings.Contains(string(body), `"isError":false`) {
		t.Fatalf("tools/call echo = (%d, tenant=%q, %s)", st, seenTenant, string(body))
	}

	// 8. V1 fix: McpToolError & all known domain apperrors -> HTTP 200 + result.isError: true + "错误：...".
	toolErrorCases := []struct {
		tool     string
		wantText string
	}{
		{"err_tool", "错误：tool failure"},
		{"err_not_found", "错误：task not found"},
		{"err_busy", "错误：task already running"},
		{"err_invalid", "错误：bad input"},
		{"err_forbidden", "错误：no permission"},
		{"err_conflict", "错误：already exists"},
		{"nonexistent_tool", "错误：Unknown tool: nonexistent_tool"},
	}
	for _, tc := range toolErrorCases {
		payload, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0",
			"id":      10,
			"method":  "tools/call",
			"params":  map[string]any{"name": tc.tool, "arguments": map[string]any{}},
		})
		st, body := disp.HandleRPC(context.Background(), auth, payload)
		if st != http.StatusOK {
			t.Fatalf("%s status = %d, want 200", tc.tool, st)
		}
		var resp struct {
			Error  any `json:"error"`
			Result struct {
				IsError bool `json:"isError"`
				Content []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"content"`
			} `json:"result"`
		}
		if err := json.Unmarshal(body, &resp); err != nil {
			t.Fatalf("%s unmarshal %s: %v", tc.tool, string(body), err)
		}
		if resp.Error != nil || !resp.Result.IsError || len(resp.Result.Content) != 1 || resp.Result.Content[0].Text != tc.wantText {
			t.Fatalf("%s resp = %s, want isError=true text=%q", tc.tool, string(body), tc.wantText)
		}
	}

	// 9. Unknown method -> -32601.
	st, body = disp.HandleRPC(context.Background(), auth, []byte(`{"jsonrpc":"2.0","id":5,"method":"resources/list"}`))
	if st != http.StatusOK || !strings.Contains(string(body), `-32601`) || !strings.Contains(string(body), "Method not found: resources/list") {
		t.Fatalf("unknown method = (%d, %s)", st, string(body))
	}

	// 10. Unexpected error & provider panic -> -32603, and redacted log does not leak Bearer secret.
	st, body = disp.HandleRPC(context.Background(), auth, []byte(`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"err_internal","arguments":{}}}`))
	if st != http.StatusOK || !strings.Contains(string(body), `-32603`) {
		t.Fatalf("err_internal = (%d, %s)", st, string(body))
	}
	if strings.Contains(logBuf.String(), "secret_leak_1234567890") {
		t.Fatalf("expected secret redacted in dispatcher warn log, got %s", logBuf.String())
	}

	st, body = disp.HandleRPC(context.Background(), auth, []byte(`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"err_panic","arguments":{}}}`))
	if st != http.StatusOK || !strings.Contains(string(body), `-32603`) {
		t.Fatalf("err_panic = (%d, %s)", st, string(body))
	}
}
