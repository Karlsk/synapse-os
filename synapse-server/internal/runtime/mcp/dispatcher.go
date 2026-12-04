package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/Karlsk/synapse-os/internal/core/apperror"
	"github.com/Karlsk/synapse-os/internal/core/tenant"
)

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

// McpDispatcher is the framework-independent JSON-RPC 2.0 dispatcher backing
// POST /mcp. It authenticates per-turn Bearer grants, restores tenant context,
// routes tools/list and tools/call to registered providers, and converts all
// *McpToolError and expected domain apperrors into HTTP 200 result.isError:true.
type McpDispatcher struct {
	grants    *McpGrants
	providers []McpToolProvider
	logger    *slog.Logger
}

// NewMcpDispatcher creates an McpDispatcher wired with grants, logger, and providers.
func NewMcpDispatcher(grants *McpGrants, logger *slog.Logger, providers ...McpToolProvider) *McpDispatcher {
	if logger == nil {
		logger = slog.Default()
	}
	filtered := make([]McpToolProvider, 0, len(providers))
	for _, p := range providers {
		if p != nil {
			filtered = append(filtered, p)
		}
	}
	return &McpDispatcher{
		grants:    grants,
		providers: filtered,
		logger:    logger,
	}
}

// HandleRPC processes one POST /mcp request and returns the HTTP status code
// and raw JSON response body (or nil body for 401/202 responses).
func (d *McpDispatcher) HandleRPC(ctx context.Context, authHeader string, rawBody []byte) (int, []byte) {
	if d == nil || d.grants == nil {
		return http.StatusUnauthorized, nil
	}
	token := extractBearer(authHeader)
	grant, ok := d.grants.Find(token)
	if !ok {
		return http.StatusUnauthorized, nil
	}

	var req rpcRequest
	if err := json.Unmarshal(rawBody, &req); err != nil {
		return http.StatusOK, marshalRPCError(nil, -32700, "Parse error: "+err.Error())
	}

	// Notifications (omitted id or id == null) are acknowledged with 202 and no body.
	trimmedID := bytes.TrimSpace(req.ID)
	if len(trimmedID) == 0 || bytes.Equal(trimmedID, []byte("null")) {
		return http.StatusAccepted, nil
	}

	companyID, err := d.grants.CompanyOf(grant)
	if err != nil {
		return http.StatusUnauthorized, nil
	}
	tenantCtx, err := tenant.WithCompany(ctx, companyID)
	if err != nil {
		return http.StatusOK, marshalRPCError(trimmedID, -32603, "Internal error: invalid tenant")
	}

	switch req.Method {
	case "initialize":
		return http.StatusOK, marshalRPCResult(trimmedID, initializePayload())
	case "ping":
		return http.StatusOK, marshalRPCResult(trimmedID, map[string]any{})
	case "tools/list":
		return http.StatusOK, marshalRPCResult(trimmedID, d.toolsList(grant))
	case "tools/call":
		res, callErr := d.callToolSafe(tenantCtx, grant, req.Params)
		if callErr != nil {
			if isToolFacingError(callErr) {
				return http.StatusOK, marshalRPCResult(trimmedID, textContent("错误："+callErr.Error(), true))
			}
			d.logger.WarnContext(tenantCtx, "mcp tool call internal error",
				slog.String("method", req.Method),
				slog.String("err", callErr.Error()),
			)
			return http.StatusOK, marshalRPCError(trimmedID, -32603, "Internal error")
		}
		return http.StatusOK, marshalRPCResult(trimmedID, textContent(res.Text, res.Error))
	default:
		return http.StatusOK, marshalRPCError(trimmedID, -32601, "Method not found: "+req.Method)
	}
}

func (d *McpDispatcher) providersFor(grant *Grant) []McpToolProvider {
	out := make([]McpToolProvider, 0, len(d.providers))
	for _, p := range d.providers {
		if slices.Contains(p.Kinds(), grant.Kind) {
			out = append(out, p)
		}
	}
	return out
}

func (d *McpDispatcher) toolsList(grant *Grant) map[string]any {
	tools := make([]ToolDef, 0)
	for _, p := range d.providersFor(grant) {
		tools = append(tools, p.Tools()...)
	}
	return map[string]any{"tools": tools}
}

func (d *McpDispatcher) callToolSafe(ctx context.Context, grant *Grant, rawParams json.RawMessage) (res McpToolResult, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("tool panic: %v", r)
		}
	}()

	var params struct {
		Name      string         `json:"name"`
		Arguments map[string]any `json:"arguments"`
	}
	if len(bytes.TrimSpace(rawParams)) > 0 {
		if uerr := json.Unmarshal(rawParams, &params); uerr != nil {
			return McpToolResult{}, NewToolError("无效的参数：" + uerr.Error())
		}
	}
	if params.Arguments == nil {
		params.Arguments = map[string]any{}
	}
	for _, p := range d.providersFor(grant) {
		if p.Handles(params.Name) {
			return p.Call(ctx, grant, params.Name, params.Arguments)
		}
	}
	return McpToolResult{}, NewToolError("Unknown tool: " + params.Name)
}

func isToolFacingError(err error) bool {
	var toolErr *McpToolError
	if errors.As(err, &toolErr) {
		return true
	}
	var unreadMat *apperror.UnreadableMaterialsError
	if errors.As(err, &unreadMat) {
		return true
	}
	var unreadLink *apperror.UnreadableLinkError
	if errors.As(err, &unreadLink) {
		return true
	}
	var appErr *apperror.AppError
	if errors.As(err, &appErr) {
		return appErr.Code != apperror.CodeInternal
	}
	return false
}

func extractBearer(authHeader string) string {
	if !strings.HasPrefix(authHeader, "Bearer ") {
		return ""
	}
	return strings.TrimSpace(authHeader[len("Bearer "):])
}

func initializePayload() map[string]any {
	return map[string]any{
		"protocolVersion": ServerProtocolVersion,
		"capabilities": map[string]any{
			"tools": map[string]any{},
		},
		"serverInfo": map[string]any{
			"name":    "superagent",
			"version": "0.1.0",
		},
	}
}

func textContent(text string, isError bool) map[string]any {
	return map[string]any{
		"content": []map[string]any{
			{
				"type": "text",
				"text": text,
			},
		},
		"isError": isError,
	}
}

func marshalRPCResult(id json.RawMessage, result any) []byte {
	resp := map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"result":  result,
	}
	b, _ := json.Marshal(resp)
	return b
}

func marshalRPCError(id json.RawMessage, code int, message string) []byte {
	var idVal any
	if len(id) > 0 {
		idVal = id
	}
	resp := map[string]any{
		"jsonrpc": "2.0",
		"id":      idVal,
		"error": map[string]any{
			"code":    code,
			"message": message,
		},
	}
	b, _ := json.Marshal(resp)
	return b
}
