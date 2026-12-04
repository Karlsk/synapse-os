package codex

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Karlsk/synapse-os/internal/core/apperror"
	"github.com/Karlsk/synapse-os/internal/core/model"
	"github.com/Karlsk/synapse-os/internal/core/spi"
	"github.com/Karlsk/synapse-os/internal/core/tenant"
	"github.com/Karlsk/synapse-os/internal/runtime/gateway"
	"github.com/Karlsk/synapse-os/internal/runtime/launcher"
	"github.com/Karlsk/synapse-os/internal/runtime/runner"
)

const (
	// DefaultCommand is the default OpenAI Codex CLI binary name.
	DefaultCommand = "codex"
	// DefaultTimeout is the default per-turn execution timeout.
	DefaultTimeout = 600 * time.Second
)

// ReasoningEffort is the whitelisted Codex model_reasoning_effort override.
// An empty string leaves Codex at its model default without injecting a flag.
type ReasoningEffort string

const (
	// ReasoningDefault omits model_reasoning_effort.
	ReasoningDefault ReasoningEffort = ""
	// ReasoningLow requests low reasoning effort.
	ReasoningLow ReasoningEffort = "low"
	// ReasoningMedium requests medium reasoning effort.
	ReasoningMedium ReasoningEffort = "medium"
	// ReasoningHigh requests high reasoning effort.
	ReasoningHigh ReasoningEffort = "high"
	// ReasoningXHigh requests extra-high reasoning effort.
	ReasoningXHigh ReasoningEffort = "xhigh"
)

// Config configures CodexRunner command, timeout, and optional reasoning effort.
type Config struct {
	Command                string
	Timeout                time.Duration
	DefaultReasoningEffort ReasoningEffort
}

func normalizeConfig(cfg Config) Config {
	if strings.TrimSpace(cfg.Command) == "" {
		cfg.Command = DefaultCommand
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = DefaultTimeout
	}
	return cfg
}

var (
	threadIDPattern   = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	serverNamePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	writeTools        = map[string]struct{}{
		"Edit":         {},
		"Write":        {},
		"MultiEdit":    {},
		"NotebookEdit": {},
		"Bash":         {},
	}
	validEfforts = map[ReasoningEffort]bool{
		ReasoningDefault: true,
		ReasoningLow:     true,
		ReasoningMedium:  true,
		ReasoningHigh:    true,
		ReasoningXHigh:   true,
	}
)

// MCPServerSpec represents a single HTTP MCP server extracted from Claude-style
// mcpConfig JSON for injection via Codex `-c mcp_servers.<name>.*` flags.
type MCPServerSpec struct {
	Name  string
	URL   string
	Token string
}

// TokenEnvVar returns the child environment variable name used to pass this
// server's Bearer token without ever placing secrets into argv.
func (s MCPServerSpec) TokenEnvVar() string {
	return "SUPERAGENT_MCP_TOKEN_" + strings.ReplaceAll(strings.ToUpper(s.Name), "-", "_")
}

