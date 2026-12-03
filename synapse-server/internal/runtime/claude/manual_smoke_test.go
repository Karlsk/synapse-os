//go:build manual

package claude_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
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

type manualTimeToolProvider struct{}

func (manualTimeToolProvider) Kinds() []mcp.GrantKind { return []mcp.GrantKind{mcp.GrantChat} }
func (manualTimeToolProvider) Tools() []mcp.ToolDef {
	return []mcp.ToolDef{
		mcp.Tool("smoke_ping", "Returns tenant-scoped pong with current UTC timestamp for Synapse-OS smoke test",
			mcp.Props(mcp.Req("tag", "string", "Short tag to echo back")), "tag"),
	}
}
func (manualTimeToolProvider) Handles(name string) bool { return name == "smoke_ping" }
func (manualTimeToolProvider) Call(ctx context.Context, grant *mcp.Grant, _ string, args map[string]any) (mcp.McpToolResult, error) {
	companyID, err := tenant.Require(ctx)
	if err != nil {
		return mcp.McpToolResult{}, err
	}
	return mcp.OKResult(fmt.Sprintf("PONG company=%s message=%s tag=%s utc=%s",
		companyID, grant.MessageID, mcp.Str(args, "tag"), time.Now().UTC().Format(time.RFC3339))), nil
}

