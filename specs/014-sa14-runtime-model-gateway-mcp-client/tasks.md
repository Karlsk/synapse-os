# Tasks: SA-14 Runtime ModelGateway & MCP Client

**Input**: Design documents from `/specs/014-sa14-runtime-model-gateway-mcp-client/`  
**Prerequisites**: `plan.md`, `spec.md`, `research.md`, `data-model.md`, `contracts/gateway-mcp-contracts.md`  
**PR Spec**: `docs/SuperAgent-Go/DDD/L1/spec_14_runtime_model_gateway_mcp_client.md` (with approved decisions `1A + 2A`)

**Organization**: Strict TDD (`RED -> GREEN -> REFACTOR`) grouped by User Story and mapped 1:1 to `spec_14` §2 Deliverables, §6 TDD Checklist, and §8 Test Checklist.

## Phase 1: Setup & Directory Readiness

- [x] T001 Create `synapse-server/internal/runtime/gateway/` and `synapse-server/internal/runtime/mcp/` directories

---

## Phase 2: User Story 1 - Model Credential Gateway, Failure Classification & Host Env Sanitization (Priority: P1) 🎯 MVP

**Goal**: Deliver `DirectCredentialGateway`, `CredentialResolver`, `IsEndpointFailure`/`IsModelFailure`, and `EnvAssembler` (`ForClaude`/`ForCodex`/`SanitizeHostEnv`/`AuthHeaders`).

**Independent Test**: `cd synapse-server && go test -race -cover -count=1 ./internal/runtime/gateway/...`

### Tests for User Story 1 (TDD RED FIRST) ⚠️

- [x] T002 [P] [US1] Write failing unit tests in `synapse-server/internal/runtime/gateway/failures_test.go` covering: HTTP status regex (`API Error: 429`, `HTTP 401`, `status 503`, `code 529`), English/Chinese phrases (`额度`, `余额不足`, `欠费`, `无法连接`, `econnrefused`, `failed to authenticate`), `IsModelFailure` (`model not found`, `404`, `模型不存在`), and non-endpoint negative cases (tool/syntax/bad-request errors returning `false`)
- [x] T003 [P] [US1] Write failing unit tests in `synapse-server/internal/runtime/gateway/direct_test.go` covering: missing tenant Fail-Closed (`tenant.ErrMissingTenant`), `403 Forbidden` passthrough with zero host env fallback, `Resolve` returning `ProxyMode: false`, `ReportEndpointFailure` skipping non-endpoint errors and switching on 429/401 errors, and `DecryptSecret` enforcing cross-tenant rejection (`crypto.ErrCrossTenantSecret`)
- [x] T004 [P] [US1] Write failing unit tests in `synapse-server/internal/runtime/gateway/env_test.go` covering: `SanitizeHostEnv` stripping `SECRET_KEY`/`DATABASE_URL`/`PGPASSWORD`/`SUPER_ADMIN_TOKEN`/`AWS_SECRET_ACCESS_KEY`/`FEISHU_APP_SECRET`/`ANTHROPIC_API_KEY`/`OPENAI_API_KEY`/`CODEX_API_KEY` while preserving allowlisted keys (`PATH`, `HOME`, `LC_*`, `XDG_*`), `ForClaude` (Bearer vs API key + `ANTHROPIC_BASE_URL` + strip list + proxy/CA), `ForCodex` (`CODEX_API_KEY` + strip list + proxy/CA), and `AuthHeaders` (Bearer vs `x-api-key`)

### Implementation for User Story 1 (TDD GREEN + REFACTOR)

- [x] T005 [P] [US1] Implement `IsEndpointFailure` and `IsModelFailure` in `synapse-server/internal/runtime/gateway/failures.go`
- [x] T006 [P] [US1] Implement `CredentialResolver` and `DirectCredentialGateway` (`NewDirectCredentialGateway`, `Resolve`, `ReportEndpointFailure`, `DecryptSecret`, compile-time `var _ spi.ModelGateway`) in `synapse-server/internal/runtime/gateway/direct.go`
- [x] T007 [P] [US1] Implement `EnvPolicy` and `EnvAssembler` (`NewEnvAssembler`, `ForClaude`, `ForCodex`, `SanitizeHostEnv`, `AuthHeaders`) in `synapse-server/internal/runtime/gateway/env.go`
- [x] T008 [US1] Verify US1 gate: `cd synapse-server && go build ./... && go test -race -cover -count=1 ./internal/runtime/gateway/...`

