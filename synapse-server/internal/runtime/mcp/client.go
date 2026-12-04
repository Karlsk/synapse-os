package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Karlsk/synapse-os/internal/core/apperror"
	"github.com/Karlsk/synapse-os/internal/core/model"
	"github.com/Karlsk/synapse-os/internal/core/spi"
	"github.com/Karlsk/synapse-os/internal/infra/httpclient"
)

const (
	defaultMCPClientTimeout  = 30 * time.Second
	maxMCPJSONResponseBytes  = 20 << 20 // 20 MiB
	maxMCPErrorSnippetBytes  = 300
	mcpScannerInitBufBytes   = 64 * 1024
	mcpScannerMaxLineBytes   = 16 * 1024 * 1024
	mcpIncomingChannelBuffer = 256
)

// TrustPolicy selects which L0 httpclient trust profile McpClient uses when
// probing remote HTTP or SSE MCP servers.
type TrustPolicy int

const (
	// TrustUntrusted (default) routes through L0 httpclient.ProfileUntrusted
	// (UntrustedEgressClient), blocking loopback, private networks, and DNS rebinding.
	TrustUntrusted TrustPolicy = iota
	// TrustInternalAdmin routes through L0 httpclient.ProfileTrusted (corporate
	// proxy & private CA) for admin-approved internal LAN/private MCP endpoints.
	TrustInternalAdmin
)

// McpClient performs read-only MCP tools/list discovery across Streamable HTTP,
// Legacy HTTP+SSE, and Stdio transports.
type McpClient struct {
	launcher        spi.ProcessLauncher
	trustedClient   *httpclient.Client
	untrustedClient *httpclient.Client
	logger          *slog.Logger
}

