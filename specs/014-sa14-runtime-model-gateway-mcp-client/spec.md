# Feature Specification: SA-14 Runtime ModelGateway & MCP Client

**Feature Branch**: `014-sa14-runtime-model-gateway-mcp-client`  
**Created**: 2026-12-03  
**Status**: Draft  
**Input**: `docs/SuperAgent-Go/DDD/L1/spec_14_runtime_model_gateway_mcp_client.md` — SA-14（spec 14）Runtime ModelGateway & MCP Client：DirectCredentialGateway、环境净化、McpGrants 与外部 McpClient（已确认 1A + 2A）。

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Tenant-Isolated Model Credential Resolution, Failover & Child Env Sanitization (Priority: P1)

Runtime adapters (`SA-12` Claude Code, `SA-13` Codex) and upstream chat/task engines (`SA-28`, `SA-30`) need a uniform credential gateway that resolves per-tenant API keys through an inverted port without coupling L1 to L2, triggers failover only on recoverable endpoint/key errors, never falls back to host environment secrets, and sanitizes host environment variables so launched CLI subprocesses cannot read platform secrets (`SECRET_KEY`, `DATABASE_URL`, `PGPASSWORD`, `SUPER_ADMIN_TOKEN`, S3/IM secrets, or host vendor keys).

**Why this priority**: Direct prerequisite for `SA-12` (`ClaudeRunner`) and `SA-13` (`CodexRunner`), and a core multi-tenant security boundary preventing credential leakage across companies or from host platform secrets into untrusted CLI runs.

**Independent Test**: Can be fully tested using a fake `CredentialResolver` and in-memory `SecretCipher` across missing-tenant, missing-company-key (`403 Forbidden`), non-endpoint vs endpoint error failover, cross-tenant ciphertext rejection, and host environment sanitization for both Claude and Codex.

**Acceptance Scenarios**:

1. **Given** a valid tenant context and a `CredentialResolver` returning an enabled tenant credential, **When** `DirectCredentialGateway.Resolve` is called, **Then** it returns a `ResolvedEndpoint` with `ProxyMode: false`; when tenant context is missing, it fails closed; when the company has no configured key, the resolver's `403 Forbidden` error is returned verbatim without ever falling back to host environment variables.
2. **Given** an active endpoint and a turn error message, **When** `ReportEndpointFailure` is called, **Then** recoverable endpoint errors (`401`/`402`/`403`/`429`/`5xx`, quota/balance exhaustion, rate limit, connection refusal/timeout) delegate failover to the resolver and return the next endpoint, while non-endpoint errors (e.g., tool or syntax errors) return `nil, nil` without switching keys.
3. **Given** an encrypted tenant secret (`v2:<companyID>:...`), **When** `DecryptSecret` is called under a different tenant context, **Then** decryption is rejected with `crypto.ErrCrossTenantSecret` and zero plaintext is exposed.
4. **Given** a host environment containing platform secrets (`SECRET_KEY`, `DATABASE_URL`, `PGPASSWORD`, `SUPER_ADMIN_TOKEN`, `AWS_SECRET_ACCESS_KEY`, `FEISHU_APP_SECRET`, `ANTHROPIC_API_KEY`, `OPENAI_API_KEY`, `CODEX_API_KEY`) alongside safe OS keys (`PATH`, `HOME`, `LANG`, `TZ`), **When** `EnvAssembler.SanitizeHostEnv`, `ForClaude`, `ForCodex`, and `AuthHeaders` are invoked, **Then** all platform and host vendor secrets are stripped, only allowlisted host keys plus configured proxy/CA and per-turn credentials enter the child environment, and upstream auth headers match bearer vs API-key mode.

---

### User Story 2 - Dynamic Built-In MCP Grants, Temp Config Mounting & Protocol Dispatcher (Priority: P1)

Every agent turn (chat, task, or personal SuperAgent round) needs a short-lived, cryptographically authenticated per-turn Bearer token bound to its company, owner, kind, and workspace so it can invoke Synapse-OS's built-in `/mcp` tools safely, support warm-process token stand-in across turns, block symlink and sibling-prefix workspace escapes, self-check local `/mcp` reachability at startup, and return actionable `isError: true` tool results for all domain errors instead of raw JSON-RPC `-32603` internal errors.

**Why this priority**: Direct prerequisite for `SA-12` (`ClaudeWarmPool` `StandIn`/`Release`/`TokenIn`), all L2–L4 built-in MCP tool providers (`SA-21`, `SA-23`, `SA-26`, `SA-29`, `SA-32`, `SA-35`, `SA-37`), and the L5 `/mcp` endpoint (`SA-38`).

