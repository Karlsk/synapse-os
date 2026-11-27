package spi

import (
	"context"
	"encoding/json"

	"github.com/Karlsk/synapse-os/internal/core/model"
)

// IMConnector abstracts persistent enterprise IM connections and owner notifications
// (V1: Feishu/DingTalk; V2: WeCom).
type IMConnector interface {
	Type() string // "feishu" | "dingtalk" | "wecom"
	Start(ctx context.Context) error
	ReconnectCompany(ctx context.Context, companyID string) error
	NotifyOwner(ctx context.Context, src model.EventSource, text string) error
	Close() error
}

// InboxProcessResult carries an optional notification message to send back to the owner.
type InboxProcessResult struct {
	NotifyText string
}

// InboxProcessor decouples L4 internal/event from L4 internal/orchestrator.
type InboxProcessor interface {
	Process(ctx context.Context, src model.EventSource, window model.EventPriority, events []model.InboxEvent) (*InboxProcessResult, error)
}

// McpToolDef describes one built-in MCP tool exposed via POST /mcp.
type McpToolDef struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
	Scope       string          `json:"-"` // "chat" | "task" | "superagent" | "common"
}

// McpToolContext carries authenticated caller and run metadata for an MCP tool invocation.
type McpToolContext struct {
	CompanyID    string
	UserID       string
	AgentID      string
	SessionID    string
	MessageID    string
	TaskID       string
	WorkspaceDir string
	Role         string // "chat" | "task" | "superagent" | "external"
}

// McpCallResult encapsulates an MCP tool execution output. Domain errors MUST be
// returned as IsError: true rather than raw protocol errors.
type McpCallResult struct {
	Text    string `json:"text"`
	IsError bool   `json:"isError,omitempty"`
}

// McpToolProvider is implemented inside each owning domain package to register built-in MCP tools.
type McpToolProvider interface {
	Group() string
	Tools(ctx context.Context, tctx McpToolContext) []McpToolDef
	Call(ctx context.Context, tctx McpToolContext, name string, args json.RawMessage) (McpCallResult, error)
}

// McpToolRegistry aggregates McpToolProviders and dispatches tool list/call requests.
type McpToolRegistry interface {
	Register(provider McpToolProvider)
	ListTools(ctx context.Context, tctx McpToolContext) []McpToolDef
	Dispatch(ctx context.Context, tctx McpToolContext, name string, args json.RawMessage) (McpCallResult, error)
}
