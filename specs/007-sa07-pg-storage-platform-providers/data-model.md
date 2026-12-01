# Data Model & PG17 Table Mapping: SA-07

## 10 Tables Across 2 Embedded Migrations

### `00001_platform_core.sql` (6 Tables: 2 Global + 4 Tenant)
1. `company` [GLOBAL] — PK `(id)`
2. `user_session` [GLOBAL, V1 new] — PK `(id)`, `idx_user_session_expires`, `idx_user_session_user`
3. `app_user` [TENANT] — PK `(company_id, id)`, `uq_app_user_username (company_id, username)`, partial `idx_app_user_phone`, `idx_app_user_external`
4. `user_manager` [TENANT] — PK `(company_id, username)`
5. `user_team` [TENANT] — PK `(company_id, username, team_path)`, `idx_user_team_path`
6. `system_setting` [TENANT] — PK `(company_id, setting_key)`

### `00002_providers_connectors.sql` (4 Tables: All Tenant)
7. `connector` [TENANT] — PK `(company_id, id)`
8. `connector_credential` [TENANT] — PK `(company_id, connector_id, owner)`
9. `model_provider` [TENANT] — PK `(company_id, id)`, `uq_model_provider_key (company_id, provider_key)`, `models_json JSONB`
10. `provider_credential` [TENANT] — PK `(company_id, id)`, `idx_provider_credential_lookup (company_id, provider_key, deleted, priority)`
