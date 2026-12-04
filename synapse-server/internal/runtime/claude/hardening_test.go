package claude

import (
	"testing"

	"github.com/Karlsk/synapse-os/internal/core/model"
)

func TestClaudeHardening(t *testing.T) {
	t.Parallel()

	t.Run("parseUser joins multiple tool_result blocks", func(t *testing.T) {
		t.Parallel()
		p := NewStreamParser()
		raw := []byte(`{"type":"user","message":{"content":[{"type":"tool_result","content":"first"},{"type":"tool_result","content":[{"type":"text","text":"second"}]}]}}`)
		ev, ok := p.Parse(raw)
		if !ok || ev.Type != model.EventToolResult || ev.Payload != "first\nsecond" {
			t.Fatalf("Parse(multi tool_result) = (%+v, %v), want first\\nsecond", ev, ok)
		}
	})

	t.Run("tokenUsageNothingUsed follows billed subset semantics", func(t *testing.T) {
		t.Parallel()
		if !tokenUsageNothingUsed(model.TokenUsage{Reasoning: 1}) {
			t.Fatalf("reasoning alone must not count as billed usage")
		}
		if tokenUsageNothingUsed(model.TokenUsage{Input: 1}) {
			t.Fatalf("non-zero input must count as billed usage")
		}
	})
}
