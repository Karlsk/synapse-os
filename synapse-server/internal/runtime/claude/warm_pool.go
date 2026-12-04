package claude

import (
	"bufio"
	"container/list"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Karlsk/synapse-os/internal/core/apperror"
	"github.com/Karlsk/synapse-os/internal/core/model"
	"github.com/Karlsk/synapse-os/internal/core/spi"
	"github.com/Karlsk/synapse-os/internal/core/tenant"
	"github.com/Karlsk/synapse-os/internal/infra/lifecycle"
	"github.com/Karlsk/synapse-os/internal/infra/obs"
	"github.com/Karlsk/synapse-os/internal/runtime/launcher"
	"github.com/Karlsk/synapse-os/internal/runtime/mcp"
	"github.com/Karlsk/synapse-os/internal/runtime/runner"
	"github.com/shopspring/decimal"
)

type warmKey struct {
	CompanyID string
	SessionID string
}

// WarmPoolStats exposes a thread-safe snapshot of pool occupancy.
type WarmPoolStats struct {
	IdleCount int
	InFlight  int
	MaxSize   int
}

type warmOutcome int

const (
	outcomeDone warmOutcome = iota
	outcomeNothing
	outcomeBroken
)

type scanLine struct {
	data []byte
	err  error
}

type keptClaude struct {
	key            warmKey
	fingerprint    string
	standingToken  string
	proc           spi.ProcessHandle
	lines          chan scanLine
	stopRead       chan struct{}
	readerDone     chan struct{}
	stderrTail     *launcher.RollingTail
	stderrDone     chan struct{}
	exited         chan struct{}
	dead           atomic.Bool
	closeOnce      sync.Once
	lastUsed       time.Time
	conversation   string
	reportedCost   decimal.Decimal
	reportedTokens map[string]model.TokenUsage
}

func (k *keptClaude) alive() bool {
	return !k.dead.Load()
}

func (k *keptClaude) closeGraceful(grace time.Duration) {
	k.closeOnce.Do(func() {
		close(k.stopRead)
		if stdin := k.proc.Stdin(); stdin != nil {
			_ = stdin.Close()
		}
		_ = k.proc.Terminate(grace)
		<-k.exited
		<-k.readerDone
		<-k.stderrDone
		// Close read pipes and delete mounted 0600 settings/MCP temp files only after exit.
		_ = k.proc.Close()
	})
}

// ClaudeWarmPool maintains an in-memory multi-tenant LRU pool of long-lived
// Claude Code CLI processes keyed by (company_id, session_id).
type ClaudeWarmPool struct {
	runner       *ClaudeRunner
	grants       *mcp.McpGrants
	logger       *slog.Logger
	metrics      *obs.Metrics
	timeout      time.Duration
	idleTTL      time.Duration
	maxSize      int
	reapInterval time.Duration
	closeGrace   time.Duration

	mu        sync.Mutex
	lru       *list.List
	byKey     map[warmKey]*list.Element
	inFlight  map[*keptClaude]struct{}
	warming   map[warmKey]struct{}
	startWG   sync.WaitGroup
	closed    bool
	closeDone chan struct{}
}

// NewWarmPool creates a ClaudeWarmPool using normalized settings from cfg.
func NewWarmPool(r *ClaudeRunner, grants *mcp.McpGrants, cfg Config, logger *slog.Logger, metrics *obs.Metrics) *ClaudeWarmPool {
	norm := normalizeConfig(cfg)
	if logger == nil {
		logger = slog.Default()
	}
	return &ClaudeWarmPool{
		runner:       r,
		grants:       grants,
		logger:       logger,
		metrics:      metrics,
		timeout:      norm.Timeout,
		idleTTL:      norm.WarmIdle,
		maxSize:      norm.WarmMax,
		reapInterval: norm.ReapInterval,
		closeGrace:   norm.CloseGrace,
		lru:          list.New(),
		byKey:        make(map[warmKey]*list.Element),
		inFlight:     make(map[*keptClaude]struct{}),
		warming:      make(map[warmKey]struct{}),
		closeDone:    make(chan struct{}),
	}
}

