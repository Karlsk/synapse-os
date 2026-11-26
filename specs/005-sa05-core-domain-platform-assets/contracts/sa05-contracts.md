# Frozen Contracts Reference: SA-05

Source of truth: [spec_05_core_domain_platform_assets_contracts.md](../../../docs/SuperAgent-Go/DDD/L1/spec_05_core_domain_platform_assets_contracts.md) `§4.1`–`§4.4`. All exported symbol names, field names, types, tags, and method signatures MUST match verbatim.

## 1. `internal/core/model`
- `platform.go`: `Company`, `QuotaOverrides`, `UserSession`, `UserSource` (`UserSourceLocal`/`Phone`/`SSO`/`WeChat`), `User` + `IsAdmin()`, `NoticeKind` (`Confirm`/`Action`/`Done`/`Notice`/`Track`), `NoticeState` (`Open`/`Done`/`Ignored`), `Notice`, `MaxTeamSegmentLen=64`, `MaxTeamDepth=8`, `NormalizeTeamPath`, `TeamAncestors`, `TeamWithin`.
- `provider.go`: `ProtocolAnthropic`/`OpenAI`/`Other`, `IntegrationKeyFeishu`/`DingTalk`, `ProviderAccessSpec`, `ProviderCatalogEntry` + `Installable()`, `ProviderStatus*`, `ModelProvider`, `InstallJobMaxLines=400`, `InstallJobSnapshot`, `CredSource*`, `CredStatus*`, `ProviderCredential`, `RunCredential` + `String()` + `GoString()`, `ConnectorKind`/`ConnectorKindMCP`, `ConnectorAuthMethod` (4 consts), `ConnectorTransport` (3 consts), `Connector`, `ConnectorCredentialCompanyOwner=""`, `ConnectorCredential`, `MCPServerSpec`.
- `assets.go`: `ProjectStatus` (2 consts), `ProjectItemKind` (3 consts), `Project`, `ProjectMember`, `WorkFileKind` (5 consts), `WorkFileKindOf`, `ParseWorkFileKind`, `WorkFileStorage*`, `WorkFileOrigin*`, `TagState*`, `MaxWorkFileTags=5`, `MaxWorkFileTagLen=20`, `WorkFile`, `CleanWorkFileTags`, `WorkFile.WithTags`/`WithContent`/`WithStorage`/`MarkDeleted`, `FileFolder`, `Skill`, `SkillDeletionStatus` (3 consts), `SkillDeletion`.
- `cost.go`: `ChoiceBy*` (6 consts), `TaskModelChoice` + `Refused()`/`WithSeq(int)`, `ModelPriceFact` + `Blended()`, `ModelPrice`, `ModelCandidate` + `Priced()`/`Blended()`, `UsageSource*` (8 consts), `TokenUsage`, `UsageContext`, `UsageRecord` + `Total()`, `ToolTime`, `TurnTiming` + `TotalMs()`.

## 2. `internal/core/store`
- `tx.go`: `TxManager`
- `platform_store.go`: `CompanyStore`, `SessionStore`, `UserStore`, `OrgStore`, `SystemSettingStore`, `NoticeStore`
- `provider_store.go`: `ConnectorStore`, `ConnectorCredentialStore`, `ModelProviderStore`, `ProviderCredentialStore`
- `assets_store.go`: `ProjectStore`, `ProjectItemStore`, `WorkFileStore`, `FileFolderStore`, `SkillStore`, `SkillDeletionStore`
- `cost_store.go`: `TaskModelChoiceStore`, `UsageStore`, `TurnTimingStore`

## 3. `internal/core/spi`
- `auth.go`: `AuthPrincipal`, `Credentials`, `Authenticator`
- `platform.go`: `OwnerTransferSummary`, `OwnerTransferHook`, `LicenseQuotaHook`
- `provider.go`: `ResolvedEndpoint` + `ToRunCredential()`, `ModelGateway`, `ModelCaller`, `ModelChecker`
- `assets.go`: `FileStore`, `type FileStorage = FileStore`, `FileStoreField`, `FileStoreProvider`, `ProjectAccess`
- `cost.go`: `ModelChoice`, `ModelRouter`, `UsageRecorder`

## 4. `internal/core/eventbus`
- `events_platform.go`: `CompanyStarted`, `IntegrationChanged`, `DefaultModelChanged`, `NoticeIgnored`
