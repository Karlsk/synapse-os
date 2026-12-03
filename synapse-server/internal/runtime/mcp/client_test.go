package mcp_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Karlsk/synapse-os/internal/core/apperror"
	"github.com/Karlsk/synapse-os/internal/core/model"
	"github.com/Karlsk/synapse-os/internal/core/spi"
	"github.com/Karlsk/synapse-os/internal/infra/httpclient"
	"github.com/Karlsk/synapse-os/internal/runtime/mcp"
)

type fakeStdioHandle struct {
	stdin  io.WriteCloser
	stdout io.ReadCloser
	waitFn func() (int, error)
	killed atomic.Bool
	closed atomic.Bool
}

func (h *fakeStdioHandle) Stdin() io.WriteCloser         { return h.stdin }
func (h *fakeStdioHandle) Stdout() io.ReadCloser         { return h.stdout }
func (h *fakeStdioHandle) Stderr() io.ReadCloser         { return nil }
func (h *fakeStdioHandle) Wait() (int, error)            { return h.waitFn() }
func (h *fakeStdioHandle) Terminate(time.Duration) error { h.killed.Store(true); return nil }
func (h *fakeStdioHandle) Kill() error {
	h.killed.Store(true)
	if h.stdin != nil {
		_ = h.stdin.Close()
	}
	if h.stdout != nil {
		_ = h.stdout.Close()
	}
	return nil
}
func (h *fakeStdioHandle) Close() error {
	h.closed.Store(true)
	return nil
}

type fakeStdioLauncher struct {
	lastSpec spi.ProcessSpec
	startFn  func(ctx context.Context, spec spi.ProcessSpec) (spi.ProcessHandle, error)
}

func (f *fakeStdioLauncher) Mode() string { return "fake" }
func (f *fakeStdioLauncher) Start(ctx context.Context, spec spi.ProcessSpec) (spi.ProcessHandle, error) {
	f.lastSpec = spec
	return f.startFn(ctx, spec)
}

func newTestHTTPClients(t *testing.T) (trusted, untrusted *httpclient.Client) {
	t.Helper()
	var err error
	trusted, err = httpclient.NewTrusted(httpclient.Options{Service: "mcp-trusted", Streaming: true})
	if err != nil {
		t.Fatalf("NewTrusted: %v", err)
	}
	untrusted, err = httpclient.NewUntrustedEgress(httpclient.Options{Service: "mcp-untrusted", Streaming: true})
	if err != nil {
		t.Fatalf("NewUntrustedEgress: %v", err)
	}
	return trusted, untrusted
}

func TestNewMcpClientValidatesClientProfiles(t *testing.T) {
	t.Parallel()

	trusted, untrusted := newTestHTTPClients(t)

	if _, err := mcp.NewMcpClient(nil, untrusted, untrusted, nil); apperror.CodeOf(err) != apperror.CodeInvalidArgument {
		t.Fatalf("wrong trusted profile err = %v, want InvalidArg", err)
	}
	if _, err := mcp.NewMcpClient(nil, trusted, trusted, nil); apperror.CodeOf(err) != apperror.CodeInvalidArgument {
		t.Fatalf("wrong untrusted profile err = %v, want InvalidArg", err)
	}
	if _, err := mcp.NewMcpClient(nil, nil, untrusted, nil); apperror.CodeOf(err) != apperror.CodeInvalidArgument {
		t.Fatalf("nil trusted client err = %v, want InvalidArg", err)
	}
	if _, err := mcp.NewMcpClient(nil, trusted, nil, nil); apperror.CodeOf(err) != apperror.CodeInvalidArgument {
		t.Fatalf("nil untrusted client err = %v, want InvalidArg", err)
	}
	if _, err := mcp.NewMcpClient(nil, trusted, untrusted, nil); err != nil {
		t.Fatalf("valid clients err = %v", err)
	}
}