**Independent Test**: Can be independently tested in memory and with `httptest.Server` by opening/closing/standing-in grants across tenants, verifying tampered HMAC rejection, testing `WorkspaceFile` symlink and sibling-prefix traps, writing/cleaning `0600` temp MCP config files, running `SelfCheckAsync` on `BackgroundGroup`, and exercising `McpDispatcher.HandleRPC` across auth, notification, `initialize`, `ping`, `tools/list`, and `tools/call` error mapping.

**Acceptance Scenarios**:

1. **Given** a tenant context, **When** `OpenChat`, `OpenTask`, or `OpenSuper` mints a grant, **Then** a process-key HMAC-authenticated Bearer token (`<48-hex>.<16-hex>`) is issued and bound to `companyID`; tampering any character causes constant-time `Find` rejection; `StandIn(standing, current)` lets an idle warm-process token resolve to the active turn grant during the turn and immediately stops resolving after `Release(standing)`; `Close(grant)` deterministically revokes the grant.
2. **Given** a task or chat grant with a workspace directory, **When** `WorkspaceFile` resolves a requested relative or absolute file path, **Then** regular files inside the real workspace succeed, while missing files, directories, symlinks pointing outside the workspace, and sibling-prefix paths (e.g., `/ws-evil/a.txt` for `/ws`) are rejected with exact validation errors.
3. **Given** a built-in `McpDispatcher` with registered `McpToolProvider`s, **When** `HandleRPC` handles requests, **Then** missing/invalid Bearer tokens return HTTP `401` empty body, notifications without `id` (or `id: null`) return HTTP `202` empty body, `initialize` returns protocol `"2024-11-05"` and `serverInfo`, unknown methods return JSON-RPC `-32601`, `*McpToolError` and known domain `apperror` codes (`InvalidArg`, `NotFound`, `Forbidden`, `Conflict`, `Busy`) return HTTP `200` with `result.isError: true` and `"错误：" + err.Error()`, and unexpected system errors/panics return `-32603` with redacted warning logs.
4. **Given** a `McpGrants` configured with `selfURL` and an L0 trusted HTTP client, **When** `SelfCheckAsync` runs inside `lifecycle.BackgroundGroup`, **Then** a temporary probe grant sends a JSON-RPC `ping` to `selfURL`, sets `SelfStatus().State` to `"ok"` on HTTP 200 with `"result"` or `"error"` with Chinese troubleshooting text otherwise, and deterministically closes the probe grant.

---

### User Story 3 - Multi-Transport External MCP Discovery Client with Egress Isolation (Priority: P2)

Enterprise connector management (`SA-20`) needs a read-only MCP `tools/list` discovery client supporting Streamable HTTP, Legacy HTTP+SSE, and local Stdio transports that strictly uses L0 `httpclient` dual trust profiles (`UntrustedEgressClient` by default to block SSRF/loopback/private IPs, `TrustedClient` only for admin-approved internal connectors) and launches Stdio processes exclusively via `spi.ProcessLauncher`.

**Why this priority**: Enables safe enterprise and custom third-party MCP connector onboarding (`SA-20`) without introducing raw `http.Client` or direct `os/exec` calls.

**Independent Test**: Can be independently tested with `httptest.Server` (for Streamable HTTP JSON/SSE + `Mcp-Session-Id` + pagination and Legacy SSE `endpoint` resolution), real L0 `NewUntrustedEgress` / `NewTrusted` clients verifying loopback blocking vs internal allowance, and a Fake `spi.ProcessLauncher` verifying Stdio `tools/list`, early-exit code reporting, and deterministic `Kill()+Close()`.

**Acceptance Scenarios**:

1. **Given** `NewMcpClient` constructed with `ProfileTrusted` and `ProfileUntrusted` clients, **When** mismatched client profiles are supplied, **Then** construction fails fast with `apperror.InvalidArg`.
2. **Given** a Streamable HTTP MCP endpoint returning `Mcp-Session-Id`, JSON or `text/event-stream` responses, and `nextCursor` pagination, **When** `ListTools` is called with `TrustInternalAdmin`, **Then** it executes `initialize` (`2025-06-18`) → `notifications/initialized` → paginated `tools/list` (up to 20 pages), sends `Mcp-Session-Id` on subsequent requests, and aggregates all tools.
3. **Given** a Legacy HTTP+SSE MCP endpoint emitting `event: endpoint` with a relative POST path and `event: message` frames, **When** `ListTools` is called, **Then** it resolves the relative endpoint URL, correlates JSON-RPC responses by `id`, and closes the SSE stream cleanly on completion or error.
4. **Given** a default `TrustUntrusted` policy targeting `127.0.0.1` or private network addresses, **When** `ListTools` is called over HTTP or SSE, **Then** L0 `UntrustedEgressClient` blocks the connection and `ListTools` surfaces `apperror.ErrEgressDenied`.
5. **Given** a Stdio MCP server specification, **When** `ListTools` is called, **Then** it starts the command exclusively via `spi.ProcessLauncher` (`DiscardStderr: true`), discovers tools over line-delimited JSON, detects early process exit with `"MCP 服务启动后就退出了（退出码 <code>）"`, and always calls `Kill()` and `Close()` on exit.

