package claude_test

import (
	"strings"
	"testing"

	"github.com/Karlsk/synapse-os/internal/core/model"
	"github.com/Karlsk/synapse-os/internal/core/spi"
	"github.com/Karlsk/synapse-os/internal/runtime/claude"
	"github.com/shopspring/decimal"
)

func TestStreamParserAllFramesDenialsAndModelUsage(t *testing.T) {
	t.Parallel()

	p := claude.NewStreamParser()
	var _ spi.StreamParser = p

	// 1. Invalid JSON and unknown bookkeeping frames are safely skipped.
	if ev, ok := p.Parse([]byte("not json")); ok || ev != nil {
		t.Fatalf("invalid json = (%+v, %v), want (nil, false)", ev, ok)
	}
	if ev, ok := p.Parse([]byte(`{"type":"system","subtype":"hook_response"}`)); ok || ev != nil {
		t.Fatalf("non-init system = (%+v, %v), want (nil, false)", ev, ok)
	}

	// 2. system/init -> SYSTEM
	ev, ok := p.Parse([]byte(`{"type":"system","subtype":"init","session_id":"sess-42"}`))
	if !ok || ev.Type != model.EventSystem || ev.Payload != "sess-42" {
		t.Fatalf("system/init = (%+v, %v)", ev, ok)
	}

	// 3. stream_event text_delta / thinking_delta / tool_use
	ev, ok = p.Parse([]byte(`{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"Hello"}}}`))
	if !ok || ev.Type != model.EventText || ev.Payload != "Hello" {
		t.Fatalf("text_delta = (%+v, %v)", ev, ok)
	}
	ev, ok = p.Parse([]byte(`{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"thinking_delta","thinking":"pondering"}}}`))
	if !ok || ev.Type != model.EventThinking || ev.Payload != "pondering" {
		t.Fatalf("thinking_delta = (%+v, %v)", ev, ok)
	}
	ev, ok = p.Parse([]byte(`{"type":"stream_event","event":{"type":"content_block_start","content_block":{"type":"tool_use","name":"Bash"}}}`))
	if !ok || ev.Type != model.EventToolUse || ev.Payload != "Bash" {
		t.Fatalf("tool_use = (%+v, %v)", ev, ok)
	}

	// 4. user/tool_result string and array content concatenation
	ev, ok = p.Parse([]byte(`{"type":"user","message":{"content":[{"type":"tool_result","content":"plain output"}]}}`))
	if !ok || ev.Type != model.EventToolResult || ev.Payload != "plain output" {
		t.Fatalf("tool_result string = (%+v, %v)", ev, ok)
	}
	ev, ok = p.Parse([]byte(`{"type":"user","message":{"content":[{"type":"tool_result","content":[{"type":"text","text":"part1 "},{"type":"image","data":"skip"},{"type":"text","text":"part2"}]}]}}`))
	if !ok || ev.Type != model.EventToolResult || ev.Payload != "part1 part2" {
		t.Fatalf("tool_result array = (%+v, %v)", ev, ok)
	}

	// 5. result with permission_denials (>120 chars truncated to 117 + "...") and modelUsage precedence over usage.
	longCmd := strings.Repeat("x", 150)
	resLine := `{"type":"result","is_error":false,"result":"done","total_cost_usd":0.125,` +
		`"permission_denials":[` +
		`{"tool_name":"Bash","tool_input":{"command":"` + longCmd + `"}},` +
		`{"tool_name":"Write","tool_input":{"file_path":"/etc/hosts"}},` +
		`{"tool_input":{}}` +
		`],` +
		`"usage":{"input_tokens":1,"output_tokens":1},` +
		`"modelUsage":{"claude-sonnet-4":{"inputTokens":100,"cacheReadInputTokens":200,"cacheCreationInputTokens":50,"cacheCreationEphemeral1hInputTokens":20,"outputTokens":80,"thinkingTokens":15,"costUSD":0.125}}}`
	ev, ok = p.Parse([]byte(resLine))
	if !ok || ev.Type != model.EventResult || ev.Payload != "done" {
		t.Fatalf("result = (%+v, %v)", ev, ok)
	}
	if ev.CostUSD == nil || !ev.CostUSD.Equal(decimal.RequireFromString("0.125")) {
		t.Fatalf("CostUSD = %v, want 0.125", ev.CostUSD)
	}
	if len(ev.PermissionDenials) != 3 {
		t.Fatalf("PermissionDenials = %+v, want 3", ev.PermissionDenials)
	}
	wantTruncated := "Bash: " + strings.Repeat("x", 117) + "..."
	if ev.PermissionDenials[0] != wantTruncated {
		t.Fatalf("denial[0] = %q, want %q", ev.PermissionDenials[0], wantTruncated)
	}
	if ev.PermissionDenials[1] != "Write: /etc/hosts" || ev.PermissionDenials[2] != "tool" {
		t.Fatalf("denial[1..2] = %+v", ev.PermissionDenials[1:])
	}
	if len(ev.Tokens) != 1 || ev.Tokens[0].Model != "claude-sonnet-4" || ev.Tokens[0].Input != 100 ||
		ev.Tokens[0].CacheRead != 200 || ev.Tokens[0].CacheWrite != 50 || ev.Tokens[0].CacheWrite1h != 20 ||
		ev.Tokens[0].Output != 80 || ev.Tokens[0].Reasoning != 15 ||
		ev.Tokens[0].CLICostUSD == nil || !ev.Tokens[0].CLICostUSD.Equal(decimal.RequireFromString("0.125")) {
		t.Fatalf("modelUsage tokens = %+v", ev.Tokens)
	}

	// After result is seen, UnreportedTokens() must be empty and Usage() returns result tokens.
	if unrep := p.UnreportedTokens(); len(unrep) != 0 {
		t.Fatalf("UnreportedTokens after result = %+v, want empty", unrep)
	}
	toks, cost := p.Usage("fallback-model")
	if len(toks) != 1 || cost == nil || !cost.Equal(decimal.RequireFromString("0.125")) {
		t.Fatalf("Usage() = (%+v, %v)", toks, cost)
	}
}

