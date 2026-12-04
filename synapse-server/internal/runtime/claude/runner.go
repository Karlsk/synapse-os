package claude

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/Karlsk/synapse-os/internal/core/model"
	"github.com/Karlsk/synapse-os/internal/core/spi"
	"github.com/Karlsk/synapse-os/internal/core/tenant"
	"github.com/Karlsk/synapse-os/internal/infra/lifecycle"
	"github.com/Karlsk/synapse-os/internal/infra/obs"
	"github.com/Karlsk/synapse-os/internal/runtime/gateway"
	"github.com/Karlsk/synapse-os/internal/runtime/launcher"
	"github.com/Karlsk/synapse-os/internal/runtime/mcp"
	"github.com/Karlsk/synapse-os/internal/runtime/runner"
)

const (
	// DefaultCommand is the default Claude Code CLI binary name.
	DefaultCommand = "claude"
	// DefaultTimeout is the default per-turn execution timeout.
	DefaultTimeout = 600 * time.Second
	// DefaultWarmIdle is the default idle TTL before warm processes are reaped.
	DefaultWarmIdle = 10 * time.Minute
	// DefaultWarmMax is the default maximum number of idle warm processes.
	DefaultWarmMax = 20
	// DefaultReapInterval is the default warm-pool idle sweep period.
	DefaultReapInterval = 30 * time.Second
	// DefaultCloseGrace is the default SIGTERM wait before SIGKILL on close.
	DefaultCloseGrace = 2 * time.Second

	errSessionInUse      = "is already in use"
	errNoConversation    = "No conversation found with session ID"
	noConversationNotice = "Previous conversation for this session was not found; continuing in a new conversation (same session id, same workspace — earlier context is not available)."
)

// Config controls ClaudeRunner execution and optional warm process pooling.
type Config struct {
	Command      string
	Timeout      time.Duration
	WarmEnabled  bool
	WarmIdle     time.Duration
	WarmMax      int
	ReapInterval time.Duration
	CloseGrace   time.Duration
}

func normalizeConfig(cfg Config) Config {
	if strings.TrimSpace(cfg.Command) == "" {
		cfg.Command = DefaultCommand
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = DefaultTimeout
	}
	if cfg.WarmIdle <= 0 {
		cfg.WarmIdle = DefaultWarmIdle
	}
	if cfg.WarmMax == 0 {
		cfg.WarmMax = DefaultWarmMax
	} else if cfg.WarmMax < 1 {
		cfg.WarmMax = 1
	}
	if cfg.ReapInterval <= 0 {
		cfg.ReapInterval = DefaultReapInterval
	}
	if cfg.CloseGrace <= 0 {
		cfg.CloseGrace = DefaultCloseGrace
	}
	return cfg
}

// ClaudeRunner executes Claude Code CLI turns through spi.ProcessLauncher and
// optionally reuses persistent processes via ClaudeWarmPool for chat turns.
type ClaudeRunner struct {
	cfg      Config
	launcher spi.ProcessLauncher
	grants   *mcp.McpGrants
	envPrep  *gateway.EnvAssembler
	logger   *slog.Logger
	metrics  *obs.Metrics
	warm     *ClaudeWarmPool
}

var _ spi.AgentRunner = (*ClaudeRunner)(nil)

// NewClaudeRunner constructs a ClaudeRunner. When cfg.WarmEnabled is true it
// also allocates a ClaudeWarmPool and registers its idle reaper on bgGroup if
// provided.
func NewClaudeRunner(
	cfg Config,
	l spi.ProcessLauncher,
	grants *mcp.McpGrants,
	envPrep *gateway.EnvAssembler,
	logger *slog.Logger,
	metrics *obs.Metrics,
	bgGroup *lifecycle.BackgroundGroup,
) *ClaudeRunner {
	norm := normalizeConfig(cfg)
	if envPrep == nil {
		envPrep = gateway.NewEnvAssembler(gateway.EnvPolicy{})
	}
	if logger == nil {
		logger = slog.Default()
	}
	r := &ClaudeRunner{
		cfg:      norm,
		launcher: l,
		grants:   grants,
		envPrep:  envPrep,
		logger:   logger,
		metrics:  metrics,
	}
	if norm.WarmEnabled {
		r.warm = NewWarmPool(r, grants, norm, logger, metrics)
		if bgGroup != nil {
			r.warm.RegisterLifecycle(bgGroup)
		}
	}
	return r
}

// Type implements spi.AgentRunner.
func (r *ClaudeRunner) Type() model.AgentType {
	return model.AgentTypeClaude
}

