package claude

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"

	"github.com/Karlsk/synapse-os/internal/core/model"
	"github.com/Karlsk/synapse-os/internal/core/spi"
	"github.com/Karlsk/synapse-os/internal/runtime/runner"
	"github.com/shopspring/decimal"
)

// ParsedEvent carries a normalized Claude stream-json event together with
// optional result-line billing and permission-denial metadata.
type ParsedEvent struct {
	Type              model.AgentEventType
	Payload           string
	CostUSD           *decimal.Decimal
	PermissionDenials []string
	Tokens            []model.TokenUsage
}

type rawClaudeUsage struct {
	InputTokens              int64 `json:"input_tokens"`
	CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
	CacheCreation            *struct {
		Ephemeral1hInputTokens int64 `json:"ephemeral_1h_input_tokens"`
	} `json:"cache_creation"`
	OutputTokens        int64 `json:"output_tokens"`
	OutputTokensDetails *struct {
		ThinkingTokens int64 `json:"thinking_tokens"`
	} `json:"output_tokens_details"`
}

type rawModelUsage struct {
	InputTokens                         int64            `json:"inputTokens"`
	CacheReadInputTokens                int64            `json:"cacheReadInputTokens"`
	CacheCreationInputTokens            int64            `json:"cacheCreationInputTokens"`
	CacheCreationEphemeral1hInputTokens int64            `json:"cacheCreationEphemeral1hInputTokens"`
	OutputTokens                        int64            `json:"outputTokens"`
	ThinkingTokens                      int64            `json:"thinkingTokens"`
	CostUSD                             *decimal.Decimal `json:"costUSD"`
}

// StreamParser incrementally parses Claude Code --output-format stream-json
// lines, deduplicating per-message assistant usage so interrupted turns still
// report accurate token counts.
type StreamParser struct {
	messageOrder []string
	messageUsage map[string]rawClaudeUsage
	messageModel map[string]string
	resultSeen   bool
	lastTokens   []model.TokenUsage
	lastCost     *decimal.Decimal
}

var _ spi.StreamParser = (*StreamParser)(nil)

// NewStreamParser creates a fresh per-turn StreamParser.
func NewStreamParser() *StreamParser {
	return &StreamParser{
		messageUsage: make(map[string]rawClaudeUsage),
		messageModel: make(map[string]string),
	}
}

// Parse decodes one NDJSON line from Claude Code into a ParsedEvent, returning
// (nil, false) for unparseable, bookkeeping, or assistant usage-only lines.
func (p *StreamParser) Parse(line []byte) (*ParsedEvent, bool) {
	trimmed := bytes.TrimSpace(line)
	if len(trimmed) == 0 {
		return nil, false
	}
	var env struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(trimmed, &env); err != nil {
		return nil, false
	}
	switch env.Type {
	case "system":
		return p.parseSystem(trimmed)
	case "stream_event":
		return p.parseStreamEvent(trimmed)
	case "user":
		return p.parseUser(trimmed)
	case "result":
		return p.parseResult(trimmed)
	case "assistant":
		p.noteUsage(trimmed)
		return nil, false
	default:
		return nil, false
	}
}

// ParseLine implements spi.StreamParser by converting a parsed frame into zero
// or more AgentEvents (permission denials, main event, optional USAGE event).
func (p *StreamParser) ParseLine(line []byte) ([]model.AgentEvent, error) {
	ev, ok := p.Parse(line)
	if !ok {
		return nil, nil
	}
	out := make([]model.AgentEvent, 0, len(ev.PermissionDenials)+2)
	for _, denial := range ev.PermissionDenials {
		out = append(out, model.AgentEvent{
			Type:    model.EventToolResult,
			Payload: "Permission denied: " + denial,
		})
	}
	out = append(out, model.AgentEvent{
		Type:    ev.Type,
		Payload: ev.Payload,
	})
	if ev.CostUSD != nil {
		out = append(out, model.AgentEvent{
			Type:    model.EventUsage,
			Payload: ev.CostUSD.String(),
		})
	}
	return out, nil
}

// Finish implements spi.StreamParser (Claude emits an explicit result frame).
func (p *StreamParser) Finish() []model.AgentEvent {
	return nil
}

// Usage implements spi.StreamParser, returning result-line tokens when a result
// was observed or unreported assistant usage otherwise.
func (p *StreamParser) Usage(fallbackModel string) ([]model.TokenUsage, *decimal.Decimal) {
	if p.resultSeen {
		return runner.WithModel(p.lastTokens, fallbackModel), p.lastCost
	}
	return runner.WithModel(p.UnreportedTokens(), fallbackModel), nil
}

