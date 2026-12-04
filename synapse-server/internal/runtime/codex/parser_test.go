package codex_test

import (
	"strings"
	"testing"

	"github.com/Karlsk/synapse-os/internal/core/model"
	"github.com/Karlsk/synapse-os/internal/core/spi"
	"github.com/Karlsk/synapse-os/internal/runtime/codex"
)

func TestStreamParserFramesToolsDedupAndTokenSplit(t *testing.T) {
	t.Parallel()

	t.Run("full_turn_frames_tool_dedup_truncation_and_5d_split", func(t *testing.T) {
		t.Parallel()

		p := codex.NewStreamParser()
		var _ spi.StreamParser = p

		longCmd := strings.Repeat("x", 130)
		lines := []string{
			``,
			`not-json`,
			`{"type":"turn.started"}`,
			`{"type":"thread.started","thread_id":"11111111-2222-3333-4444-555555555555"}`,
			// Tool 1: command_execution started + completed with same id -> single TOOL_USE, truncated at 120 chars.
			`{"type":"item.started","item":{"id":"cmd-1","type":"command_execution","command":"` + longCmd + `"}}`,
			`{"type":"item.completed","item":{"id":"cmd-1","type":"command_execution","command":"` + longCmd + `"}}`,
			// Tool 2: file_change with multiple paths.
			`{"type":"item.started","item":{"id":"fc-1","type":"file_change","changes":[{"path":"a.go"},{"path":"b.go"}]}}`,
			// Tool 3: mcp_tool_call with server+tool, plus blank one falling back to bare "MCP".
			`{"type":"item.started","item":{"id":"mcp-1","type":"mcp_tool_call","server":"superagent","tool":"list_files"}}`,
			`{"type":"item.completed","item":{"id":"mcp-empty","type":"mcp_tool_call","server":"","tool":""}}`,
			// Tool 4: web_search only reported on item.completed without id.
			`{"type":"item.completed","item":{"type":"web_search","query":"golang 1.26"}}`,
			// Reasoning (blank ignored, non-blank emitted) and item.type=error config warning (silent).
			`{"type":"item.completed","item":{"type":"reasoning","text":"   "}}`,
			`{"type":"item.completed","item":{"type":"reasoning","text":"Checking files"}}`,
			`{"type":"item.completed","item":{"type":"error","message":"ignoring 1 unrecognized configuration setting"}}`,
			// Agent message -> TEXT and cached as lastMessage for RESULT.
			`{"type":"item.completed","item":{"type":"agent_message","text":"All done."}}`,
			// turn.completed -> RESULT(lastMessage) + 5D usage (20588 input, 20224 cached -> 364 uncached).
			`{"type":"turn.completed","usage":{"input_tokens":20588,"cached_input_tokens":20224,"cache_write_input_tokens":0,"output_tokens":420,"reasoning_output_tokens":120}}`,
		}

		var got []model.AgentEvent
		for _, line := range lines {
			evs, err := p.ParseLine([]byte(line))
			if err != nil {
				t.Fatalf("ParseLine(%q) unexpected err: %v", line, err)
			}
			got = append(got, evs...)
		}
		if fin := p.Finish(); len(fin) != 0 {
			t.Fatalf("Finish() = %+v, want empty", fin)
		}

		if p.ThreadID() != "11111111-2222-3333-4444-555555555555" {
			t.Fatalf("ThreadID() = %q", p.ThreadID())
		}
		if !p.Finished() {
			t.Fatalf("Finished() = false, want true")
		}

		want := []struct {
			typ     model.AgentEventType
			payload string
		}{
			{model.EventSystem, "11111111-2222-3333-4444-555555555555"},
			{model.EventToolUse, "Bash: " + strings.Repeat("x", 117) + "..."},
			{model.EventToolUse, "Edit: a.go, b.go"},
			{model.EventToolUse, "MCP: superagent.list_files"},
			{model.EventToolUse, "MCP"},
			{model.EventToolUse, "WebSearch: golang 1.26"},
			{model.EventThinking, "Checking files"},
			{model.EventText, "All done."},
			{model.EventResult, "All done."},
		}
		if len(got) != len(want) {
			t.Fatalf("got %d events (%+v), want %d", len(got), got, len(want))
		}
		for i, w := range want {
			if got[i].Type != w.typ || got[i].Payload != w.payload {
				t.Fatalf("event[%d] = (%s, %q), want (%s, %q)", i, got[i].Type, got[i].Payload, w.typ, w.payload)
			}
		}

		usage, cost := p.Usage("gpt-5-codex")
		if cost != nil {
			t.Fatalf("expected nil cliCostUSD for Codex, got %v", cost)
		}
		if len(usage) != 1 {
			t.Fatalf("usage len = %d, want 1", len(usage))
		}
		u := usage[0]
		if u.Model != "gpt-5-codex" || u.Input != 364 || u.CacheRead != 20224 || u.CacheWrite != 0 || u.Output != 420 || u.Reasoning != 120 || u.CLICostUSD != nil {
			t.Fatalf("usage[0] = %+v, want uncached=364 cacheRead=20224 output=420 reasoning=120", u)
		}
	})

	t.Run("turn_failed_top_level_error_and_default_model", func(t *testing.T) {
		t.Parallel()

		p := codex.NewStreamParser()
		evs1, _ := p.ParseLine([]byte(`{"type":"error"}`))
		if len(evs1) != 1 || evs1[0].Type != model.EventError || evs1[0].Payload != "Codex error" {
			t.Fatalf("top-level default error = %+v", evs1)
		}
		evs2, _ := p.ParseLine([]byte(`{"type":"error","message":"rate limited"}`))
		if len(evs2) != 1 || evs2[0].Type != model.EventError || evs2[0].Payload != "rate limited" {
			t.Fatalf("top-level custom error = %+v", evs2)
		}
		evsReconn, _ := p.ParseLine([]byte(`{"type":"error","message":"Reconnecting... 2/5 (stream disconnected before completion: Connection reset by peer)"}`))
		if len(evsReconn) != 1 || evsReconn[0].Type != model.EventThinking || !strings.HasPrefix(evsReconn[0].Payload, "Reconnecting... 2/5") {
			t.Fatalf("transient reconnect error = %+v, want EventThinking", evsReconn)
		}
		evs3, _ := p.ParseLine([]byte(`{"type":"turn.failed","error":{"message":"sandbox denied"},"usage":{"input_tokens":100,"cached_input_tokens":40,"cache_write_input_tokens":10,"output_tokens":20,"reasoning_output_tokens":5}}`))
		if len(evs3) != 1 || evs3[0].Type != model.EventError || evs3[0].Payload != "sandbox denied" {
			t.Fatalf("turn.failed = %+v", evs3)
		}
		if !p.Finished() {
			t.Fatalf("Finished() expected true after turn.failed")
		}
		evs4, _ := p.ParseLine([]byte(`{"type":"turn.failed"}`))
		if len(evs4) != 1 || evs4[0].Type != model.EventError || evs4[0].Payload != "Codex turn failed" {
			t.Fatalf("turn.failed default = %+v", evs4)
		}

		usage, cost := p.Usage("   ")
		if cost != nil || len(usage) != 1 {
			t.Fatalf("Usage = (%+v, %v)", usage, cost)
		}
		if usage[0].Model != "default" || usage[0].Input != 50 || usage[0].CacheRead != 40 || usage[0].CacheWrite != 10 || usage[0].Output != 20 || usage[0].Reasoning != 5 {
			t.Fatalf("usage[0] = %+v", usage[0])
		}
	})
}
