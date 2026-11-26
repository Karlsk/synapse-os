# Data Model & Store Inventory: SA-05

## 1. Domain Entities (`internal/core/model`)

| File | Entities, Enums & Value Objects | Key Helpers / Invariants |
|---|---|---|
| `platform.go` | `Company`, `QuotaOverrides`, `UserSession`, `UserSource` (`LOCAL`/`PHONE`/`SSO`/`WECHAT`), `User`, `NoticeKind` (`CONFIRM`/`ACTION`/`DONE`/`NOTICE`/`TRACK`), `NoticeState` (`OPEN`/`DONE`/`IGNORED`), `Notice` | `User.IsAdmin()`, `NormalizeTeamPath`, `TeamAncestors`, `TeamWithin` (`MaxTeamSegmentLen=64`, `MaxTeamDepth=8`) |
| `provider.go` | `Protocol*`, `IntegrationKeyFeishu`/`DingTalk`, `ProviderAccessSpec`, `ProviderCatalogEntry`, `ProviderStatus*`, `ModelProvider`, `InstallJobSnapshot` (`InstallJobMaxLines=400`), `CredSource*`/`CredStatus*`, `ProviderCredential`, `RunCredential`, `ConnectorKind`, `ConnectorAuthMethod`, `ConnectorTransport`, `Connector`, `ConnectorCredential`, `MCPServerSpec` | `ProviderCatalogEntry.Installable()`, `RunCredential.String()` & `GoString()` (redacted `APIKey`) |
| `assets.go` | `ProjectStatus`, `ProjectItemKind`, `Project`, `ProjectMember`, `WorkFileKind`, `WorkFile`, `FileFolder`, `Skill`, `SkillDeletionStatus`, `SkillDeletion` | `WorkFileKindOf`, `ParseWorkFileKind`, `CleanWorkFileTags` (rune-safe 20 chars, max 5, dedup), `WorkFile.WithTags`/`WithContent`/`WithStorage`/`MarkDeleted` |
| `cost.go` | `ChoiceBy*`, `TaskModelChoice`, `ModelPriceFact`, `ModelPrice`, `ModelCandidate`, `UsageSource*`, `TokenUsage`, `UsageContext`, `UsageRecord`, `ToolTime`, `TurnTiming` | `TaskModelChoice.Refused`/`WithSeq`, `ModelPriceFact.Blended` (`(3*In+Out)/4`), `ModelCandidate.Priced`/`Blended`, `UsageRecord.Total`, `TurnTiming.TotalMs` |

## 2. Store Conservation Ledger (19 Stores + `TxManager`)

- **Global Stores (2)**: `CompanyStore`, `SessionStore`
- **Tenant Stores (17)**: `UserStore`, `OrgStore`, `SystemSettingStore`, `NoticeStore`, `ConnectorStore`, `ConnectorCredentialStore`, `ModelProviderStore`, `ProviderCredentialStore`, `ProjectStore`, `ProjectItemStore`, `WorkFileStore`, `FileFolderStore`, `SkillStore`, `SkillDeletionStore`, `TaskModelChoiceStore`, `UsageStore`, `TurnTimingStore`
- **Transaction Port**: `TxManager` (`WithinTx`, `WithinReadOnlyTx`)
