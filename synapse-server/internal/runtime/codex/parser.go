package codex

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"

	"github.com/Karlsk/synapse-os/internal/core/model"
	"github.com/Karlsk/synapse-os/internal/core/spi"
	"github.com/Karlsk/synapse-os/internal/runtime/runner"
	"github.com/shopspring/decimal"
)

var toolItemTypes = map[string]struct{}{
	"command_execution": {},
	"file_change":       {},
	"mcp_tool_call":     {},
	"web_search":        {},
}

type rawCodexUsage struct {
	InputTokens           int64 `json:"input_tokens"`
	CachedInputTokens     int64 `json:"cached_input_tokens"`
	CacheWriteInputTokens int64 `json:"cache_write_input_tokens"`
	OutputTokens          int64 `json:"output_tokens"`
	ReasoningOutputTokens int64 `json:"reasoning_output_tokens"`
}

type rawCodexItem struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Text    string `json:"text"`
	Message string `json:"message"`
	Command string `json:"command"`
	Server  string `json:"server"`
	Tool    string `json:"tool"`
	Query   string `json:"query"`
	Changes []struct {
		Path string `json:"path"`
	} `json:"changes"`
}

// StreamParser incrementally parses `codex exec --json` NDJSON lines into
// normalized AgentEvents while tracking the discovered thread ID, last agent
// message, terminal status, and five-dimensional token usage.
type StreamParser struct {
	announcedTools map[string]struct{}
	threadID       string
	lastMessage    string
	finished       bool
	// [0]=totalInput, [1]=cachedInput, [2]=cacheWrite, [3]=output, [4]=reasoning
	tokens [5]int64
}

var _ spi.StreamParser = (*StreamParser)(nil)

// NewStreamParser creates a fresh per-turn Codex StreamParser.
func NewStreamParser() *StreamParser {
	return &StreamParser{
		announcedTools: make(map[string]struct{}),
	}
}

// ParseLine implements spi.StreamParser by decoding one Codex JSONL line into
// zero or more AgentEvents. Unparseable or bookkeeping lines are silently skipped.
func (p *StreamParser) ParseLine(line []byte) ([]model.AgentEvent, error) {
	trimmed := bytes.TrimSpace(line)
	if len(trimmed) == 0 {
		return nil, nil
	}

	var env struct {
		Type     string         `json:"type"`
		ThreadID string         `json:"thread_id"`
		Message  string         `json:"message"`
		Item     *rawCodexItem  `json:"item"`
		Usage    *rawCodexUsage `json:"usage"`
		Error    *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(trimmed, &env); err != nil {
		slog.Debug("skipping unparseable codex line", "error", err)
		return nil, nil
	}

	var out []model.AgentEvent
	switch env.Type {
	case "thread.started":
		if env.ThreadID != "" {
			p.threadID = env.ThreadID
			out = append(out, model.AgentEvent{
				Type:    model.EventSystem,
				Payload: env.ThreadID,
			})
		}
	case "item.started":
		if env.Item != nil {
			p.announceTool(env.Item, &out)
		}
	case "item.completed":
		if env.Item == nil {
			return nil, nil
		}
		switch env.Item.Type {
		case "agent_message":
			p.lastMessage = env.Item.Text
			out = append(out, model.AgentEvent{
				Type:    model.EventText,
				Payload: env.Item.Text,
			})
		case "reasoning":
			if strings.TrimSpace(env.Item.Text) != "" {
				out = append(out, model.AgentEvent{
					Type:    model.EventThinking,
					Payload: env.Item.Text,
				})
			}
		case "error":
			// Non-fatal configuration warnings (e.g. unrecognized setting); log only.
			slog.Debug("codex config warning", "message", env.Item.Message)
		default:
			p.announceTool(env.Item, &out)
		}
	case "turn.completed":
		p.finished = true
		p.addUsage(env.Usage)
		out = append(out, model.AgentEvent{
			Type:    model.EventResult,
			Payload: p.lastMessage,
		})
	case "turn.failed":
		p.finished = true
		p.addUsage(env.Usage)
		msg := "Codex turn failed"
		if env.Error != nil && strings.TrimSpace(env.Error.Message) != "" {
			msg = env.Error.Message
		}
		out = append(out, model.AgentEvent{
			Type:    model.EventError,
			Payload: msg,
		})
	case "error":
		msg := "Codex error"
		if strings.TrimSpace(env.Message) != "" {
			msg = env.Message
		}
		if isTransientReconnectError(msg) {
			// Codex emits transient "Reconnecting... N/M" frames during stream
			// recovery; surface as THINKING so successful retries never trigger
			// terminal error handling upstream.
			slog.Warn("codex transient reconnect", "message", msg)
			out = append(out, model.AgentEvent{
				Type:    model.EventThinking,
				Payload: msg,
			})
		} else {
			out = append(out, model.AgentEvent{
				Type:    model.EventError,
				Payload: msg,
			})
		}
	}
	return out, nil
}

func isTransientReconnectError(msg string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(msg)), "reconnecting...")
}

