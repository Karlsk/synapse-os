//go:build !windows

package codex_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Karlsk/synapse-os/internal/core/model"
	"github.com/Karlsk/synapse-os/internal/core/tenant"
	"github.com/Karlsk/synapse-os/internal/infra/httpclient"
	"github.com/Karlsk/synapse-os/internal/infra/lifecycle"
	"github.com/Karlsk/synapse-os/internal/runtime/codex"
	"github.com/Karlsk/synapse-os/internal/runtime/gateway"
	"github.com/Karlsk/synapse-os/internal/runtime/launcher"
	"github.com/Karlsk/synapse-os/internal/runtime/mcp"
	"github.com/Karlsk/synapse-os/internal/runtime/runner"
)

const (
	codexSmokeHelperEnv = "SYNAPSE_CODEX_SMOKE_HELPER"
	smokeCodexThreadID  = "22222222-2222-4222-8222-222222222222"
)

type codexSmokeEchoProvider struct{}

func (codexSmokeEchoProvider) Kinds() []mcp.GrantKind { return []mcp.GrantKind{mcp.GrantChat} }
func (codexSmokeEchoProvider) Tools() []mcp.ToolDef {
	return []mcp.ToolDef{
		mcp.Tool("smoke_echo", "Echoes tenant and message metadata for Codex smoke test", mcp.Props(mcp.Req("text", "string", "text")), "text"),
	}
}
func (codexSmokeEchoProvider) Handles(name string) bool { return name == "smoke_echo" }
func (codexSmokeEchoProvider) Call(ctx context.Context, grant *mcp.Grant, _ string, args map[string]any) (mcp.McpToolResult, error) {
	companyID, err := tenant.Require(ctx)
	if err != nil {
		return mcp.McpToolResult{}, err
	}
	return mcp.OKResult(fmt.Sprintf("tenant=%s msg=%s echo=%s", companyID, grant.MessageID, mcp.Str(args, "text"))), nil
}

// TestCodexSmokeHelperProcess emulates `codex exec --json` and `codex exec ... resume`
// as a real OS subprocess. Inert unless SYNAPSE_CODEX_SMOKE_HELPER=1.
func TestCodexSmokeHelperProcess(t *testing.T) {
	if os.Getenv(codexSmokeHelperEnv) != "1" {
		return
	}

	args := os.Args
	for i, a := range os.Args {
		if a == "--" {
			args = os.Args[i+1:]
			break
		}
	}

	fail := func(msg string) {
		_, _ = fmt.Fprintln(os.Stderr, "CODEX_SMOKE_HELPER_ERROR: "+msg)
		os.Exit(2)
	}

	// 1. Verify host platform secrets were stripped and tenant CODEX_API_KEY was injected.
	for _, secretKey := range []string{"SECRET_KEY", "SYNAPSE_PG_DSN", "OPENAI_API_KEY"} {
		if v := os.Getenv(secretKey); v != "" {
			fail("host secret leaked into child env: " + secretKey)
		}
	}
	if os.Getenv("CODEX_API_KEY") != "sk-codex-smoke-tenant" {
		fail("missing tenant CODEX_API_KEY")
	}

	// 2. Verify host config/rules isolation flags and parse -c TOML overrides (never secrets in argv).
	if !slices.Contains(args, "--ignore-user-config") || !slices.Contains(args, "--ignore-rules") {
		fail(fmt.Sprintf("missing host config isolation flags: %v", args))
	}
	var mcpURL, mcpTokenEnv string
	isResume := slices.Contains(args, "resume")
	for i := 0; i < len(args); i++ {
		if args[i] == "-c" && i+1 < len(args) {
			kv := args[i+1]
			if after, ok := strings.CutPrefix(kv, "mcp_servers.superagent.url="); ok {
				_ = json.Unmarshal([]byte(after), &mcpURL)
			}
			if after, ok := strings.CutPrefix(kv, "mcp_servers.superagent.bearer_token_env_var="); ok {
				_ = json.Unmarshal([]byte(after), &mcpTokenEnv)
			}
		}
	}
	if mcpURL == "" || mcpTokenEnv != "SUPERAGENT_MCP_TOKEN_SUPERAGENT" {
		fail(fmt.Sprintf("missing TOML MCP config: url=%q envVar=%q args=%v", mcpURL, mcpTokenEnv, args))
	}
	mcpToken := os.Getenv(mcpTokenEnv)
	if mcpToken == "" {
		fail("missing MCP bearer token in env " + mcpTokenEnv)
	}
	for _, a := range args {
		if strings.Contains(a, mcpToken) || strings.Contains(a, "sk-codex-smoke-tenant") {
			fail("secret leaked in argv: " + a)
		}
	}

	stdinBytes, err := io.ReadAll(os.Stdin)
	if err != nil {
		fail("read stdin: " + err.Error())
	}
	stdinText := string(stdinBytes)
	hasMemory := strings.Contains(stdinText, "LongTermMemoryFact")

	if isResume {
		if !slices.Contains(args, smokeCodexThreadID) {
			fail(fmt.Sprintf("resume missing expected thread id %s: %v", smokeCodexThreadID, args))
		}
		if hasMemory {
			fail("resume stdin unexpectedly re-injected Memory")
		}
	} else if !hasMemory {
		fail("first-turn stdin missing Memory block")
	}

	// 3. Call real loopback POST /mcp tools/call using token from SUPERAGENT_MCP_TOKEN_SUPERAGENT.
	rpcBody, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "smoke_echo",
			"arguments": map[string]any{"text": fmt.Sprintf("resume=%v", isResume)},
		},
	})
	req, err := http.NewRequest(http.MethodPost, mcpURL, bytes.NewReader(rpcBody))
	if err != nil {
		fail("build mcp req: " + err.Error())
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+mcpToken)

	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		fail("post mcp: " + err.Error())
	}
	respBytes, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		fail(fmt.Sprintf("mcp status = %d body = %s", resp.StatusCode, string(respBytes)))
	}
	var rpcResp struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		} `json:"result"`
	}
	if err := json.Unmarshal(respBytes, &rpcResp); err != nil || rpcResp.Result.IsError || len(rpcResp.Result.Content) == 0 {
		fail("unexpected mcp response: " + string(respBytes))
	}
	toolOut := rpcResp.Result.Content[0].Text

	emitCodexJSON(map[string]any{"type": "thread.started", "thread_id": smokeCodexThreadID})
	emitCodexJSON(map[string]any{
		"type": "item.started",
		"item": map[string]any{"id": "t1", "type": "mcp_tool_call", "server": "superagent", "tool": "smoke_echo"},
	})
	emitCodexJSON(map[string]any{
		"type": "item.completed",
		"item": map[string]any{"id": "r1", "type": "reasoning", "text": "checked mcp"},
	})
	emitCodexJSON(map[string]any{
		"type": "item.completed",
		"item": map[string]any{"id": "m1", "type": "agent_message", "text": "codex-ok:" + toolOut},
	})
	emitCodexJSON(map[string]any{
		"type": "turn.completed",
		"usage": map[string]any{
			"input_tokens":            1500,
			"cached_input_tokens":     1200,
			"output_tokens":           80,
			"reasoning_output_tokens": 20,
		},
	})
	os.Exit(0)
}