**Checkpoint**: `internal/runtime/gateway` compiles, passes `-race` with ≥ 80% coverage, and has zero imports of `internal/platform` or `internal/storage`.

---

## Phase 3: User Story 2 - Built-In MCP Grants, Temp Config Mounting & Protocol Dispatcher (Priority: P1)

**Goal**: Deliver `McpGrants` (HMAC tokens, `StandIn`/`Release`, `WorkspaceFile`, `0600` temp config files, `BackgroundGroup` `SelfCheckAsync`, built-in tool constants + `FilesHint`), `McpToolProvider`/`McpTools` (2A), and `McpDispatcher` (unified `isError: true` fix).

**Independent Test**: `cd synapse-server && go test -race -cover -count=1 -run 'Test(McpGrants|Grants|TempMCP|SelfCheck|McpDispatcher|McpTools)' ./internal/runtime/mcp/...`

### Tests & Implementation: McpGrants, Constants & Config Files (Spec §6 T2)

- [x] T009 [US2] Write failing unit tests in `synapse-server/internal/runtime/mcp/grants_test.go` covering: 10 tool allowlist counts & `FilesHint`, `OpenChat`/`OpenTask`/`OpenSuper` Fail-Closed tenant check, `<48-hex>.<16-hex>` HMAC tamper rejection in `Find`, `StandIn`/`Release` (including after original standing grant was closed), `CompanyOf`, `RequireDocAccess` (CHAT/TASK allow, SUPER background deny, SUPER read allow vs write deny), `WorkspaceFile` (regular file pass, missing file, dir, external symlink escape, `/ws-evil/a.txt` sibling-prefix escape), `McpConfig`/`WithServers`/`TokenIn`, `BuildTempConfigMount`/`WriteTempMCPConfig` (`0600` perm + idempotent cleanup), and `SelfCheckAsync` via `lifecycle.BackgroundGroup` + `httptest.Server` (`ok` & `error` states with deterministic probe grant close)
- [x] T010 [P] [US2] Implement protocol constants, 10 built-in tool allowlists, and verbatim `FilesHint` in `synapse-server/internal/runtime/mcp/constants.go`
- [x] T011 [P] [US2] Implement `BuildTempConfigMount` and `WriteTempMCPConfig` (`0600` + `sync.Once` cleanup) in `synapse-server/internal/runtime/mcp/config_file.go`
- [x] T012 [US2] Implement `GrantKind`, `Grant`, `SelfStatus`, `McpGrants`, `WithServers`, `TokenIn`, and `RequireDocAccess` in `synapse-server/internal/runtime/mcp/grants.go`

### Tests & Implementation: McpToolProvider, McpTools (2A) & McpDispatcher (Spec §6 T3)

- [x] T013 [US2] Write failing unit tests in `synapse-server/internal/runtime/mcp/dispatcher_test.go` covering: `McpTools` builders & arg/owner helpers (`Tool`, `Props`, `Req`, `Opt`, `Str`, `StrPtr`, `RequireArg`, `RequireOwner`), `HandleRPC` (`401` missing/bad Bearer, `-32700` bad JSON, `202` notification without `id` / `id: null`, `initialize` `"2024-11-05"`, `ping`, `tools/list` kind filtering, `tools/call` OK result, unknown method `-32601`, unknown tool `isError: true`, `*McpToolError` & `apperror.{InvalidArg,NotFound,Forbidden,Conflict,Busy}` -> HTTP 200 `isError: true` + `"错误：..."`, unknown error & provider panic -> `-32603` + redacted log)
- [x] T014 [P] [US2] Implement `McpToolProvider` interface in `synapse-server/internal/runtime/mcp/provider.go`
- [x] T015 [P] [US2] Implement `McpToolResult`, `OKResult`, `McpToolError`, `NewToolError`, `ToolDef`, and approved `2A` `McpTools` helpers (`PropField`, `Tool`, `Req`, `Opt`, `Props`, `Str`, `StrPtr`, `RequireArg`, `RequireOwner`) in `synapse-server/internal/runtime/mcp/tools.go`
- [x] T016 [US2] Implement `McpDispatcher` (`NewMcpDispatcher`, `HandleRPC`, panic recovery, unified `isToolFacingError` mapping) in `synapse-server/internal/runtime/mcp/dispatcher.go`
- [x] T017 [US2] Verify US2 gate: `cd synapse-server && go build ./... && go test -race -cover -count=1 ./internal/runtime/mcp/...`

