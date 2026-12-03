# Implementation Plan: SA-14 Runtime ModelGateway & MCP Client

**Branch**: `014-sa14-runtime-model-gateway-mcp-client` | **Date**: 2026-12-03 | **Spec**: [spec.md](file:///Users/gaorenjie/Documents/Coding/aiops-workspace/synapse-os/specs/014-sa14-runtime-model-gateway-mcp-client/spec.md)  
**PR Spec Source**: [spec_14_runtime_model_gateway_mcp_client.md](file:///Users/gaorenjie/Documents/Coding/aiops-workspace/synapse-os/docs/SuperAgent-Go/DDD/L1/spec_14_runtime_model_gateway_mcp_client.md)

## Summary

Implement the L1 credential gateway and MCP protocol foundation (`SA-14`) across two packages:
1. `internal/runtime/gateway`: `DirectCredentialGateway` (V1 `spi.ModelGateway` over inverted `CredentialResolver` + optional `*crypto.SecretCipher`), `IsEndpointFailure` / `IsModelFailure` (exact Java `EndpointFailures.java` rule parity), and `EnvAssembler` (`ForClaude`, `ForCodex`, `SanitizeHostEnv` with built-in safe allowlist & platform secret blocklist, `AuthHeaders`).
2. `internal/runtime/mcp`: pure in-memory `McpGrants` (process-key HMAC-SHA256 authenticated tokens `<48-hex>.<16-hex>`, tenant binding, `StandIn`/`Release` for `ClaudeWarmPool`, all 10 built-in tool allowlists + `FilesHint`, `RequireDocAccess`, symlink/sibling-prefix-proof `WorkspaceFile`, `0600` temp `mcp-config.json` helpers, and `BackgroundGroup`-managed `SelfCheckAsync` over L0 trusted `httpclient`), `McpToolProvider`/`McpTools` (decision `2A` 1:1 builders & arg helpers)/`McpToolResult`/`McpToolError`, framework-agnostic `McpDispatcher` (unifying `*McpToolError` and known `apperror` codes into HTTP 200 `isError: true`), and `McpClient` (Streamable HTTP / Legacy SSE / Stdio read-only `tools/list` enforcing L0 `httpclient.ProfileTrusted` vs `ProfileUntrusted` isolation and `spi.ProcessLauncher` for Stdio).

## Technical Context

**Language/Version**: Go 1.26.1 (`synapse-server/`, `module github.com/Karlsk/synapse-os`, Go Modules, `CGO_ENABLED=0` single static binary)  
**Primary Dependencies**: Go standard library (`crypto/hmac`, `crypto/rand`, `crypto/sha256`, `crypto/subtle`, `encoding/hex`, `encoding/json`, `bufio`, `net/http`, `net/url`, `path/filepath`, `regexp`, `log/slog`, `sync`, `os`, `io`, `context`, `time`) + existing internal L0 packages (`internal/core/{model,spi,tenant,apperror,crypto}`, `internal/infra/{httpclient,lifecycle,obs}`). Zero new third-party dependencies. Zero Redis, zero ClickHouse, zero GORM, zero reflection DI.  
**Storage**: Pure in-memory concurrency structures (`sync.RWMutex` maps in `McpGrants`) and ephemeral `0600` OS temp files (`superagent-mcp-*.json`). Zero PostgreSQL tables or SQL migrations.  
**Testing**: Colocated `*_test.go` table-driven tests with `t.Parallel()`, in-memory `SecretCipher` + fake `CredentialResolver`, `httptest.Server` for `SelfCheckAsync`, `McpDispatcher`, and `McpClient` (HTTP/SSE), real L0 `httpclient.NewTrusted` / `NewUntrustedEgress` for SSRF blocking verification, Fake `spi.ProcessLauncher` for Stdio transport, `go test -race ./...`, and `internal/arch_test.go`.  
**Target Platform**: Linux & macOS servers (cross-platform Go).  
**Project Type**: Backend Go runtime library packages under `synapse-server/internal/runtime/`.  
**Performance Goals**: O(1) constant-time HMAC format validation before map lookup; bounded 256-entry channels for SSE/Stdio event frames; `ClientMaxPages = 20` pagination cap; `httpclient.ReadLimited` response caps; zero leaked goroutines on SSE/Stdio shutdown.  
**Constraints**: Zero `import internal/platform` or `internal/storage`; zero `os/exec` (Stdio strictly via `spi.ProcessLauncher`); zero raw `http.Client` (all outbound HTTP strictly via L0 `internal/infra/httpclient`); zero mutations to `SA-01` `internal/infra/config` (decision `1A`); both packages ≥ 80% statement coverage under `-race`.  
**Scale/Scope**: 2 packages, 6 deliverables (`spec_14` §2), 7 test groups (`spec_14` §8).

## Constitution Check

Compliance with `.specify/memory/constitution.md` (v1.0.1) and `AGENTS.md`:

- [x] **V1 Scope & Zero Redundant Infra**: Zero Redis, zero ClickHouse, zero new third-party libraries; `McpGrants` is pure in-memory.
- [x] **L0–L6 Layering & Explicit Wiring**:
  - `internal/runtime/gateway` (L1) imports ONLY `internal/core/{model,spi,tenant,apperror,crypto}` (L0), `internal/infra/obs` (L0, if needed), and Go stdlib. Uses inverted `CredentialResolver` port — zero `import internal/platform`.
  - `internal/runtime/mcp` (L1) imports ONLY `internal/core/{model,spi,tenant,apperror}` (L0), `internal/infra/{httpclient,lifecycle,obs}` (L0), and Go stdlib. Zero `import internal/storage`, zero L2–L5 imports.
- [x] **Multi-Tenant Fail-Closed & Crypto**: `DirectCredentialGateway.Resolve` & `ReportEndpointFailure` require `tenant.Require(ctx)`; `DecryptSecret` enforces `crypto.SecretCipher` cross-tenant check (`ErrCrossTenantSecret`); `McpGrants.Open*` requires `tenant.Require(ctx)` and binds `companies[token]`; `McpDispatcher` restores tenant context from `CompanyOf(grant)`; zero host env fallback for tenant API keys.
- [x] **Infrastructure Isolation**: Zero `pgx`/`goose`; zero `os/exec` (`McpClient` Stdio uses `spi.ProcessLauncher`); zero raw `http.Client` (`McpGrants.SelfCheckAsync` & `McpClient` strictly use L0 `internal/infra/httpclient.Client` with explicit `Profile()` checks).
- [x] **PG17 Schema & Migrations**: N/A (zero DB tables/migrations).
- [x] **Resilience & Concurrency**: `SelfCheckAsync` registered on `lifecycle.BackgroundGroup`; `McpClient` enforces `ctx` deadline, `ClientMaxPages=20`, bounded 256-slot channels, `httpclient.ReadLimited`, deterministic `Kill()+Close()` on Stdio and stream close on SSE; lock-free I/O in `McpGrants`.
- [x] **API, MCP & Go Quality Gates**: `McpDispatcher` preserves `POST /mcp` JSON-RPC 2.0 protocol (`2024-11-05`), `401` empty body, `202` notification ack, and wraps all `*McpToolError` + known `apperror` domain errors as HTTP `200` `result.isError: true`; `gofmt`, `go vet`, `go build`, `go test -race ./...` (`arch_test` + `guard_test`), ≥ 80% coverage.

## Project Structure

### Documentation (this feature)

```text
specs/014-sa14-runtime-model-gateway-mcp-client/
├── spec.md                              # Feature specification (with 1A + 2A)
├── plan.md                              # This file
├── research.md                          # Java parity audit, StandIn HMAC & httpclient design notes
├── data-model.md                        # In-memory grant tables & ephemeral 0600 mount files
├── quickstart.md                        # Verification commands
├── checklists/
│   └── requirements.md                  # Spec quality checklist
├── contracts/
│   └── gateway-mcp-contracts.md         # Frozen Go contracts aligned with spec_14 §4 (incl. 2A)
└── tasks.md                             # Actionable TDD task breakdown (/speckit-tasks)
```

### Source Code (repository root)

```text
synapse-server/internal/runtime/
├── gateway/
│   ├── direct.go                        # CredentialResolver, DirectCredentialGateway (Resolve/ReportEndpointFailure/DecryptSecret)
│   ├── direct_test.go                   # Tenant fail-closed, 403 passthrough, failover, cross-tenant DecryptSecret
│   ├── failures.go                      # IsEndpointFailure, IsModelFailure (exact Java EndpointFailures parity)
│   ├── failures_test.go                 # All HTTP status regex, English/Chinese phrases, model-gone, negative cases
│   ├── env.go                           # EnvPolicy, EnvAssembler (ForClaude/ForCodex/SanitizeHostEnv/AuthHeaders)
│   └── env_test.go                      # Host secret stripping, allowlist retention, proxy/CA, Claude/Codex, AuthHeaders
└── mcp/
    ├── constants.go                     # ServerProtocolVersion, ClientProtocolVersion, ClientMaxPages, 10 tool lists, FilesHint
    ├── grants.go                        # GrantKind, Grant, SelfStatus, McpGrants (HMAC tokens, StandIn/Release, WorkspaceFile, SelfCheckAsync, WithServers, TokenIn, RequireDocAccess)
    ├── config_file.go                   # BuildTempConfigMount (0600), WriteTempMCPConfig (0600 + sync.Once cleanup)
    ├── grants_test.go                   # HMAC tamper rejection, closed-grant StandIn, symlink/sibling-prefix WorkspaceFile, 0600 config, BackgroundGroup SelfCheckAsync
    ├── provider.go                      # McpToolProvider interface
    ├── tools.go                         # McpToolResult, OKResult, McpToolError, NewToolError, ToolDef, PropField, Tool, Req, Opt, Props, Str, StrPtr, RequireArg, RequireOwner
    ├── dispatcher.go                    # McpDispatcher (HandleRPC, panic recovery, unified isError:true mapping)
    ├── dispatcher_test.go               # 401/202/initialize/ping/tools/list/tools/call, domain apperror -> isError:true, unknown error/panic -> -32603, McpTools builders
    ├── client.go                        # TrustPolicy, McpClient (NewMcpClient profile guard, Streamable HTTP, Legacy SSE, Stdio via ProcessLauncher)
    └── client_test.go                   # Profile guard, Streamable HTTP JSON/SSE/Session-Id/2-page cursor, Legacy SSE endpoint merge, Stdio early-exit & Kill+Close, Untrusted loopback block vs Trusted internal allow
```

**Structure Decision**: Direct 1:1 alignment with `spec_14` §2 Deliverables Table (6 deliverables across `internal/runtime/gateway` and `internal/runtime/mcp`), incorporating approved decisions `1A` and `2A`.

## Complexity Tracking

No constitution violations; table intentionally empty.
