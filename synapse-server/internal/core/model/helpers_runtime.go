package model

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

var (
	linkURLRe        = regexp.MustCompile("https?://[^\\s<>\"'`，。；、（）【】《》「」]+")
	trailingURLChars = ".,;:!?)]}*_~>"
)

// ExtractLinkURLs extracts deduplicated HTTP/HTTPS URLs from text in order of
// first appearance, preserving balanced Wikipedia-style parentheses while
// stripping trailing sentence or Markdown punctuation (matching LinkUrls.java).
func ExtractLinkURLs(text string) []string {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	matches := linkURLRe.FindAllString(text, -1)
	if len(matches) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(matches))
	out := make([]string, 0, len(matches))
	for _, u := range matches {
		for len(u) > 0 && strings.ContainsRune(trailingURLChars, rune(u[len(u)-1])) {
			if strings.HasSuffix(u, ")") && strings.Contains(u, "(") &&
				strings.Count(u, "(") >= strings.Count(u, ")") {
				break
			}
			u = u[:len(u)-1]
		}
		if len(u) <= len("https://") {
			continue
		}
		if _, dup := seen[u]; dup {
			continue
		}
		seen[u] = struct{}{}
		out = append(out, u)
	}
	return out
}

type openTool struct {
	name      string
	startedAt int64
}

type toolAgg struct {
	name  string
	count int
	ms    int64
}

// TurnTimer measures 7-stage execution timings and per-tool FIFO durations for
// a single chat or task turn, guaranteeing Prep+Retry+Startup+Model+Tools+Output+Save == TotalMs().
// Safe for concurrent event emission across goroutines.
type TurnTimer struct {
	mu    sync.Mutex
	clock func() int64

	start    int64
	prepEnd  int64
	retry    int64
	attempts int

	attemptStart int64
	firstEvent   int64
	firstOutput  int64
	runEnd       int64
	toolsTotal   int64
	open         []openTool
	tools        map[string]*toolAgg
	toolOrder    []string
}

// NewTurnTimer starts a new TurnTimer anchored to the current UTC wall-clock
// time while advancing via Go's monotonic clock so NTP step-backs never yield
// negative stage durations.
func NewTurnTimer() *TurnTimer {
	base := time.Now()
	baseMs := base.UnixMilli()
	return newTurnTimerWithClock(func() int64 {
		return baseMs + time.Since(base).Milliseconds()
	})
}

func newTurnTimerWithClock(clock func() int64) *TurnTimer {
	return &TurnTimer{
		clock:        clock,
		start:        clock(),
		prepEnd:      -1,
		attemptStart: -1,
		firstEvent:   -1,
		firstOutput:  -1,
		runEnd:       -1,
		tools:        make(map[string]*toolAgg),
	}
}

// AttemptStarted marks the start of a CLI execution attempt. Prior failed
// attempts roll into RetryMs and per-attempt stage counters reset.
func (t *TurnTimer) AttemptStarted() {
	t.mu.Lock()
	defer t.mu.Unlock()

	now := t.clock()
	if t.prepEnd < 0 {
		t.prepEnd = now
	} else {
		t.retry += now - t.attemptStart
	}
	t.attemptStart = now
	t.firstEvent = -1
	t.firstOutput = -1
	t.runEnd = -1
	t.toolsTotal = 0
	t.open = t.open[:0]
	clear(t.tools)
	t.toolOrder = t.toolOrder[:0]
	t.attempts++
}

// AttemptEnded marks the end of the current CLI attempt and closes any still-open tool calls.
func (t *TurnTimer) AttemptEnded() {
	t.mu.Lock()
	defer t.mu.Unlock()

	now := t.clock()
	t.runEnd = now
	for len(t.open) > 0 {
		t.closeToolLocked(now)
	}
}

// OnEvent records timing milestones and tool call FIFO open/close durations for ev.
func (t *TurnTimer) OnEvent(ev AgentEvent) {
	t.mu.Lock()
	defer t.mu.Unlock()

	now := t.clock()
	if t.runEnd >= 0 && now > t.runEnd {
		now = t.runEnd
	}
	t.seenLocked(ev.Type, now)
	if ev.Type == EventToolUse {
		name := strings.TrimSpace(ev.Payload)
		if name == "" {
			name = "tool"
		}
		t.open = append(t.open, openTool{name: name, startedAt: now})
	}
}