**Checkpoint**: `McpGrants`, `McpTools`, and `McpDispatcher` pass all tests under `-race`.

---

## Phase 4: User Story 3 - Multi-Transport External McpClient with Egress Isolation (Priority: P2)

**Goal**: Deliver `McpClient` (`TrustUntrusted` / `TrustInternalAdmin`) supporting Streamable HTTP, Legacy HTTP+SSE, and Stdio over L0 `httpclient` and `spi.ProcessLauncher`.

**Independent Test**: `cd synapse-server && go test -race -cover -count=1 -run 'TestMcpClient' ./internal/runtime/mcp/...`

### Tests for User Story 3 (TDD RED FIRST) ⚠️

- [x] T018 [US3] Write failing unit tests in `synapse-server/internal/runtime/mcp/client_test.go` covering: `NewMcpClient` profile mismatch rejection (`InvalidArg`), Streamable HTTP (`Mcp-Session-Id` propagation, JSON & SSE response branches, 2-page `nextCursor` pagination, HTTP 401/403 Chinese error), Legacy SSE (`event: endpoint` relative merge, `event: message` id correlation, clean stream close), Stdio via Fake `spi.ProcessLauncher` (`tools/list` success, early process exit `"MCP 服务启动后就退出了（退出码 <code>）"`, timeout `"MCP 服务没有及时响应"`, deterministic `Kill()+Close()`), and egress isolation (`TrustUntrusted` blocking `127.0.0.1` with `apperror.ErrEgressDenied` vs `TrustInternalAdmin` succeeding)

### Implementation for User Story 3 (TDD GREEN + REFACTOR)

- [x] T019 [US3] Implement `TrustPolicy`, `McpClient`, `NewMcpClient`, and `ListTools` (Streamable HTTP, Legacy SSE, Stdio) in `synapse-server/internal/runtime/mcp/client.go`
- [x] T020 [US3] Verify US3 gate: `cd synapse-server && go test -race -cover -count=1 ./internal/runtime/mcp/...`

**Checkpoint**: All 3 user stories are independently implemented and passing under `-race`.

---

## Phase 5: Polish, Full Verification Gates & Doc Sync

- [x] T021 Run full hard gates in `synapse-server/`: `gofmt -l .`, `go vet ./...`, `go build ./...`, `go test -race -count=1 ./...` (including `internal/arch_test.go` and `internal/infra/config` `config_test.go`), and `go test -race -cover -count=1 ./internal/runtime/gateway/... ./internal/runtime/mcp/...` (both ≥ 80% coverage)
- [x] T022 Audit security & architecture red lines: zero `os/exec` in `gateway`/`mcp`, zero raw `http.Client`, zero Redis, zero `internal/platform` / `internal/storage` imports, `0600` temp config files, `EvalSymlinks` + `filepath.Rel` in `WorkspaceFile`, redacted logs
- [x] T023 Sync documentation per `spec_14` §7 (with `1A` + `2A`): update `docs/SuperAgent-Go/03_核心抽象与插件化引擎_Runtime_MCP与ModelGateway.md` §1.3 & §3 (`EnvAssembler` + `McpClient` dual-trust policy), confirm `configs/config.example.yaml` `mcp.self_url` (no `SA-01` schema changes), and update `docs/SuperAgent-Go/DDD/README.md` (`SA-14` → `已实施（待提交）`)