// RegisterLifecycle attaches the periodic idle reaper to bgGroup and triggers
// CloseAll when the background context is cancelled.
func (p *ClaudeWarmPool) RegisterLifecycle(bgGroup *lifecycle.BackgroundGroup) {
	if bgGroup == nil {
		return
	}
	bgGroup.Go("claude-warm-reaper", func(ctx context.Context) error {
		ticker := time.NewTicker(p.reapInterval)
		defer ticker.Stop()
		defer p.CloseAll()
		for {
			select {
			case <-ctx.Done():
				return nil
			case <-ticker.C:
				p.reapIdle()
			}
		}
	})
}

// RegisterShutdown registers CloseAll on the L0 ShutdownManager at
// PhaseConnections with a 5-second budget.
func (p *ClaudeWarmPool) RegisterShutdown(sm *lifecycle.ShutdownManager) {
	if sm == nil {
		return
	}
	sm.Register(lifecycle.PhaseConnections, "claude-warm-pool", 5*time.Second, func(_ context.Context) error {
		p.CloseAll()
		return nil
	})
}

// Warmup starts and parks an idle warm process for (company_id, session_id).
// Calling Warmup when an alive process with a matching fingerprint is already
// pooled is an idempotent no-op that refreshes its LRU recency.
func (p *ClaudeWarmPool) Warmup(ctx context.Context, req model.AgentRunRequest) error {
	companyID, err := tenant.Require(ctx)
	if err != nil {
		return err
	}
	key := warmKey{CompanyID: companyID, SessionID: req.SessionID}
	fp := fingerprint(companyID, req)

	var stale *keptClaude
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return apperror.Conflict("claude warm pool is closed")
	}
	if _, busy := p.warming[key]; busy {
		p.mu.Unlock()
		return nil
	}
	if el, ok := p.byKey[key]; ok {
		existing := el.Value.(*keptClaude)
		if existing.alive() && existing.fingerprint == fp {
			existing.lastUsed = time.Now()
			p.lru.MoveToFront(el)
			p.mu.Unlock()
			return nil
		}
		p.lru.Remove(el)
		delete(p.byKey, key)
		stale = existing
		p.setPoolGauge(p.lru.Len())
	}
	p.warming[key] = struct{}{}
	p.startWG.Add(1)
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		delete(p.warming, key)
		p.mu.Unlock()
		p.startWG.Done()
	}()

	if stale != nil {
		stale.closeGraceful(p.closeGrace)
	}

	kept, err := p.start(ctx, key, req, fp)
	if err != nil {
		return err
	}
	if !p.putBack(key, kept) {
		return apperror.Conflict("claude warm pool is closed")
	}
	return nil
}

// Run executes a single chat turn on a warm process for (company_id, session_id).
// Returning false signals that no user-visible output was produced so the caller
// can transparently fall back to a cold Run.
func (p *ClaudeWarmPool) Run(ctx context.Context, req model.AgentRunRequest, sink spi.EventSink) bool {
	companyID, err := tenant.Require(ctx)
	if err != nil {
		return false
	}
	key := warmKey{CompanyID: companyID, SessionID: req.SessionID}
	fp := fingerprint(companyID, req)

	kept := p.take(key)
	if kept != nil && (!kept.alive() || kept.fingerprint != fp) {
		p.dropInFlight(kept)
		kept.closeGraceful(p.closeGrace)
		kept = nil
	}
	if kept == nil {
		if !p.beginStart() {
			return false
		}
		started, startErr := p.start(ctx, key, req, fp)
		if startErr != nil {
			p.startWG.Done()
			p.logger.DebugContext(ctx, "claude warm process start failed; falling back to cold",
				"session_id", req.SessionID,
				"error", startErr,
			)
			return false
		}
		tracked := p.trackInFlight(started)
		if !tracked {
			started.closeGraceful(p.closeGrace)
			p.startWG.Done()
			return false
		}
		p.startWG.Done()
		kept = started
	}

	outcome := p.turn(ctx, kept, req, sink)
	switch {
	case outcome == outcomeNothing && ctx.Err() == nil:
		p.dropInFlight(kept)
		kept.closeGraceful(p.closeGrace)
		return false
	case outcome == outcomeDone && kept.alive() && ctx.Err() == nil:
		p.putBack(key, kept)
		return true
	default:
		p.dropInFlight(kept)
		kept.closeGraceful(p.closeGrace)
		return true
	}
}

