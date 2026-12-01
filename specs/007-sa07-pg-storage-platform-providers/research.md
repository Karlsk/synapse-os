# Research & Java Audit Notes: SA-07

## 1. L0 `internal/infra/db` Export Verification
- `db.QuerierFromCtx(ctx context.Context, pool *pgxpool.Pool) db.Querier` (in `tx.go`) — exact match.
- `db.MapError(op string, err error) error` (in `errors.go`) — handles `23505` -> `Conflict`, `22001`/`22P02` -> `InvalidArgument`, `57014`/ctx errors passthrough.
- `db.MigrateUp(ctx, pool, fs, dir) ([]MigrationResult, error)`, `db.MigrateDownOne(ctx, pool, fs, dir) (*MigrationResult, error)`, `db.MigrateVersion(ctx, pool, fs, dir) (int64, error)` (in `migrate.go`).
- `db.NewTestSchemaDB(t, migrationsFS, dir) *db.DB` (in `harness.go`) — auto-skips when `TEST_POSTGRES_DSN` is unset.

## 2. Java JDBC Reference Audit (`superagent-storage/.../jdbc/`)
- Audited all 8 Java store implementations (`JdbcCompanyStore`, `AbstractJdbcUserStore`/`MysqlUserStore`, `AbstractJdbcOrgStore`, `AbstractJdbcSystemSettingStore`, `AbstractJdbcConnectorStore`, `AbstractJdbcConnectorCredentialStore`, `AbstractJdbcModelProviderStore`, `AbstractJdbcProviderCredentialStore`/`MysqlProviderCredentialStore`) and `TenantScopeGuardTest`.
- **Zero conflicts with `spec_07`**:
  - `UserStore`: `UPDATE` by `(company_id, id)` then `INSERT` on `RowsAffected == 0`; `FindByPhone("")` & `FindByExternalID("")` short-circuit after `s.company(ctx)` check; `ListUsers` `ORDER BY created_at ASC`.
  - `OrgStore`: `Manager`/`Managers` ignore empty manager strings; `SetManager` deletes when blank; `SetTeams` runs inside `s.tx.WithinTx`; `Teams` `ORDER BY team_path ASC`, `Memberships` `ORDER BY username ASC, team_path ASC`.
  - `ProviderCredentialStore`: default empty `source` -> `"console"` and empty `status` -> `"unknown"`; `List` filters `deleted = FALSE ORDER BY priority ASC, created_at ASC`; `Find` filters `deleted = FALSE`; `KnownKeyHashes` deliberately includes `deleted = TRUE` rows with `key_hash <> ''`; `Delete` uses atomic `UPDATE ... SET deleted = TRUE`.
  - `CompanyStore`: `List` `ORDER BY created_at ASC`; nullable quota fields (`*int`, `*int64`) preserve `nil` vs `0` vs positive values.