func TestStreamParserErrorFallbackUsageFallbackAndUnreportedTokens(t *testing.T) {
	t.Parallel()

	// 1. is_error=true with empty result joins errors[]; fallback usage when modelUsage absent.
	p1 := claude.NewStreamParser()
	evs, err := p1.ParseLine([]byte(`{"type":"result","is_error":true,"result":"","errors":["No conversation found with session ID: abc","second error"],"total_cost_usd":0.05,"usage":{"input_tokens":40,"cache_read_input_tokens":10,"cache_creation_input_tokens":5,"cache_creation":{"ephemeral_1h_input_tokens":3},"output_tokens":12,"output_tokens_details":{"thinking_tokens":4}}}`))
	if err != nil {
		t.Fatalf("ParseLine: %v", err)
	}
	if len(evs) != 2 || evs[0].Type != model.EventError || evs[0].Payload != "No conversation found with session ID: abc; second error" || evs[1].Type != model.EventUsage || evs[1].Payload != "0.05" {
		t.Fatalf("ParseLine error result = %+v", evs)
	}
	toks, _ := p1.Usage("claude-opus")
	if len(toks) != 1 || toks[0].Model != "claude-opus" || toks[0].Input != 40 || toks[0].CacheWrite1h != 3 || toks[0].Reasoning != 4 {
		t.Fatalf("fallback usage = %+v", toks)
	}

	// is_error=true with empty result AND empty errors[] falls back to subtype.
	pSub := claude.NewStreamParser()
	evSub, ok := pSub.Parse([]byte(`{"type":"result","is_error":true,"subtype":"error_max_turns"}`))
	if !ok || evSub.Type != model.EventError || evSub.Payload != "error_max_turns" {
		t.Fatalf("subtype fallback = (%+v, %v)", evSub, ok)
	}

	// 2. UnreportedTokens deduplicates repeated assistant frames by message.id and aggregates by model.
	p2 := claude.NewStreamParser()
	// Same msg_1 appears twice (multiple content blocks): latest snapshot (output=30) must win!
	_, _ = p2.Parse([]byte(`{"type":"assistant","message":{"id":"msg_1","model":"claude-sonnet","usage":{"input_tokens":100,"cache_read_input_tokens":50,"output_tokens":10}}}`))
	_, _ = p2.Parse([]byte(`{"type":"assistant","message":{"id":"msg_1","model":"claude-sonnet","usage":{"input_tokens":100,"cache_read_input_tokens":50,"output_tokens":30}}}`))
	// Second API call msg_2 on same model adds to totals (including thinking_tokens).
	_, _ = p2.Parse([]byte(`{"type":"assistant","message":{"id":"msg_2","model":"claude-sonnet","usage":{"input_tokens":20,"cache_creation_input_tokens":15,"cache_creation":{"ephemeral_1h_input_tokens":7},"output_tokens":40,"output_tokens_details":{"thinking_tokens":18}}}}`))
	// Side call msg_3 on haiku tracked separately.
	_, _ = p2.Parse([]byte(`{"type":"assistant","message":{"id":"msg_3","model":"claude-haiku","usage":{"input_tokens":10,"output_tokens":5}}}`))

	unrep := p2.UnreportedTokens()
	if len(unrep) != 2 {
		t.Fatalf("UnreportedTokens count = %d, want 2: %+v", len(unrep), unrep)
	}
	if unrep[0].Model != "claude-sonnet" || unrep[0].Input != 120 || unrep[0].CacheRead != 50 ||
		unrep[0].CacheWrite != 15 || unrep[0].CacheWrite1h != 7 || unrep[0].Output != 70 || unrep[0].Reasoning != 18 {
		t.Fatalf("unrep[0] = %+v", unrep[0])
	}
	if unrep[1].Model != "claude-haiku" || unrep[1].Input != 10 || unrep[1].Output != 5 {
		t.Fatalf("unrep[1] = %+v", unrep[1])
	}
	if fin := p2.Finish(); len(fin) != 0 {
		t.Fatalf("Finish() = %+v, want nil", fin)
	}
}
