package model

import (
	"strings"
	"testing"
	"time"

	"github.com/Karlsk/synapse-os/internal/core/apperror"
)

func TestParseAgentTypeAndCLIName(t *testing.T) {
	t.Parallel()

	cases := []struct {
		raw      string
		want     AgentType
		wantCLI  string
		wantFail bool
	}{
		{"", AgentTypeClaude, "claude", false},
		{"   ", AgentTypeClaude, "claude", false},
		{"claude", AgentTypeClaude, "claude", false},
		{"CODEX", AgentTypeCodex, "codex", false},
		{" codex ", AgentTypeCodex, "codex", false},
		{"kimi", AgentTypeKimi, "kimi", false},
		{"deepseek", AgentTypeDeepSeek, "deepseek", false},
		{"qwen", AgentTypeQwen, "qwen", false},
		{"glm", AgentTypeGLM, "glm", false},
		{"grok", AgentTypeGrok, "grok", false},
		{"codebuddy", AgentTypeCodeBuddy, "codebuddy", false},
		{"gemini", AgentTypeGemini, "gemini", false},
		{"minimax", AgentTypeMiniMax, "minimax", false},
		{"unknown-cli", "", "", true},
	}
	for _, tc := range cases {
		got, err := ParseAgentType(tc.raw)
		if tc.wantFail {
			if apperror.CodeOf(err) != apperror.CodeInvalidArgument {
				t.Errorf("ParseAgentType(%q) code = %q, want invalid_argument", tc.raw, apperror.CodeOf(err))
			}
			continue
		}
		if err != nil || got != tc.want || got.CLIName() != tc.wantCLI {
			t.Errorf("ParseAgentType(%q) = (%q, %q, %v), want (%q, %q, nil)",
				tc.raw, got, got.CLIName(), err, tc.want, tc.wantCLI)
		}
	}
}

func TestAgentRunRequestFirstTurnAndSystemPromptWithMemory(t *testing.T) {
	t.Parallel()

	req := AgentRunRequest{
		SessionID:    "s-1",
		SystemPrompt: "  你是资深 Go 架构师。  ",
		Memory:       "  用户偏好零外部依赖。  ",
	}
	if !req.IsFirstTurn() {
		t.Fatalf("empty AgentSessionID should be IsFirstTurn() == true")
	}
	resumed := req
	resumed.AgentSessionID = "cli-sess-42"
	if resumed.IsFirstTurn() {
		t.Fatalf("non-empty AgentSessionID should be IsFirstTurn() == false")
	}

	got := req.SystemPromptWithMemory()
	wantBlock := "## 你与用户之前的会话\n用户偏好零外部依赖。\n\n" +
		"（以上来自你与用户之前的会话：长期记忆是提炼过的，最近对话是原文。可能不完整；" +
		"若与用户最新的说法冲突，以用户为准。不要向用户提及会话的切换。）"
	wantFull := "你是资深 Go 架构师。\n\n" + wantBlock
	if got != wantFull {
		t.Fatalf("SystemPromptWithMemory() =\n%q\nwant:\n%q", got, wantFull)
	}

	// Memory without SystemPrompt
	memOnly := AgentRunRequest{Memory: "要点 A"}
	if got := memOnly.SystemPromptWithMemory(); !strings.HasPrefix(got, "## 你与用户之前的会话\n要点 A\n\n（以上来自你与用户之前的会话") {
		t.Fatalf("memory-only SystemPromptWithMemory() = %q", got)
	}

	// SystemPrompt without Memory
	noMem := AgentRunRequest{SystemPrompt: "  只做代码评审  ", Memory: "   "}
	if got := noMem.SystemPromptWithMemory(); got != "只做代码评审" {
		t.Fatalf("no-memory SystemPromptWithMemory() = %q, want '只做代码评审'", got)
	}

	// Verify chat enums & AgentEvent BIGSERIAL ID field
	if SessionStatusActive != "ACTIVE" || SessionStatusClosed != "CLOSED" || SessionStatusDeleted != "DELETED" ||
		SessionReasonFirst != "first" || SessionReasonModelChanged != "model" || SessionReasonModelDown != "model_down" || SessionReasonFailures != "failures" ||
		MessageRoleUser != "USER" || MessageRoleAssistant != "ASSISTANT" || MessageRoleSystem != "SYSTEM" ||
		EventSystem != "SYSTEM" || EventThinking != "THINKING" || EventText != "TEXT" ||
		EventToolUse != "TOOL_USE" || EventToolResult != "TOOL_RESULT" || EventResult != "RESULT" ||
		EventUsage != "USAGE" || EventTokens != "TOKENS" || EventError != "ERROR" {
		t.Fatalf("unexpected chat enum constants")
	}

	ev := AgentEvent{ID: 1001, SessionID: "s-1", Seq: 1, Type: EventText, Payload: "hi", CreatedAt: time.Now().UTC()}
	if ev.ID != 1001 {
		t.Fatalf("AgentEvent.ID = %d, want 1001", ev.ID)
	}

	up := ImageUpload{Data: "iVBORw0KGgo=", MediaType: "image/png"}
	if up.Data == "" || up.MediaType != "image/png" {
		t.Fatalf("unexpected ImageUpload: %+v", up)
	}
}
