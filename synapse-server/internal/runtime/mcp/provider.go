package mcp

import "context"

// McpToolProvider is implemented by domain modules to expose built-in tools
// through Synapse-OS's /mcp server without coupling L1 to business packages.
type McpToolProvider interface {
	Kinds() []GrantKind
	Tools() []ToolDef
	Handles(name string) bool
	Call(ctx context.Context, grant *Grant, name string, args map[string]any) (McpToolResult, error)
}
