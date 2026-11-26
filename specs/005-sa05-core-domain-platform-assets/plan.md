# Implementation Plan: SA-05 Core Domain Models, Store Interfaces, SPIs & Platform Events

**Branch**: `005-sa05-core-domain-platform-assets` | **Date**: 2026-11-26 | **Spec**: [spec.md](./spec.md)  
**Input**: Frozen PR Spec `docs/SuperAgent-Go/DDD/L1/spec_05_core_domain_platform_assets_contracts.md` (`SA-05`)

## Summary

Freeze the first half of Synapse-OS's zero-driver core domain contract layer (`internal/core/{model,store,spi,eventbus}`) covering **Platform Governance**, **Model Providers & Connectors**, **Knowledge Assets**, and **Cost Routing / Token Usage / Turn Timing**. Deliver 4 domain model files with pure domain algorithms (`TeamPaths`, `RunCredential` redaction, `WorkFileKindOf`/`CleanWorkFileTags`, `decimal` pricing/usage helpers), `TxManager` + 19 database Store interfaces (aligned 100% with `SA-07`/`SA-08`/`SA-10`), 9 cross-module / Phase-2 SPI groups, 4 platform domain event structs, and comprehensive TDD unit tests verified under `go test -race -cover` and `internal/arch_test.go`.

## Technical Context

- **Language & Module**: Go `1.26.1` (`synapse-server/`, `module github.com/Karlsk/synapse-os`, `CGO_ENABLED=0`)
- **Dependencies**: Go standard library + `github.com/shopspring/decimal v1.6.0` (already pinned in `synapse-server/go.mod`) + internal L0 packages (`internal/core/apperror`, `internal/core/eventbus`)
- **Prohibited Imports**: `pgx/v5`, `goose/v3`, `database/sql`, `gin-gonic/gin`, `os/exec`, any Redis/ClickHouse/GORM driver, any upper-layer package (L1–L5)
- **Architectural Layer**: L0 (`layerOfTopPkg["core"] = 0` in `internal/arch_test.go`; sequenced in L1 wave because it depends on `SA-01` `apperror` and `SA-04` `eventbus`/`arch_test.go`)
- **Testing & Coverage Gate**: Table-driven `*_test.go` with `t.Parallel()`, `-race`, statement coverage ≥ 85% across `internal/core/model` and `internal/core/spi`, plus `internal/arch_test.go` full green

## Constitution Check

*GATE: Verified against `.specify/memory/constitution.md` v1.0.1.*

1. **Principle I (Enterprise-First & V1 Scope)**: PASS — Zero Redis, zero ClickHouse, zero public self-registration, integration keys strictly scoped to `feishu`/`dingtalk`, zero legacy presets/deprecated columns.
2. **Principle II (Strict L0–L6 Unidirectional Layering & Same-Layer Isolation)**: PASS — `internal/core/{model,store,spi,eventbus}` live at L0, providing the exact inversion ports (`store.*`, `spi.*`, `eventbus.*`) that prevent L1–L5 sibling imports. Enforced by `internal/arch_test.go`.
3. **Principle III (Fail-Closed Multi-Tenant & Secret Redaction)**: PASS — All 17 tenant Stores omit `companyID` params (forcing `tenant.Require(ctx)` in PG implementations); `RunCredential.String()` & `GoString()` always redact `APIKey`.
4. **Principle IV (Infrastructure Isolation)**: PASS — Zero `pgx`, `database/sql`, `gin`, `os/exec`, or `net/http` client usage anywhere in `internal/core/{model,store,spi}`.
5. **Principle V (PG17 Schema Discipline)**: PASS — `time.Time` UTC, `*decimal.Decimal` (`NUMERIC(16,6)`), `[]byte` (`JSONB`), zero physical FKs, `UserSession` persisted in PG17.
6. **Principle VI (Resilience & Bounded Concurrency)**: PASS — Pure value objects/interfaces; `InstallJobMaxLines = 400`, `MaxWorkFileTags = 5`, `MaxWorkFileTagLen = 20`, `MaxTeamDepth = 8`, `MaxTeamSegmentLen = 64`.
7. **Principle VII (API Fidelity, Go Style & Verification Discipline)**: PASS — Idiomatic Go naming (`ID`, `URL`, `CLI`, `MCP`, `JSON`, `USD`), no `I`/`Impl` interface affixes, `ctx` first param on all Store/SPI methods, TDD unit tests with `-race` and ≥ 85% coverage.

## Project Structure

### Documentation (this feature)

```text
specs/005-sa05-core-domain-platform-assets/
├── plan.md
├── research.md
├── data-model.md
├── quickstart.md
├── contracts/
│   └── sa05-contracts.md
├── checklists/
│   └── requirements.md
└── tasks.md
```

### Source Code (`synapse-server/`)

```text
synapse-server/internal/core/
├── model/
│   ├── platform.go         # Company, QuotaOverrides, UserSession, User, Notice, TeamPaths
│   ├── platform_test.go
│   ├── provider.go         # ProviderCatalogEntry, ModelProvider, InstallJobSnapshot, ProviderCredential, RunCredential, Connector*, MCPServerSpec
│   ├── provider_test.go
│   ├── assets.go           # Project, ProjectMember, WorkFile, WorkFileKind, FileFolder, Skill, SkillDeletion + CleanWorkFileTags/WorkFileKindOf
│   ├── assets_test.go
│   ├── cost.go             # TaskModelChoice, ModelPriceFact, ModelPrice, ModelCandidate, TokenUsage, UsageContext, UsageRecord, ToolTime, TurnTiming
│   └── cost_test.go
├── store/
│   ├── tx.go               # TxManager (identical signature to internal/infra/db.TxManager)
│   ├── platform_store.go   # CompanyStore, SessionStore, UserStore, OrgStore, SystemSettingStore, NoticeStore
│   ├── provider_store.go   # ConnectorStore, ConnectorCredentialStore, ModelProviderStore, ProviderCredentialStore
│   ├── assets_store.go     # ProjectStore, ProjectItemStore, WorkFileStore, FileFolderStore, SkillStore, SkillDeletionStore
│   └── cost_store.go       # TaskModelChoiceStore, UsageStore, TurnTimingStore
├── spi/
│   ├── auth.go             # AuthPrincipal, Credentials, Authenticator
│   ├── platform.go         # OwnerTransferSummary, OwnerTransferHook, LicenseQuotaHook
│   ├── provider.go         # ResolvedEndpoint, ModelGateway, ModelCaller, ModelChecker
│   ├── assets.go           # FileStore, FileStorage alias, FileStoreField, FileStoreProvider, ProjectAccess
│   ├── cost.go             # ModelChoice, ModelRouter, UsageRecorder
│   └── platform_assets_test.go
└── eventbus/
    └── events_platform.go  # CompanyStarted, IntegrationChanged, DefaultModelChanged, NoticeIgnored
```

## Complexity Tracking

No Constitution violations or deviations. All symbols and package placements adhere 100% to `spec_05` and Constitution v1.0.1.
