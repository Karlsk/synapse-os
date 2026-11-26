# Feature Specification: SA-05 Core Domain Models, Store Interfaces, SPIs & Platform Events

**Feature Branch**: `005-sa05-core-domain-platform-assets`  
**Created**: 2026-11-26  
**Status**: Draft  
**Input**: `docs/SuperAgent-Go/DDD/L1/spec_05_core_domain_platform_assets_contracts.md` (`SA-05`, PR 05 — Platform governance, model providers & connectors, knowledge assets, and cost/usage contracts)

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Platform Governance Domain Models & Org Team Path Validation (Priority: P1)

Downstream platform services (`SA-15`–`SA-17`), authentication, and PG17 storage (`SA-07`, `SA-10`) require strongly typed, zero-driver domain entities for enterprise tenants (`Company`, `QuotaOverrides`), persistent server-side sessions (`UserSession`), provisioned accounts (`User`, `UserSource`), inbox notices (`Notice`, `NoticeKind`, `NoticeState`), and deterministic department path validation (`TeamPaths`).

**Why this priority**: Every tenant-scoped service and authentication flow depends on these platform primitives and Fail-Closed tenant/role semantics.

**Independent Test**: `cd synapse-server && go test -race -cover ./internal/core/model/...` validates `User.IsAdmin`, `TeamPaths` normalization/ancestor/containment rules, and enum constants without any database or HTTP runtime.

**Acceptance Scenarios**:

