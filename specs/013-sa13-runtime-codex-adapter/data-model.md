# Data Model & Runtime State: SA-13

No PostgreSQL tables or migrations are added in `SA-13`. All runtime entities are in-memory structs or workspace-scoped local files:

## Entities

1. **`ReasoningEffort` (`string`)**: Whitelisted enum `{"" (ReasoningDefault), "low", "medium", "high", "xhigh"}`.
2. **`Config`**: `{Command string, Timeout time.Duration, DefaultReasoningEffort ReasoningEffort}` (normalized defaults: `"codex"`, `600s`, `""`).
3. **`MCPServerSpec`**: `{Name string, URL string, Token string}` with `TokenEnvVar() string` (`"SUPERAGENT_MCP_TOKEN_" + strings.ReplaceAll(strings.ToUpper(s.Name), "-", "_")`).
4. **`StreamParser`**: Per-turn stateful parser holding `announcedTools map[string]struct{}`, `threadID string`, `lastMessage string`, `finished bool`, `tokens [5]int64` (`[totalInput, cachedInput, cacheWrite, output, reasoning]`).
5. **Workspace Thread Mapping File**:
   - Path: `<workspaceDir>/.superagent/codex-sessions/<sessionId>`
   - Permissions: dir `0700`, file `0600`
   - Validation: `sessionId` checked against `/`, `\`, `..` + `tenant.SafeJoin`; content strictly validated against 36-char UUID regex on both read and write.