func TestMcpClientStreamableHTTPPaginationSSEAndEgressIsolation(t *testing.T) {
	t.Parallel()

	trusted, untrusted := newTestHTTPClients(t)
	client, err := mcp.NewMcpClient(nil, trusted, untrusted, nil)
	if err != nil {
		t.Fatalf("NewMcpClient: %v", err)
	}

	var sawSessionID atomic.Bool
	var sawCustomHeader atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Custom-Key") == "val-1" {
			sawCustomHeader.Store(true)
		}
		var req struct {
			ID     *int           `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		switch req.Method {
		case "initialize":
			w.Header().Set("Mcp-Session-Id", "sess-abc")
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":{"protocolVersion":"2025-06-18"}}`, *req.ID)
		case "notifications/initialized":
			if r.Header.Get("Mcp-Session-Id") == "sess-abc" {
				sawSessionID.Store(true)
			}
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			if r.Header.Get("Mcp-Session-Id") != "sess-abc" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			cursor, _ := req.Params["cursor"].(string)
			if cursor == "" {
				// Page 1 via text/event-stream branch.
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = fmt.Fprintf(w, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":%d,\"result\":{\"tools\":[{\"name\":\"tool_a\"}],\"nextCursor\":\"page2\"}}\n\n", *req.ID)
				return
			}
			// Page 2 via application/json branch.
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":{"tools":[{"name":"tool_b"}]}}`, *req.ID)
		}
	}))
	defer srv.Close()

	spec := model.MCPServerSpec{
		Name:      "corp-http",
		Transport: model.ConnectorTransportHTTP,
		URL:       srv.URL,
		Headers:   map[string]string{"X-Custom-Key": "val-1"},
	}

	// 1. Default TrustUntrusted MUST block 127.0.0.1 loopback via L0 UntrustedEgressClient.
	if _, err := client.ListTools(context.Background(), spec, 5*time.Second, mcp.TrustUntrusted); !errors.Is(err, apperror.ErrEgressDenied) {
		t.Fatalf("TrustUntrusted on 127.0.0.1 err = %v, want ErrEgressDenied", err)
	}

	// 2. TrustInternalAdmin succeeds across JSON + SSE + 2-page cursor pagination.
	tools, err := client.ListTools(context.Background(), spec, 5*time.Second, mcp.TrustInternalAdmin)
	if err != nil {
		t.Fatalf("ListTools(TrustInternalAdmin): %v", err)
	}
	if len(tools) != 2 || tools[0]["name"] != "tool_a" || tools[1]["name"] != "tool_b" {
		t.Fatalf("tools = %+v, want [tool_a, tool_b]", tools)
	}
	if !sawSessionID.Load() || !sawCustomHeader.Load() {
		t.Fatalf("expected Mcp-Session-Id and custom header propagated")
	}

	// 3. HTTP 401 maps to localized auth error.
	srv401 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte("invalid token"))
	}))
	defer srv401.Close()

	_, err = client.ListTools(context.Background(), model.MCPServerSpec{
		Name:      "unauth",
		Transport: model.ConnectorTransportHTTP,
		URL:       srv401.URL,
	}, 5*time.Second, mcp.TrustInternalAdmin)
	if err == nil || !strings.Contains(err.Error(), "授权无效或已过期，请重新授权") {
		t.Fatalf("401 err = %v, want localized auth error", err)
	}
}