// Finish implements spi.StreamParser (Codex emits explicit turn.completed/turn.failed frames).
func (p *StreamParser) Finish() []model.AgentEvent {
	return nil
}

// Usage implements spi.StreamParser, splitting OpenAI-style cumulative input tokens
// into non-overlapping uncached/cacheRead/cacheWrite buckets via runner.FromTotalInput.
// Codex never reports USD cost, so cliCostUSD is always nil.
func (p *StreamParser) Usage(fallbackModel string) ([]model.TokenUsage, *decimal.Decimal) {
	u := runner.FromTotalInput(
		runner.ModelOrDefault(fallbackModel),
		p.tokens[0],
		p.tokens[1],
		p.tokens[2],
		p.tokens[3],
		p.tokens[4],
	)
	return []model.TokenUsage{u}, nil
}

// ThreadID returns the Codex thread ID observed in `thread.started`, or "".
func (p *StreamParser) ThreadID() string {
	return p.threadID
}

// Finished reports whether `turn.completed` or `turn.failed` has been observed.
func (p *StreamParser) Finished() bool {
	return p.finished
}

func (p *StreamParser) addUsage(u *rawCodexUsage) {
	if u == nil {
		return
	}
	p.tokens[0] += max(int64(0), u.InputTokens)
	p.tokens[1] += max(int64(0), u.CachedInputTokens)
	p.tokens[2] += max(int64(0), u.CacheWriteInputTokens)
	p.tokens[3] += max(int64(0), u.OutputTokens)
	p.tokens[4] += max(int64(0), u.ReasoningOutputTokens)
}

func (p *StreamParser) announceTool(item *rawCodexItem, out *[]model.AgentEvent) {
	if _, ok := toolItemTypes[item.Type]; !ok {
		return
	}
	label := toolLabel(item)
	key := item.ID
	if key == "" {
		// Deduplicate item.started + item.completed pairs that omit item.ID.
		key = item.Type + ":" + label
	}
	if _, seen := p.announcedTools[key]; seen {
		return
	}
	p.announcedTools[key] = struct{}{}
	*out = append(*out, model.AgentEvent{
		Type:    model.EventToolUse,
		Payload: label,
	})
}

func toolLabel(item *rawCodexItem) string {
	var name, detail string
	switch item.Type {
	case "command_execution":
		name = "Bash"
		detail = item.Command
	case "file_change":
		name = "Edit"
		paths := make([]string, 0, len(item.Changes))
		for _, c := range item.Changes {
			paths = append(paths, c.Path)
		}
		detail = strings.Join(paths, ", ")
	case "mcp_tool_call":
		name = "MCP"
		detail = item.Server + "." + item.Tool
	default:
		name = "WebSearch"
		detail = item.Query
	}

	detail = strings.TrimSpace(detail)
	runes := []rune(detail)
	if len(runes) > 120 {
		detail = string(runes[:117]) + "..."
	}
	if detail == "" || detail == "." {
		return name
	}
	return name + ": " + detail
}
