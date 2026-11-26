# Tasks: SA-05 Core Domain Models, Store Interfaces, SPIs & Platform Events

**Input**: Design documents from `/specs/005-sa05-core-domain-platform-assets/` and frozen PR Spec `docs/SuperAgent-Go/DDD/L1/spec_05_core_domain_platform_assets_contracts.md`

**Prerequisites**: `plan.md` (required), `spec.md` (required), `research.md`, `data-model.md`, `contracts/sa05-contracts.md`, `quickstart.md`

**Tests**: TDD is MANDATORY per PR Spec `§6` & `§8` — write `*_test.go` first (RED) before production implementations (GREEN), then verify under `-race -cover` (≥ 85% coverage) and `internal/arch_test.go`.

**Organization**: Grouped by user story (`US1`–`US4`) matching PR Spec `§2` deliverables and `§6` TDD granularity (`T1`–`T8`).

## Path Conventions

- Backend module root: `synapse-server/` (`module github.com/Karlsk/synapse-os`, Go `1.26.1`)
- Target L0 contract packages: `synapse-server/internal/core/{model,store,spi,eventbus}/`

---

## Phase 1: Setup (Shared Infrastructure)

**Purpose**: Verify pinned dependencies and package directory skeleton (maps to PR Spec `§6 T1`)

- [X] T001 Verify `synapse-server/go.mod` pins `github.com/shopspring/decimal` with zero Redis/ClickHouse/GORM entries, and confirm directory skeleton `synapse-server/internal/core/{model,store,spi,eventbus}/`

---

## Phase 2: User Story 1 - Platform Governance Models & TeamPaths (Priority: P1) 🎯 MVP

**Goal**: Deliver `internal/core/model/platform.go` covering `Company`, `QuotaOverrides`, `UserSession`, `User`/`UserSource`/`IsAdmin`, `Notice`/`NoticeKind`/`NoticeState`, and `TeamPaths` (`NormalizeTeamPath`, `TeamAncestors`, `TeamWithin`) (maps to PR Spec `§2 #1`, `§6 T2`, `§8 #1,#2`).

### Tests for User Story 1 (TDD RED First) ⚠️

- [X] T002 [P] [US1] Write TDD RED unit tests covering `TeamPaths` (`NormalizeTeamPath` valid/invalid cases returning `apperror.CodeInvalidArgument`, `TeamAncestors`, `TeamWithin`), `User.IsAdmin`, `QuotaOverrides`, `UserSession`, and `UserSource`/`NoticeKind`/`NoticeState` constants in `synapse-server/internal/core/model/platform_test.go`

### Implementation for User Story 1 (GREEN → REFACTOR)

- [X] T003 [US1] Implement `Company`, `QuotaOverrides`, `UserSession`, `UserSource`, `User`, `User.IsAdmin`, `NoticeKind`, `NoticeState`, `Notice`, `MaxTeamSegmentLen`, `MaxTeamDepth`, `NormalizeTeamPath`, `TeamAncestors`, and `TeamWithin` in `synapse-server/internal/core/model/platform.go`

---

## Phase 3: User Story 2 - Provider, Credential Redaction, Integration & Connector Models (Priority: P1)

**Goal**: Deliver `internal/core/model/provider.go` covering provider catalog specs, `ModelProvider`, `InstallJobSnapshot`, `ProviderCredential`, redacted `RunCredential` (`String`/`GoString`), V1 integration keys (`feishu`/`dingtalk`), and MCP connector models (maps to PR Spec `§2 #2`, `§6 T3`, `§8 #3`).

### Tests for User Story 2 (TDD RED First) ⚠️

- [X] T004 [P] [US2] Write TDD RED unit tests covering `RunCredential.String()` & `GoString()` secret redaction (`%v`/`%+v`/`%#v` never leak `APIKey`), `ProviderCatalogEntry.Installable()`, V1 integration constants (`feishu`/`dingtalk` only), and connector/credential constants in `synapse-server/internal/core/model/provider_test.go`

### Implementation for User Story 2 (GREEN → REFACTOR)

- [X] T005 [US2] Implement `Protocol*`, `IntegrationKeyFeishu`, `IntegrationKeyDingTalk`, `ProviderAccessSpec`, `ProviderCatalogEntry`, `ProviderStatus*`, `ModelProvider`, `InstallJobMaxLines`, `InstallJobSnapshot`, `CredSource*`/`CredStatus*`, `ProviderCredential`, `RunCredential` (`String` + `GoString`), `ConnectorKind`, `ConnectorAuthMethod`, `ConnectorTransport`, `Connector`, `ConnectorCredentialCompanyOwner`, `ConnectorCredential`, and `MCPServerSpec` in `synapse-server/internal/core/model/provider.go`

---

## Phase 4: User Story 3 - Knowledge Asset Models & Unicode-Safe File Tagging (Priority: P2)

**Goal**: Deliver `internal/core/model/assets.go` covering `Project`, `ProjectMember`, `WorkFile`/`WorkFileKind`, `FileFolder`, `Skill`, `SkillDeletion`, extension classification, UTF-8 rune-safe `CleanWorkFileTags`, and immutable `WorkFile` update helpers (maps to PR Spec `§2 #3`, `§6 T4`, `§8 #4`).