// EvictSession removes and closes any idle warm process for (companyID, sessionID).
func (p *ClaudeWarmPool) EvictSession(companyID, sessionID string) {
	key := warmKey{CompanyID: companyID, SessionID: sessionID}
	var victim *keptClaude
	p.mu.Lock()
	if el, ok := p.byKey[key]; ok {
		p.lru.Remove(el)
		delete(p.byKey, key)
		victim = el.Value.(*keptClaude)
		p.setPoolGauge(p.lru.Len())
	}
	p.mu.Unlock()

	if victim != nil {
		victim.closeGraceful(p.closeGrace)
	}
}

// CloseAll idempotently closes every idle and in-flight warm process outside
// the pool mutex and resets CLIWarmPoolSize to 0.
func (p *ClaudeWarmPool) CloseAll() {
	var toClose []*keptClaude
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		<-p.closeDone
		return
	}
	p.closed = true
	for e := p.lru.Front(); e != nil; e = e.Next() {
		toClose = append(toClose, e.Value.(*keptClaude))
	}
	p.lru.Init()
	clear(p.byKey)
	for k := range p.inFlight {
		toClose = append(toClose, k)
	}
	clear(p.inFlight)
	p.setPoolGauge(0)
	p.mu.Unlock()
	defer close(p.closeDone)

	var wg sync.WaitGroup
	for _, k := range toClose {
		wg.Add(1)
		go func(proc *keptClaude) {
			defer wg.Done()
			proc.closeGraceful(p.closeGrace)
		}(k)
	}
	wg.Wait()
	// Wait for any in-flight start() calls that began before p.closed=true;
	// their putBack/trackInFlight will observe p.closed and close their process.
	p.startWG.Wait()
}

// Stats returns current idle, in-flight, and capacity counts.
func (p *ClaudeWarmPool) Stats() WarmPoolStats {
	p.mu.Lock()
	defer p.mu.Unlock()
	return WarmPoolStats{
		IdleCount: p.lru.Len(),
		InFlight:  len(p.inFlight),
		MaxSize:   p.maxSize,
	}
}

func (p *ClaudeWarmPool) beginStart() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return false
	}
	p.startWG.Add(1)
	return true
}

func (p *ClaudeWarmPool) trackInFlight(kept *keptClaude) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return false
	}
	p.inFlight[kept] = struct{}{}
	return true
}

func (p *ClaudeWarmPool) dropInFlight(kept *keptClaude) {
	p.mu.Lock()
	delete(p.inFlight, kept)
	p.mu.Unlock()
}

func (p *ClaudeWarmPool) take(key warmKey) *keptClaude {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil
	}
	el, ok := p.byKey[key]
	if !ok {
		return nil
	}
	p.lru.Remove(el)
	delete(p.byKey, key)
	kept := el.Value.(*keptClaude)
	p.inFlight[kept] = struct{}{}
	p.setPoolGauge(p.lru.Len())
	return kept
}

