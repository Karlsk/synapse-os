//go:build !windows

package claude_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Karlsk/synapse-os/internal/core/model"
	"github.com/Karlsk/synapse-os/internal/core/tenant"
	"github.com/Karlsk/synapse-os/internal/infra/httpclient"
	"github.com/Karlsk/synapse-os/internal/infra/lifecycle"
	"github.com/Karlsk/synapse-os/internal/infra/obs"
	"github.com/Karlsk/synapse-os/internal/runtime/claude"
	"github.com/Karlsk/synapse-os/internal/runtime/gateway"
	"github.com/Karlsk/synapse-os/internal/runtime/launcher"
	"github.com/Karlsk/synapse-os/internal/runtime/mcp"
	"github.com/Karlsk/synapse-os/internal/runtime/runner"
)

const smokeHelperEnv = "SYNAPSE_CLAUDE_SMOKE_HELPER"

type smokeEchoProvider struct{}

func (smokeEchoProvider) Kinds() []mcp.GrantKind { return []mcp.GrantKind{mcp.GrantChat} }
func (smokeEchoProvider) Tools() []mcp.ToolDef {
	return []mcp.ToolDef{
		mcp.Tool("smoke_echo", "Echoes tenant and turn message metadata", mcp.Props(mcp.Req("text", "string", "text")), "text"),
	}
}
func (smokeEchoProvider) Handles(name string) bool { return name == "smoke_echo" }
func (smokeEchoProvider) Call(ctx context.Context, grant *mcp.Grant, _ string, args map[string]any) (mcp.McpToolResult, error) {
	companyID, err := tenant.Require(ctx)
	if err != nil {
		return mcp.McpToolResult{}, err
	}
	return mcp.OKResult(fmt.Sprintf("tenant=%s msg=%s echo=%s", companyID, grant.MessageID, mcp.Str(args, "text"))), nil
}