---

### Edge Cases

- What happens when `DirectCredentialGateway.Resolve` is called with a `nil` resolver or missing tenant context? Fails closed with an explicit error and never panics or reads host env.
- What happens when `McpGrants.StandIn(standing, current)` is called after `standing`'s original turn grant was closed (`Close(grant1)`)? `Find(standing)` still validates `standing`'s HMAC against `current`'s company and resolves to `grants[current]` until `Release(standing)`.
- What happens when `WithServers(baseConfig, servers)` receives a server named `"superagent"` or invalid `baseConfig` JSON? Existing `"superagent"` entry is never overwritten; invalid `baseConfig` falls back cleanly to a fresh `mcpServers` map.
- What happens when `McpDispatcher.HandleRPC` receives malformed JSON, invalid `params`, unknown tool name, or a panicking `McpToolProvider`? Malformed JSON returns `-32700`; unknown tool returns HTTP 200 `isError: true` (`"错误：Unknown tool: <name>"`); panics are recovered cleanly and mapped to `-32603` without crashing the server.
- What happens when `McpClient.ListTools` encounters HTTP 401/403, timeout, or >20 pagination pages? 401/403 returns `"授权无效或已过期，请重新授权"` (+ body excerpt); timeout returns `"MCP 服务没有及时响应"`; pagination halts safely at `ClientMaxPages = 20`.
- What happens when `WriteTempMCPConfig` is called with blank config or `cleanup()` is called multiple times? Blank config returns an error or `BuildTempConfigMount` returns `false`; `cleanup()` is idempotent via `sync.Once`.

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: `internal/runtime/gateway` MUST implement `spi.ModelGateway` via `DirectCredentialGateway` using the inverted `CredentialResolver` port and optional `*crypto.SecretCipher`, enforcing `tenant.Require(ctx)`, returning `ProxyMode: false`, never falling back to host environment keys, and enforcing cross-tenant rejection in `DecryptSecret`.
- **FR-002**: `internal/runtime/gateway` MUST provide `IsEndpointFailure` and `IsModelFailure` matching Java `EndpointFailures.java` regex and phrase coverage verbatim (HTTP status patterns `401/402/403/429/500/502/503/504/529`, auth/quota/billing/network phrases, Chinese phrases `额度`/`余额不足`/`欠费`/`无法连接`/`模型不存在`/`模型不可用`, and 404/model-gone patterns for `IsModelFailure`).
- **FR-003**: `internal/runtime/gateway` MUST provide `EnvAssembler` (`ForClaude`, `ForCodex`, `SanitizeHostEnv`, `AuthHeaders`) with built-in safe host key allowlist, built-in platform/vendor secret blocklist, corporate proxy/CA injection, and zero modifications to `SA-01` `internal/infra/config` (decision `1A`).
- **FR-004**: `internal/runtime/mcp` MUST provide pure in-memory `McpGrants` (zero Redis) supporting `NewMcpGrants`, `SetBoundPort`, `Available`, `SelfURL`, `SelfStatus`, `SelfCheckAsync(bgGroup)`, `OpenChat`/`OpenTask`/`OpenSuper`, `Close`, `Find` (constant-time HMAC verification + `StandIn` fallback), `CompanyOf`, `StandIn`, `Release`, `McpConfig`, `WorkspaceFile` (`EvalSymlinks` + `filepath.Rel` + `IsRegular`), `WithServers`, `TokenIn`, `RequireDocAccess`, `BuildTempConfigMount` (`0600`), `WriteTempMCPConfig` (`0600` + idempotent cleanup), and all 10 built-in tool allowlist slices plus verbatim `FilesHint`.
- **FR-005**: `internal/runtime/mcp` MUST provide `McpToolResult`, `OKResult`, `McpToolError`, `NewToolError`, `ToolDef`, `McpToolProvider`, and the 1:1 `McpTools` schema/argument helpers (`PropField`, `Tool`, `Req`, `Opt`, `Props`, `Str`, `StrPtr`, `RequireArg`, `RequireOwner` per decision `2A`).
- **FR-006**: `internal/runtime/mcp` MUST provide `McpDispatcher` (`NewMcpDispatcher`, `HandleRPC`) implementing JSON-RPC 2.0 MCP (`2024-11-05`) with `401` auth rejection, `202` notification ack, `initialize`/`ping`/`tools/list`/`tools/call`, panic recovery, and unified V1 error mapping converting `*McpToolError` and `apperror.{InvalidArg,NotFound,Forbidden,Conflict,Busy}` to HTTP `200` with `result.isError: true` and `"错误：" + err.Error()`.
- **FR-007**: `internal/runtime/mcp` MUST provide `McpClient` (`NewMcpClient`, `ListTools`, `TrustUntrusted`, `TrustInternalAdmin`) enforcing L0 `httpclient.ProfileTrusted` / `ProfileUntrusted` separation, supporting Streamable HTTP (JSON + SSE + `Mcp-Session-Id` + cursor pagination up to 20 pages), Legacy HTTP+SSE (`endpoint` resolution + `id` correlation), and Stdio (strictly via `spi.ProcessLauncher` with `DiscardStderr: true`, early-exit detection, and `Kill()+Close()`).
- **FR-008**: Both packages MUST strictly satisfy L0–L6 layering and L1 isolation (`internal/runtime/gateway` imports only `internal/core/{model,spi,tenant,apperror,crypto}`, `internal/infra/obs`, stdlib; `internal/runtime/mcp` imports only `internal/core/{model,spi,tenant,apperror}`, `internal/infra/{httpclient,lifecycle,obs}`, stdlib; zero `internal/platform`, `internal/storage`, `os/exec`, raw `http.Client`, or Redis).