// TestManualClaudeLiveSmoke runs a real 2-turn conversation against the real
// `claude` CLI binary + real Anthropic/relay API + real loopback /mcp server.
//
// Run from synapse-server/:
//
//	SYNAPSE_TEST_API_KEY="sk-ant-..." \
//	go test -tags=manual -v -run ^TestManualClaudeLiveSmoke$ ./internal/runtime/claude/...
func TestManualClaudeLiveSmoke(t *testing.T) {
	apiKey := strings.TrimSpace(os.Getenv("SYNAPSE_TEST_API_KEY"))
	if apiKey == "" {
		t.Skip("SYNAPSE_TEST_API_KEY is not set; see docs/SuperAgent-Go/L1_Runtime手动冒烟测试指南.md")
	}

	cliCmd := strings.TrimSpace(os.Getenv("SYNAPSE_TEST_CLAUDE_CMD"))
	if cliCmd == "" {
		cliCmd = claude.DefaultCommand
	}
	baseURL := strings.TrimSpace(os.Getenv("SYNAPSE_TEST_BASE_URL"))
	bearer, _ := strconv.ParseBool(strings.TrimSpace(os.Getenv("SYNAPSE_TEST_BEARER")))
	modelName := strings.TrimSpace(os.Getenv("SYNAPSE_TEST_MODEL"))

	cp := runner.NewCliPaths("", runner.NetworkOptions{
		HTTPProxy:    os.Getenv("HTTP_PROXY"),
		HTTPSProxy:   os.Getenv("HTTPS_PROXY"),
		NoProxy:      os.Getenv("NO_PROXY"),
		CABundleFile: os.Getenv("NODE_EXTRA_CA_CERTS"),
	})
	if resolved, ok := cp.Find(cliCmd); !ok {
		t.Fatalf("cannot find %q in PATH (%v); install with: npm install -g @anthropic-ai/claude-code", cliCmd, cp.SearchPath())
	} else {
		t.Logf("using real Claude CLI: %s", resolved)
	}

	trustedHTTP, err := httpclient.NewTrusted(httpclient.Options{Service: "manual-mcp-selfcheck"})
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
	dispatcher = mcp.NewMcpDispatcher(grants, nil, manualTimeToolProvider{})

	metrics, err := obs.NewMetrics("manual-smoke")
	if err != nil {
		t.Fatalf("NewMetrics: %v", err)
	}
	bg := lifecycle.NewBackgroundGroup(context.Background())
	defer func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = bg.Stop(stopCtx)
	}()

	cr := claude.NewClaudeRunner(
		claude.Config{
			Command:      cliCmd,
			Timeout:      120 * time.Second,
			WarmEnabled:  true,
			WarmMax:      2,
			WarmIdle:     5 * time.Minute,
			ReapInterval: 30 * time.Second,
			CloseGrace:   2 * time.Second,
		},
		launcher.NewLocalLauncher(cp),
		grants,
		gateway.NewEnvAssembler(gateway.EnvPolicy{
			HTTPProxy:    os.Getenv("HTTP_PROXY"),
			HTTPSProxy:   os.Getenv("HTTPS_PROXY"),
			NoProxy:      os.Getenv("NO_PROXY"),
			CABundleFile: os.Getenv("NODE_EXTRA_CA_CERTS"),
		}),
		nil,
		metrics,
		bg,
	)
	defer func() { _ = cr.Close() }()

	ctx, err := tenant.WithCompany(context.Background(), "acme-manual")
	if err != nil {
		t.Fatalf("tenant.WithCompany: %v", err)
	}

	wsDir := t.TempDir()
	sessionID := fmt.Sprintf("11111111-1111-4111-8111-%012d", time.Now().UnixNano()%1_000_000_000_000)

	runTurn := func(turn int, msgID, agentSessID, prompt string) (convID string) {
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
			AllowedTools:   []string{"mcp__superagent__smoke_ping"},
			MCPConfig:      grants.McpConfig(g),
			SystemPrompt:   "You are running inside a Synapse-OS smoke test. Reply briefly in Chinese.",
			Credential: &model.RunCredential{
				ID:      "manual-cred",
				BaseURL: baseURL,
				APIKey:  apiKey,
				Bearer:  bearer,
			},
		}

		start := time.Now()
		var firstText time.Duration
		var textBuf strings.Builder
		var sawResult, sawError bool
		err = cr.RunChat(ctx, req, func(ev model.AgentEvent) {
			switch ev.Type {
			case model.EventSystem:
				convID = ev.Payload
				t.Logf("[Turn %d][+%s] SYSTEM session=%s", turn, time.Since(start).Round(time.Millisecond), ev.Payload)
			case model.EventText:
				if firstText == 0 {
					firstText = time.Since(start)
				}
				textBuf.WriteString(ev.Payload)
			case model.EventToolUse:
				t.Logf("[Turn %d][+%s] TOOL_USE %s", turn, time.Since(start).Round(time.Millisecond), ev.Payload)
			case model.EventToolResult:
				t.Logf("[Turn %d][+%s] TOOL_RESULT %s", turn, time.Since(start).Round(time.Millisecond), ev.Payload)
			case model.EventUsage:
				t.Logf("[Turn %d][+%s] USAGE_DELTA_USD=%s", turn, time.Since(start).Round(time.Millisecond), ev.Payload)
			case model.EventTokens:
				t.Logf("[Turn %d][+%s] TOKENS_DELTA=%s", turn, time.Since(start).Round(time.Millisecond), ev.Payload)
			case model.EventResult:
				sawResult = true
				t.Logf("[Turn %d][+%s] RESULT (firstText=%s): %s", turn, time.Since(start).Round(time.Millisecond), firstText.Round(time.Millisecond), ev.Payload)
			case model.EventError:
				sawError = true
				t.Errorf("[Turn %d][+%s] ERROR: %s", turn, time.Since(start).Round(time.Millisecond), ev.Payload)
			}
		})
		if err != nil {
			t.Fatalf("RunChat turn %d error: %v", turn, err)
		}
		if sawError || !sawResult {
			t.Fatalf("Turn %d did not complete cleanly (sawResult=%v, sawError=%v, text=%q)", turn, sawResult, sawError, textBuf.String())
		}
		t.Logf("[Turn %d] WarmPool stats after turn: %+v", turn, cr.WarmPool().Stats())
		return convID
	}

	// Turn 1: Cold-start warm process + invoke real loopback MCP tool `smoke_ping`.
	convID := runTurn(1, "msg-manual-1", "", "请先调用 smoke_ping 工具（tag 填 turn1），然后记住暗号「蓝鲸-42」，用一句话回复我。")

	// Turn 2: Reuse the live warm process + verify StandIn & context memory & differential billing.
	_ = runTurn(2, "msg-manual-2", convID, "我上一轮告诉你的暗号是什么？请顺便再调用一次 smoke_ping（tag 填 turn2），简短回答。")
}
