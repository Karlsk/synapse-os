# Data Model & Ephemeral Storage Layout: SA-14

SA-14 introduces **zero PostgreSQL tables or SQL migrations** and **zero Redis dependencies**.

## 1. `DirectCredentialGateway` & `EnvAssembler` (`internal/runtime/gateway`)

- **Stateless**: Holds only `CredentialResolver`, optional `*crypto.SecretCipher`, and immutable `EnvPolicy`.
- **Credential Flow**: `ctx` (`tenant.Require`) → `CredentialResolver.ResolveCurrent` → `*spi.ResolvedEndpoint{ProxyMode: false}` → `EnvAssembler.ForClaude` / `ForCodex` / `AuthHeaders`.

## 2. `McpGrants` In-Memory Tables (`internal/runtime/mcp`)

Protected by `sync.RWMutex`:
- `grants map[string]*Grant`: active per-turn grants keyed by full Bearer token (`<48-hex>.<16-hex>`).
- `companies map[string]string`: validated `companyID` for every open grant token.
- `standIns map[string]string`: maps warm-process `standing` token → active turn `current` token during an in-flight turn; cleared on `Release(standing)`.
- `hmacKey [32]byte`: cryptographically random per-process key initialized once in `NewMcpGrants`.
- `selfURL string` & `configured bool`: explicit configured URL or auto-derived `http://127.0.0.1:<port>/mcp` (updatable via `SetBoundPort` when `!configured`).
- `status SelfStatus`: `{"unchecked" | "ok" | "error", error, checkedAt}`.

## 3. Ephemeral `mcp-config.json` Files

- **Mounted via `LocalLauncher`**: `BuildTempConfigMount(mcpConfig)` returns `spi.TempFileSpec{Key: "mcp-config", Prefix: "superagent-mcp-", Suffix: ".json", Content: []byte(mcpConfig), Mode: 0o600}`.
- **Standalone temp file**: `WriteTempMCPConfig(mcpConfig)` writes `os.CreateTemp("", "superagent-mcp-*.json")`, enforces `Chmod(0o600)`, and returns an idempotent `sync.Once` `cleanup()` function.