func TestMcpClientLegacySSERelativeEndpointAndIDCorrelation(t *testing.T) {
	t.Parallel()

	trusted, untrusted := newTestHTTPClients(t)
	client, err := mcp.NewMcpClient(nil, trusted, untrusted, nil)
	if err != nil {
		t.Fatalf("NewMcpClient: %v", err)
	}

	msgCh := make(chan string, 16)
	var sseClosed atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/sse" {
			w.Header().Set("Content-Type", "text/event-stream")
			flusher := w.(http.Flusher)
			_, _ = fmt.Fprint(w, "event: endpoint\ndata: /rpc?sid=42\n\n")
			flusher.Flush()
			for {
				select {
				case msg := <-msgCh:
					_, _ = fmt.Fprintf(w, "event: message\ndata: %s\n\n", msg)
					flusher.Flush()
				case <-r.Context().Done():
					sseClosed.Store(true)
					return
				}
			}
		}
		if r.Method == http.MethodPost && r.URL.Path == "/rpc" && r.URL.Query().Get("sid") == "42" {
			var req struct {
				ID     *int   `json:"id"`
				Method string `json:"method"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			w.WriteHeader(http.StatusAccepted)
			if req.ID == nil {
				return
			}
			switch req.Method {
			case "initialize":
				msgCh <- fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"protocolVersion":"2025-06-18"}}`, *req.ID)
			case "tools/list":
				msgCh <- fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"tools":[{"name":"sse_tool"}]}}`, *req.ID)
			}
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	tools, err := client.ListTools(context.Background(), model.MCPServerSpec{
		Name:      "legacy-sse",
		Transport: model.ConnectorTransportSSE,
		URL:       srv.URL + "/sse",
	}, 5*time.Second, mcp.TrustInternalAdmin)
	if err != nil {
		t.Fatalf("ListTools(SSE): %v", err)
	}
	if len(tools) != 1 || tools[0]["name"] != "sse_tool" {
		t.Fatalf("SSE tools = %+v, want [sse_tool]", tools)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !sseClosed.Load() {
		time.Sleep(15 * time.Millisecond)
	}
	if !sseClosed.Load() {
		t.Fatalf("expected SSE GET stream closed cleanly after ListTools returned")
	}
}

func TestMcpClientStdioDiscoveryEarlyExitAndCleanup(t *testing.T) {
	t.Parallel()

	trusted, untrusted := newTestHTTPClients(t)

	t.Run("discovers_tools_and_kills_closes_process", func(t *testing.T) {
		t.Parallel()
		var handle *fakeStdioHandle
		fl := &fakeStdioLauncher{
			startFn: func(_ context.Context, _ spi.ProcessSpec) (spi.ProcessHandle, error) {
				inR, inW := io.Pipe()
				outR, outW := io.Pipe()
				done := make(chan struct{})
				go func() {
					defer close(done)
					defer outW.Close()
					// Emit noisy non-JSON banner lines before valid JSON-RPC replies.
					_, _ = fmt.Fprintln(outW, "starting mcp server...")
					_, _ = fmt.Fprintln(outW, "{not valid json banner")
					sc := bufio.NewScanner(inR)
					for sc.Scan() {
						var req struct {
							ID     *int   `json:"id"`
							Method string `json:"method"`
						}
						if err := json.Unmarshal(sc.Bytes(), &req); err != nil || req.ID == nil {
							continue
						}
						switch req.Method {
						case "initialize":
							_, _ = fmt.Fprintf(outW, "{\"jsonrpc\":\"2.0\",\"id\":%d,\"result\":{\"protocolVersion\":\"2025-06-18\"}}\n", *req.ID)
						case "tools/list":
							_, _ = fmt.Fprintf(outW, "{\"jsonrpc\":\"2.0\",\"id\":%d,\"result\":{\"tools\":[{\"name\":\"stdio_tool\"}]}}\n", *req.ID)
						}
					}
				}()
				handle = &fakeStdioHandle{
					stdin:  inW,
					stdout: outR,
					waitFn: func() (int, error) {
						<-done
						return 0, nil
					},
				}
				return handle, nil
			},
		}

		client, err := mcp.NewMcpClient(fl, trusted, untrusted, nil)
		if err != nil {
			t.Fatalf("NewMcpClient: %v", err)
		}
		tools, err := client.ListTools(context.Background(), model.MCPServerSpec{
			Name:      "local-stdio",
			Transport: model.ConnectorTransportStdio,
			Command:   "fake-mcp",
			Args:      []string{"--stdio"},
			Env:       map[string]string{"TOKEN": "x"},
		}, 5*time.Second, mcp.TrustUntrusted)
		if err != nil {
			t.Fatalf("ListTools(Stdio): %v", err)
		}
		if len(tools) != 1 || tools[0]["name"] != "stdio_tool" {
			t.Fatalf("Stdio tools = %+v, want [stdio_tool]", tools)
		}
		if !fl.lastSpec.DiscardStderr {
			t.Fatalf("expected DiscardStderr=true on stdio ProcessSpec")
		}
		for _, secretKey := range []string{"SECRET_KEY", "SUPERAGENT_SECRET_KEY", "DATABASE_URL", "SYNAPSE_PG_DSN", "SYNAPSE_SUPER_ADMIN_TOKEN", "SYNAPSE_PROMETHEUS_TOKEN", "ANTHROPIC_API_KEY", "OPENAI_API_KEY"} {
			if !slices.Contains(fl.lastSpec.StripEnvKeys, secretKey) {
				t.Fatalf("expected stdio StripEnvKeys to contain %q, got %v", secretKey, fl.lastSpec.StripEnvKeys)
			}
		}
		if !handle.killed.Load() || !handle.closed.Load() {
			t.Fatalf("expected Kill() and Close() called on stdio handle")
		}
	})

	t.Run("reports_early_exit_code", func(t *testing.T) {
		t.Parallel()
		var once sync.Once
		fl := &fakeStdioLauncher{
			startFn: func(_ context.Context, _ spi.ProcessSpec) (spi.ProcessHandle, error) {
				inR, inW := io.Pipe()
				outR, outW := io.Pipe()
				_ = inR.Close()
				_ = outW.Close()
				return &fakeStdioHandle{
					stdin:  inW,
					stdout: outR,
					waitFn: func() (int, error) {
						once.Do(func() {})
						return 17, errors.New("exit status 17")
					},
				}, nil
			},
		}
		client, _ := mcp.NewMcpClient(fl, trusted, untrusted, nil)
		_, err := client.ListTools(context.Background(), model.MCPServerSpec{
			Name:      "crash-stdio",
			Transport: model.ConnectorTransportStdio,
			Command:   "crash",
		}, 2*time.Second, mcp.TrustUntrusted)
		if err == nil || !strings.Contains(err.Error(), "MCP 服务启动后就退出了（退出码 17）") {
			t.Fatalf("early exit err = %v, want exit code 17 message", err)
		}
	})

	t.Run("reports_timeout_when_server_silent", func(t *testing.T) {
		t.Parallel()
		fl := &fakeStdioLauncher{
			startFn: func(ctx context.Context, _ spi.ProcessSpec) (spi.ProcessHandle, error) {
				inR, inW := io.Pipe()
				outR, outW := io.Pipe()
				go func() {
					_, _ = io.Copy(io.Discard, inR)
				}()
				go func() {
					<-ctx.Done()
					_ = inR.Close()
					_ = outW.Close()
				}()
				return &fakeStdioHandle{
					stdin:  inW,
					stdout: outR,
					waitFn: func() (int, error) {
						<-ctx.Done()
						return -1, ctx.Err()
					},
				}, nil
			},
		}
		client, _ := mcp.NewMcpClient(fl, trusted, untrusted, nil)
		_, err := client.ListTools(context.Background(), model.MCPServerSpec{
			Name:      "silent-stdio",
			Transport: model.ConnectorTransportStdio,
			Command:   "silent",
		}, 120*time.Millisecond, mcp.TrustUntrusted)
		if err == nil || !strings.Contains(err.Error(), "MCP 服务没有及时响应") {
			t.Fatalf("timeout err = %v, want localized timeout message", err)
		}
	})
}
