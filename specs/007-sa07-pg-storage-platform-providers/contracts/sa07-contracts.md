# Frozen Contracts Reference: SA-07 (`internal/storage/postgres`)

Source of truth: [spec_07_pg_storage_platform_providers.md](../../../docs/SuperAgent-Go/DDD/L1/spec_07_pg_storage_platform_providers.md) `§3`–`§5`.

## Exported Symbols
- `var MigrationsFS embed.FS` (`//go:embed migrations/*.sql`)
- `func Migrate(ctx context.Context, pool *pgxpool.Pool) error`
- `func MigrateDown(ctx context.Context, pool *pgxpool.Pool) error`
- `func MigrateDownOne(ctx context.Context, pool *pgxpool.Pool) error`
- `func NewCompanyStore(pool *pgxpool.Pool) store.CompanyStore`
- `func NewSessionStore(pool *pgxpool.Pool) store.SessionStore`
- `func NewUserStore(pool *pgxpool.Pool) store.UserStore`
- `func NewOrgStore(pool *pgxpool.Pool, tx store.TxManager) store.OrgStore`
- `func NewSystemSettingStore(pool *pgxpool.Pool) store.SystemSettingStore`
- `func NewConnectorStore(pool *pgxpool.Pool) store.ConnectorStore`
- `func NewConnectorCredentialStore(pool *pgxpool.Pool) store.ConnectorCredentialStore`
- `func NewModelProviderStore(pool *pgxpool.Pool) store.ModelProviderStore`
- `func NewProviderCredentialStore(pool *pgxpool.Pool) store.ProviderCredentialStore`