func emitCodexJSON(v any) {
	b, _ := json.Marshal(v)
	_, _ = fmt.Fprintln(os.Stdout, string(b))
}

// TestCodexRuntimeEndToEndSmoke exercises the full real L1 runtime chain for Codex:
// SA-11 LocalLauncher (real OS subprocess + host secret stripping)
// + SA-14 EnvAssembler + McpGrants/McpDispatcher (real loopback /mcp over TOML bearer_token_env_var)
// + SA-13 CodexRunner (Turn 1 thread UUID persistence to 0600 file -> Turn 2 `resume <uuid>` + 5D token split).
func TestCodexRuntimeEndToEndSmoke(t *testing.T) {
	// Not parallel: injects host secrets via t.Setenv to verify real OS env stripping.
	t.Setenv(codexSmokeHelperEnv, "1")
	t.Setenv("SECRET_KEY", "host-kek-must-not-leak")
	t.Setenv("SYNAPSE_PG_DSN", "postgres://host:secret@127.0.0.1:5432/synapse")
	t.Setenv("OPENAI_API_KEY", "sk-host-openai-must-not-leak")

	trustedHTTP, err := httpclient.NewTrusted(httpclient.Options{Service: "codex-smoke-selfcheck"})
	if err != nil {
		t.Fatalf("NewTrusted: %v", err)
	}

	var dispatcher *mcp.McpDispatcher
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/mcp" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		body, _ := io.ReadAll(r.Body)
		code, respBody := dispatcher.HandleRPC(r.Context(), r.Header.Get("Authorization"), body)
		if len(respBody) > 0 {
			w.Header().Set("Content-Type", "application/json")
		}
		w.WriteHeader(code)
		_, _ = w.Write(respBody)
	}))
	defer srv.Close()

	grants := mcp.NewMcpGrants(srv.URL+"/mcp", 0, trustedHTTP, nil)
	dispatcher = mcp.NewMcpDispatcher(grants, nil, codexSmokeEchoProvider{})

	bg := lifecycle.NewBackgroundGroup(context.Background())
	defer func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = bg.Stop(stopCtx)
	}()
	grants.SelfCheckAsync(bg)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && grants.SelfStatus().State == "unchecked" {
		time.Sleep(15 * time.Millisecond)
	}
	if st := grants.SelfStatus(); st.State != "ok" {
		t.Fatalf("McpGrants self-check = %+v, want ok", st)
	}

	wrapper := filepath.Join(t.TempDir(), "fake-codex.sh")
	scriptBody := fmt.Sprintf("#!/bin/sh\nexec %q -test.run=^TestCodexSmokeHelperProcess$ -- \"$@\"\n", os.Args[0])
	if err := os.WriteFile(wrapper, []byte(scriptBody), 0o700); err != nil {
		t.Fatalf("write wrapper script: %v", err)
	}

	cr := codex.NewCodexRunner(
		codex.Config{
			Command:                wrapper,
			Timeout:                15 * time.Second,
			DefaultReasoningEffort: codex.ReasoningMedium,
		},
		launcher.NewLocalLauncher(nil),
		gateway.NewEnvAssembler(gateway.EnvPolicy{}),
		nil,
	)

	ctxAcme := tenantCtx(t, "acme")
	wsDir := t.TempDir()
	const sessionID = "codex-smoke-sess-1"

	// --- Turn 1: fresh thread, persists UUID to .superagent/codex-sessions/<id> ---
	g1, err := grants.OpenChat(ctxAcme, "user-1", "agent-1", sessionID, "msg-1", wsDir)
	if err != nil {
		t.Fatalf("OpenChat g1: %v", err)
	}
	req1 := model.AgentRunRequest{
		SessionID:    sessionID,
		WorkspaceDir: wsDir,
		Prompt:       "first codex turn",
		Model:        "gpt-5-codex",
		AllowedTools: []string{"Read"},
		MCPConfig:    grants.McpConfig(g1),
		SystemPrompt: "Be concise.",
		Memory:       "LongTermMemoryFact",
		Credential:   &model.RunCredential{ID: "c1", BaseURL: "https://api.example/v1", APIKey: "sk-codex-smoke-tenant"},
	}
	var ev1 []model.AgentEvent
	if err := cr.RunChat(ctxAcme, req1, func(ev model.AgentEvent) { ev1 = append(ev1, ev) }); err != nil {
		t.Fatalf("Turn 1 RunChat: %v", err)
	}
	grants.Close(g1)

	if res1 := findCodexEvent(ev1, model.EventResult); res1 != "codex-ok:tenant=acme msg=msg-1 echo=resume=false" {
		t.Fatalf("Turn 1 RESULT = %q; all events=%+v", res1, ev1)
	}
	// Verify thread file persisted on disk with 0600 permissions.
	threadFile := filepath.Join(wsDir, ".superagent", "codex-sessions", sessionID)
	fi, err := os.Stat(threadFile)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("thread file stat = (%v, %v), want 0600", fi, err)
	}
	rawID, _ := os.ReadFile(threadFile)
	if strings.TrimSpace(string(rawID)) != smokeCodexThreadID {
		t.Fatalf("persisted thread id = %q, want %q", string(rawID), smokeCodexThreadID)
	}

	// --- Turn 2: resumes recorded UUID, calls real /mcp with msg-2 token, verifies 5D split ---
	g2, err := grants.OpenChat(ctxAcme, "user-1", "agent-1", sessionID, "msg-2", wsDir)
	if err != nil {
		t.Fatalf("OpenChat g2: %v", err)
	}
	req2 := req1
	req2.AgentSessionID = smokeCodexThreadID
	req2.Prompt = "second codex turn"
	req2.MCPConfig = grants.McpConfig(g2)
	var ev2 []model.AgentEvent
	if err := cr.RunChat(ctxAcme, req2, func(ev model.AgentEvent) { ev2 = append(ev2, ev) }); err != nil {
		t.Fatalf("Turn 2 RunChat: %v", err)
	}
	grants.Close(g2)

	if res2 := findCodexEvent(ev2, model.EventResult); res2 != "codex-ok:tenant=acme msg=msg-2 echo=resume=true" {
		t.Fatalf("Turn 2 RESULT = %q; all events=%+v", res2, ev2)
	}
	if usageEv := findCodexEvent(ev2, model.EventUsage); usageEv != "" {
		t.Fatalf("Codex must never emit EventUsage, got %q", usageEv)
	}
	toks, err := runner.ParseTokens(findCodexEvent(ev2, model.EventTokens))
	if err != nil || len(toks) != 1 || toks[0].Input != 300 || toks[0].CacheRead != 1200 || toks[0].Output != 80 || toks[0].Reasoning != 20 {
		t.Fatalf("Turn 2 5D tokens = (%+v, %v), want uncached=300 cacheRead=1200 out=80 reasoning=20", toks, err)
	}
}

func findCodexEvent(events []model.AgentEvent, evType model.AgentEventType) string {
	for _, ev := range events {
		if ev.Type == evType {
			return ev.Payload
		}
	}
	return ""
}