func (p *ClaudeWarmPool) putBack(key warmKey, kept *keptClaude) bool {
	var evicted []*keptClaude
	accepted := false

	p.mu.Lock()
	delete(p.inFlight, kept)
	if p.closed {
		evicted = append(evicted, kept)
	} else {
		accepted = true
		kept.lastUsed = time.Now()
		if oldEl, exists := p.byKey[key]; exists {
			p.lru.Remove(oldEl)
			delete(p.byKey, key)
			evicted = append(evicted, oldEl.Value.(*keptClaude))
		}
		el := p.lru.PushFront(kept)
		p.byKey[key] = el
		for p.lru.Len() > p.maxSize {
			back := p.lru.Back()
			if back == nil {
				break
			}
			p.lru.Remove(back)
			old := back.Value.(*keptClaude)
			delete(p.byKey, old.key)
			evicted = append(evicted, old)
		}
		p.setPoolGauge(p.lru.Len())
	}
	p.mu.Unlock()

	for _, k := range evicted {
		k.closeGraceful(p.closeGrace)
	}
	return accepted
}

func (p *ClaudeWarmPool) reapIdle() {
	now := time.Now()
	var expired []*keptClaude

	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	for el := p.lru.Back(); el != nil; {
		prev := el.Prev()
		k := el.Value.(*keptClaude)
		if !k.alive() || now.Sub(k.lastUsed) >= p.idleTTL {
			p.lru.Remove(el)
			delete(p.byKey, k.key)
			expired = append(expired, k)
		}
		el = prev
	}
	if len(expired) > 0 {
		p.setPoolGauge(p.lru.Len())
	}
	p.mu.Unlock()

	for _, k := range expired {
		k.closeGraceful(p.closeGrace)
	}
}

func (p *ClaudeWarmPool) setPoolGauge(n int) {
	if p.metrics != nil && p.metrics.CLIWarmPoolSize != nil {
		p.metrics.CLIWarmPoolSize.Set(float64(n))
	}
}

func (p *ClaudeWarmPool) start(ctx context.Context, key warmKey, req model.AgentRunRequest, fp string) (*keptClaude, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	spec, err := p.runner.buildProcessSpec(ctx, req, true)
	if err != nil {
		return nil, err
	}
	// Warm processes outlive individual turns; lifecycle is governed by
	// closeGraceful on turn timeout, eviction, idle reap, or CloseAll.
	proc, err := p.runner.launcher.Start(context.Background(), spec)
	if err != nil {
		return nil, err
	}

	k := &keptClaude{
		key:            key,
		fingerprint:    fp,
		standingToken:  mcp.TokenIn(req.MCPConfig),
		proc:           proc,
		lines:          make(chan scanLine, 64),
		stopRead:       make(chan struct{}),
		readerDone:     make(chan struct{}),
		stderrTail:     launcher.NewRollingTail(0),
		stderrDone:     make(chan struct{}),
		exited:         make(chan struct{}),
		lastUsed:       time.Now(),
		reportedTokens: make(map[string]model.TokenUsage),
	}

	go func() {
		defer close(k.readerDone)
		defer close(k.lines)
		sc := launcher.NewLineScanner(proc.Stdout(), launcher.DefaultScannerMaxLine)
		for sc.Scan() {
			raw := append([]byte(nil), sc.Bytes()...)
			select {
			case k.lines <- scanLine{data: raw}:
			case <-k.stopRead:
				return
			}
		}
		if err := sc.Err(); err != nil {
			select {
			case k.lines <- scanLine{err: err}:
			case <-k.stopRead:
			}
		}
	}()
	go func() {
		defer close(k.stderrDone)
		launcher.DrainStderr(context.Background(), proc.Stderr(), k.stderrTail, launcher.DrainOptions{
			SessionID: req.SessionID,
			CLIName:   model.AgentTypeClaude.CLIName(),
			Logger:    p.logger,
		})
	}()
	go func() {
		defer close(k.exited)
		// LocalLauncher decouples pipe read ends from cmd.Wait(), so reaping
		// immediately avoids zombie processes and updates alive() promptly even
		// if k.lines is full.
		_, _ = proc.Wait()
		k.dead.Store(true)
	}()

	return k, nil
}