// TestClaudeSmokeHelperProcess acts as a real OS subprocess emulating Claude
// Code's --input-format stream-json / --output-format stream-json protocol.
// It is inert during normal `go test` runs unless SYNAPSE_CLAUDE_SMOKE_HELPER=1.
func TestClaudeSmokeHelperProcess(t *testing.T) {
	if os.Getenv(smokeHelperEnv) != "1" {
		return
	}
	// Locate forwarded Claude CLI arguments after "--".
	args := os.Args
	for i, a := range os.Args {
		if a == "--" {
			args = os.Args[i+1:]
			break
		}
	}

	var settingsPath, mcpPath string
	for i := 0; i < len(args); i++ {
		if args[i] == "--settings" && i+1 < len(args) {
			settingsPath = args[i+1]
		}
		if args[i] == "--mcp-config" && i+1 < len(args) {
			mcpPath = args[i+1]
		}
	}

	fail := func(msg string) {
		_, _ = fmt.Fprintln(os.Stderr, "SMOKE_HELPER_ERROR: "+msg)
		os.Exit(2)
	}

	// 1. Verify host platform secrets were stripped at the OS process boundary.
	for _, secretKey := range []string{"SECRET_KEY", "SYNAPSE_PG_DSN", "SUPER_ADMIN_TOKEN"} {
		if v := os.Getenv(secretKey); v != "" {
			fail("host secret leaked into child env: " + secretKey)
		}
	}
	if os.Getenv("ANTHROPIC_API_KEY") != "sk-smoke-tenant" {
		fail("missing tenant ANTHROPIC_API_KEY")
	}
	if os.Getenv("CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC") != "1" {
		fail("missing CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1")
	}
	if os.Getenv("CLAUDE_CODE_DISABLE_AUTO_MEMORY") != "1" {
		fail("missing CLAUDE_CODE_DISABLE_AUTO_MEMORY=1")
	}

	// 2. Verify mounted --settings and --mcp-config exist on disk with strict 0600 permissions.
	for label, p := range map[string]string{"settings": settingsPath, "mcp-config": mcpPath} {
		if p == "" {
			fail("missing mounted path for " + label)
		}
		info, err := os.Stat(p)
		if err != nil {
			fail("stat " + label + ": " + err.Error())
		}
		if info.Mode().Perm() != 0o600 {
			fail(fmt.Sprintf("%s perm = %04o, want 0600", label, info.Mode().Perm()))
		}
	}

	settingsRaw, err := os.ReadFile(settingsPath)
	if err != nil {
		fail("read settings: " + err.Error())
	}
	var settingsDoc struct {
		AutoMemoryEnabled *bool             `json:"autoMemoryEnabled"`
		Env               map[string]string `json:"env"`
	}
	if err := json.Unmarshal(settingsRaw, &settingsDoc); err != nil {
		fail("parse settings: " + err.Error())
	}
	if settingsDoc.AutoMemoryEnabled == nil || *settingsDoc.AutoMemoryEnabled {
		fail("expected autoMemoryEnabled=false in settings")
	}
	if settingsDoc.Env["ANTHROPIC_API_KEY"] != "sk-smoke-tenant" || settingsDoc.Env["ANTHROPIC_AUTH_TOKEN"] != "" {
		fail(fmt.Sprintf("unexpected settings env: %+v", settingsDoc.Env))
	}

	mcpRaw, err := os.ReadFile(mcpPath)
	if err != nil {
		fail("read mcp-config: " + err.Error())
	}
	var mcpDoc struct {
		MCPServers struct {
			SuperAgent struct {
				URL     string            `json:"url"`
				Headers map[string]string `json:"headers"`
			} `json:"superagent"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(mcpRaw, &mcpDoc); err != nil {
		fail("parse mcp-config: " + err.Error())
	}
	mcpURL := mcpDoc.MCPServers.SuperAgent.URL
	mcpAuth := mcpDoc.MCPServers.SuperAgent.Headers["Authorization"]
	if mcpURL == "" || !strings.HasPrefix(mcpAuth, "Bearer ") {
		fail("invalid superagent entry in mcp-config")
	}

	// Emit startup diagnostics file path record on turn 1 so parent can verify deletion on Close.
	pid := os.Getpid()
	httpClient := &http.Client{Timeout: 5 * time.Second}

	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	turn := 0
	for sc.Scan() {
		turn++
		var inMsg struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		}
		_ = json.Unmarshal(sc.Bytes(), &inMsg)

		// Perform a REAL loopback POST /mcp tools/call using the startup standing token.
		rpcBody, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0",
			"id":      turn,
			"method":  "tools/call",
			"params": map[string]any{
				"name":      "smoke_echo",
				"arguments": map[string]any{"text": inMsg.Message.Content},
			},
		})
		req, err := http.NewRequest(http.MethodPost, mcpURL, bytes.NewReader(rpcBody))
		if err != nil {
			fail("build mcp req: " + err.Error())
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", mcpAuth)

		resp, err := httpClient.Do(req)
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
			fail("unexpected mcp rpc response: " + string(respBytes))
		}
		toolOut := rpcResp.Result.Content[0].Text

		if turn == 1 {
			emitJSON(map[string]any{
				"type":       "system",
				"subtype":    "init",
				"session_id": fmt.Sprintf("smoke-conv-pid-%d", pid),
			})
		}
		emitJSON(map[string]any{
			"type": "stream_event",
			"event": map[string]any{
				"type":          "content_block_start",
				"content_block": map[string]any{"type": "tool_use", "name": "mcp__superagent__smoke_echo"},
			},
		})
		emitJSON(map[string]any{
			"type": "user",
			"message": map[string]any{
				"content": []map[string]any{
					{
						"type":    "tool_result",
						"content": fmt.Sprintf("pid=%d settings=%s mcp=%s | %s", pid, settingsPath, mcpPath, toolOut),
					},
				},
			},
		})
		emitJSON(map[string]any{
			"type": "stream_event",
			"event": map[string]any{
				"type":  "content_block_delta",
				"delta": map[string]any{"type": "text_delta", "text": "ok:" + toolOut},
			},
		})

		// Report cumulative usage across turns like real Claude Code warm processes.
		cost := 0.12
		inTok, outTok := 100, 25
		if turn >= 2 {
			cost = 0.30
			inTok, outTok = 240, 60
		}
		emitJSON(map[string]any{
			"type":           "result",
			"is_error":       false,
			"result":         "ok:" + toolOut,
			"total_cost_usd": cost,
			"modelUsage": map[string]any{
				"claude-sonnet": map[string]any{
					"inputTokens":  inTok,
					"outputTokens": outTok,
					"costUSD":      cost,
				},
			},
		})
	}
	os.Exit(0)
}

func emitJSON(v any) {
	b, _ := json.Marshal(v)
	_, _ = fmt.Fprintln(os.Stdout, string(b))
}

// TestClaudeRuntimeEndToEndSmoke exercises the full real L1 runtime chain:
// SA-11 LocalLauncher (real OS subprocess + 0600 mounted temp files + process-group cleanup)
// + SA-14 EnvAssembler (host secret stripping) + McpGrants/McpDispatcher (real loopback /mcp HTTP)
// + SA-12 ClaudeRunner & ClaudeWarmPool (2-turn PID reuse, StandIn/Release, differential billing).
func TestClaudeRuntimeEndToEndSmoke(t *testing.T) {
	// Not parallel: injects host secrets via t.Setenv to prove real OS env stripping.
	t.Setenv(smokeHelperEnv, "1")
	t.Setenv("SECRET_KEY", "host-kek-must-be-stripped")
	t.Setenv("SYNAPSE_PG_DSN", "postgres://host:secret@127.0.0.1:5432/synapse")
	t.Setenv("SUPER_ADMIN_TOKEN", "host-admin-token-must-be-stripped")

	trustedHTTP, err := httpclient.NewTrusted(httpclient.Options{Service: "smoke-selfcheck"})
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
	dispatcher = mcp.NewMcpDispatcher(grants, nil, smokeEchoProvider{})

	// Wrapper script invokes this test binary as a real Claude-compatible subprocess.
	wrapper := filepath.Join(t.TempDir(), "fake-claude.sh")
	scriptBody := fmt.Sprintf("#!/bin/sh\nexec %q -test.run=^TestClaudeSmokeHelperProcess$ -- \"$@\"\n", os.Args[0])
	if err := os.WriteFile(wrapper, []byte(scriptBody), 0o700); err != nil {
		t.Fatalf("write wrapper script: %v", err)
	}

	metrics, err := obs.NewMetrics("smoke-test")
	if err != nil {
		t.Fatalf("NewMetrics: %v", err)
	}
	bg := lifecycle.NewBackgroundGroup(context.Background())
	defer func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = bg.Stop(stopCtx)
	}()

	localLauncher := launcher.NewLocalLauncher(nil)
	envPrep := gateway.NewEnvAssembler(gateway.EnvPolicy{})
	cr := claude.NewClaudeRunner(
		claude.Config{
			Command:      wrapper,
			Timeout:      15 * time.Second,
			WarmEnabled:  true,
			WarmMax:      4,
			WarmIdle:     time.Minute,
			ReapInterval: time.Minute,
			CloseGrace:   time.Second,
		},
		localLauncher,
		grants,
		envPrep,
		nil,
		metrics,
		bg,
	)

	// Verify startup /mcp self-check passes over real loopback HTTP.
	grants.SelfCheckAsync(bg)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && grants.SelfStatus().State == "unchecked" {
		time.Sleep(15 * time.Millisecond)
	}
	if st := grants.SelfStatus(); st.State != "ok" {
		t.Fatalf("McpGrants self-check = %+v, want ok", st)
	}

	ctxAcme := tenantCtx(t, "acme")
	wsDir := t.TempDir()

	// --- Turn 1 (cold-starts warm process, calls real /mcp with msg-1 grant) ---
	g1, err := grants.OpenChat(ctxAcme, "user-1", "agent-1", "smoke-sess-1", "msg-1", wsDir)
	if err != nil {
		t.Fatalf("OpenChat g1: %v", err)
	}
	standingToken := g1.Token
	req1 := model.AgentRunRequest{
		SessionID:    "smoke-sess-1",
		WorkspaceDir: wsDir,
		Prompt:       "hello-1",
		Model:        "claude-sonnet",
		SystemPrompt: "Be concise.",
		MCPConfig:    grants.McpConfig(g1),
		Credential:   &model.RunCredential{ID: "cred-1", APIKey: "sk-smoke-tenant"},
	}
	var ev1 []model.AgentEvent
	if err := cr.RunChat(ctxAcme, req1, func(ev model.AgentEvent) { ev1 = append(ev1, ev) }); err != nil {
		t.Fatalf("RunChat turn 1: %v", err)
	}
	grants.Close(g1)

	toolRes1 := findEventPayload(ev1, model.EventToolResult)
	if !strings.Contains(toolRes1, "tenant=acme msg=msg-1 echo=hello-1") {
		t.Fatalf("turn 1 TOOL_RESULT = %q, want real MCP reply for msg-1; all events=%+v", toolRes1, ev1)
	}
	pid1, settingsPath, mcpPath := parseHelperMeta(t, toolRes1)

	// --- Turn 2 (reuses SAME warm OS PID, calls real /mcp via StandIn -> msg-2 grant) ---
	g2, err := grants.OpenChat(ctxAcme, "user-1", "agent-1", "smoke-sess-1", "msg-2", wsDir)
	if err != nil {
		t.Fatalf("OpenChat g2: %v", err)
	}
	req2 := req1
	req2.AgentSessionID = findEventPayload(ev1, model.EventSystem)
	req2.Prompt = "hello-2"
	req2.MCPConfig = grants.McpConfig(g2)
	var ev2 []model.AgentEvent
	if err := cr.RunChat(ctxAcme, req2, func(ev model.AgentEvent) { ev2 = append(ev2, ev) }); err != nil {
		t.Fatalf("RunChat turn 2: %v", err)
	}
	grants.Close(g2)

	toolRes2 := findEventPayload(ev2, model.EventToolResult)
	if !strings.Contains(toolRes2, "tenant=acme msg=msg-2 echo=hello-2") {
		t.Fatalf("turn 2 TOOL_RESULT = %q, want StandIn MCP reply for msg-2; all events=%+v", toolRes2, ev2)
	}
	pid2, _, _ := parseHelperMeta(t, toolRes2)
	if pid2 != pid1 {
		t.Fatalf("expected warm pool PID reuse: turn1 pid=%d, turn2 pid=%d", pid1, pid2)
	}

	// Verify Turn 2 differential billing: cumulative 0.30 - 0.12 = 0.18; tokens 140 in / 35 out.
	if gotUsage := findEventPayload(ev2, model.EventUsage); gotUsage != "0.18" {
		t.Fatalf("turn 2 USAGE delta = %q, want \"0.18\"", gotUsage)
	}
	toks2, err := runner.ParseTokens(findEventPayload(ev2, model.EventTokens))
	if err != nil || len(toks2) != 1 || toks2[0].Input != 140 || toks2[0].Output != 35 {
		t.Fatalf("turn 2 TOKENS delta = (%+v, %v), want 140 in / 35 out", toks2, err)
	}

	// Verify idle standing token is immediately rejected with HTTP 401 after Turn 2 ends.
	idleReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":99,"method":"ping"}`))
	idleReq.Header.Set("Content-Type", "application/json")
	idleReq.Header.Set("Authorization", "Bearer "+standingToken)
	idleResp, err := http.DefaultClient.Do(idleReq)
	if err != nil {
		t.Fatalf("idle standing token probe: %v", err)
	}
	_ = idleResp.Body.Close()
	if idleResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("idle standing token HTTP status = %d, want 401", idleResp.StatusCode)
	}

	// Graceful close must terminate OS process and delete 0600 mounted temp files.
	if err := cr.Close(); err != nil {
		t.Fatalf("cr.Close: %v", err)
	}
	if _, err := os.Stat(settingsPath); !os.IsNotExist(err) {
		t.Fatalf("expected settings temp file %q removed on Close, stat err=%v", settingsPath, err)
	}
	if _, err := os.Stat(mcpPath); !os.IsNotExist(err) {
		t.Fatalf("expected mcp-config temp file %q removed on Close, stat err=%v", mcpPath, err)
	}
	waitDeadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(waitDeadline) {
		if err := syscall.Kill(pid1, 0); err == syscall.ESRCH {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if err := syscall.Kill(pid1, 0); err != syscall.ESRCH {
		t.Fatalf("expected warm child PID %d terminated, kill(0) err=%v", pid1, err)
	}
}

func findEventPayload(events []model.AgentEvent, evType model.AgentEventType) string {
	for _, ev := range events {
		if ev.Type == evType {
			return ev.Payload
		}
	}
	return ""
}

func parseHelperMeta(t *testing.T, toolResult string) (pid int, settingsPath, mcpPath string) {
	t.Helper()
	head, _, _ := strings.Cut(toolResult, " | ")
	for _, field := range strings.Fields(head) {
		k, v, ok := strings.Cut(field, "=")
		if !ok {
			continue
		}
		switch k {
		case "pid":
			n, err := strconv.Atoi(v)
			if err != nil {
				t.Fatalf("parse pid from %q: %v", toolResult, err)
			}
			pid = n
		case "settings":
			settingsPath = v
		case "mcp":
			mcpPath = v
		}
	}
	if pid == 0 || settingsPath == "" || mcpPath == "" {
		t.Fatalf("incomplete helper metadata in %q", toolResult)
	}
	return pid, settingsPath, mcpPath
}
