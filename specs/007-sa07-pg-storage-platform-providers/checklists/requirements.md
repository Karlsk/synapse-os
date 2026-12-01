# Specification Quality Checklist: SA-07

- [x] All 8 Java JDBC reference stores (`JdbcCompanyStore`, `AbstractJdbc{User,Org,SystemSetting,Connector,ConnectorCredential,ModelProvider,ProviderCredential}Store`, `Mysql{User,ProviderCredential}Store`) and `TenantScopeGuardTest` audited with zero unresolved conflicts
- [x] Reconciled `spec_07` delegation to actual L0 `SA-02` `internal/infra/db` exports (`db.MigrateUp`, `db.MigrateDownOne`, `db.MigrateVersion`, `db.QuerierFromCtx`, `db.MapError`, `db.NewTestSchemaDB`) without modifying any `SA-02` contract
- [x] All FRs (FR-001..FR-007) and SCs (SC-001..SC-004) map 1:1 to `spec_07 §2`–`§9`