### Tests for User Story 3 (TDD RED First) ⚠️

- [X] T006 [P] [US3] Write TDD RED unit tests covering `WorkFileKindOf` (all extensions + unknown/no-ext/trailing-dot), `ParseWorkFileKind`, `CleanWorkFileTags` (strip `#`, CJK/ASCII punctuation normalization, 20-rune Chinese-safe truncation, case-insensitive dedup, max 5 cap), and immutable `WorkFile.WithTags`/`WithContent`/`WithStorage`/`MarkDeleted` in `synapse-server/internal/core/model/assets_test.go`

### Implementation for User Story 3 (GREEN → REFACTOR)

- [X] T007 [US3] Implement `ProjectStatus`, `ProjectItemKind`, `Project`, `ProjectMember`, `WorkFileKind`, `WorkFileKindOf`, `ParseWorkFileKind`, `WorkFile` constants & struct, `CleanWorkFileTags`, `WorkFile.WithTags`/`WithContent`/`WithStorage`/`MarkDeleted`, `FileFolder`, `Skill`, `SkillDeletionStatus`, and `SkillDeletion` in `synapse-server/internal/core/model/assets.go`

---

## Phase 5: User Story 4 - Exact Decimal Cost Models, 19 Store Ports, 9 SPIs & Platform Events (Priority: P1)

**Goal**: Deliver `internal/core/model/cost.go`, `internal/core/store/` (`TxManager` + 19 Store interfaces), `internal/core/spi/` (9 SPI groups), and `internal/core/eventbus/events_platform.go` (4 platform events) with full contract & reflection tests (maps to PR Spec `§2 #4–#8`, `§6 T5–T7`, `§8 #5–#7`).

### Tests for User Story 4 (TDD RED First) ⚠️

- [X] T008 [P] [US4] Write TDD RED unit tests covering `ModelPriceFact.Blended` exact decimal `(3*In+Out)/4`, `ModelCandidate.Priced`/`Blended`, `TaskModelChoice.Refused`/`WithSeq`, `UsageRecord.Total`, `TurnTiming.TotalMs`, and reflection checks confirming zero deprecated entity fields in `synapse-server/internal/core/model/cost_test.go`
- [X] T009 [P] [US4] Write TDD RED unit tests covering `ResolvedEndpoint.ToRunCredential()` (nil-safe + field copy), compile-time equivalence `FileStorage = FileStore`, `TxManager` signature parity with `internal/infra/db.TxManager`, and synchronous/asynchronous `eventbus.Bus` roundtrips for `CompanyStarted`/`IntegrationChanged`/`DefaultModelChanged`/`NoticeIgnored` in `synapse-server/internal/core/spi/platform_assets_test.go`

### Implementation for User Story 4 (GREEN → REFACTOR)

- [X] T010 [P] [US4] Implement `ChoiceBy*`, `TaskModelChoice` (`Refused`, `WithSeq`), `ModelPriceFact` (`Blended`), `ModelPrice`, `ModelCandidate` (`Priced`, `Blended`), `UsageSource*`, `TokenUsage`, `UsageContext`, `UsageRecord` (`Total`), `ToolTime`, and `TurnTiming` (`TotalMs`) in `synapse-server/internal/core/model/cost.go`
- [X] T011 [P] [US4] Implement `TxManager` and all 19 database Store interfaces verbatim from `spec_05 §4.1B` across `synapse-server/internal/core/store/{tx,platform_store,provider_store,assets_store,cost_store}.go`
- [X] T012 [P] [US4] Implement all 9 SPI groups verbatim from `spec_05 §4.1C` across `synapse-server/internal/core/spi/{auth,platform,provider,assets,cost}.go`
- [X] T013 [P] [US4] Implement the 4 platform/cost domain events (`CompanyStarted`, `IntegrationChanged`, `DefaultModelChanged`, `NoticeIgnored`) in `synapse-server/internal/core/eventbus/events_platform.go`

---

## Phase 6: Polish, Documentation Sync & Verification Gates

**Purpose**: Complete PR Spec `§7` documentation sync and `§6 T8` / `§9` acceptance gates

- [X] T014 [P] Update `docs/SuperAgent-Go/01_Go工程架构_目录结构与核心底座设计.md` §1 directory tree (`domain/` → `model/`) per `spec_05 §7`
- [X] T015 [P] Update `synapse-server/README.md` with `internal/core/{model,store,spi}` package map clarifying `SA-05` vs `SA-06` contract boundaries per `spec_05 §7`
- [X] T016 [P] Update `docs/SuperAgent-Go/DDD/README.md` implementation board row for `SA-05` to `已实施（待提交）` per `spec_05 §7`
- [X] T017 Run all hard quality gates in `synapse-server/`: `gofmt -l .` (zero output), `go vet ./...`, `go build ./...`, `go test -race -count=1 -cover ./internal/core/model/... ./internal/core/spi/... ./internal/core/store/... ./internal/core/eventbus/...` (verify ≥ 85% coverage), `go test -race -v -count=1 ./internal` (`arch_test.go`), and `go test -race -count=1 ./...` (full regression)