// UnreportedTokens returns per-model token usage accumulated from assistant
// messages when the turn ended without a result frame (timeout/cancel/crash).
// Returns nil once a result frame has been observed.
func (p *StreamParser) UnreportedTokens() []model.TokenUsage {
	if p.resultSeen || len(p.messageOrder) == 0 {
		return nil
	}
	type agg struct {
		modelName string
		usage     model.TokenUsage
	}
	var order []string
	byModel := make(map[string]*agg)
	for _, id := range p.messageOrder {
		u := p.messageUsage[id]
		m := p.messageModel[id]
		entry, ok := byModel[m]
		if !ok {
			entry = &agg{modelName: m, usage: model.TokenUsage{Model: m}}
			byModel[m] = entry
			order = append(order, m)
		}
		entry.usage.Input += max(int64(0), u.InputTokens)
		entry.usage.CacheRead += max(int64(0), u.CacheReadInputTokens)
		entry.usage.CacheWrite += max(int64(0), u.CacheCreationInputTokens)
		if u.CacheCreation != nil {
			entry.usage.CacheWrite1h += max(int64(0), u.CacheCreation.Ephemeral1hInputTokens)
		}
		entry.usage.Output += max(int64(0), u.OutputTokens)
		if u.OutputTokensDetails != nil {
			entry.usage.Reasoning += max(int64(0), u.OutputTokensDetails.ThinkingTokens)
		}
	}
	out := make([]model.TokenUsage, 0, len(order))
	for _, m := range order {
		out = append(out, byModel[m].usage)
	}
	return out
}

func (p *StreamParser) parseSystem(raw []byte) (*ParsedEvent, bool) {
	var msg struct {
		Subtype   string `json:"subtype"`
		SessionID string `json:"session_id"`
	}
	if err := json.Unmarshal(raw, &msg); err != nil || msg.Subtype != "init" {
		return nil, false
	}
	return &ParsedEvent{
		Type:    model.EventSystem,
		Payload: msg.SessionID,
	}, true
}

func (p *StreamParser) parseStreamEvent(raw []byte) (*ParsedEvent, bool) {
	var msg struct {
		Event struct {
			Type  string `json:"type"`
			Delta struct {
				Type     string `json:"type"`
				Text     string `json:"text"`
				Thinking string `json:"thinking"`
			} `json:"delta"`
			ContentBlock struct {
				Type string `json:"type"`
				Name string `json:"name"`
			} `json:"content_block"`
		} `json:"event"`
	}
	if err := json.Unmarshal(raw, &msg); err != nil {
		return nil, false
	}
	switch msg.Event.Type {
	case "content_block_delta":
		switch msg.Event.Delta.Type {
		case "text_delta":
			return &ParsedEvent{Type: model.EventText, Payload: msg.Event.Delta.Text}, true
		case "thinking_delta":
			return &ParsedEvent{Type: model.EventThinking, Payload: msg.Event.Delta.Thinking}, true
		}
	case "content_block_start":
		if msg.Event.ContentBlock.Type == "tool_use" {
			return &ParsedEvent{Type: model.EventToolUse, Payload: msg.Event.ContentBlock.Name}, true
		}
	}
	return nil, false
}

func (p *StreamParser) parseUser(raw []byte) (*ParsedEvent, bool) {
	var msg struct {
		Message struct {
			Content []struct {
				Type    string          `json:"type"`
				Content json.RawMessage `json:"content"`
			} `json:"content"`
		} `json:"message"`
	}
	if err := json.Unmarshal(raw, &msg); err != nil {
		return nil, false
	}
	var parts []string
	for _, block := range msg.Message.Content {
		if block.Type != "tool_result" {
			continue
		}
		text := extractToolResultText(block.Content)
		if strings.TrimSpace(text) != "" {
			parts = append(parts, text)
		}
	}
	if len(parts) > 0 {
		return &ParsedEvent{
			Type:    model.EventToolResult,
			Payload: strings.Join(parts, "\n"),
		}, true
	}
	return nil, false
}

func extractToolResultText(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return ""
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err == nil {
			return s
		}
		return ""
	}
	if trimmed[0] == '[' {
		var blocks []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if err := json.Unmarshal(trimmed, &blocks); err != nil {
			return ""
		}
		var sb strings.Builder
		for _, b := range blocks {
			if b.Type == "text" {
				sb.WriteString(b.Text)
			}
		}
		return sb.String()
	}
	return ""
}

func (p *StreamParser) noteUsage(raw []byte) {
	var msg struct {
		Message struct {
			ID    string          `json:"id"`
			Model string          `json:"model"`
			Usage *rawClaudeUsage `json:"usage"`
		} `json:"message"`
	}
	if err := json.Unmarshal(raw, &msg); err != nil {
		return
	}
	if msg.Message.ID == "" || msg.Message.Usage == nil {
		return
	}
	if _, exists := p.messageUsage[msg.Message.ID]; !exists {
		p.messageOrder = append(p.messageOrder, msg.Message.ID)
	}
	p.messageUsage[msg.Message.ID] = *msg.Message.Usage
	p.messageModel[msg.Message.ID] = msg.Message.Model
}

