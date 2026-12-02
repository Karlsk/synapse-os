package runner

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Karlsk/synapse-os/internal/core/model"
	"github.com/Karlsk/synapse-os/internal/core/spi"
)

// ModelOrDefault normalizes a blank model name to "default".
func ModelOrDefault(modelName string) string {
	if strings.TrimSpace(modelName) == "" {
		return "default"
	}
	return modelName
}

// NewEvent constructs an AgentEvent stamped with the current UTC timestamp.
func NewEvent(sessionID string, seq int64, evType model.AgentEventType, payload string) model.AgentEvent {
	return model.AgentEvent{
		SessionID: sessionID,
		Seq:       seq,
		Type:      evType,
		Payload:   payload,
		CreatedAt: time.Now().UTC(),
	}
}

func tokenUsageNothingUsed(u model.TokenUsage) bool {
	return u.Input+u.CacheRead+u.CacheWrite+u.Output == 0
}

// EmitTokens filters out models with zero billed tokens and emits a single
// EventTokens JSON array event to sink. Emits nothing if sink is nil or no
// usage entries have non-zero billed counts.
func EmitTokens(sink spi.EventSink, sessionID string, seq int64, usage []model.TokenUsage) {
	if sink == nil || len(usage) == 0 {
		return
	}
	used := make([]model.TokenUsage, 0, len(usage))
	for _, u := range usage {
		if !tokenUsageNothingUsed(u) {
			used = append(used, u)
		}
	}
	if len(used) == 0 {
		return
	}
	raw, err := json.Marshal(used)
	if err != nil {
		return
	}
	sink(NewEvent(sessionID, seq, model.EventTokens, string(raw)))
}

// ParseTokens decodes a JSON array payload produced by EmitTokens.
func ParseTokens(rawJSON string) ([]model.TokenUsage, error) {
	var out []model.TokenUsage
	if err := json.Unmarshal([]byte(rawJSON), &out); err != nil {
		return nil, fmt.Errorf("not a token usage list: %w", err)
	}
	return out, nil
}

// FromTotalInput splits OpenAI-style total input tokens (which include cached
// tokens) into non-overlapping uncached input, cacheRead, and cacheWrite
// buckets, clamping uncached input at 0.
func FromTotalInput(modelName string, totalInput, cacheRead, cacheWrite, output, reasoning int64) model.TokenUsage {
	uncached := max(int64(0), totalInput-cacheRead-cacheWrite)
	return model.TokenUsage{
		Model:        modelName,
		Input:        uncached,
		CacheRead:    cacheRead,
		CacheWrite:   cacheWrite,
		CacheWrite1h: 0,
		Output:       output,
		Reasoning:    reasoning,
		CLICostUSD:   nil,
	}
}

// WithModel returns a copy of usage where any entry with a blank Model is
// populated with ModelOrDefault(fallbackModel).
func WithModel(usage []model.TokenUsage, fallbackModel string) []model.TokenUsage {
	if len(usage) == 0 {
		return nil
	}
	fallback := ModelOrDefault(fallbackModel)
	out := make([]model.TokenUsage, len(usage))
	for i, u := range usage {
		if strings.TrimSpace(u.Model) == "" {
			u.Model = fallback
		}
		out[i] = u
	}
	return out
}