func (p *ClaudeWarmPool) turn(ctx context.Context, k *keptClaude, req model.AgentRunRequest, sink spi.EventSink) (outcome warmOutcome) {
	var seq int64
	nextSeq := func() int64 {
		seq++
		return seq
	}

	payload, err := buildStdinMessage(req.Prompt, req.Images)
	if err != nil {
		emitEvent(sink, req.SessionID, nextSeq(), model.EventError, "Cannot read attached image: "+err.Error())
		return outcomeBroken
	}

	if p.grants != nil && k.standingToken != "" {
		if current := mcp.TokenIn(req.MCPConfig); current != "" {
			p.grants.StandIn(k.standingToken, current)
			defer p.grants.Release(k.standingToken)
		}
	}

	turnCtx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()

	parser := NewStreamParser()
	var said bool
	defer func() {
		if !said {
			return
		}
		if rem := parser.UnreportedTokens(); len(rem) > 0 {
			runner.EmitTokens(sink, req.SessionID, nextSeq(), runner.WithModel(rem, req.Model))
		}
	}()

	stdin := k.proc.Stdin()
	if stdin == nil {
		return outcomeNothing
	}
	// Write stdin asynchronously so large prompts/multimodal payloads can never
	// deadlock turnCtx cancellation or timeout if the warm child stalls.
	writeErrCh := make(chan error, 1)
	go func() {
		_, werr := stdin.Write(payload)
		writeErrCh <- werr
	}()
	writeCh := writeErrCh
	defer func() {
		if writeCh != nil {
			if outcome != outcomeDone {
				k.closeGraceful(p.closeGrace)
			}
			<-writeCh
		}
	}()

	if k.conversation != "" {
		emitEvent(sink, req.SessionID, nextSeq(), model.EventSystem, k.conversation)
	}

	for {
		select {
		case werr := <-writeCh:
			writeCh = nil
			if werr != nil {
				k.closeGraceful(p.closeGrace)
				if !said {
					return outcomeNothing
				}
				return outcomeBroken
			}

		case <-turnCtx.Done():
			k.closeGraceful(p.closeGrace)
			if !said {
				return outcomeNothing
			}
			if ctx.Err() == nil {
				emitEvent(sink, req.SessionID, nextSeq(), model.EventError, fmt.Sprintf("Agent timed out after %ds", int64(p.timeout/time.Second)))
			}
			return outcomeBroken

		case item, ok := <-k.lines:
			if !ok {
				if !said {
					return outcomeNothing
				}
				k.closeGraceful(p.closeGrace)
				if ctx.Err() == nil {
					why := strings.TrimSpace(k.stderrTail.String())
					msg := "claude exited before finishing"
					if why != "" {
						msg += ": " + why
					}
					emitEvent(sink, req.SessionID, nextSeq(), model.EventError, msg)
				}
				return outcomeBroken
			}

			if item.err != nil {
				k.closeGraceful(p.closeGrace)
				if ctx.Err() == nil {
					if errors.Is(item.err, bufio.ErrTooLong) {
						emitEvent(sink, req.SessionID, nextSeq(), model.EventError, "claude output line exceeded 16 MiB buffer limit")
					} else {
						emitEvent(sink, req.SessionID, nextSeq(), model.EventError, fmt.Sprintf("claude run failed: %v", item.err))
					}
				}
				return outcomeBroken
			}

			ev, parsed := parser.Parse(item.data)
			if !parsed {
				continue
			}
			if ev.Type == model.EventSystem {
				k.conversation = ev.Payload
				emitEvent(sink, req.SessionID, nextSeq(), ev.Type, ev.Payload)
				continue
			}
			if !said && ev.Type == model.EventError && strings.Contains(ev.Payload, errNoConversation) {
				return outcomeNothing
			}

			said = true
			for _, denial := range ev.PermissionDenials {
				emitEvent(sink, req.SessionID, nextSeq(), model.EventToolResult, "Permission denied: "+denial)
			}
			emitEvent(sink, req.SessionID, nextSeq(), ev.Type, ev.Payload)

			if ev.CostUSD != nil {
				delta := ev.CostUSD.Sub(k.reportedCost)
				if delta.IsNegative() {
					delta = decimal.Zero
				}
				if ev.CostUSD.GreaterThan(k.reportedCost) {
					k.reportedCost = *ev.CostUSD
				}
				emitEvent(sink, req.SessionID, nextSeq(), model.EventUsage, delta.String())
			}
			if len(ev.Tokens) > 0 {
				deltaTokens := k.sinceLastResult(ev.Tokens)
				if len(deltaTokens) > 0 {
					runner.EmitTokens(sink, req.SessionID, nextSeq(), runner.WithModel(deltaTokens, req.Model))
				}
			}
			if ev.Type == model.EventResult || ev.Type == model.EventError {
				return outcomeDone
			}
		}
	}
}

