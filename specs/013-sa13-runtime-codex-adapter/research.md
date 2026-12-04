# Research & Verification Notes: SA-13

## Java Reference Audit (`../orgin/SuperAgent`)

1. **`CodexCliAgentRunner.java` (L1–L335)**:
   - `WRITE_TOOLS = {"Edit", "Write", "MultiEdit", "NotebookEdit", "Bash"}` (L55).
   - `THREAD_ID = [0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}` (L61).
   - Command assembly order (L163–L219): `exec`, `--json`, `--skip-git-repo-check`, sandbox/bypass, `-c model_provider="openai"`, `-c openai_base_url=...`, (`-c model_reasoning_effort=...` Go V1 enhancement), HTTP MCP `-c mcp_servers.<name>.{url,default_tools_approval_mode,bearer_token_env_var}`, `resume` (if threadID != ""), `-m <model>` (reject leading `-`), `--image=<path>`, `<threadID>`, `-`.
   - `ParseHTTPMCPServers` (L228–L255): regex `^[A-Za-z0-9_-]{1,64}$`, skips blank `url` (which naturally skips STDIO entries) and unparseable JSON with Warn log; extracts `Bearer ` token into `SUPERAGENT_MCP_TOKEN_<UPPER_UNDERSCORE>`. Sort server names in Go for deterministic argv ordering.
   - `BuildPrompt` (L270–L276): `<system>\n<trimmed>\n</system>\n\n<prompt>` when non-blank, using `SystemPromptWithMemory()` when `freshThread == true` and `SystemPrompt` otherwise.
   - Thread file `<workspaceDir>/.superagent/codex-sessions/<sessionId>` (L278–L312), hardened in Go with `0700`/`0600` permissions and `tenant.SafeJoin` path-traversal rejection.
   - Stderr exit diagnostic tail capped at 400 characters (L331–L334).

2. **`CodexStreamParser.java` (L1–L161)**:
   - `thread.started` → `EventSystem(thread_id)` + store `threadID`.
   - `item.started` → `announceTool(item)`.
   - `item.completed`: `agent_message` → `EventText` + store `lastMessage`; `reasoning` (non-blank) → `EventThinking`; `error` → Debug log only; default → `announceTool(item)`.
   - `turn.completed` → `finished = true`, `addUsage(usage)`, `EventResult(lastMessage)`.
   - `turn.failed` → `finished = true`, `addUsage(usage)`, `EventError(error.message || "Codex turn failed")`.
   - `error` → `EventError(message || "Codex error")`.
   - Tool labels: `command_execution`→`Bash`, `file_change`→`Edit`, `mcp_tool_call`→`MCP` (`server.tool`), `web_search`→`WebSearch`; dedup by `item.id` (fallback `<type><len>`); rune-truncate detail >120 to `117 + "..."`; omit `: ` if detail is `""` or `"."`.
   - Token usage: 5-slot accumulator → `runner.FromTotalInput(runner.ModelOrDefault(fallbackModel), t[0], t[1], t[2], t[3], t[4])`, `cliCostUSD == nil`.

## Existing Go Prerequisites Verified

- `internal/runtime/gateway/env.go`: `EnvAssembler.ForCodex(cred)` sets `CODEX_API_KEY`, strips platform secrets & host vendor keys, applies corporate proxy/CA.
- `internal/runtime/launcher/stream.go`: `NewLineScanner`, `NewRollingTail`, `DrainStderr(ctx, r, tail, DrainOptions{...})`.
- `internal/runtime/runner/{tokens.go,jsonline.go,registry.go}`: `FromTotalInput`, `EmitTokens`, `ParseTokens`, `ModelOrDefault`, `NewEvent`, `JSONLineRunner`, `JSONLineAdapter`, `Registry`.
- `internal/infra/config/config.go`: `CodexConfig` already has `Command` and `TimeoutSeconds` (`KnownFields(true)`).
