# Feature Specification: SA-13 Runtime Codex Adapter

**Feature Branch**: `013-sa13-runtime-codex-adapter`  
**Created**: 2026-12-03  
**Status**: Draft  
**Source PR Spec**: `docs/SuperAgent-Go/DDD/L1/spec_13_runtime_codex_adapter.md`

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Codex JSONL Stream Parsing & Five-Dimensional Token Accounting (Priority: P1)

As an upper-layer chat, task, or usage subsystem consuming `spi.StreamParser`, I need `CodexStreamParser` to normalize `codex exec --json` NDJSON lines into platform `AgentEvent` frames and split OpenAI-style cumulative input/output tokens into non-overlapping five-dimensional `TokenUsage` buckets without emitting fake USD cost events.

**Why this priority**: Stream parsing is the foundational protocol boundary for every Codex turn, including thread ID discovery, tool-use visibility, configuration warning suppression, and accurate token billing.

**Independent Test**: Feed captured Codex NDJSON sequences into `CodexStreamParser` and verify `thread.started` → `SYSTEM`, deduplicated 4-category tool labels with 120-char truncation, `agent_message` → `TEXT`, `reasoning` → `THINKING`, `item.type=error` silence, `turn.completed`/`turn.failed`/top-level `error` transitions, and `FromTotalInput` splitting (`20588` total with `20224` cached → `364` uncached + `20224` cacheRead).

**Acceptance Scenarios**:

1. **Given** a `thread.started` line with a UUID `thread_id`, **When** parsed, **Then** `EventSystem` is emitted with `thread_id` and `ThreadID()` returns it.
2. **Given** `item.started` and `item.completed` for the same `item.id` across `command_execution`, `file_change`, `mcp_tool_call`, and `web_search`, **When** parsed, **Then** each tool is announced once as `EventToolUse` (`Bash:`, `Edit:`, `MCP:`, `WebSearch:`), details exceeding 120 characters are truncated to `117 + "..."`, and blank/dot-only details fall back to the bare tool name.
3. **Given** an `item.completed` with `item.type == "error"`, **When** parsed, **Then** no event is emitted (only debug-logged).
4. **Given** `turn.completed` or `turn.failed` with `usage` counts, **When** `Usage(fallbackModel)` is queried, **Then** `Finished()` is true, `FromTotalInput` returns non-overlapping 5D counts with nil `CLICostUSD`, and no `USAGE` event is emitted.

---

### User Story 2 - Codex Runner Execution, Sandbox/MCP Translation & Anti-Injection Guards (Priority: P1)

As an enterprise platform executing Codex CLI turns across multi-tenant workspaces, I need `CodexRunner` to assemble `codex exec --json` and `codex exec ... resume` invocations via `spi.ProcessLauncher` + `gateway.EnvAssembler`, persist and validate workspace thread IDs, translate HTTP MCP servers to TOML `-c` overrides with env-isolated tokens, pass `--image=<absPath>` and stdin `<system>` prompts, and enforce strict injection defenses.

**Why this priority**: `CodexRunner` is Synapse-OS V1's second GA runtime engine enabling dual-vendor resilience alongside Claude Code while maintaining full tenant, secret, and subprocess isolation.

**Independent Test**: Run `CodexRunner` against a Fake `spi.ProcessLauncher` and temporary workspace verifying sandbox mode mapping, model `-` injection rejection, reasoning effort whitelist, HTTP MCP TOML `-c` translation + `SUPERAGENT_MCP_TOKEN_*` env isolation (skipping STDIO/invalid names), tampered thread-file rejection, valid UUID resume flow, `--image=` format, `<system>` + `Memory` stdin composition, timeout, and non-zero exit diagnostics.

**Acceptance Scenarios**:

1. **Given** `SkipPermissions`, write-capable `AllowedTools` (`Edit`/`Write`/`MultiEdit`/`NotebookEdit`/`Bash`), or read-only tools, **When** `CodexRunner.Run` builds the command, **Then** it emits `--dangerously-bypass-approvals-and-sandbox`, `-s workspace-write`, or `-s read-only` respectively.
2. **Given** `req.Model` starting with `"-"` or a non-whitelisted `DefaultReasoningEffort`, **When** `Run` is called, **Then** `EventError` is emitted (`"Invalid model name: ..."` / `"Invalid reasoning effort: ..."`) and no subprocess is launched.
3. **Given** a workspace file `.superagent/codex-sessions/<sessionId>` tampered with `"--dangerously-bypass-approvals-and-sandbox"`, **When** a follow-up turn runs, **Then** strict 36-char UUID validation rejects it and starts a fresh thread; a valid UUID triggers `codex exec ... resume ... <uuid> -`.
4. **Given** `MCPConfig` containing HTTP MCP servers (with Bearer tokens), STDIO servers, and invalid server names, **When** translated, **Then** only valid HTTP servers become `-c mcp_servers.<name>.{url,default_tools_approval_mode,bearer_token_env_var}` and tokens live exclusively in `SUPERAGENT_MCP_TOKEN_<UPPER>` env vars (never in argv).
5. **Given** a first turn vs a resumed turn with `SystemPrompt`, `Memory`, and `Images`, **When** launched, **Then** images use `--image=<path>` before trailing `-`, and stdin prepends `<system>...</system>` including `Memory` only on fresh threads.

---