func (k *keptClaude) sinceLastResult(current []model.TokenUsage) []model.TokenUsage {
	out := make([]model.TokenUsage, 0, len(current))
	for _, cur := range current {
		prev := k.reportedTokens[cur.Model]
		delta := model.TokenUsage{
			Model:        cur.Model,
			Input:        max(int64(0), cur.Input-prev.Input),
			CacheRead:    max(int64(0), cur.CacheRead-prev.CacheRead),
			CacheWrite:   max(int64(0), cur.CacheWrite-prev.CacheWrite),
			CacheWrite1h: max(int64(0), cur.CacheWrite1h-prev.CacheWrite1h),
			Output:       max(int64(0), cur.Output-prev.Output),
			Reasoning:    max(int64(0), cur.Reasoning-prev.Reasoning),
		}
		if cur.CLICostUSD != nil {
			prevCost := decimal.Zero
			if prev.CLICostUSD != nil {
				prevCost = *prev.CLICostUSD
			}
			d := cur.CLICostUSD.Sub(prevCost)
			if d.IsNegative() {
				d = decimal.Zero
			}
			delta.CLICostUSD = &d
		}

		updated := model.TokenUsage{
			Model:        cur.Model,
			Input:        max(prev.Input, cur.Input),
			CacheRead:    max(prev.CacheRead, cur.CacheRead),
			CacheWrite:   max(prev.CacheWrite, cur.CacheWrite),
			CacheWrite1h: max(prev.CacheWrite1h, cur.CacheWrite1h),
			Output:       max(prev.Output, cur.Output),
			Reasoning:    max(prev.Reasoning, cur.Reasoning),
			CLICostUSD:   prev.CLICostUSD,
		}
		if cur.CLICostUSD != nil {
			if prev.CLICostUSD == nil || cur.CLICostUSD.GreaterThan(*prev.CLICostUSD) {
				v := *cur.CLICostUSD
				updated.CLICostUSD = &v
			}
		}
		k.reportedTokens[cur.Model] = updated

		if !tokenUsageNothingUsed(delta) {
			out = append(out, delta)
		}
	}
	return out
}

func tokenUsageNothingUsed(u model.TokenUsage) bool {
	return u.Input+u.CacheRead+u.CacheWrite+u.Output == 0
}

func fingerprint(companyID string, req model.AgentRunRequest) string {
	mcpNormalized := req.MCPConfig
	if tok := mcp.TokenIn(mcpNormalized); tok != "" {
		mcpNormalized = strings.ReplaceAll(mcpNormalized, tok, "")
	}
	var credBaseURL, credBearer, credKey string
	if req.Credential != nil {
		credBaseURL = req.Credential.BaseURL
		credBearer = strconv.FormatBool(req.Credential.Bearer)
		credKey = req.Credential.APIKey
	}
	parts := []string{
		companyID,
		req.WorkspaceDir,
		req.Model,
		req.SystemPrompt, // intentionally excludes Memory (first-turn only)
		strings.Join(req.AllowedTools, ","),
		strconv.FormatBool(req.SkipPermissions),
		strconv.FormatBool(len(req.Images) > 0),
		mcpNormalized,
		credBaseURL + "|" + credBearer + "|" + credKey,
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\n")))
	return hex.EncodeToString(sum[:])
}