func (p *StreamParser) parseResult(raw []byte) (*ParsedEvent, bool) {
	var msg struct {
		IsError           bool                     `json:"is_error"`
		Result            string                   `json:"result"`
		Subtype           string                   `json:"subtype"`
		Errors            []json.RawMessage        `json:"errors"`
		TotalCostUSD      *decimal.Decimal         `json:"total_cost_usd"`
		Usage             *rawClaudeUsage          `json:"usage"`
		ModelUsage        map[string]rawModelUsage `json:"modelUsage"`
		PermissionDenials []struct {
			ToolName  string `json:"tool_name"`
			ToolInput struct {
				Command  string `json:"command"`
				FilePath string `json:"file_path"`
			} `json:"tool_input"`
		} `json:"permission_denials"`
	}
	if err := json.Unmarshal(raw, &msg); err != nil {
		return nil, false
	}

	text := msg.Result
	if msg.IsError && strings.TrimSpace(text) == "" {
		if len(msg.Errors) > 0 {
			parts := make([]string, 0, len(msg.Errors))
			for _, item := range msg.Errors {
				var s string
				if err := json.Unmarshal(item, &s); err == nil {
					parts = append(parts, s)
				} else {
					parts = append(parts, string(bytes.TrimSpace(item)))
				}
			}
			text = strings.Join(parts, "; ")
		} else if strings.TrimSpace(msg.Subtype) != "" {
			text = msg.Subtype
		} else {
			text = "error"
		}
	}

	denials := make([]string, 0, len(msg.PermissionDenials))
	for _, d := range msg.PermissionDenials {
		tool := d.ToolName
		if strings.TrimSpace(tool) == "" {
			tool = "tool"
		}
		detail := d.ToolInput.Command
		if strings.TrimSpace(detail) == "" {
			detail = d.ToolInput.FilePath
		}
		runes := []rune(detail)
		if len(runes) > 120 {
			detail = string(runes[:117]) + "..."
		}
		if strings.TrimSpace(detail) == "" {
			denials = append(denials, tool)
		} else {
			denials = append(denials, tool+": "+detail)
		}
	}

	tokens := extractResultTokens(msg.ModelUsage, msg.Usage, msg.TotalCostUSD)
	p.resultSeen = true
	p.lastTokens = tokens
	p.lastCost = msg.TotalCostUSD

	evType := model.EventResult
	if msg.IsError {
		evType = model.EventError
	}
	return &ParsedEvent{
		Type:              evType,
		Payload:           text,
		CostUSD:           msg.TotalCostUSD,
		PermissionDenials: denials,
		Tokens:            tokens,
	}, true
}

func extractResultTokens(byModel map[string]rawModelUsage, fallbackUsage *rawClaudeUsage, totalCost *decimal.Decimal) []model.TokenUsage {
	if len(byModel) > 0 {
		keys := make([]string, 0, len(byModel))
		for k := range byModel {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		out := make([]model.TokenUsage, 0, len(keys))
		for _, k := range keys {
			m := byModel[k]
			out = append(out, model.TokenUsage{
				Model:        k,
				Input:        max(int64(0), m.InputTokens),
				CacheRead:    max(int64(0), m.CacheReadInputTokens),
				CacheWrite:   max(int64(0), m.CacheCreationInputTokens),
				CacheWrite1h: max(int64(0), m.CacheCreationEphemeral1hInputTokens),
				Output:       max(int64(0), m.OutputTokens),
				Reasoning:    max(int64(0), m.ThinkingTokens),
				CLICostUSD:   m.CostUSD,
			})
		}
		return out
	}
	if fallbackUsage != nil {
		var cw1h, thinking int64
		if fallbackUsage.CacheCreation != nil {
			cw1h = max(int64(0), fallbackUsage.CacheCreation.Ephemeral1hInputTokens)
		}
		if fallbackUsage.OutputTokensDetails != nil {
			thinking = max(int64(0), fallbackUsage.OutputTokensDetails.ThinkingTokens)
		}
		return []model.TokenUsage{{
			Input:        max(int64(0), fallbackUsage.InputTokens),
			CacheRead:    max(int64(0), fallbackUsage.CacheReadInputTokens),
			CacheWrite:   max(int64(0), fallbackUsage.CacheCreationInputTokens),
			CacheWrite1h: cw1h,
			Output:       max(int64(0), fallbackUsage.OutputTokens),
			Reasoning:    thinking,
			CLICostUSD:   totalCost,
		}}
	}
	return nil
}