### Key Entities

- **DirectCredentialGateway & EnvAssembler**: V1 `spi.ModelGateway` adapter over `CredentialResolver` and child-process environment sanitizer/builder.
- **McpGrants & Grant**: Per-turn authenticated MCP session grant bound to `(companyID, kind, owner, taskID/agentID/sessionID/messageID, workspace)` plus warm-pool `StandIn` mapping and `SelfStatus`.
- **McpToolProvider & McpDispatcher**: Plugin interface for built-in MCP tool groups and framework-independent JSON-RPC 2.0 dispatcher.
- **McpClient & TrustPolicy**: Read-only multi-transport external MCP tool discovery client enforcing L0 trusted/untrusted egress boundaries.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: 100% of host platform secrets (`SECRET_KEY`, `DATABASE_URL`, `PGPASSWORD`, `SUPER_ADMIN_TOKEN`, S3/IM/host LLM keys) are removed by `EnvAssembler.SanitizeHostEnv`, and `DirectCredentialGateway` never leaks cross-tenant secrets or host environment keys.
- **SC-002**: 100% of tampered MCP Bearer tokens, cross-workspace symlinks, and sibling-prefix paths are rejected, and all known domain errors in `McpDispatcher` map to HTTP `200` `isError: true` rather than `-32603`.
- **SC-003**: `McpClient` blocks loopback/private IP targets under `TrustUntrusted` (`apperror.ErrEgressDenied`), succeeds across Streamable HTTP, Legacy SSE, and Stdio transports, and leaves zero orphan goroutines or subprocesses.
- **SC-004**: All 7 test suites from `spec_14` §8 pass under `go test -race -count=1 ./...` (including `internal/arch_test.go`), with ≥ 80% statement coverage in both `internal/runtime/gateway` and `internal/runtime/mcp`.

## Assumptions

- **Approved Decisions**:
  - `1A`: `SA-01` `internal/infra/config/config.go` (`RuntimeConfig`) stays untouched; `EnvPolicy` uses built-in safe defaults & programmatic configuration without adding new YAML keys to `configs/config.example.yaml`.
  - `2A`: `internal/runtime/mcp/tools.go` exports 1:1 Go equivalents of Java `McpTools.java` builders and arg helpers (`PropField`, `Tool`, `Req`, `Opt`, `Props`, `Str`, `StrPtr`, `RequireArg`, `RequireOwner`).
- **Prerequisites Ready**: `SA-01` (`obs`, `lifecycle`, `apperror`), `SA-03` (`httpclient`, `egress`), `SA-04` (`tenant`, `crypto`, `arch_test.go`), `SA-06` (`model`, `spi`), and `SA-11` (`launcher`, `runner`) are merged on `main` and green.
- **Out of Scope**: `CredentialService` (`SA-18`), L2–L4 concrete `McpToolProvider` implementations (`SA-21`–`SA-37`), and Gin `/mcp` route registration (`SA-38`).