// Capabilities implements spi.AgentRunner.
func (r *ClaudeRunner) Capabilities() spi.RunnerCapabilities {
	return spi.RunnerCapabilities{
		Type:            model.AgentTypeClaude,
		SupportImages:   true,
		SupportStdioMCP: true,
		SupportWarmPool: r.warm != nil,
		Maturity:        "ga",
	}
}

// WarmPool returns the underlying warm pool, or nil when WarmEnabled is false.
func (r *ClaudeRunner) WarmPool() *ClaudeWarmPool {
	return r.warm
}

// Close idempotently shuts down all warm processes managed by this runner.
func (r *ClaudeRunner) Close() error {
	if r.warm != nil {
		r.warm.CloseAll()
	}
	return nil
}

// RunChat executes a conversational turn, attempting the warm process pool
// first and seamlessly falling back to a cold Run if the warm process produced
// no user-visible output.
func (r *ClaudeRunner) RunChat(ctx context.Context, req model.AgentRunRequest, sink spi.EventSink) error {
	if r.warm != nil && r.warm.Run(ctx, req, sink) {
		return ctx.Err()
	}
	return r.Run(ctx, req, sink)
}

type retryKind int

const (
	retryNone retryKind = iota
	retryResume
	retryNewConversation
)

// Run executes a cold Claude Code CLI turn with dual self-healing retries:
// first-turn "is already in use" -> retry with --resume, and resumed
// "No conversation found with session ID" -> emit notice and retry fresh.
func (r *ClaudeRunner) Run(ctx context.Context, req model.AgentRunRequest, sink spi.EventSink) error {
	var seq int64
	nextSeq := func() int64 {
		seq++
		return seq
	}

	retry, err := r.attempt(ctx, req, sink, nextSeq)
	if err != nil {
		return err
	}
	if retry == retryResume && ctx.Err() == nil {
		resumed := req
		resumed.AgentSessionID = req.SessionID
		retry, err = r.attempt(ctx, resumed, sink, nextSeq)
		if err != nil {
			return err
		}
	}
	if retry == retryNewConversation && ctx.Err() == nil {
		emitEvent(sink, req.SessionID, nextSeq(), model.EventThinking, noConversationNotice)
		fresh := req
		fresh.AgentSessionID = ""
		_, err = r.attempt(ctx, fresh, sink, nextSeq)
		if err != nil {
			return err
		}
	}
	return nil
}