// NewMcpClient constructs an McpClient after strictly validating that trusted
// has ProfileTrusted and untrusted has ProfileUntrusted so profiles can never
// be accidentally swapped.
func NewMcpClient(l spi.ProcessLauncher, trusted, untrusted *httpclient.Client, logger *slog.Logger) (*McpClient, error) {
	if trusted == nil || trusted.Profile() != httpclient.ProfileTrusted {
		return nil, apperror.InvalidArg("trusted client must be non-nil with ProfileTrusted")
	}
	if untrusted == nil || untrusted.Profile() != httpclient.ProfileUntrusted {
		return nil, apperror.InvalidArg("untrusted client must be non-nil with ProfileUntrusted")
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &McpClient{
		launcher:        l,
		trustedClient:   trusted,
		untrustedClient: untrusted,
		logger:          logger,
	}, nil
}

// ListTools connects to spec over its declared transport, runs the standard MCP
// initialize -> notifications/initialized -> paginated tools/list flow, and
// returns raw tool definitions without invoking any tool.
func (c *McpClient) ListTools(ctx context.Context, spec model.MCPServerSpec, timeout time.Duration, policy TrustPolicy) ([]map[string]any, error) {
	if timeout <= 0 {
		timeout = defaultMCPClientTimeout
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	transport := spec.Transport
	if transport == "" {
		transport = model.ConnectorTransportStdio
	}

	httpCli := c.untrustedClient
	if policy == TrustInternalAdmin {
		httpCli = c.trustedClient
	}

	switch transport {
	case model.ConnectorTransportStdio:
		return c.listStdio(runCtx, spec)
	case model.ConnectorTransportHTTP:
		return c.listStreamableHTTP(runCtx, spec, httpCli)
	case model.ConnectorTransportSSE:
		return c.listSSE(runCtx, spec, httpCli)
	default:
		return nil, apperror.InvalidArg("unsupported MCP transport: " + string(transport))
	}
}

type rpcResponse struct {
	ID     *int            `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  json.RawMessage `json:"error"`
}

type mcpWire interface {
	request(id int, method string, params any) (rpcResponse, error)
	notify(method string) error
}

func converse(wire mcpWire) ([]map[string]any, error) {
	initParams := map[string]any{
		"protocolVersion": ClientProtocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo": map[string]any{
			"name":    "superagent",
			"version": "1",
		},
	}
	initResp, err := wire.request(1, "initialize", initParams)
	if err != nil {
		return nil, err
	}
	if _, err := extractResult(initResp); err != nil {
		return nil, err
	}
	if err := wire.notify("notifications/initialized"); err != nil {
		return nil, err
	}

	var tools []map[string]any
	cursor := ""
	for page := range ClientMaxPages {
		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		resp, err := wire.request(2+page, "tools/list", params)
		if err != nil {
			return nil, err
		}
		resBytes, err := extractResult(resp)
		if err != nil {
			return nil, err
		}
		var pageResult struct {
			Tools      []map[string]any `json:"tools"`
			NextCursor string           `json:"nextCursor"`
		}
		if len(bytes.TrimSpace(resBytes)) > 0 {
			if err := json.Unmarshal(resBytes, &pageResult); err != nil {
				return nil, fmt.Errorf("decode tools/list result: %w", err)
			}
		}
		tools = append(tools, pageResult.Tools...)
		cursor = strings.TrimSpace(pageResult.NextCursor)
		if cursor == "" {
			break
		}
	}
	return tools, nil
}

func extractResult(resp rpcResponse) (json.RawMessage, error) {
	if len(bytes.TrimSpace(resp.Error)) > 0 && !bytes.Equal(bytes.TrimSpace(resp.Error), []byte("null")) {
		var errObj struct {
			Message string `json:"message"`
		}
		if err := json.Unmarshal(resp.Error, &errObj); err == nil && errObj.Message != "" {
			return nil, fmt.Errorf("MCP 服务返回错误：%s", errObj.Message)
		}
		return nil, fmt.Errorf("MCP 服务返回错误：%s", string(resp.Error))
	}
	return resp.Result, nil
}

func buildRPCMessage(id *int, method string, params any) ([]byte, error) {
	msg := map[string]any{
		"jsonrpc": "2.0",
		"method":  method,
	}
	if id != nil {
		msg["id"] = *id
	}
	if params != nil {
		msg["params"] = params
	}
	return json.Marshal(msg)
}

// --- Streamable HTTP transport ---

type streamableHTTPWire struct {
	ctx       context.Context
	spec      model.MCPServerSpec
	cli       *httpclient.Client
	sessionID string
}

func (c *McpClient) listStreamableHTTP(ctx context.Context, spec model.MCPServerSpec, cli *httpclient.Client) ([]map[string]any, error) {
	return converse(&streamableHTTPWire{
		ctx:  ctx,
		spec: spec,
		cli:  cli,
	})
}

func (w *streamableHTTPWire) request(id int, method string, params any) (rpcResponse, error) {
	resp, err := w.post(&id, method, params)
	if err != nil {
		return rpcResponse{}, err
	}
	defer func() { _ = resp.Body.Close() }()

	if sid := strings.TrimSpace(resp.Header.Get("Mcp-Session-Id")); sid != "" {
		w.sessionID = sid
	}
	if resp.StatusCode >= 400 {
		return rpcResponse{}, errors.New(formatHTTPFailure(resp))
	}
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(ct, "text/event-stream") {
		return firstSSEMatching(resp.Body, id)
	}
	body, err := httpclient.ReadLimited(resp.Body, maxMCPJSONResponseBytes)
	if err != nil {
		return rpcResponse{}, translateHTTPError(err)
	}
	var out rpcResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return rpcResponse{}, fmt.Errorf("decode MCP HTTP response: %w", err)
	}
	return out, nil
}

func (w *streamableHTTPWire) notify(method string) error {
	resp, err := w.post(nil, method, nil)
	if err != nil {
		return err
	}
	_, _ = httpclient.ReadLimited(resp.Body, 4096)
	_ = resp.Body.Close()
	return nil
}

func (w *streamableHTTPWire) post(id *int, method string, params any) (*http.Response, error) {
	raw, err := buildRPCMessage(id, method, params)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(w.ctx, http.MethodPost, w.spec.URL, bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("build MCP HTTP request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", ClientProtocolVersion)
	applyHeaders(req, w.spec.Headers)
	if w.sessionID != "" {
		req.Header.Set("Mcp-Session-Id", w.sessionID)
	}
	resp, err := w.cli.Do(req)
	if err != nil {
		return nil, translateHTTPError(err)
	}
	return resp, nil
}

func firstSSEMatching(r io.Reader, id int) (rpcResponse, error) {
	sc := newMCPScanner(io.LimitReader(r, maxMCPJSONResponseBytes))
	var data strings.Builder
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "data:") {
			if data.Len() > 0 {
				data.WriteByte('\n')
			}
			data.WriteString(strings.TrimPrefix(line[5:], " "))
		} else if line == "" && data.Len() > 0 {
			var msg rpcResponse
			raw := data.String()
			data.Reset()
			if err := json.Unmarshal([]byte(raw), &msg); err == nil && msg.ID != nil && *msg.ID == id {
				return msg, nil
			}
		}
	}
	if data.Len() > 0 {
		var msg rpcResponse
		if err := json.Unmarshal([]byte(data.String()), &msg); err == nil && msg.ID != nil && *msg.ID == id {
			return msg, nil
		}
	}
	return rpcResponse{}, errors.New("MCP 服务没有返回结果")
}

// --- Legacy HTTP+SSE transport ---

type sseEvent struct {
	name string
	data string
}

type legacySSEWire struct {
	ctx     context.Context
	spec    model.MCPServerSpec
	cli     *httpclient.Client
	postURL string
	events  <-chan sseEvent
}

func (c *McpClient) listSSE(ctx context.Context, spec model.MCPServerSpec, cli *httpclient.Client) ([]map[string]any, error) {
	baseURL, err := url.Parse(spec.URL)
	if err != nil {
		return nil, fmt.Errorf("invalid MCP SSE url: %w", err)
	}

	sseCtx, sseCancel := context.WithCancel(ctx)
	defer sseCancel()

	openReq, err := http.NewRequestWithContext(sseCtx, http.MethodGet, spec.URL, nil)
	if err != nil {
		return nil, fmt.Errorf("build MCP SSE request: %w", err)
	}
	openReq.Header.Set("Accept", "text/event-stream")
	applyHeaders(openReq, spec.Headers)

	streamResp, err := cli.Do(openReq)
	if err != nil {
		return nil, translateHTTPError(err)
	}
	if streamResp.StatusCode >= 400 {
		defer func() { _ = streamResp.Body.Close() }()
		return nil, errors.New(formatHTTPFailure(streamResp))
	}

	events := make(chan sseEvent, mcpIncomingChannelBuffer)
	readerDone := make(chan struct{})
	go func() {
		defer close(readerDone)
		defer close(events)
		readSSEStream(sseCtx, io.LimitReader(streamResp.Body, maxMCPJSONResponseBytes), events)
	}()
	defer func() {
		sseCancel()
		_ = streamResp.Body.Close()
		<-readerDone
	}()

	anchorURL := baseURL
	if streamResp.Request != nil && streamResp.Request.URL != nil {
		anchorURL = streamResp.Request.URL
	}

	var postURL string
	for postURL == "" {
		ev, err := recvSSE(ctx, events)
		if err != nil {
			return nil, err
		}
		if ev.name == "endpoint" {
			rel, err := url.Parse(strings.TrimSpace(ev.data))
			if err != nil {
				return nil, fmt.Errorf("invalid SSE endpoint %q: %w", ev.data, err)
			}
			resolved := anchorURL.ResolveReference(rel)
			if !sameSSEOrigin(anchorURL, resolved) {
				return nil, apperror.Forbidden("MCP SSE endpoint origin mismatch")
			}
			postURL = resolved.String()
		}
	}

	return converse(&legacySSEWire{
		ctx:     ctx,
		spec:    spec,
		cli:     cli,
		postURL: postURL,
		events:  events,
	})
}

func (w *legacySSEWire) request(id int, method string, params any) (rpcResponse, error) {
	if err := w.post(&id, method, params); err != nil {
		return rpcResponse{}, err
	}
	for {
		ev, err := recvSSE(w.ctx, w.events)
		if err != nil {
			return rpcResponse{}, err
		}
		if ev.name != "" && ev.name != "message" {
			continue
		}
		var msg rpcResponse
		if err := json.Unmarshal([]byte(ev.data), &msg); err != nil {
			continue
		}
		if msg.ID != nil && *msg.ID == id {
			return msg, nil
		}
	}
}

func (w *legacySSEWire) notify(method string) error {
	return w.post(nil, method, nil)
}

func (w *legacySSEWire) post(id *int, method string, params any) error {
	raw, err := buildRPCMessage(id, method, params)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(w.ctx, http.MethodPost, w.postURL, bytes.NewReader(raw))
	if err != nil {
		return fmt.Errorf("build MCP SSE POST request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	applyHeaders(req, w.spec.Headers)
	resp, err := w.cli.Do(req)
	if err != nil {
		return translateHTTPError(err)
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = httpclient.ReadLimited(resp.Body, 4096)
	if resp.StatusCode >= 400 {
		return fmt.Errorf("MCP 服务拒绝了请求（HTTP %d）", resp.StatusCode)
	}
	return nil
}

func sameSSEOrigin(anchor, candidate *url.URL) bool {
	if anchor == nil || candidate == nil {
		return false
	}
	if !strings.EqualFold(anchor.Scheme, candidate.Scheme) {
		return false
	}
	if !strings.EqualFold(anchor.Hostname(), candidate.Hostname()) {
		return false
	}
	if effectivePort(anchor) != effectivePort(candidate) {
		return false
	}
	// Reject injected userinfo credentials unless identical to anchor.
	if candidate.User != nil {
		if anchor.User == nil || candidate.User.String() != anchor.User.String() {
			return false
		}
	}
	return true
}

func effectivePort(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	switch strings.ToLower(u.Scheme) {
	case "http":
		return "80"
	case "https":
		return "443"
	default:
		return ""
	}
}

func readSSEStream(ctx context.Context, r io.Reader, out chan<- sseEvent) {
	sc := newMCPScanner(r)
	eventName := ""
	hasData := false
	var data strings.Builder
	flush := func() bool {
		if !hasData {
			eventName = ""
			return true
		}
		ev := sseEvent{name: eventName, data: data.String()}
		eventName = ""
		hasData = false
		data.Reset()
		select {
		case out <- ev:
			return true
		case <-ctx.Done():
			return false
		}
	}
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "event:"):
			eventName = strings.TrimSpace(line[6:])
		case strings.HasPrefix(line, "data:"):
			if hasData {
				data.WriteByte('\n')
			}
			hasData = true
			data.WriteString(strings.TrimPrefix(line[5:], " "))
		case line == "":
			if !flush() {
				return
			}
		}
	}
	flush()
}

func recvSSE(ctx context.Context, events <-chan sseEvent) (sseEvent, error) {
	select {
	case ev, ok := <-events:
		if !ok {
			if ctx.Err() != nil {
				return sseEvent{}, errors.New("MCP 服务没有及时响应")
			}
			return sseEvent{}, errors.New("MCP 服务没有返回结果")
		}
		return ev, nil
	case <-ctx.Done():
		return sseEvent{}, errors.New("MCP 服务没有及时响应")
	}
}

// --- Stdio transport ---

type stdioWire struct {
	ctx      context.Context
	proc     spi.ProcessHandle
	incoming <-chan rpcResponse
	waitDone <-chan int
}

var stdioBlockedHostEnvKeys = []string{
	"SECRET_KEY", "SUPERAGENT_SECRET_KEY", "SYNAPSE_SECRET_KEY_FILE",
	"SUPER_ADMIN_TOKEN", "SYNAPSE_SUPER_ADMIN_TOKEN", "SYNAPSE_PROMETHEUS_TOKEN",
	"DATABASE_URL", "SYNAPSE_PG_DSN", "PGPASSWORD", "PGPASSFILE", "PGUSER",
	"S3_ACCESS_KEY", "S3_SECRET_KEY", "AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN",
	"FEISHU_APP_SECRET", "DINGTALK_CLIENT_SECRET",
	"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_BASE_URL",
	"OPENAI_API_KEY", "OPENAI_BASE_URL", "CODEX_API_KEY",
}

func (c *McpClient) listStdio(ctx context.Context, spec model.MCPServerSpec) ([]map[string]any, error) {
	if c.launcher == nil {
		return nil, apperror.InvalidArg("stdio MCP transport requires ProcessLauncher")
	}
	strip := append([]string(nil), stdioBlockedHostEnvKeys...)
	proc, err := c.launcher.Start(ctx, spi.ProcessSpec{
		Command:       spec.Command,
		Args:          spec.Args,
		Env:           spec.Env,
		StripEnvKeys:  strip,
		DiscardStderr: true,
	})
	if err != nil {
		return nil, fmt.Errorf("启动 MCP 服务失败：%w", err)
	}

	ioCtx, ioCancel := context.WithCancel(ctx)
	incoming := make(chan rpcResponse, mcpIncomingChannelBuffer)
	readerDone := make(chan struct{})
	go func() {
		defer close(readerDone)
		defer close(incoming)
		readStdioJSONLines(ioCtx, proc.Stdout(), incoming)
	}()

	waitDone := make(chan int, 1)
	go func() {
		code, _ := proc.Wait()
		waitDone <- code
		close(waitDone)
	}()

	defer func() {
		// Cancel reader context BEFORE killing/waiting so a full incoming channel
		// can never stall cleanup for the outer timeout duration.
		ioCancel()
		_ = proc.Kill()
		<-readerDone
		<-waitDone
		_ = proc.Close()
	}()

	return converse(&stdioWire{
		ctx:      ctx,
		proc:     proc,
		incoming: incoming,
		waitDone: waitDone,
	})
}

func (w *stdioWire) request(id int, method string, params any) (rpcResponse, error) {
	if err := w.send(&id, method, params); err != nil {
		return rpcResponse{}, err
	}
	return w.awaitID(id)
}

func (w *stdioWire) notify(method string) error {
	return w.send(nil, method, nil)
}

func (w *stdioWire) send(id *int, method string, params any) error {
	raw, err := buildRPCMessage(id, method, params)
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	if _, err := w.proc.Stdin().Write(raw); err != nil {
		if code, exited := w.checkExited(200 * time.Millisecond); exited {
			return fmt.Errorf("MCP 服务启动后就退出了（退出码 %d）", code)
		}
		return err
	}
	return nil
}

func (w *stdioWire) awaitID(id int) (rpcResponse, error) {
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case msg, ok := <-w.incoming:
			if !ok {
				if code, exited := w.checkExited(200 * time.Millisecond); exited {
					return rpcResponse{}, fmt.Errorf("MCP 服务启动后就退出了（退出码 %d）", code)
				}
				if w.ctx.Err() != nil {
					return rpcResponse{}, errors.New("MCP 服务没有及时响应")
				}
				return rpcResponse{}, errors.New("MCP 服务没有返回结果")
			}
			if msg.ID != nil && *msg.ID == id {
				return msg, nil
			}
		case <-w.ctx.Done():
			return rpcResponse{}, errors.New("MCP 服务没有及时响应")
		case <-ticker.C:
			if len(w.incoming) == 0 {
				if code, exited := w.checkExited(0); exited {
					return rpcResponse{}, fmt.Errorf("MCP 服务启动后就退出了（退出码 %d）", code)
				}
			}
		}
	}
}

func (w *stdioWire) checkExited(wait time.Duration) (int, bool) {
	if wait <= 0 {
		select {
		case code, ok := <-w.waitDone:
			if ok {
				return code, true
			}
		default:
		}
		return 0, false
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case code, ok := <-w.waitDone:
		if ok {
			return code, true
		}
	case <-timer.C:
	}
	return 0, false
}

func readStdioJSONLines(ctx context.Context, r io.Reader, out chan<- rpcResponse) {
	if r == nil {
		return
	}
	sc := newMCPScanner(r)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 || line[0] != '{' {
			continue
		}
		var msg rpcResponse
		if err := json.Unmarshal(line, &msg); err != nil {
			continue
		}
		select {
		case out <- msg:
		case <-ctx.Done():
			return
		}
	}
}

// --- shared helpers ---

func newMCPScanner(r io.Reader) *bufio.Scanner {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, mcpScannerInitBufBytes), mcpScannerMaxLineBytes)
	return sc
}

func applyHeaders(req *http.Request, hdrs map[string]string) {
	for k, v := range hdrs {
		req.Header.Set(k, v)
	}
}

func translateHTTPError(err error) error {
	if err == nil {
		return nil
	}
	if kind, ok := httpclient.KindOf(err); ok {
		switch kind {
		case httpclient.KindEgressDenied:
			return err
		case httpclient.KindTimeout:
			return errors.New("MCP 服务没有及时响应")
		}
	}
	if errors.Is(err, apperror.ErrEgressDenied) {
		return err
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return errors.New("MCP 服务没有及时响应")
	}
	return fmt.Errorf("连不上 MCP 服务：%w", err)
}

func formatHTTPFailure(resp *http.Response) string {
	snippet, _ := io.ReadAll(io.LimitReader(resp.Body, maxMCPErrorSnippetBytes))
	body := strings.TrimSpace(string(snippet))
	why := fmt.Sprintf("MCP 服务返回 HTTP %d", resp.StatusCode)
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		why = "授权无效或已过期，请重新授权"
	}
	if body != "" {
		return why + "：" + body
	}
	return why
}