// ParseHTTPMCPServers extracts valid HTTP MCP servers from a unified mcpConfig
// JSON document, silently skipping STDIO servers, invalid names, and bad JSON.
func ParseHTTPMCPServers(mcpConfig string) []MCPServerSpec {
	if strings.TrimSpace(mcpConfig) == "" {
		return nil
	}
	var root struct {
		MCPServers map[string]struct {
			URL     string            `json:"url"`
			Headers map[string]string `json:"headers"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(mcpConfig), &root); err != nil {
		slog.Warn("ignoring unreadable MCP config for codex", "error", err)
		return nil
	}
	if len(root.MCPServers) == 0 {
		return nil
	}

	names := make([]string, 0, len(root.MCPServers))
	for name := range root.MCPServers {
		names = append(names, name)
	}
	slices.Sort(names)

	out := make([]MCPServerSpec, 0, len(names))
	for _, name := range names {
		srv := root.MCPServers[name]
		if !serverNamePattern.MatchString(name) {
			slog.Debug("skipping codex MCP server with invalid name", "name", name)
			continue
		}
		url := strings.TrimSpace(srv.URL)
		if url == "" {
			slog.Debug("skipping non-HTTP MCP server for codex", "name", name)
			continue
		}
		var token string
		if auth := srv.Headers["Authorization"]; strings.HasPrefix(auth, "Bearer ") {
			token = strings.TrimSpace(auth[len("Bearer "):])
		}
		out = append(out, MCPServerSpec{
			Name:  name,
			URL:   url,
			Token: token,
		})
	}
	return out
}

// BuildPrompt assembles the stdin prompt for Codex, prepending a `<system>`
// block on every turn and including long-term Memory only on fresh threads.
func BuildPrompt(req model.AgentRunRequest, freshThread bool) string {
	sys := req.SystemPrompt
	if freshThread {
		sys = req.SystemPromptWithMemory()
	}
	sys = strings.TrimSpace(sys)
	if sys != "" {
		return "<system>\n" + sys + "\n</system>\n\n" + req.Prompt
	}
	return req.Prompt
}

// CodexRunner executes OpenAI Codex CLI (`codex exec --json`) turns through
// spi.ProcessLauncher with UUID-validated workspace thread persistence and
// TOML-translated HTTP MCP server configuration.
type CodexRunner struct {
	cfg      Config
	launcher spi.ProcessLauncher
	envPrep  *gateway.EnvAssembler
	logger   *slog.Logger
}

var _ spi.AgentRunner = (*CodexRunner)(nil)

// NewCodexRunner constructs a CodexRunner with normalized defaults.
func NewCodexRunner(
	cfg Config,
	l spi.ProcessLauncher,
	envPrep *gateway.EnvAssembler,
	logger *slog.Logger,
) *CodexRunner {
	if envPrep == nil {
		envPrep = gateway.NewEnvAssembler(gateway.EnvPolicy{})
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &CodexRunner{
		cfg:      normalizeConfig(cfg),
		launcher: l,
		envPrep:  envPrep,
		logger:   logger,
	}
}

// Type implements spi.AgentRunner.
func (r *CodexRunner) Type() model.AgentType {
	return model.AgentTypeCodex
}

// Capabilities implements spi.AgentRunner, advertising native image support
// while clarifying that STDIO MCP and warm pooling are not supported by Codex.
func (r *CodexRunner) Capabilities() spi.RunnerCapabilities {
	return spi.RunnerCapabilities{
		Type:            model.AgentTypeCodex,
		SupportImages:   true,
		SupportStdioMCP: false,
		SupportWarmPool: false,
		Maturity:        "ga",
	}
}

// RunChat implements spi.AgentRunner by delegating to stateless Run.
func (r *CodexRunner) RunChat(ctx context.Context, req model.AgentRunRequest, sink spi.EventSink) error {
	return r.Run(ctx, req, sink)
}

// Run implements spi.AgentRunner for a single Codex CLI turn.
func (r *CodexRunner) Run(ctx context.Context, req model.AgentRunRequest, sink spi.EventSink) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	var seq int64
	nextSeq := func() int64 {
		seq++
		return seq
	}

	var threadID string
	if !req.IsFirstTurn() {
		threadID = r.readThreadID(ctx, req)
		if threadID == "" {
			r.logger.WarnContext(ctx, "session has no recorded codex thread; starting a new one", "session_id", req.SessionID)
		}
	}

	spec, stdinPayload, err := r.buildProcessSpec(ctx, req, threadID)
	if err != nil {
		emitEvent(sink, req.SessionID, nextSeq(), model.EventError, err.Error())
		return nil
	}

	r.logger.DebugContext(ctx, "starting codex process",
		"session_id", req.SessionID,
		"model", req.Model,
		"resume", threadID != "",
		"args", spec.Args,
	)

	turnCtx, cancel := context.WithTimeout(ctx, r.cfg.Timeout)
	defer cancel()

	proc, err := r.launcher.Start(turnCtx, spec)
	if err != nil {
		emitEvent(sink, req.SessionID, nextSeq(), model.EventError, "Failed to start codex: "+err.Error())
		return nil
	}
	defer func() {
		_ = proc.Close()
	}()

	parser := NewStreamParser()
	defer func() {
		toks, _ := parser.Usage(req.Model)
		runner.EmitTokens(sink, req.SessionID, nextSeq(), toks)
	}()

	tail := launcher.NewRollingTail(0)
	stderrDone := make(chan struct{})
	go func() {
		defer close(stderrDone)
		launcher.DrainStderr(turnCtx, proc.Stderr(), tail, launcher.DrainOptions{
			SessionID: req.SessionID,
			CLIName:   model.AgentTypeCodex.CLIName(),
			Logger:    r.logger,
		})
	}()

	stdinDone := make(chan struct{})
	if stdin := proc.Stdin(); stdin != nil {
		go func() {
			defer close(stdinDone)
			if len(stdinPayload) > 0 {
				if _, werr := stdin.Write(stdinPayload); werr != nil {
					r.logger.DebugContext(ctx, "codex stdin write failed", "session_id", req.SessionID, "error", werr)
				}
			}
			_ = stdin.Close()
		}()
	} else {
		close(stdinDone)
	}

	var (
		sawScanErr  bool
		sawTerminal bool
	)
	sc := launcher.NewLineScanner(proc.Stdout(), launcher.DefaultScannerMaxLine)
	for sc.Scan() {
		evs, _ := parser.ParseLine(sc.Bytes())
		for _, ev := range evs {
			if ev.Type == model.EventSystem && threadID == "" {
				r.recordThreadID(ctx, req, ev.Payload)
			}
			if ev.Type == model.EventResult || ev.Type == model.EventError {
				sawTerminal = true
			}
			emitEvent(sink, req.SessionID, nextSeq(), ev.Type, ev.Payload)
		}
	}

	if scanErr := sc.Err(); scanErr != nil && ctx.Err() == nil && !errors.Is(turnCtx.Err(), context.DeadlineExceeded) {
		_ = proc.Kill()
		sawScanErr = true
		if errors.Is(scanErr, bufio.ErrTooLong) {
			emitEvent(sink, req.SessionID, nextSeq(), model.EventError, "codex output line exceeded 16 MiB buffer limit")
		} else {
			emitEvent(sink, req.SessionID, nextSeq(), model.EventError, fmt.Sprintf("codex run failed: %v", scanErr))
		}
	}

	<-stderrDone
	<-stdinDone
	exitCode, waitErr := proc.Wait()

	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(turnCtx.Err(), context.DeadlineExceeded) {
		emitEvent(sink, req.SessionID, nextSeq(), model.EventError, fmt.Sprintf("Codex timed out after %ds", int64(r.cfg.Timeout/time.Second)))
		return nil
	}
	if (exitCode != 0 || waitErr != nil) && !parser.Finished() && !sawScanErr && !sawTerminal {
		emitEvent(sink, req.SessionID, nextSeq(), model.EventError, fmt.Sprintf("codex exited with code %d: %s", exitCode, tail400(tail.String())))
	}
	return nil
}

func (r *CodexRunner) buildProcessSpec(ctx context.Context, req model.AgentRunRequest, threadID string) (spi.ProcessSpec, []byte, error) {
	if !validEfforts[r.cfg.DefaultReasoningEffort] {
		return spi.ProcessSpec{}, nil, apperror.InvalidArg("Invalid reasoning effort: " + string(r.cfg.DefaultReasoningEffort))
	}

	// Isolate tenant runs from host ~/.codex/config.toml plugins/MCP/rules while
	// preserving CODEX_HOME auth when Credential is nil.
	args := []string{"exec", "--json", "--skip-git-repo-check", "--ignore-user-config", "--ignore-rules"}
	if req.SkipPermissions {
		r.logger.WarnContext(ctx, "codex running with --dangerously-bypass-approvals-and-sandbox", "session_id", req.SessionID)
		args = append(args, "--dangerously-bypass-approvals-and-sandbox")
	} else {
		sandbox := "read-only"
		for _, t := range req.AllowedTools {
			if _, ok := writeTools[t]; ok {
				sandbox = "workspace-write"
				break
			}
		}
		args = append(args, "-s", sandbox)
	}

	if req.Credential != nil {
		if req.Credential.BaseURL != "" {
			// Codex forbids overriding the reserved built-in `openai` provider entry.
			// Define an inline custom provider for third-party/relay Responses gateways
			// using CODEX_API_KEY via env_key (never in argv), HTTPS SSE transport,
			// and disabled OpenAI-only server-side web_search.
			args = append(args,
				"-c", `model_provider="openai-custom"`,
				"-c", `model_providers.openai-custom.name="openai-custom"`,
				"-c", "model_providers.openai-custom.base_url="+tomlQuote(req.Credential.BaseURL),
				"-c", `model_providers.openai-custom.env_key="CODEX_API_KEY"`,
				"-c", `model_providers.openai-custom.wire_api="responses"`,
				"-c", "model_providers.openai-custom.supports_websockets=false",
				"-c", `web_search="disabled"`,
			)
		} else {
			args = append(args, "-c", `model_provider="openai"`)
		}
	}
	if r.cfg.DefaultReasoningEffort != ReasoningDefault {
		args = append(args, "-c", "model_reasoning_effort="+tomlQuote(string(r.cfg.DefaultReasoningEffort)))
	}

	env, strip := r.envPrep.ForCodex(req.Credential)
	usedTokenVars := make(map[string]struct{})
	for _, srv := range ParseHTTPMCPServers(req.MCPConfig) {
		args = append(args,
			"-c", "mcp_servers."+srv.Name+".url="+tomlQuote(srv.URL),
			"-c", "mcp_servers."+srv.Name+`.default_tools_approval_mode="approve"`,
		)
		if srv.Token != "" {
			baseVar := srv.TokenEnvVar()
			envVar := baseVar
			if _, exists := usedTokenVars[envVar]; exists {
				sum := sha256.Sum256([]byte(srv.Name))
				hashed := baseVar + "_" + strings.ToUpper(hex.EncodeToString(sum[:4]))
				envVar = hashed
				for n := 2; ; n++ {
					if _, dup := usedTokenVars[envVar]; !dup {
						break
					}
					envVar = fmt.Sprintf("%s_%d", hashed, n)
				}
			}
			usedTokenVars[envVar] = struct{}{}
			args = append(args, "-c", "mcp_servers."+srv.Name+".bearer_token_env_var="+tomlQuote(envVar))
			env[envVar] = srv.Token
		}
	}

	if threadID != "" {
		args = append(args, "resume")
	}
	if m := strings.TrimSpace(req.Model); m != "" {
		if strings.HasPrefix(m, "-") {
			return spi.ProcessSpec{}, nil, apperror.InvalidArg("Invalid model name: " + m)
		}
		args = append(args, "-m", m)
	}
	for _, img := range req.Images {
		// Stick "--image=" so Codex does not swallow the trailing "-" stdin marker.
		args = append(args, "--image="+img.Path)
	}
	if threadID != "" {
		args = append(args, threadID)
	}
	args = append(args, "-")

	stdinPayload := []byte(BuildPrompt(req, threadID == ""))
	companyID, _ := tenant.Require(ctx)
	return spi.ProcessSpec{
		CompanyID:    companyID,
		OwnerUserID:  req.OwnerUserID,
		Command:      r.cfg.Command,
		Args:         args,
		WorkDir:      req.WorkspaceDir,
		Env:          env,
		StripEnvKeys: strip,
	}, stdinPayload, nil
}

func threadFilePath(req model.AgentRunRequest) (string, error) {
	if strings.TrimSpace(req.WorkspaceDir) == "" || strings.TrimSpace(req.SessionID) == "" {
		return "", apperror.InvalidArg("missing workspace or session id")
	}
	if strings.ContainsAny(req.SessionID, `/\`) || strings.Contains(req.SessionID, "..") {
		return "", apperror.InvalidArg("invalid session id")
	}
	return tenant.SafeJoin(req.WorkspaceDir, ".superagent", "codex-sessions", req.SessionID)
}

func (r *CodexRunner) readThreadID(ctx context.Context, req model.AgentRunRequest) string {
	path, err := threadFilePath(req)
	if err != nil {
		return ""
	}
	fi, err := os.Lstat(path)
	if err != nil || fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		return ""
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		r.logger.WarnContext(ctx, "could not read codex thread id", "session_id", req.SessionID, "error", err)
		return ""
	}
	id := strings.TrimSpace(string(raw))
	if !threadIDPattern.MatchString(id) {
		r.logger.WarnContext(ctx, "ignoring malformed codex thread id file", "session_id", req.SessionID)
		return ""
	}
	return id
}

func (r *CodexRunner) recordThreadID(ctx context.Context, req model.AgentRunRequest, id string) {
	id = strings.TrimSpace(id)
	if !threadIDPattern.MatchString(id) {
		r.logger.WarnContext(ctx, "ignoring unexpected codex thread id", "session_id", req.SessionID)
		return
	}
	path, err := threadFilePath(req)
	if err != nil {
		return
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		r.logger.WarnContext(ctx, "could not create codex session dir", "session_id", req.SessionID, "error", err)
		return
	}
	// Re-verify canonical containment now that .superagent/codex-sessions exists,
	// then write via temp+rename so a symlink planted at path cannot be followed.
	if verified, err := threadFilePath(req); err != nil || verified != path {
		r.logger.WarnContext(ctx, "codex session path escaped workspace", "session_id", req.SessionID)
		return
	}
	tmp, err := os.CreateTemp(dir, ".codex-thread-*.tmp")
	if err != nil {
		r.logger.WarnContext(ctx, "could not create codex thread temp file", "session_id", req.SessionID, "error", err)
		return
	}
	tmpPath := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpPath) }
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		cleanup()
		r.logger.WarnContext(ctx, "could not chmod codex thread temp file", "session_id", req.SessionID, "error", err)
		return
	}
	if _, err := tmp.Write([]byte(id)); err != nil {
		_ = tmp.Close()
		cleanup()
		r.logger.WarnContext(ctx, "could not write codex thread id", "session_id", req.SessionID, "error", err)
		return
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		r.logger.WarnContext(ctx, "could not close codex thread temp file", "session_id", req.SessionID, "error", err)
		return
	}
	if err := os.Rename(tmpPath, path); err != nil {
		cleanup()
		r.logger.WarnContext(ctx, "could not record codex thread id", "session_id", req.SessionID, "error", err)
	}
}

func tomlQuote(v string) string {
	// A JSON-quoted string is a valid TOML basic string.
	b, _ := json.Marshal(v)
	return string(b)
}

func tail400(s string) string {
	trimmed := strings.TrimSpace(s)
	runes := []rune(trimmed)
	if len(runes) <= 400 {
		return trimmed
	}
	return string(runes[len(runes)-400:])
}

func emitEvent(sink spi.EventSink, sessionID string, seq int64, evType model.AgentEventType, payload string) {
	if sink == nil {
		return
	}
	sink(runner.NewEvent(sessionID, seq, evType, payload))
}