func (r *ClaudeRunner) attempt(
	ctx context.Context,
	req model.AgentRunRequest,
	sink spi.EventSink,
	nextSeq func() int64,
) (retryKind, error) {
	var stdinPayload []byte
	if len(req.Images) > 0 {
		var err error
		stdinPayload, err = buildStdinMessage(req.Prompt, req.Images)
		if err != nil {
			emitEvent(sink, req.SessionID, nextSeq(), model.EventError, "Cannot read attached image: "+err.Error())
			return retryNone, nil
		}
	}

	spec, err := r.buildProcessSpec(ctx, req, false)
	if err != nil {
		emitEvent(sink, req.SessionID, nextSeq(), model.EventError, "Cannot prepare the run's settings: "+err.Error())
		return retryNone, nil
	}

	r.logger.DebugContext(ctx, "starting claude process",
		"session_id", req.SessionID,
		"model", req.Model,
		"first_turn", req.IsFirstTurn(),
		"args_skeleton", sanitizeArgsForLog(spec.Args),
	)

	turnCtx, cancel := context.WithTimeout(ctx, r.cfg.Timeout)
	defer cancel()

	proc, err := r.launcher.Start(turnCtx, spec)
	if err != nil {
		emitEvent(sink, req.SessionID, nextSeq(), model.EventError, "Failed to start agent: "+err.Error())
		return retryNone, nil
	}
	defer func() {
		_ = proc.Close()
	}()

	parser := NewStreamParser()
	defer func() {
		if rem := parser.UnreportedTokens(); len(rem) > 0 {
			runner.EmitTokens(sink, req.SessionID, nextSeq(), runner.WithModel(rem, req.Model))
		}
	}()

	tail := launcher.NewRollingTail(0)
	stderrDone := make(chan struct{})
	go func() {
		defer close(stderrDone)
		launcher.DrainStderr(turnCtx, proc.Stderr(), tail, launcher.DrainOptions{
			SessionID: req.SessionID,
			CLIName:   model.AgentTypeClaude.CLIName(),
			Logger:    r.logger,
		})
	}()

	stdinDone := make(chan struct{})
	if stdin := proc.Stdin(); stdin != nil {
		go func() {
			defer close(stdinDone)
			if len(stdinPayload) > 0 {
				if _, werr := stdin.Write(stdinPayload); werr != nil {
					r.logger.DebugContext(ctx, "claude stdin write failed", "session_id", req.SessionID, "error", werr)
				}
			}
			_ = stdin.Close()
		}()
	} else {
		close(stdinDone)
	}

	var (
		retry       = retryNone
		sawTerminal bool
	)

	sc := launcher.NewLineScanner(proc.Stdout(), launcher.DefaultScannerMaxLine)
	for sc.Scan() {
		ev, ok := parser.Parse(sc.Bytes())
		if !ok {
			continue
		}
		if !req.IsFirstTurn() && ev.Type == model.EventError && strings.Contains(ev.Payload, errNoConversation) {
			retry = retryNewConversation
			sawTerminal = true
			continue
		}
		for _, denial := range ev.PermissionDenials {
			emitEvent(sink, req.SessionID, nextSeq(), model.EventToolResult, "Permission denied: "+denial)
		}
		emitEvent(sink, req.SessionID, nextSeq(), ev.Type, ev.Payload)
		if ev.Type == model.EventResult || ev.Type == model.EventError {
			sawTerminal = true
		}
		if ev.CostUSD != nil {
			emitEvent(sink, req.SessionID, nextSeq(), model.EventUsage, ev.CostUSD.String())
		}
		if len(ev.Tokens) > 0 {
			runner.EmitTokens(sink, req.SessionID, nextSeq(), runner.WithModel(ev.Tokens, req.Model))
		}
	}

	scanErr := sc.Err()
	if scanErr != nil && ctx.Err() == nil && !errors.Is(turnCtx.Err(), context.DeadlineExceeded) {
		_ = proc.Kill()
		sawTerminal = true
		if errors.Is(scanErr, bufio.ErrTooLong) {
			emitEvent(sink, req.SessionID, nextSeq(), model.EventError, "claude output line exceeded 16 MiB buffer limit")
		} else {
			emitEvent(sink, req.SessionID, nextSeq(), model.EventError, fmt.Sprintf("claude run failed: %v", scanErr))
		}
	}

	<-stderrDone
	<-stdinDone
	exitCode, waitErr := proc.Wait()

	if retry != retryNone {
		return retry, nil
	}
	if ctx.Err() != nil {
		return retryNone, ctx.Err()
	}
	if errors.Is(turnCtx.Err(), context.DeadlineExceeded) {
		emitEvent(sink, req.SessionID, nextSeq(), model.EventError, fmt.Sprintf("Agent timed out after %ds", int64(r.cfg.Timeout/time.Second)))
		return retryNone, nil
	}
	if (exitCode != 0 || waitErr != nil) && !sawTerminal {
		why := tail.String()
		if req.IsFirstTurn() && strings.Contains(why, errSessionInUse) {
			return retryResume, nil
		}
		emitEvent(sink, req.SessionID, nextSeq(), model.EventError, formatExitError(exitCode, why))
	}
	return retryNone, nil
}

func (r *ClaudeRunner) buildSettingsJSON(req model.AgentRunRequest) ([]byte, bool, error) {
	// Always disable Claude Code's host-global auto-memory (~/.claude/projects/*/memory/)
	// because Synapse-OS manages tenant-isolated long-term memory itself (SA-29).
	root := map[string]any{
		"autoMemoryEnabled": false,
	}
	if len(req.Images) > 0 {
		// Disables Claude artifacts edge incompatibility on image turns.
		root["enableArtifact"] = false
	}
	if req.Credential != nil {
		envObj := map[string]string{
			"ANTHROPIC_API_KEY":    "",
			"ANTHROPIC_AUTH_TOKEN": "",
		}
		if req.Credential.BaseURL != "" {
			envObj["ANTHROPIC_BASE_URL"] = req.Credential.BaseURL
		}
		if req.Credential.Bearer {
			envObj["ANTHROPIC_AUTH_TOKEN"] = req.Credential.APIKey
		} else {
			envObj["ANTHROPIC_API_KEY"] = req.Credential.APIKey
		}
		root["env"] = envObj
	}
	b, err := json.Marshal(root)
	return b, true, err
}

