package model

import (
	"reflect"
	"testing"
	"time"

	"github.com/shopspring/decimal"
)

func TestCostDecimalCalculationsAndChoiceRefused(t *testing.T) {
	t.Parallel()

	// ModelPriceFact.Blended() = (3*Input + Output) / 4
	fact := ModelPriceFact{
		Input:  decimal.RequireFromString("3.00"),
		Output: decimal.RequireFromString("15.00"),
	}
	wantBlended := decimal.RequireFromString("6.00")
	if got := fact.Blended(); !got.Equal(wantBlended) {
		t.Fatalf("ModelPriceFact.Blended() = %s, want %s", got, wantBlended)
	}

	// Fractional exact decimal precision (no float64 drift)
	cheap := ModelPriceFact{
		Input:  decimal.RequireFromString("0.15"),
		Output: decimal.RequireFromString("0.60"),
	}
	if got := cheap.Blended(); !got.Equal(decimal.RequireFromString("0.2625")) {
		t.Fatalf("cheap.Blended() = %s, want 0.2625", got)
	}

	// ModelCandidate.Priced & Blended
	unpriced := ModelCandidate{ID: "local-llm", CLI: "claude"}
	if unpriced.Priced() {
		t.Fatalf("expected unpriced candidate Priced() == false")
	}
	if b, ok := unpriced.Blended(); ok || !b.Equal(decimal.Zero) {
		t.Fatalf("unpriced.Blended() = (%s, %v), want (0, false)", b, ok)
	}

	inPrice := decimal.RequireFromString("3.00")
	outPrice := decimal.RequireFromString("15.00")
	priced := ModelCandidate{ID: "claude-sonnet", CLI: "claude", Input: &inPrice, Output: &outPrice}
	if !priced.Priced() {
		t.Fatalf("expected priced candidate Priced() == true")
	}
	if b, ok := priced.Blended(); !ok || !b.Equal(wantBlended) {
		t.Fatalf("priced.Blended() = (%s, %v), want (6.00, true)", b, ok)
	}

	// TaskModelChoice.Refused & WithSeq
	refused := TaskModelChoice{TaskID: "t-1", By: ChoiceByFixed, Model: "   "}
	if !refused.Refused() {
		t.Fatalf("expected ChoiceByFixed with blank model to be Refused")
	}
	if (TaskModelChoice{By: ChoiceByDefault, Model: ""}).Refused() {
		t.Fatalf("ChoiceByDefault with empty model must not report Refused")
	}
	if (TaskModelChoice{By: ChoiceByFixed, Model: "claude-sonnet"}).Refused() {
		t.Fatalf("ChoiceByFixed with non-empty model must not report Refused")
	}
	sequenced := refused.WithSeq(4)
	if refused.Seq != 0 || sequenced.Seq != 4 {
		t.Fatalf("WithSeq mutated original or failed to set Seq: orig=%d next=%d", refused.Seq, sequenced.Seq)
	}

	// UsageRecord.Total() = Input + CacheRead + CacheWrite + Output (no double-counting Reasoning/CacheWrite1h)
	usage := UsageRecord{
		ID:           "u-1",
		Source:       UsageSourceTask,
		Input:        1000,
		CacheRead:    2000,
		CacheWrite:   500,
		CacheWrite1h: 300, // sub-bucket, must NOT be added twice
		Output:       400,
		Reasoning:    150, // sub-bucket, must NOT be added twice
	}
	if got := usage.Total(); got != 3900 {
		t.Fatalf("UsageRecord.Total() = %d, want 3900", got)
	}

	// TurnTiming.TotalMs()
	start := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	timing := TurnTiming{
		SessionID:  "s-1",
		MessageID:  "m-1",
		StartedAt:  start,
		FinishedAt: start.Add(2345 * time.Millisecond),
		Tools:      []ToolTime{{Name: "read_file", Count: 2, Ms: 120}},
	}
	if got := timing.TotalMs(); got != 2345 {
		t.Fatalf("TurnTiming.TotalMs() = %d, want 2345", got)
	}
}

func TestNoDeprecatedEntityFields(t *testing.T) {
	t.Parallel()

	forbidden := map[string]bool{
		"CharacterKey": true,
		"TrackedJSON":  true,
		"EventSource":  true,
		"Tier":         true,
	}
	entities := []any{
		Company{}, UserSession{}, User{}, Notice{},
		ModelProvider{}, ProviderCredential{}, Connector{}, ConnectorCredential{},
		Project{}, ProjectMember{}, WorkFile{}, FileFolder{}, Skill{}, SkillDeletion{},
		UsageRecord{}, TurnTiming{},
	}
	for _, ent := range entities {
		rt := reflect.TypeOf(ent)
		for i := range rt.NumField() {
			name := rt.Field(i).Name
			if forbidden[name] {
				t.Errorf("entity %s contains deprecated field %s", rt.Name(), name)
			}
		}
	}
}
