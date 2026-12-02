package runner_test

import (
	"context"
	"sync"
	"testing"

	"github.com/Karlsk/synapse-os/internal/core/apperror"
	"github.com/Karlsk/synapse-os/internal/core/model"
	"github.com/Karlsk/synapse-os/internal/core/spi"
	"github.com/Karlsk/synapse-os/internal/runtime/runner"
)

type stubRunner struct {
	typ  model.AgentType
	caps spi.RunnerCapabilities
}

func (s *stubRunner) Type() model.AgentType                { return s.typ }
func (s *stubRunner) Capabilities() spi.RunnerCapabilities { return s.caps }
func (s *stubRunner) Run(_ context.Context, _ model.AgentRunRequest, _ spi.EventSink) error {
	return nil
}
func (s *stubRunner) RunChat(_ context.Context, _ model.AgentRunRequest, _ spi.EventSink) error {
	return nil
}

func TestRegistryRegisterValidationOrderAndConcurrency(t *testing.T) {
	t.Parallel()

	reg := runner.NewRegistry()

	// Reject nil runner and empty AgentType.
	if err := reg.Register(nil); apperror.CodeOf(err) != apperror.CodeInvalidArgument {
		t.Fatalf("Register(nil) code = %v, want %v", apperror.CodeOf(err), apperror.CodeInvalidArgument)
	}
	if err := reg.Register(&stubRunner{typ: ""}); apperror.CodeOf(err) != apperror.CodeInvalidArgument {
		t.Fatalf("Register(empty type) code = %v, want %v", apperror.CodeOf(err), apperror.CodeInvalidArgument)
	}

	claude := &stubRunner{
		typ: model.AgentTypeClaude,
		caps: spi.RunnerCapabilities{
			Type:            model.AgentTypeClaude,
			SupportImages:   true,
			SupportStdioMCP: true,
			SupportWarmPool: true,
			Maturity:        "ga",
		},
	}
	codex := &stubRunner{
		typ: model.AgentTypeCodex,
		caps: spi.RunnerCapabilities{
			Type:            model.AgentTypeCodex,
			SupportImages:   true,
			SupportStdioMCP: false,
			SupportWarmPool: false,
			Maturity:        "ga",
		},
	}

	if err := reg.Register(claude); err != nil {
		t.Fatalf("Register(claude): %v", err)
	}
	if err := reg.Register(codex); err != nil {
		t.Fatalf("Register(codex): %v", err)
	}

	// Duplicate registration returns Conflict and does not overwrite existing entry.
	dup := &stubRunner{
		typ:  model.AgentTypeClaude,
		caps: spi.RunnerCapabilities{Type: model.AgentTypeClaude, Maturity: "experimental"},
	}
	if err := reg.Register(dup); apperror.CodeOf(err) != apperror.CodeConflict {
		t.Fatalf("Register(duplicate) code = %v, want %v", apperror.CodeOf(err), apperror.CodeConflict)
	}

	// Lookup hit and miss.
	got, ok := reg.Get(model.AgentTypeClaude)
	if !ok || got != claude {
		t.Fatalf("Get(CLAUDE) = (%v, %v), want original claude runner", got, ok)
	}
	if _, ok := reg.Get(model.AgentTypeKimi); ok {
		t.Fatalf("Get(KIMI) unexpectedly found unregistered runner")
	}

	// Deterministic registration order + defensive snapshot copy.
	caps := reg.Capabilities()
	if len(caps) != 2 || caps[0].Type != model.AgentTypeClaude || caps[1].Type != model.AgentTypeCodex {
		t.Fatalf("Capabilities() = %+v, want [CLAUDE, CODEX]", caps)
	}
	caps[0].Maturity = "mutated"
	if reg.Capabilities()[0].Maturity != "ga" {
		t.Fatalf("Capabilities() leaked mutable internal slice")
	}

	// Concurrent reads and duplicate-register attempts under -race.
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 50 {
				if r, ok := reg.Get(model.AgentTypeCodex); !ok || r.Type() != model.AgentTypeCodex {
					t.Errorf("concurrent Get(CODEX) failed")
				}
				c := reg.Capabilities()
				if len(c) != 2 || c[0].Type != model.AgentTypeClaude || c[1].Type != model.AgentTypeCodex {
					t.Errorf("concurrent Capabilities() order mismatch: %+v", c)
				}
				_ = reg.Register(dup)
			}
		}()
	}
	wg.Wait()
}