func (r *ClaudeRunner) buildProcessSpec(ctx context.Context, req model.AgentRunRequest, kept bool) (spi.ProcessSpec, error) {
	var mountFiles []spi.TempFileSpec
	args := []string{"-p", "--output-format", "stream-json", "--include-partial-messages", "--verbose"}

	if m := strings.TrimSpace(req.Model); m != "" {
		args = append(args, "--model", m)
	}

	sysPrompt := req.SystemPrompt
	if req.IsFirstTurn() {
		sysPrompt = req.SystemPromptWithMemory()
	}
	if strings.TrimSpace(sysPrompt) != "" {
		args = append(args, "--append-system-prompt", sysPrompt)
	}

	if strings.TrimSpace(req.MCPConfig) != "" {
		mountFiles = append(mountFiles, spi.TempFileSpec{
			Key:     "mcp-config",
			Prefix:  "superagent-mcp-",
			Suffix:  ".json",
			Content: []byte(req.MCPConfig),
			Mode:    0o600,
		})
		args = append(args, "--mcp-config", "${mount:mcp-config}")
	}
	args = append(args, "--strict-mcp-config")

	if req.IsFirstTurn() {
		args = append(args, "--session-id", req.SessionID)
	} else {
		args = append(args, "--resume", req.AgentSessionID)
	}

	if req.SkipPermissions {
		r.logger.WarnContext(ctx, "claude running with --dangerously-skip-permissions", "session_id", req.SessionID)
		args = append(args, "--dangerously-skip-permissions")
	} else if len(req.AllowedTools) > 0 {
		args = append(args, "--allowedTools", strings.Join(req.AllowedTools, " "))
	}

	settingsBytes, hasSettings, err := r.buildSettingsJSON(req)
	if err != nil {
		return spi.ProcessSpec{}, err
	}
	if hasSettings {
		mountFiles = append(mountFiles, spi.TempFileSpec{
			Key:     "settings",
			Prefix:  "superagent-settings-",
			Suffix:  ".json",
			Content: settingsBytes,
			Mode:    0o600,
		})
		args = append(args, "--settings", "${mount:settings}")
	}

	if kept || len(req.Images) > 0 {
		args = append(args, "--input-format", "stream-json")
	} else {
		args = append(args, "--", req.Prompt)
	}

	env, strip := r.envPrep.ForClaude(req.Credential)
	env["CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC"] = "1"
	env["CLAUDE_CODE_DISABLE_AUTO_MEMORY"] = "1"

	companyID, _ := tenant.Require(ctx)
	return spi.ProcessSpec{
		CompanyID:    companyID,
		OwnerUserID:  req.OwnerUserID,
		Command:      r.cfg.Command,
		Args:         args,
		WorkDir:      req.WorkspaceDir,
		Env:          env,
		StripEnvKeys: strip,
		MountFiles:   mountFiles,
	}, nil
}

func buildStdinMessage(prompt string, images []model.ImageAttachment) ([]byte, error) {
	if len(images) == 0 {
		payload := map[string]any{
			"type": "user",
			"message": map[string]any{
				"role":    "user",
				"content": prompt,
			},
		}
		b, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		return append(b, '\n'), nil
	}

	blocks := make([]map[string]any, 0, len(images)+1)
	for _, img := range images {
		raw, err := os.ReadFile(img.Path)
		if err != nil {
			return nil, err
		}
		mediaType := strings.TrimSpace(img.MediaType)
		if mediaType == "" {
			mediaType = "image/png"
		}
		blocks = append(blocks, map[string]any{
			"type": "image",
			"source": map[string]any{
				"type":       "base64",
				"media_type": mediaType,
				"data":       base64.StdEncoding.EncodeToString(raw),
			},
		})
	}
	if prompt != "" {
		blocks = append(blocks, map[string]any{
			"type": "text",
			"text": prompt,
		})
	}

	payload := map[string]any{
		"type": "user",
		"message": map[string]any{
			"role":    "user",
			"content": blocks,
		},
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

func emitEvent(sink spi.EventSink, sessionID string, seq int64, evType model.AgentEventType, payload string) {
	if sink == nil {
		return
	}
	sink(runner.NewEvent(sessionID, seq, evType, payload))
}

func formatExitError(exitCode int, stderrTail string) string {
	trimmed := strings.TrimSpace(stderrTail)
	if trimmed != "" {
		return fmt.Sprintf("claude exited with code %d: %s", exitCode, trimmed)
	}
	return fmt.Sprintf("claude exited with code %d", exitCode)
}

func sanitizeArgsForLog(args []string) []string {
	out := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		if args[i] == "--" {
			out = append(out, "--", "<prompt>")
			break
		}
		if args[i] == "--append-system-prompt" && i+1 < len(args) {
			out = append(out, args[i], "<system-prompt>")
			i++
			continue
		}
		out = append(out, args[i])
	}
	return out
}
