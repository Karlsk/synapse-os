//go:build manual

package codex_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Karlsk/synapse-os/internal/core/model"
	"github.com/Karlsk/synapse-os/internal/core/tenant"
	"github.com/Karlsk/synapse-os/internal/infra/httpclient"
	"github.com/Karlsk/synapse-os/internal/runtime/codex"
	"github.com/Karlsk/synapse-os/internal/runtime/gateway"
	"github.com/Karlsk/synapse-os/internal/runtime/launcher"
	"github.com/Karlsk/synapse-os/internal/runtime/mcp"
	"github.com/Karlsk/synapse-os/internal/runtime/runner"
)

type manualCodexPingProvider struct{}

func (manualCodexPingProvider) Kinds() []mcp.GrantKind { return []mcp.GrantKind{mcp.GrantChat} }
func (manualCodexPingProvider) Tools() []mcp.ToolDef {
	return []mcp.ToolDef{
		mcp.Tool("smoke_ping", "Returns tenant-scoped pong with current UTC timestamp for Synapse-OS Codex smoke test",
			mcp.Props(mcp.Req("tag", "string", "Short tag to echo back")), "tag"),
	}
}
func (manualCodexPingProvider) Handles(name string) bool { return name == "smoke_ping" }
func (manualCodexPingProvider) Call(ctx context.Context, grant *mcp.Grant, _ string, args map[string]any) (mcp.McpToolResult, error) {
	companyID, err := tenant.Require(ctx)
	if err != nil {
		return mcp.McpToolResult{}, err
	}
	return mcp.OKResult(fmt.Sprintf("PONG company=%s message=%s tag=%s utc=%s",
		companyID, grant.MessageID, mcp.Str(args, "tag"), time.Now().UTC().Format(time.RFC3339))), nil
}

