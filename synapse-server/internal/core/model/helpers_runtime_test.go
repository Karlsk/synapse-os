package model

import (
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestExtractLinkURLsBalancedParensAndCJKStop(t *testing.T) {
	t.Parallel()

	if got := ExtractLinkURLs("   "); len(got) != 0 {
		t.Fatalf("ExtractLinkURLs(blank) = %v, want empty", got)
	}

	text := `
请参考 https://en.wikipedia.org/wiki/Go_(programming_language) 和文档（https://example.com/a/b.），
另外见 (https://a.com/x.) 以及重复 https://en.wikipedia.org/wiki/Go_(programming_language)。
空前缀 https:// 不应提取。
`
	got := ExtractLinkURLs(text)
	want := []string{
		"https://en.wikipedia.org/wiki/Go_(programming_language)",
		"https://example.com/a/b",
		"https://a.com/x",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("ExtractLinkURLs() = %v, want %v", got, want)
	}
}

func TestTurnTimerJavaParityIdentityAndConcurrency(t *testing.T) {
	t.Parallel()

	// 1:1 port of Java TurnTimerTest.stagesAddUpToTheTurnAndAFailedAttemptIsRetryTime
	var now atomic.Int64
	now.Store(1_000)
	at := func(ms int64) { now.Store(ms) }
	ev := func(typ AgentEventType, payload string) AgentEvent {
		return AgentEvent{SessionID: "s", Type: typ, Payload: payload, CreatedAt: time.Now().UTC()}
	}

	timer := newTurnTimerWithClock(now.Load)
	var seenCount int
	sink := timer.TapTools(func(_ AgentEvent) { seenCount++ })

	at(1_500)
	timer.AttemptStarted() // prep 500
	at(2_000)
	sink(ev(EventError, "401"))
	at(2_100)
	timer.AttemptEnded()
	at(2_200)
	timer.AttemptStarted() // failed attempt: 700 retry
	at(5_200)
	sink(ev(EventSystem, "id")) // startup 3000
	at(9_200)
	sink(ev(EventThinking, "")) // model 4000
	at(10_000)
	sink(ev(EventToolUse, "Bash"))
	at(13_000)
	sink(ev(EventToolResult, "ok")) // tool 3000
	at(13_500)
	sink(ev(EventToolUse, "Bash"))
	at(14_500)
	sink(ev(EventToolResult, "ok")) // tool 1000
	at(16_200)
	sink(ev(EventResult, "done"))
	timer.AttemptEnded()
	at(16_500)
	timing := timer.Finish("s", "m", "") // save 300

	if seenCount != 8 {
		t.Fatalf("downstream sink saw %d events, want 8", seenCount)
	}
	if timing.PrepMs != 500 || timing.RetryMs != 700 || timing.StartupMs != 3_000 ||
		timing.ModelMs != 4_000 || timing.ToolsMs != 4_000 || timing.OutputMs != 3_000 ||
		timing.SaveMs != 300 || timing.Attempts != 2 {
		t.Fatalf("unexpected TurnTiming stages: %+v", timing)
	}
	wantTools := []ToolTime{{Name: "Bash", Count: 2, Ms: 4_000}}
	if !slices.Equal(timing.Tools, wantTools) {
		t.Fatalf("Tools = %+v, want %+v", timing.Tools, wantTools)
	}
	sum := timing.PrepMs + timing.RetryMs + timing.StartupMs + timing.ModelMs + timing.ToolsMs + timing.OutputMs + timing.SaveMs
	if sum != timing.TotalMs() {
		t.Fatalf("7-stage sum = %d != TotalMs() = %d", sum, timing.TotalMs())
	}

	// 1:1 port of TurnTimerTest.aTurnThatNeverReachedTheCliIsAllPrep
	now.Store(1_000)
	zeroTimer := newTurnTimerWithClock(now.Load)
	at(1_800)
	zt := zeroTimer.Finish("s", "m", "prep-only")
	if zt.PrepMs != 800 || zt.Attempts != 0 || zt.TotalMs() != 800 || len(zt.Tools) != 0 {
		t.Fatalf("0-attempt TurnTiming = %+v", zt)
	}

	// Blank tool name normalizes to "tool", unclosed tool closes on AttemptEnded, and Tools sort by Ms DESC
	now.Store(100)
	t2 := newTurnTimerWithClock(now.Load)
	t2.AttemptStarted()
	now.Store(200)
	t2.OnEvent(ev(EventToolUse, "   ")) // unnamed -> "tool"
	now.Store(300)
	t2.OnEvent(ev(EventToolResult, "ok")) // 100ms
	t2.OnEvent(ev(EventToolUse, "Read"))
	now.Store(800)
	t2.AttemptEnded() // closes "Read" at 500ms
	res2 := t2.Finish("s", "m", "sort")
	if len(res2.Tools) != 2 || res2.Tools[0].Name != "Read" || res2.Tools[0].Ms != 500 ||
		res2.Tools[1].Name != "tool" || res2.Tools[1].Ms != 100 {
		t.Fatalf("expected tools sorted Ms DESC [Read:500, tool:100], got %+v", res2.Tools)
	}

	// Finish called without prior AttemptEnded must still close still-open tool calls at end.
	now.Store(1_000)
	aborted := newTurnTimerWithClock(now.Load)
	at(1_100)
	aborted.AttemptStarted() // prep 100
	at(1_300)
	aborted.OnEvent(ev(EventToolUse, "Bash")) // startup 200, model 0
	at(2_000)
	resAborted := aborted.Finish("s", "m", "aborted-no-attempt-ended") // open tool closes at 700ms
	if resAborted.ToolsMs != 700 || len(resAborted.Tools) != 1 || resAborted.Tools[0] != (ToolTime{Name: "Bash", Count: 1, Ms: 700}) {
		t.Fatalf("aborted Finish() tools = (%dms, %+v), want (700ms, [Bash:1:700])", resAborted.ToolsMs, resAborted.Tools)
	}
	abortedSum := resAborted.PrepMs + resAborted.RetryMs + resAborted.StartupMs + resAborted.ModelMs + resAborted.ToolsMs + resAborted.OutputMs + resAborted.SaveMs
	if abortedSum != resAborted.TotalMs() {
		t.Fatalf("aborted 7-stage sum %d != TotalMs %d", abortedSum, resAborted.TotalMs())
	}

	// Tap() and NewTurnTimer() under concurrent access (-race)
	realTimer := NewTurnTimer()
	realTimer.AttemptStarted()
	tapSink := realTimer.Tap(nil)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tapSink(ev(EventText, "chunk"))
		}()
	}
	wg.Wait()
	realTimer.AttemptEnded()
	rt := realTimer.Finish("s", "m", "concurrent")
	sumRT := rt.PrepMs + rt.RetryMs + rt.StartupMs + rt.ModelMs + rt.ToolsMs + rt.OutputMs + rt.SaveMs
	if sumRT != rt.TotalMs() {
		t.Fatalf("concurrent 7-stage sum %d != TotalMs %d", sumRT, rt.TotalMs())
	}
}