1. **Given** raw team path `" /研发//平台部/ "`, **When** `NormalizeTeamPath` is called, **Then** it returns `"研发/平台部"` with nil error.
2. **Given** invalid team paths (empty, 9 levels deep, 65-rune segment, leading dot `.secret`, `›`, `\`, or control chars `\x00`/`\n`), **When** `NormalizeTeamPath` is called, **Then** it returns `apperror.InvalidArg` (`invalid_argument`).
3. **Given** `"a/b/c"`, **When** `TeamAncestors` and `TeamWithin` are invoked, **Then** `TeamAncestors` returns `["a/b/c", "a/b", "a"]`, `TeamWithin("a/b", "a")` is `true`, and `TeamWithin("ab", "a")` is `false`.
4. **Given** a `User` with roles `["USER", "ADMIN"]` vs `["USER"]`, **When** `IsAdmin()` is called, **Then** it returns `true` and `false` respectively.

---

### User Story 2 - Provider, Credential Redaction, Integration & Connector Models (Priority: P1)

Provider management (`SA-18`–`SA-20`), runtime launchers, and MCP connector pools require typed provider catalog entries, install job snapshots, multi-key credentials, MCP server specs, and leak-proof temporary runtime credentials (`RunCredential`).

**Why this priority**: Secret redaction (`RunCredential`) and V1 commercial integration scope (`feishu`, `dingtalk` only) are non-negotiable security and product red lines.

**Independent Test**: Unit tests in `internal/core/model/provider_test.go` verify `RunCredential.String()` / `GoString()` never expose `APIKey`, `ProviderCatalogEntry.Installable()` reflects `InstallCommand`, and integration keys exclude legacy SaaS presets.

**Acceptance Scenarios**:

1. **Given** a `RunCredential` containing a real `APIKey`, **When** formatted via `String()`, `GoString()`, `%v`, `%+v`, or `%#v`, **Then** the output contains `apiKey=<redacted>` and never contains the secret plaintext.
2. **Given** a `ProviderCatalogEntry` with empty vs non-empty `InstallCommand`, **When** `Installable()` is called, **Then** it returns `false` and `true` respectively.
3. **Given** V1 commercial integration constants, **When** inspecting exported integration keys, **Then** only `feishu` and `dingtalk` exist (no GitHub/Gitee/Notion/Confluence).

---

### User Story 3 - Knowledge Asset Models & Unicode-Safe File Tagging (Priority: P2)

Asset services (`SA-21`–`SA-23`) and PG17 storage (`SA-08`) require typed models for collaborative projects (`Project`, `ProjectMember`, `ProjectItemKind`), work files (`WorkFile`, `WorkFileKind`, `FileFolder`), reusable skills (`Skill`, `SkillDeletion`), file extension classification, and CJK-safe tag sanitization.

**Why this priority**: Protects Chinese/Unicode tags against byte-splitting corruption and guarantees immutable update helpers for work files across storage migrations.

**Independent Test**: Unit tests in `internal/core/model/assets_test.go` verify `WorkFileKindOf`, `ParseWorkFileKind`, `CleanWorkFileTags`, and `WorkFile.With*` / `MarkDeleted`.

**Acceptance Scenarios**:

1. **Given** filenames ending in `.md`, `.pdf`, `.xlsx`, `.png`, `.webp`, `.mp4`, unknown extensions, or no extension, **When** `WorkFileKindOf` is called, **Then** it classifies them into `document`, `image`, `video`, or `other` accurately.
2. **Given** raw tags containing `#`, mixed English/Chinese punctuation (`，`, `;`, `；`, whitespace), >20 Chinese characters, case-insensitive duplicates, and >5 entries, **When** `CleanWorkFileTags` is called, **Then** it strips `#`, normalizes separators, truncates safely at 20 Unicode runes without corrupting UTF-8, deduplicates case-insensitively, and caps at 5 tags.
3. **Given** a `WorkFile`, **When** `WithTags`, `WithContent`, `WithStorage`, or `MarkDeleted` is invoked, **Then** a new updated value is returned without mutating the receiver.

---

### User Story 4 - Exact Decimal Cost Models, 19 Store Ports, 9 SPIs & Platform Events (Priority: P1)

Cost routing/billing (`SA-24`–`SA-25`), PG17 storage (`SA-07`, `SA-08`, `SA-10`), and cross-layer modules require exact decimal pricing/usage models, `TxManager` + 19 database Store interfaces, 9 cross-module/Phase-2 SPI groups, and 4 platform domain events compatible with `SA-04`'s generic `eventbus.Bus`.

**Why this priority**: Freezes the exact compile-time contracts consumed by all downstream L1–L5 PRs (`SA-06`–`SA-42`) while enforcing zero upper-layer, zero DB-driver, and zero Redis imports.

**Independent Test**: `go test -race -cover ./internal/core/... ./internal` verifies exact decimal calculations (`ModelPriceFact.Blended`, `ModelCandidate.Blended`, `UsageRecord.Total`, `TaskModelChoice.Refused`, `TurnTiming.TotalMs`), SPI contract roundtrips (`ResolvedEndpoint.ToRunCredential`, `FileStorage = FileStore`, `eventbus` pub/sub), and `internal/arch_test.go` full green.

**Acceptance Scenarios**:

1. **Given** `ModelPriceFact{Input: 3.00, Output: 15.00}`, **When** `Blended()` is called, **Then** it returns exact decimal `6.00` (`(3*Input + Output) / 4`), while unpriced `ModelCandidate.Blended()` returns `(0, false)`.
2. **Given** `TaskModelChoice{By: ChoiceByFixed, Model: ""}`, **When** `Refused()` is called, **Then** it returns `true`; when `By: ChoiceByDefault`, it returns `false`.
3. **Given** `UsageRecord` and `TurnTiming`, **When** `Total()` and `TotalMs()` are called, **Then** `Total()` sums `Input + CacheRead + CacheWrite + Output` (excluding sub-buckets `Reasoning`/`CacheWrite1h`) and `TotalMs()` returns `FinishedAt.Sub(StartedAt).Milliseconds()`.
4. **Given** `ResolvedEndpoint` (both nil and non-nil), `FileStorage = FileStore` alias, and the 4 platform events (`CompanyStarted`, `IntegrationChanged`, `DefaultModelChanged`, `NoticeIgnored`), **When** tested with `SA-04` `eventbus.Bus`, **Then** nil converts safely without panic, `FileStorage` and `FileStore` are compile-time identical, and all 4 events roundtrip cleanly.

---

### Edge Cases

- `NormalizeTeamPath` with only slashes (`"///"`) or whitespace segments must fail with `apperror.InvalidArg`.
- `TeamAncestors("")` must return empty/nil slice without infinite loop; `TeamWithin("ab", "a")` must return `false`.
- `CleanWorkFileTags(nil)` or tags that become empty after stripping `#` / separators must not emit empty strings.
- `WorkFileKindOf("file.")` (trailing dot) or `WorkFileKindOf("README")` (no dot) must return `WorkFileOther`.
- `ResolvedEndpoint(nil).ToRunCredential()` must return `nil` without panicking.
- All packages under `internal/core/{model,store,spi,eventbus}` must pass `internal/arch_test.go` with zero `pgx`/`database/sql`/`gin`/`os/exec`/Redis imports.

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: `internal/core/model` MUST define platform entities (`Company`, `QuotaOverrides`, `UserSession`, `User`, `UserSource`, `Notice`, `NoticeKind`, `NoticeState`), `User.IsAdmin()`, and `TeamPaths` functions (`NormalizeTeamPath`, `TeamAncestors`, `TeamWithin`) matching `spec_05 §4.1A` and `§5.1`.
- **FR-002**: `internal/core/model` MUST define provider, install snapshot, credential, integration (`feishu`/`dingtalk` only), and connector models (`ProviderAccessSpec`, `ProviderCatalogEntry`, `ModelProvider`, `InstallJobSnapshot`, `ProviderCredential`, `RunCredential`, `Connector`, `ConnectorKind`, `ConnectorAuthMethod`, `ConnectorTransport`, `ConnectorCredential`, `MCPServerSpec`) with `RunCredential.String()` and `GoString()` strictly redacting `APIKey`.
- **FR-003**: `internal/core/model` MUST define knowledge asset models (`Project`, `ProjectStatus`, `ProjectItemKind`, `ProjectMember`, `WorkFile`, `WorkFileKind`, `FileFolder`, `Skill`, `SkillDeletion`, `SkillDeletionStatus`) with `WorkFileKindOf`, `ParseWorkFileKind`, UTF-8 rune-safe `CleanWorkFileTags`, and immutable `WorkFile` helpers (`WithTags`, `WithContent`, `WithStorage`, `MarkDeleted`).
- **FR-004**: `internal/core/model` MUST define cost/routing/usage/timing models (`TaskModelChoice`, `ModelPriceFact`, `ModelPrice`, `ModelCandidate`, `TokenUsage`, `UsageContext`, `UsageRecord`, `ToolTime`, `TurnTiming`) using `github.com/shopspring/decimal` for monetary fields (`NUMERIC(16,6)` compatible) and exact helper methods (`Refused`, `WithSeq`, `Blended`, `Priced`, `Total`, `TotalMs`).
- **FR-005**: `internal/core/store` MUST define `TxManager` (matching `internal/infra/db.TxManager`) and all 19 database Store interfaces (`CompanyStore`, `SessionStore`, `UserStore`, `OrgStore`, `SystemSettingStore`, `NoticeStore`, `ConnectorStore`, `ConnectorCredentialStore`, `ModelProviderStore`, `ProviderCredentialStore`, `ProjectStore`, `ProjectItemStore`, `WorkFileStore`, `FileFolderStore`, `SkillStore`, `SkillDeletionStore`, `TaskModelChoiceStore`, `UsageStore`, `TurnTimingStore`) matching `spec_05 §4.1B` and compatible 100% with `SA-07`/`SA-08`/`SA-10`.
- **FR-006**: `internal/core/spi` MUST define all 9 SPI groups (`Authenticator` + `AuthPrincipal`/`Credentials`, `OwnerTransferHook` + `OwnerTransferSummary`, `LicenseQuotaHook`, `ModelGateway` + `ResolvedEndpoint`, `ModelCaller`, `ModelChecker`, `FileStore`/`FileStorage` + `FileStoreField`/`FileStoreProvider`, `ProjectAccess`, `ModelRouter` + `ModelChoice`, `UsageRecorder`) matching `spec_05 §4.1C`.
- **FR-007**: `internal/core/eventbus/events_platform.go` MUST define the 4 platform/cost domain event structs (`CompanyStarted`, `IntegrationChanged`, `DefaultModelChanged`, `NoticeIgnored`) matching `spec_05 §4.1D`.
- **FR-008**: All contracts MUST remain strictly self-contained with zero references to `SA-06` types, zero deprecated fields (`*.tier` on entities, `character_key`, `tracked_json`, `MaterialPrompt`), zero public self-registration constants, zero Redis dependencies/abstractions, and zero DB/HTTP/exec driver imports.

### Explicit Non-Goals (Out of Scope)

- Agent, Chat, Runtime, Task, Automation, Inbox, EventSource, and SuperAgent models/Stores/SPIs/events (deferred to `SA-06`).
- PostgreSQL 17 DDL migrations and concrete Store implementations (deferred to `SA-07`–`SA-10`).
- HTTP DTOs and Gin route registrations (deferred to L5 `SA-38`–`SA-40`).

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: `cd synapse-server && gofmt -l .` produces zero output, `go vet ./...` zero warnings, `go build ./...` succeeds cleanly.
- **SC-002**: `go test -race -cover ./internal/core/... ./internal` passes 100% including `internal/arch_test.go`, with statement coverage ≥ 85% across newly added testable packages (`internal/core/model`, `internal/core/spi`).
- **SC-003**: All 8 deliverables in `spec_05 §2`, all 19 Store interfaces + `TxManager`, all 9 SPI groups, and all 4 platform events match `spec_05 §4.1` verbatim with zero signature drift against `spec_07`/`spec_08`.
- **SC-004**: Full regression `go test -race ./...` passes across all L0 + SA-05 packages with zero Redis/ClickHouse/GORM dependencies.