### User Story 3 - Pluggable CLI Adapter Extension Contract & Verification Suite (Priority: P2)

As a platform engineer adding future CLI engines (`DeepSeek`, `Qwen`, `Kimi`, `Gemini`, `GLM`, `CodeBuddy`) in V1.x/V2, I need an automated 8-invariant contract test suite verifying that both `CodexRunner` and a sample `runner.JSONLineRunner`-based adapter satisfy all platform runtime invariants with zero upper-layer modifications.

**Why this priority**: Formalizes the pluggable runtime architecture promised in `SA-11`–`SA-14` and prevents contract drift across future adapters.

**Independent Test**: Execute `adapter_contract_test.go` against both `CodexRunner` and `stubVendorAdapter` (built atop `runner.JSONLineRunner`) verifying all 8 invariants under `-race`.

**Acceptance Scenarios**:

1. **Given** any `spi.AgentRunner` implementation under test, **When** `verifyRunnerContract` runs, **Then** it validates capability self-description, launcher-only execution, zero secret leakage in argv, immediate `ctx` cancellation without fake `RESULT`, strictly monotonic `Seq` with matching `SessionID`, explicit `EventError` on non-zero exit without terminal event, non-negative 5D tokens with zero-usage suppression, and interface-only invocation through `runner.Registry`.

---

### Edge Cases

- Malformed or blank JSONL lines from Codex stdout are skipped without failing the turn.
- Invalid JSON in `MCPConfig` is logged at Warn level and skipped without aborting execution.
- `SessionID` containing path separators (`/`, `\`) or `..` is rejected by workspace thread-file path validation (`tenant.SafeJoin`).
- Missing `req.Credential` still launches cleanly via `EnvAssembler.ForCodex(nil)` (stripping host secrets without injecting `model_provider`/`openai_base_url` overrides).
- Caller `ctx` cancellation returns `ctx.Err()` promptly without emitting spurious timeout or non-zero exit errors.

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: Implement `StreamParser` in `internal/runtime/codex/parser.go` fulfilling `spi.StreamParser` plus `ThreadID()` and `Finished()`, faithfully mapping all Codex NDJSON frame types, 4-category deduplicated tool labels with 120-char rune truncation, `item.type=error` debug suppression, and 5-dimensional `FromTotalInput` token splitting (never emitting `USAGE`).
- **FR-002**: Implement `CodexRunner` and `Config` in `internal/runtime/codex/runner.go` fulfilling `spi.AgentRunner` (`Type() == CODEX`, `Capabilities()` with `SupportImages: true`, `SupportStdioMCP: false`, `SupportWarmPool: false`, `Maturity: "ga"`, `RunChat` delegating to `Run`).
- **FR-003**: Assemble `codex exec --json --skip-git-repo-check` argv in exact frozen order with sandbox mapping, `model_provider="openai"` + `openai_base_url` overrides, whitelisted `DefaultReasoningEffort`, HTTP MCP TOML `-c` injection (`ParseHTTPMCPServers` + `MCPServerSpec.TokenEnvVar()`), `resume` subcommand + UUID placement, `-m <model>` with `-`-prefix rejection, `--image=<path>`, and trailing `-`.
- **FR-004**: Persist and read workspace thread IDs at `<workspaceDir>/.superagent/codex-sessions/<sessionId>` (`0700` dir / `0600` file) with `tenant.SafeJoin` path-traversal protection and strict 36-char UUID regex validation on both read and write.
- **FR-005**: Assemble stdin prompts via `BuildPrompt(req, freshThread)` prepending `<system>...</system>` on every turn and including `Memory` only when `freshThread == true`.
- **FR-006**: Route all subprocess execution through `spi.ProcessLauncher` and environment assembly/secret scrubbing through `gateway.EnvAssembler.ForCodex`, draining stderr concurrently via `launcher.DrainStderr` + `launcher.RollingTail` (capped at 400 chars in exit error diagnostics) and emitting `TOKENS` in `defer`.
- **FR-007**: Deliver `adapter_contract_test.go` verifying all 8 pluggable CLI adapter contract invariants against both `CodexRunner` and a sample `runner.JSONLineRunner`-backed `stubVendorAdapter`.

### Boundaries (Explicitly Out of Scope)

- No PostgreSQL tables, migrations, Redis clients, or warm process pooling (`SupportWarmPool: false`).
- No implementation of the 8 non-GA pruned adapters (`GLM`, `Gemini`, `DeepSeek`, `Qwen`, `Kimi`, `MiniMax`, `CodeBuddy`, `GrokAcp`).
- No modifications to prior PR contracts (`SA-01`–`SA-12`, `SA-14`), including `internal/infra/config/config.go` (`config.CodexConfig`).

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: `gofmt -l .` produces zero output; `go vet ./...`, `go build ./...`, and `go test -race -count=1 ./...` pass across 100% of packages (including `internal/arch_test.go` and `SA-11`/`SA-14` regressions).
- **SC-002**: `go test -race -cover -count=1 ./internal/runtime/codex/...` achieves ≥ 80% statement coverage with zero data races.
- **SC-003**: Static audit confirms zero imports of `os/exec`, `net/http`, `internal/runtime/claude`, `internal/storage`, L2–L5 packages, or Redis inside `internal/runtime/codex/`.
- **SC-004**: All 6 test groups in `spec_13` §8 (including the 8-invariant adapter contract suite) pass with full assertion fidelity.
