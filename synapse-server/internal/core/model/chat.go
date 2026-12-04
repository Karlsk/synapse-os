package model

import (
	"strings"
	"time"

	"github.com/Karlsk/synapse-os/internal/core/apperror"
)

// AgentType identifies a pluggable CLI runtime engine (CLAUDE and CODEX are V1 GA;
// remaining values are reserved for future runtime plugins).
type AgentType string

const (
	AgentTypeClaude    AgentType = "CLAUDE"    // V1 GA
	AgentTypeCodex     AgentType = "CODEX"     // V1 GA
	AgentTypeKimi      AgentType = "KIMI"      // reserved plugin extension
	AgentTypeDeepSeek  AgentType = "DEEPSEEK"  // reserved plugin extension
	AgentTypeQwen      AgentType = "QWEN"      // reserved plugin extension
	AgentTypeGLM       AgentType = "GLM"       // reserved plugin extension
	AgentTypeGrok      AgentType = "GROK"      // reserved plugin extension
	AgentTypeCodeBuddy AgentType = "CODEBUDDY" // reserved plugin extension
	AgentTypeGemini    AgentType = "GEMINI"    // reserved plugin extension
	AgentTypeMiniMax   AgentType = "MINIMAX"   // reserved plugin extension
)

// CLIName returns the lowercase provider/CLI key corresponding to t.
func (t AgentType) CLIName() string {
	return strings.ToLower(string(t))
}

// ParseAgentType normalizes raw into an AgentType. Blank input defaults to AgentTypeClaude.
func ParseAgentType(raw string) (AgentType, error) {
	s := strings.ToUpper(strings.TrimSpace(raw))
	if s == "" {
		return AgentTypeClaude, nil
	}
	switch AgentType(s) {
	case AgentTypeClaude, AgentTypeCodex, AgentTypeKimi, AgentTypeDeepSeek,
		AgentTypeQwen, AgentTypeGLM, AgentTypeGrok, AgentTypeCodeBuddy,
		AgentTypeGemini, AgentTypeMiniMax:
		return AgentType(s), nil
	default:
		return "", apperror.InvalidArg("不支持的执行引擎类型: " + raw)
	}
}

// SessionStatus represents the lifecycle state of a ChatSession.
type SessionStatus string

const (
	SessionStatusActive  SessionStatus = "ACTIVE"
	SessionStatusClosed  SessionStatus = "CLOSED"
	SessionStatusDeleted SessionStatus = "DELETED"
)

// Session rotation reason constants.
const (
	SessionReasonFirst        = "first"
	SessionReasonModelChanged = "model"
	SessionReasonModelDown    = "model_down"
	SessionReasonFailures     = "failures"
)

// MessageRole classifies participants in a ChatSession transcript.
type MessageRole string

const (
	MessageRoleUser      MessageRole = "USER"
	MessageRoleAssistant MessageRole = "ASSISTANT"
	MessageRoleSystem    MessageRole = "SYSTEM"
)

// AgentEventType classifies streaming events emitted by a CLI runner.
type AgentEventType string

const (
	EventSystem     AgentEventType = "SYSTEM"
	EventThinking   AgentEventType = "THINKING"
	EventText       AgentEventType = "TEXT"
	EventToolUse    AgentEventType = "TOOL_USE"
	EventToolResult AgentEventType = "TOOL_RESULT"
	EventResult     AgentEventType = "RESULT"
	EventUsage      AgentEventType = "USAGE"
	EventTokens     AgentEventType = "TOKENS" // intercepted by spi.TapUsage; not persisted to agent_event
	EventError      AgentEventType = "ERROR"
)

// ChatSession represents a multi-turn conversation thread with an Agent.
type ChatSession struct {
	ID             string
	Title          string
	AgentType      AgentType
	AgentSessionID string
	WorkspaceDir   string
	AgentID        string
	Status         SessionStatus
	CreatedAt      time.Time
	UpdatedAt      time.Time
	Model          string
	Reason         string
	CLIRestarts    int
}

// ChatMessage represents a persisted user, assistant, or system message in a ChatSession.
type ChatMessage struct {
	ID        string
	SessionID string
	Role      MessageRole
	Content   string
	CreatedAt time.Time
	Author    string // USER message speaker app_user.id
}

// AgentEvent represents a single streaming event persisted with a monotonic
// PG17 BIGSERIAL ID for cursor-based replay (Last-Event-ID).
type AgentEvent struct {
	ID        int64
	SessionID string
	MessageID string
	Seq       int64
	Type      AgentEventType
	Payload   string
	CreatedAt time.Time
}

// ImageUpload carries raw client-supplied Base64 image payload submitted for
// storage in ImageAttachmentStore. MediaType is advisory only and ignored
// during magic-byte sniffing.
type ImageUpload struct {
	Data      string `json:"data"`
	MediaType string `json:"mediaType,omitempty"`
}

// ImageAttachment carries a local image file path and verified MIME type for a turn.
type ImageAttachment struct {
	Path      string
	MediaType string
}

// AgentRunRequest encapsulates all inputs required for a single CLI turn execution.
type AgentRunRequest struct {
	SessionID       string
	AgentSessionID  string
	WorkspaceDir    string
	Prompt          string
	Model           string
	AllowedTools    []string
	SkipPermissions bool
	MCPConfig       string `json:"-"`
	SystemPrompt    string
	Images          []ImageAttachment
	Memory          string
	Credential      *RunCredential
	OwnerUserID     string // identifies owning employee for Phase-2 per-user sandboxing
}

// IsFirstTurn reports whether this turn starts a new CLI conversation.
func (r AgentRunRequest) IsFirstTurn() bool {
	return strings.TrimSpace(r.AgentSessionID) == ""
}

// SystemPromptWithMemory frames the agent's long-term memory as background
// context appended to SystemPrompt, matching Java AgentRunRequest.java:L81-L89 verbatim.
func (r AgentRunRequest) SystemPromptWithMemory() string {
	base := strings.TrimSpace(r.SystemPrompt)
	mem := strings.TrimSpace(r.Memory)
	if mem == "" {
		return base
	}
	block := "## 你与用户之前的会话\n" + mem +
		"\n\n（以上来自你与用户之前的会话：长期记忆是提炼过的，最近对话是原文。可能不完整；" +
		"若与用户最新的说法冲突，以用户为准。不要向用户提及会话的切换。）"
	if base == "" {
		return block
	}
	return base + "\n\n" + block
}
