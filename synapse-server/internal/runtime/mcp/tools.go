package mcp

import (
	"fmt"
	"maps"
	"strings"
)

// McpToolResult carries a tool's text response back to the calling agent.
type McpToolResult struct {
	Text  string
	Error bool
}

// OKResult constructs a successful McpToolResult.
func OKResult(text string) McpToolResult {
	return McpToolResult{Text: text, Error: false}
}

// McpToolError signals a tool-level error that the agent can inspect and retry
// (always returned as HTTP 200 with result.isError: true, never JSON-RPC -32603).
type McpToolError struct {
	Message string
}

// Error implements the error interface.
func (e *McpToolError) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

// NewToolError constructs a *McpToolError with msg.
func NewToolError(msg string) *McpToolError {
	return &McpToolError{Message: msg}
}

// ToolDef represents a JSON-serializable MCP tool schema definition.
type ToolDef map[string]any

// PropField describes a single named JSON Schema property used by Props.
type PropField struct {
	Name   string
	Schema map[string]any
}

// Tool constructs a ToolDef with object inputSchema, properties, and required
// field list (matching McpTools.java:16-30).
func Tool(name, description string, properties map[string]any, required ...string) ToolDef {
	if properties == nil {
		properties = map[string]any{}
	}
	reqList := required
	if reqList == nil {
		reqList = []string{}
	}
	return ToolDef{
		"name":        name,
		"description": description,
		"inputSchema": map[string]any{
			"type":       "object",
			"properties": properties,
			"required":   reqList,
		},
	}
}

// Req defines a JSON Schema property intended to be listed in Tool's required names.
func Req(name, typ, desc string) PropField {
	return PropField{
		Name: name,
		Schema: map[string]any{
			"type":        typ,
			"description": desc,
		},
	}
}

// Opt defines an optional JSON Schema property.
func Opt(name, typ, desc string) PropField {
	return Req(name, typ, desc)
}

// Props assembles a JSON Schema properties map from fields, copying each field's
// schema so callers can safely extend individual fields (e.g. array items).
func Props(fields ...PropField) map[string]any {
	out := make(map[string]any, len(fields))
	for _, f := range fields {
		cp := make(map[string]any, len(f.Schema))
		maps.Copy(cp, f.Schema)
		out[f.Name] = cp
	}
	return out
}

// Str extracts key from args as a string, returning "" when missing or null.
func Str(args map[string]any, key string) string {
	if args == nil {
		return ""
	}
	v, ok := args[key]
	if !ok || v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

// StrPtr extracts key from args as a non-blank string pointer, or nil if absent/blank.
func StrPtr(args map[string]any, key string) *string {
	v := Str(args, key)
	if strings.TrimSpace(v) == "" {
		return nil
	}
	return &v
}

// RequireArg extracts a required non-blank string argument or returns *McpToolError.
func RequireArg(args map[string]any, key string) (string, error) {
	v := Str(args, key)
	if strings.TrimSpace(v) == "" {
		return "", NewToolError("缺少参数：" + key)
	}
	return v, nil
}

// RequireOwner verifies grant has a non-blank signed-in Owner or returns *McpToolError.
func RequireOwner(grant *Grant, what string) (string, error) {
	if grant == nil || strings.TrimSpace(grant.Owner) == "" {
		return "", NewToolError(what + "需要登录用户，本次运行没有关联用户。")
	}
	return grant.Owner, nil
}