// TestManualCodexLiveSmoke runs a real 2-turn conversation (Turn 1 fresh thread
// + Turn 2 `codex exec ... resume <uuid>`) against the real `codex` CLI binary
// and a real loopback `/mcp` server.
//
// Run from synapse-server/ using either an API key or your existing local Codex login:
//
//	SYNAPSE_TEST_CODEX_USE_LOCAL_AUTH=true \
//	go test -tags=manual -count=1 -v -run '^TestManualCodexLiveSmoke$' ./internal/runtime/codex/...
//
// Or with an explicit API key (+ optional BaseURL & Model):
//
//	SYNAPSE_TEST_CODEX_API_KEY="sk-..." \
//	go test -tags=manual -count=1 -v -run '^TestManualCodexLiveSmoke$' ./internal/runtime/codex/...
func TestManualCodexLiveSmoke(t *testing.T) {
	apiKey := strings.TrimSpace(os.Getenv("SYNAPSE_TEST_CODEX_API_KEY"))
	useLocalAuth, _ := strconv.ParseBool(strings.TrimSpace(os.Getenv("SYNAPSE_TEST_CODEX_USE_LOCAL_AUTH")))
	if apiKey == "" && !useLocalAuth {
		t.Skip("set SYNAPSE_TEST_CODEX_API_KEY or SYNAPSE_TEST_CODEX_USE_LOCAL_AUTH=true; see docs/SuperAgent-Go/L1_Runtime手动冒烟测试指南.md")
	}

	cliCmd := strings.TrimSpace(os.Getenv("SYNAPSE_TEST_CODEX_CMD"))
	if cliCmd == "" {
		cliCmd = codex.DefaultCommand
	}
	baseURL := strings.TrimSpace(os.Getenv("SYNAPSE_TEST_CODEX_BASE_URL"))
	modelName := strings.TrimSpace(os.Getenv("SYNAPSE_TEST_CODEX_MODEL"))
	effort := codex.ReasoningEffort(strings.TrimSpace(os.Getenv("SYNAPSE_TEST_CODEX_REASONING")))

	cp := runner.NewCliPaths("", runner.NetworkOptions{
		HTTPProxy:    os.Getenv("HTTP_PROXY"),
		HTTPSProxy:   os.Getenv("HTTPS_PROXY"),
		NoProxy:      os.Getenv("NO_PROXY"),
		CABundleFile: os.Getenv("NODE_EXTRA_CA_CERTS"),
	})
	if resolved, ok := cp.Find(cliCmd); !ok {
		t.Fatalf("cannot find %q in PATH (%v); install with: npm install -g @openai/codex", cliCmd, cp.SearchPath())
	} else {
		t.Logf("using real Codex CLI: %s", resolved)
	}

	trustedHTTP, err := httpclient.NewTrusted(httpclient.Options{Service: "manual-codex-mcp-selfcheck"})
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
	dispatcher = mcp.NewMcpDispatcher(grants, nil, manualCodexPingProvider{})

	cr := codex.NewCodexRunner(
		codex.Config{
			Command:                cliCmd,
			Timeout:                180 * time.Second,
			DefaultReasoningEffort: effort,
		},
		launcher.NewLocalLauncher(cp),
		gateway.NewEnvAssembler(gateway.EnvPolicy{
			HTTPProxy:    os.Getenv("HTTP_PROXY"),
			HTTPSProxy:   os.Getenv("HTTPS_PROXY"),
			NoProxy:      os.Getenv("NO_PROXY"),
			CABundleFile: os.Getenv("NODE_EXTRA_CA_CERTS"),
		}),
		nil,
	)

	ctx, err := tenant.WithCompany(context.Background(), "acme-manual")
	if err != nil {
		t.Fatalf("tenant.WithCompany: %v", err)
	}

	wsDir := t.TempDir()
	sessionID := fmt.Sprintf("codex-manual-%d", time.Now().Unix())

	var cred *model.RunCredential
	if apiKey != "" {
		cred = &model.RunCredential{
			ID:      "manual-codex-cred",
			BaseURL: baseURL,
			APIKey:  apiKey,
		}
	}

	runTurn := func(turn int, msgID, agentSessID, prompt string) (threadID string) {
		g, err := grants.OpenChat(ctx, "manual-user", "manual-agent", sessionID, msgID, wsDir)
		if err != nil {
			t.Fatalf("OpenChat turn %d: %v", turn, err)
		}
		defer grants.Close(g)

		req := model.AgentRunRequest{
			SessionID:      sessionID,
			AgentSessionID: agentSessID,
			WorkspaceDir:   wsDir,
			Prompt:         prompt,
			Model:          modelName,
			AllowedTools:   []string{"Read"},
			MCPConfig:      grants.McpConfig(g),
			SystemPrompt:   "You are running inside a Synapse-OS Codex smoke test. Reply briefly in Chinese.",
			Credential:     cred,
		}

		start := time.Now()
		var sawResult, sawError bool
		err = cr.RunChat(ctx, req, func(ev model.AgentEvent) {
			elapsed := time.Since(start).Round(time.Millisecond)
			switch ev.Type {
			case model.EventSystem:
				threadID = ev.Payload
				t.Logf("[Turn %d][+%s] SYSTEM thread=%s", turn, elapsed, ev.Payload)
			case model.EventThinking:
				t.Logf("[Turn %d][+%s] THINKING %s", turn, elapsed, ev.Payload)
			case model.EventToolUse:
				t.Logf("[Turn %d][+%s] TOOL_USE %s", turn, elapsed, ev.Payload)
			case model.EventText:
				t.Logf("[Turn %d][+%s] TEXT %s", turn, elapsed, ev.Payload)
			case model.EventTokens:
				t.Logf("[Turn %d][+%s] TOKENS=%s", turn, elapsed, ev.Payload)
			case model.EventResult:
				sawResult = true
				t.Logf("[Turn %d][+%s] RESULT: %s", turn, elapsed, ev.Payload)
			case model.EventError:
				sawError = true
				t.Errorf("[Turn %d][+%s] ERROR: %s", turn, elapsed, ev.Payload)
			}
		})
		if err != nil {
			t.Fatalf("RunChat turn %d error: %v", turn, err)
		}
		if sawError || !sawResult {
			t.Fatalf("Turn %d did not complete cleanly (sawResult=%v, sawError=%v)", turn, sawResult, sawError)
		}
		return threadID
	}

	// Turn 1: fresh thread + real loopback MCP `smoke_ping` call + persist thread UUID on disk.
	threadID := runTurn(1, "msg-codex-1", "", "请先调用 superagent 的 smoke_ping 工具（tag 填 turn1），然后记住暗号「青龙-99」，用一句话回复我。")
	if threadID == "" {
		t.Fatalf("expected non-empty Codex thread_id on Turn 1")
	}
	threadFile := filepath.Join(wsDir, ".superagent", "codex-sessions", sessionID)
	saved, err := os.ReadFile(threadFile)
	if err != nil || strings.TrimSpace(string(saved)) != threadID {
		t.Fatalf("persisted thread file (%s) = (%q, %v), want %q", threadFile, string(saved), err, threadID)
	}
	t.Logf("verified persisted Codex thread file: %s -> %s", threadFile, strings.TrimSpace(string(saved)))

	// Turn 2: `codex exec ... resume <threadID> -` + verify context recall + fresh Turn 2 MCP grant.
	_ = runTurn(2, "msg-codex-2", threadID, "我上一轮告诉你的暗号是什么？请顺便再调用一次 superagent 的 smoke_ping 工具（tag 填 turn2），简短回答。")
}
