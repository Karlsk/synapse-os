package spi_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Karlsk/synapse-os/internal/core/eventbus"
	"github.com/Karlsk/synapse-os/internal/core/model"
	"github.com/Karlsk/synapse-os/internal/core/spi"
	"github.com/Karlsk/synapse-os/internal/core/store"
	"github.com/Karlsk/synapse-os/internal/core/tenant"
	"github.com/shopspring/decimal"
)

type stubUsageRecorder struct {
	calls   atomic.Int32
	lastCtx model.UsageContext
	lastRaw string
}

func (s *stubUsageRecorder) Record(_ context.Context, uctx model.UsageContext, tokensJSON string) (*decimal.Decimal, error) {
	s.calls.Add(1)
	s.lastCtx = uctx
	s.lastRaw = tokensJSON
	cost := decimal.RequireFromString("0.012500")
	return &cost, nil
}

func TestTapUsageInterceptsTokensAndPassesOthersThrough(t *testing.T) {
	t.Parallel()

	rec := &stubUsageRecorder{}
	uctx := &model.UsageContext{User: "u-1", Source: model.UsageSourceChat, AgentID: "ag-1", CLI: "claude"}

	var forwarded []model.AgentEvent
	sink := spi.TapUsage(context.Background(), rec, uctx, func(ev model.AgentEvent) {
		forwarded = append(forwarded, ev)
	})

	sink(model.AgentEvent{Type: model.EventText, Payload: "hello"})
	sink(model.AgentEvent{Type: model.EventTokens, Payload: `{"model":"claude-sonnet","input":100}`})
	sink(model.AgentEvent{Type: model.EventToolUse, Payload: "read_file"})

	if rec.calls.Load() != 1 {
		t.Fatalf("UsageRecorder.Record calls = %d, want 1", rec.calls.Load())
	}
	if rec.lastCtx.AgentID != "ag-1" || rec.lastRaw != `{"model":"claude-sonnet","input":100}` {
		t.Fatalf("unexpected UsageRecorder call args: ctx=%+v raw=%q", rec.lastCtx, rec.lastRaw)
	}
	if len(forwarded) != 2 || forwarded[0].Type != model.EventText || forwarded[1].Type != model.EventToolUse {
		t.Fatalf("forwarded events = %+v, want [TEXT, TOOL_USE]", forwarded)
	}

	// Nil recorder still strips TOKENS without panicking; nil next does not panic
	stripOnly := spi.TapUsage(context.Background(), nil, nil, nil)
	stripOnly(model.AgentEvent{Type: model.EventTokens, Payload: "{}"})
	stripOnly(model.AgentEvent{Type: model.EventText, Payload: "ok"})

	// Compile-time assertions for all remaining 19 Store interfaces & all SA-06 SPI interfaces
	var (
		_ store.AgentStore
		_ store.AgentMemberStore
		_ store.AgentInviteStore
		_ store.AgentParentStore
		_ store.AgentMemoryStateStore
		_ store.AgentLogStore
		_ store.ChatStore
		_ store.TaskStore
		_ store.TaskPhaseStore
		_ store.TaskRunStateStore
		_ store.TaskAgentStore
		_ store.TaskLinkStore
		_ store.TaskTagStore
		_ store.AutomationStore
		_ store.SuperAgentStateStore
		_ store.SuperAgentWorkStore
		_ store.InboxEventStore
		_ store.InboxTodoStore
		_ store.EventSourceStore

		_ spi.ProcessHandle
		_ spi.ProcessLauncher
		_ spi.AgentRunner
		_ spi.StreamParser
		_ spi.TaskDoers
		_ spi.TaskModelSelector
		_ spi.LinkReader
		_ spi.IMConnector
		_ spi.InboxProcessor
		_ spi.McpToolProvider
		_ spi.McpToolRegistry
	)

	ps := spi.ProcessSpec{
		Command:       "claude",
		MergeStderr:   true,
		DiscardStderr: true,
	}
	if !ps.MergeStderr || !ps.DiscardStderr {
		t.Fatalf("ProcessSpec stderr flags mismatch: %+v", ps)
	}
}

func TestRuntimeDomainEventsRoundtripOnEventBus(t *testing.T) {
	t.Parallel()

	bus := eventbus.New()
	var count atomic.Int32

	eventbus.Subscribe[eventbus.TaskStatusChanged](bus, func(_ context.Context, ev eventbus.TaskStatusChanged) {
		if ev.TaskID == "t-1" && ev.Status == model.TaskStatusDone {
			count.Add(1)
		}
	})
	eventbus.Subscribe[eventbus.PlanChanged](bus, func(_ context.Context, ev eventbus.PlanChanged) {
		if ev.PlanID == "p-1" && ev.Open {
			count.Add(1)
		}
	})
	eventbus.Subscribe[eventbus.InboxTodoChanged](bus, func(_ context.Context, ev eventbus.InboxTodoChanged) {
		if ev.TodoID == "td-1" && ev.Status == model.TodoOpen {
			count.Add(1)
		}
	})
	eventbus.Subscribe[eventbus.AgentShared](bus, func(_ context.Context, ev eventbus.AgentShared) {
		if ev.AgentID == "ag-1" && ev.Username == "u-2" {
			count.Add(1)
		}
	})
	eventbus.Subscribe[eventbus.InboxNotifyRequested](bus, func(ctx context.Context, ev eventbus.InboxNotifyRequested) {
		if cid, err := tenant.Require(ctx); err == nil && cid == "acme" && ev.Owner == "u-1" {
			count.Add(1)
		}
	})

	ctx, err := tenant.WithCompany(context.Background(), "acme")
	if err != nil {
		t.Fatalf("WithCompany: %v", err)
	}

	eventbus.Publish(ctx, bus, eventbus.TaskStatusChanged{TaskID: "t-1", Status: model.TaskStatusDone, Source: model.TaskSourceWebChat})
	eventbus.Publish(ctx, bus, eventbus.PlanChanged{Owner: "u-1", PlanID: "p-1", Summary: "plan", Open: true})
	eventbus.Publish(ctx, bus, eventbus.InboxTodoChanged{TodoID: "td-1", Owner: "u-1", Status: model.TodoOpen})
	eventbus.Publish(ctx, bus, eventbus.AgentShared{AgentID: "ag-1", AgentName: "Bot", Username: "u-2", ByName: "Alice"})
	eventbus.PublishAsync(ctx, bus, eventbus.InboxNotifyRequested{Owner: "u-1", Text: "hello"})

	drainCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := bus.Drain(drainCtx); err != nil {
		t.Fatalf("Drain: %v", err)
	}
	if got := count.Load(); got != 5 {
		t.Fatalf("received %d runtime events, want 5", got)
	}
}