// Tap wraps next to record stage milestones without opening tool call intervals.
func (t *TurnTimer) Tap(next func(AgentEvent)) func(AgentEvent) {
	return func(ev AgentEvent) {
		t.mu.Lock()
		t.seenLocked(ev.Type, t.clock())
		t.mu.Unlock()
		if next != nil {
			next(ev)
		}
	}
}

// TapTools wraps next to record stage milestones and per-tool FIFO durations.
func (t *TurnTimer) TapTools(next func(AgentEvent)) func(AgentEvent) {
	return func(ev AgentEvent) {
		t.OnEvent(ev)
		if next != nil {
			next(ev)
		}
	}
}

func (t *TurnTimer) seenLocked(typ AgentEventType, now int64) {
	if t.firstEvent < 0 {
		t.firstEvent = now
	}
	isOutput := typ == EventText || typ == EventThinking || typ == EventToolUse || typ == EventResult
	if isOutput && t.firstOutput < 0 {
		t.firstOutput = now
	}
	if typ == EventToolResult && len(t.open) > 0 {
		t.closeToolLocked(now)
	}
}

func (t *TurnTimer) closeToolLocked(now int64) {
	head := t.open[0]
	t.open = t.open[1:]
	ms := max(int64(0), now-head.startedAt)
	t.toolsTotal += ms
	agg, ok := t.tools[head.name]
	if !ok {
		agg = &toolAgg{name: head.name}
		t.tools[head.name] = agg
		t.toolOrder = append(t.toolOrder, head.name)
	}
	agg.count++
	agg.ms += ms
}

// Finish finalizes timing measurement and returns an immutable TurnTiming
// satisfying PrepMs+RetryMs+StartupMs+ModelMs+ToolsMs+OutputMs+SaveMs == TotalMs().
func (t *TurnTimer) Finish(sessionID, messageID, label string) TurnTiming {
	t.mu.Lock()
	defer t.mu.Unlock()

	end := t.clock()
	startedAt := time.UnixMilli(t.start).UTC()
	finishedAt := time.UnixMilli(end).UTC()

	if t.attempts == 0 {
		return TurnTiming{
			SessionID:  sessionID,
			MessageID:  messageID,
			Label:      label,
			StartedAt:  startedAt,
			FinishedAt: finishedAt,
			PrepMs:     max(int64(0), end-t.start),
			Tools:      []ToolTime{},
		}
	}

	ran := t.runEnd
	if ran < 0 {
		ran = end
	}
	for len(t.open) > 0 {
		t.closeToolLocked(ran)
	}

	startupEnd := ran
	if t.firstEvent >= 0 {
		startupEnd = t.firstEvent
	}
	startup := startupEnd - t.attemptStart

	var modelMs int64
	if t.firstEvent >= 0 {
		modelEnd := ran
		if t.firstOutput >= 0 {
			modelEnd = t.firstOutput
		}
		modelMs = modelEnd - t.firstEvent
	}

	var outputMs, toolsMs int64
	if t.firstOutput >= 0 {
		afterFirstOutput := max(int64(0), ran-t.firstOutput)
		toolsMs = min(t.toolsTotal, afterFirstOutput)
		outputMs = max(int64(0), ran-t.firstOutput-t.toolsTotal)
	}

	perTool := make([]ToolTime, 0, len(t.toolOrder))
	for _, name := range t.toolOrder {
		agg := t.tools[name]
		perTool = append(perTool, ToolTime{Name: agg.name, Count: agg.count, Ms: agg.ms})
	}
	slices.SortStableFunc(perTool, func(a, b ToolTime) int {
		return cmp.Compare(b.Ms, a.Ms)
	})

	return TurnTiming{
		SessionID:  sessionID,
		MessageID:  messageID,
		Label:      label,
		StartedAt:  startedAt,
		FinishedAt: finishedAt,
		PrepMs:     t.prepEnd - t.start,
		StartupMs:  startup,
		ModelMs:    modelMs,
		ToolsMs:    toolsMs,
		OutputMs:   outputMs,
		RetryMs:    t.retry,
		SaveMs:     max(int64(0), end-ran),
		Attempts:   t.attempts,
		Tools:      perTool,
	}
}
