package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/Karlsk/synapse-os/internal/core/model"
	"github.com/Karlsk/synapse-os/internal/core/store"
	"github.com/Karlsk/synapse-os/internal/infra/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	_ store.SystemSettingStore       = (*systemSettingStore)(nil)
	_ store.ConnectorStore           = (*connectorStore)(nil)
	_ store.ConnectorCredentialStore = (*connectorCredentialStore)(nil)
	_ store.ModelProviderStore       = (*modelProviderStore)(nil)
	_ store.ProviderCredentialStore  = (*providerCredentialStore)(nil)
)

// ==================== 5. SystemSettingStore [TENANT] ====================

type systemSettingStore struct {
	baseStore
}

// NewSystemSettingStore constructs a tenant-scoped PostgreSQL SystemSettingStore.
func NewSystemSettingStore(pool *pgxpool.Pool) store.SystemSettingStore {
	return &systemSettingStore{baseStore: baseStore{pool: pool}}
}

func (s *systemSettingStore) All(ctx context.Context) (map[string]string, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.q(ctx).Query(ctx, `
		SELECT setting_key, setting_value
		  FROM system_setting
		 WHERE company_id = $1
		 ORDER BY setting_key ASC`, cid,
	)
	if err != nil {
		return nil, db.MapError("system_setting.all", err)
	}
	defer rows.Close()

	out := make(map[string]string)
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, db.MapError("system_setting.all.scan", err)
		}
		out[k] = v
	}
	if err := rows.Err(); err != nil {
		return nil, db.MapError("system_setting.all.rows", err)
	}
	return out, nil
}

func (s *systemSettingStore) Put(ctx context.Context, key, value string) error {
	cid, err := s.company(ctx)
	if err != nil {
		return err
	}
	_, err = s.q(ctx).Exec(ctx, `
		INSERT INTO system_setting (company_id, setting_key, setting_value, updated_at)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (company_id, setting_key) DO UPDATE SET
			setting_value = EXCLUDED.setting_value,
			updated_at    = EXCLUDED.updated_at`,
		cid, key, value, utc(time.Now()),
	)
	return db.MapError("system_setting.put", err)
}

// ==================== 6. ConnectorStore [TENANT] ====================

type connectorStore struct {
	baseStore
}

// NewConnectorStore constructs a tenant-scoped PostgreSQL ConnectorStore.
func NewConnectorStore(pool *pgxpool.Pool) store.ConnectorStore {
	return &connectorStore{baseStore: baseStore{pool: pool}}
}

func (s *connectorStore) ListConnectors(ctx context.Context) ([]model.Connector, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.q(ctx).Query(ctx, `
		SELECT id, name, description, kind, auth_method, enabled,
		       transport, endpoint, token_env, created_at, updated_at
		  FROM connector
		 WHERE company_id = $1
		 ORDER BY created_at ASC`, cid,
	)
	if err != nil {
		return nil, db.MapError("connector.list", err)
	}
	defer rows.Close()

	out := make([]model.Connector, 0)
	for rows.Next() {
		c, err := scanConnector(rows)
		if err != nil {
			return nil, db.MapError("connector.list.scan", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, db.MapError("connector.list.rows", err)
	}
	return out, nil
}

func (s *connectorStore) FindConnector(ctx context.Context, id string) (*model.Connector, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	c, err := scanConnector(s.q(ctx).QueryRow(ctx, `
		SELECT id, name, description, kind, auth_method, enabled,
		       transport, endpoint, token_env, created_at, updated_at
		  FROM connector
		 WHERE company_id = $1 AND id = $2`, cid, id,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, db.MapError("connector.find", err)
	}
	return &c, nil
}

func (s *connectorStore) Save(ctx context.Context, c model.Connector) (*model.Connector, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	c.CreatedAt = utc(c.CreatedAt)
	c.UpdatedAt = utc(c.UpdatedAt)
	_, err = s.q(ctx).Exec(ctx, `
		INSERT INTO connector (
			company_id, id, name, description, kind, auth_method, enabled,
			transport, endpoint, token_env, created_at, updated_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
		ON CONFLICT (company_id, id) DO UPDATE SET
			name        = EXCLUDED.name,
			description = EXCLUDED.description,
			kind        = EXCLUDED.kind,
			auth_method = EXCLUDED.auth_method,
			enabled     = EXCLUDED.enabled,
			transport   = EXCLUDED.transport,
			endpoint    = EXCLUDED.endpoint,
			token_env   = EXCLUDED.token_env,
			updated_at  = EXCLUDED.updated_at`,
		cid, c.ID, c.Name, c.Description, string(c.Kind), string(c.AuthMethod),
		c.Enabled, string(c.Transport), c.Endpoint, c.TokenEnv, c.CreatedAt, c.UpdatedAt,
	)
	if err != nil {
		return nil, db.MapError("connector.save", err)
	}
	return &c, nil
}

func (s *connectorStore) Delete(ctx context.Context, id string) error {
	cid, err := s.company(ctx)
	if err != nil {
		return err
	}
	_, err = s.q(ctx).Exec(ctx, `DELETE FROM connector WHERE company_id = $1 AND id = $2`, cid, id)
	return db.MapError("connector.delete", err)
}

func scanConnector(row rowScanner) (model.Connector, error) {
	var c model.Connector
	var kind, authMethod, transport string
	err := row.Scan(
		&c.ID, &c.Name, &c.Description, &kind, &authMethod, &c.Enabled,
		&transport, &c.Endpoint, &c.TokenEnv, &c.CreatedAt, &c.UpdatedAt,
	)
	if err != nil {
		return model.Connector{}, err
	}
	c.Kind = model.ConnectorKind(kind)
	c.AuthMethod = model.ConnectorAuthMethod(authMethod)
	c.Transport = model.ConnectorTransport(transport)
	return c, nil
}

// ==================== 7. ConnectorCredentialStore [TENANT] ====================

type connectorCredentialStore struct {
	baseStore
}

// NewConnectorCredentialStore constructs a tenant-scoped PostgreSQL ConnectorCredentialStore.
func NewConnectorCredentialStore(pool *pgxpool.Pool) store.ConnectorCredentialStore {
	return &connectorCredentialStore{baseStore: baseStore{pool: pool}}
}

func (s *connectorCredentialStore) Find(ctx context.Context, connectorID, owner string) (*model.ConnectorCredential, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	var c model.ConnectorCredential
	err = s.q(ctx).QueryRow(ctx, `
		SELECT connector_id, owner, secret_cipher, account_label,
		       updated_at, refresh_cipher, expires_at
		  FROM connector_credential
		 WHERE company_id = $1 AND connector_id = $2 AND owner = $3`,
		cid, connectorID, owner,
	).Scan(
		&c.ConnectorID, &c.Owner, &c.SecretCipher, &c.AccountLabel,
		&c.UpdatedAt, &c.RefreshCipher, &c.ExpiresAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, db.MapError("connector_credential.find", err)
	}
	return &c, nil
}

func (s *connectorCredentialStore) List(ctx context.Context, connectorID string) ([]model.ConnectorCredential, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.q(ctx).Query(ctx, `
		SELECT connector_id, owner, secret_cipher, account_label,
		       updated_at, refresh_cipher, expires_at
		  FROM connector_credential
		 WHERE company_id = $1 AND connector_id = $2
		 ORDER BY owner ASC`, cid, connectorID,
	)
	if err != nil {
		return nil, db.MapError("connector_credential.list", err)
	}
	defer rows.Close()

	out := make([]model.ConnectorCredential, 0)
	for rows.Next() {
		var c model.ConnectorCredential
		if err := rows.Scan(
			&c.ConnectorID, &c.Owner, &c.SecretCipher, &c.AccountLabel,
			&c.UpdatedAt, &c.RefreshCipher, &c.ExpiresAt,
		); err != nil {
			return nil, db.MapError("connector_credential.list.scan", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, db.MapError("connector_credential.list.rows", err)
	}
	return out, nil
}

func (s *connectorCredentialStore) Save(ctx context.Context, c model.ConnectorCredential) (*model.ConnectorCredential, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	c.UpdatedAt = utc(c.UpdatedAt)
	c.ExpiresAt = utcPtr(c.ExpiresAt)
	_, err = s.q(ctx).Exec(ctx, `
		INSERT INTO connector_credential (
			company_id, connector_id, owner, secret_cipher, account_label,
			updated_at, refresh_cipher, expires_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
		ON CONFLICT (company_id, connector_id, owner) DO UPDATE SET
			secret_cipher  = EXCLUDED.secret_cipher,
			account_label  = EXCLUDED.account_label,
			updated_at     = EXCLUDED.updated_at,
			refresh_cipher = EXCLUDED.refresh_cipher,
			expires_at     = EXCLUDED.expires_at`,
		cid, c.ConnectorID, c.Owner, c.SecretCipher, c.AccountLabel,
		c.UpdatedAt, c.RefreshCipher, c.ExpiresAt,
	)
	if err != nil {
		return nil, db.MapError("connector_credential.save", err)
	}
	return &c, nil
}

func (s *connectorCredentialStore) Delete(ctx context.Context, connectorID, owner string) error {
	cid, err := s.company(ctx)
	if err != nil {
		return err
	}
	_, err = s.q(ctx).Exec(ctx,
		`DELETE FROM connector_credential WHERE company_id = $1 AND connector_id = $2 AND owner = $3`,
		cid, connectorID, owner,
	)
	return db.MapError("connector_credential.delete", err)
}

func (s *connectorCredentialStore) DeleteAll(ctx context.Context, connectorID string) error {
	cid, err := s.company(ctx)
	if err != nil {
		return err
	}
	_, err = s.q(ctx).Exec(ctx,
		`DELETE FROM connector_credential WHERE company_id = $1 AND connector_id = $2`,
		cid, connectorID,
	)
	return db.MapError("connector_credential.delete_all", err)
}

// ==================== 8. ModelProviderStore [TENANT] ====================

type modelProviderStore struct {
	baseStore
}

// NewModelProviderStore constructs a tenant-scoped PostgreSQL ModelProviderStore.
func NewModelProviderStore(pool *pgxpool.Pool) store.ModelProviderStore {
	return &modelProviderStore{baseStore: baseStore{pool: pool}}
}

func (s *modelProviderStore) List(ctx context.Context) ([]model.ModelProvider, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.q(ctx).Query(ctx, `
		SELECT id, provider_key, installed, can_infer, current_version, latest_version,
		       status, last_checked_at, models_json, models_error, models_checked_at,
		       created_at, updated_at
		  FROM model_provider
		 WHERE company_id = $1
		 ORDER BY created_at ASC`, cid,
	)
	if err != nil {
		return nil, db.MapError("model_provider.list", err)
	}
	defer rows.Close()

	out := make([]model.ModelProvider, 0)
	for rows.Next() {
		p, err := scanModelProvider(rows)
		if err != nil {
			return nil, db.MapError("model_provider.list.scan", err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, db.MapError("model_provider.list.rows", err)
	}
	return out, nil
}

func (s *modelProviderStore) FindByID(ctx context.Context, id string) (*model.ModelProvider, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	p, err := scanModelProvider(s.q(ctx).QueryRow(ctx, `
		SELECT id, provider_key, installed, can_infer, current_version, latest_version,
		       status, last_checked_at, models_json, models_error, models_checked_at,
		       created_at, updated_at
		  FROM model_provider
		 WHERE company_id = $1 AND id = $2`, cid, id,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, db.MapError("model_provider.find_by_id", err)
	}
	return &p, nil
}

func (s *modelProviderStore) FindByKey(ctx context.Context, providerKey string) (*model.ModelProvider, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	p, err := scanModelProvider(s.q(ctx).QueryRow(ctx, `
		SELECT id, provider_key, installed, can_infer, current_version, latest_version,
		       status, last_checked_at, models_json, models_error, models_checked_at,
		       created_at, updated_at
		  FROM model_provider
		 WHERE company_id = $1 AND provider_key = $2`, cid, providerKey,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, db.MapError("model_provider.find_by_key", err)
	}
	return &p, nil
}

func (s *modelProviderStore) Save(ctx context.Context, p model.ModelProvider) (*model.ModelProvider, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	p.CreatedAt = utc(p.CreatedAt)
	p.UpdatedAt = utc(p.UpdatedAt)
	p.LastCheckedAt = utcPtr(p.LastCheckedAt)
	p.ModelsCheckedAt = utcPtr(p.ModelsCheckedAt)
	p.ModelsJSON = nullableJSONB(p.ModelsJSON)

	_, err = s.q(ctx).Exec(ctx, `
		INSERT INTO model_provider (
			company_id, id, provider_key, installed, can_infer, current_version, latest_version,
			status, last_checked_at, models_json, models_error, models_checked_at,
			created_at, updated_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)
		ON CONFLICT (company_id, id) DO UPDATE SET
			provider_key      = EXCLUDED.provider_key,
			installed         = EXCLUDED.installed,
			can_infer         = EXCLUDED.can_infer,
			current_version   = EXCLUDED.current_version,
			latest_version    = EXCLUDED.latest_version,
			status            = EXCLUDED.status,
			last_checked_at   = EXCLUDED.last_checked_at,
			models_json       = EXCLUDED.models_json,
			models_error      = EXCLUDED.models_error,
			models_checked_at = EXCLUDED.models_checked_at,
			updated_at        = EXCLUDED.updated_at`,
		cid, p.ID, p.ProviderKey, p.Installed, p.CanInfer, p.CurrentVersion, p.LatestVersion,
		p.Status, p.LastCheckedAt, p.ModelsJSON, p.ModelsError, p.ModelsCheckedAt,
		p.CreatedAt, p.UpdatedAt,
	)
	if err != nil {
		return nil, db.MapError("model_provider.save", err)
	}
	return &p, nil
}

func (s *modelProviderStore) Delete(ctx context.Context, id string) error {
	cid, err := s.company(ctx)
	if err != nil {
		return err
	}
	_, err = s.q(ctx).Exec(ctx, `DELETE FROM model_provider WHERE company_id = $1 AND id = $2`, cid, id)
	return db.MapError("model_provider.delete", err)
}

func scanModelProvider(row rowScanner) (model.ModelProvider, error) {
	var p model.ModelProvider
	err := row.Scan(
		&p.ID, &p.ProviderKey, &p.Installed, &p.CanInfer, &p.CurrentVersion, &p.LatestVersion,
		&p.Status, &p.LastCheckedAt, &p.ModelsJSON, &p.ModelsError, &p.ModelsCheckedAt,
		&p.CreatedAt, &p.UpdatedAt,
	)
	return p, err
}

// ==================== 9. ProviderCredentialStore [TENANT] ====================

type providerCredentialStore struct {
	baseStore
}

// NewProviderCredentialStore constructs a tenant-scoped PostgreSQL ProviderCredentialStore.
func NewProviderCredentialStore(pool *pgxpool.Pool) store.ProviderCredentialStore {
	return &providerCredentialStore{baseStore: baseStore{pool: pool}}
}

func (s *providerCredentialStore) List(ctx context.Context, providerKey string) ([]model.ProviderCredential, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.q(ctx).Query(ctx, `
		SELECT id, provider_key, label, base_url, key_cipher, bearer, priority, enabled,
		       status, last_error, checked_at, deleted, created_at, updated_at, source, key_hash
		  FROM provider_credential
		 WHERE company_id = $1 AND provider_key = $2 AND deleted = FALSE
		 ORDER BY priority ASC, created_at ASC`, cid, providerKey,
	)
	if err != nil {
		return nil, db.MapError("provider_credential.list", err)
	}
	defer rows.Close()

	out := make([]model.ProviderCredential, 0)
	for rows.Next() {
		c, err := scanProviderCredential(rows)
		if err != nil {
			return nil, db.MapError("provider_credential.list.scan", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, db.MapError("provider_credential.list.rows", err)
	}
	return out, nil
}

func (s *providerCredentialStore) Find(ctx context.Context, id string) (*model.ProviderCredential, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	c, err := scanProviderCredential(s.q(ctx).QueryRow(ctx, `
		SELECT id, provider_key, label, base_url, key_cipher, bearer, priority, enabled,
		       status, last_error, checked_at, deleted, created_at, updated_at, source, key_hash
		  FROM provider_credential
		 WHERE company_id = $1 AND id = $2 AND deleted = FALSE`, cid, id,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, db.MapError("provider_credential.find", err)
	}
	return &c, nil
}

// KnownKeyHashes deliberately includes soft-deleted rows so previously deleted
// host-imported credentials are never re-imported automatically.
func (s *providerCredentialStore) KnownKeyHashes(ctx context.Context, providerKey string) (map[string]struct{}, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.q(ctx).Query(ctx, `
		SELECT key_hash
		  FROM provider_credential
		 WHERE company_id = $1 AND provider_key = $2 AND key_hash <> ''`,
		cid, providerKey,
	)
	if err != nil {
		return nil, db.MapError("provider_credential.known_key_hashes", err)
	}
	defer rows.Close()

	out := make(map[string]struct{})
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err != nil {
			return nil, db.MapError("provider_credential.known_key_hashes.scan", err)
		}
		out[h] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		return nil, db.MapError("provider_credential.known_key_hashes.rows", err)
	}
	return out, nil
}

func (s *providerCredentialStore) Save(ctx context.Context, c model.ProviderCredential) error {
	cid, err := s.company(ctx)
	if err != nil {
		return err
	}
	if c.Source == "" {
		c.Source = model.CredSourceConsole
	}
	if c.Status == "" {
		c.Status = model.CredStatusUnknown
	}
	_, err = s.q(ctx).Exec(ctx, `
		INSERT INTO provider_credential (
			company_id, id, provider_key, label, base_url, key_cipher, bearer, priority,
			enabled, status, last_error, checked_at, deleted, created_at, updated_at, source, key_hash
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,FALSE,$13,$14,$15,$16)
		ON CONFLICT (company_id, id) DO UPDATE SET
			provider_key = EXCLUDED.provider_key,
			label        = EXCLUDED.label,
			base_url     = EXCLUDED.base_url,
			key_cipher   = EXCLUDED.key_cipher,
			bearer       = EXCLUDED.bearer,
			priority     = EXCLUDED.priority,
			enabled      = EXCLUDED.enabled,
			status       = EXCLUDED.status,
			last_error   = EXCLUDED.last_error,
			checked_at   = EXCLUDED.checked_at,
			deleted      = FALSE,
			updated_at   = EXCLUDED.updated_at,
			source       = EXCLUDED.source,
			key_hash     = EXCLUDED.key_hash`,
		cid, c.ID, c.ProviderKey, c.Label, c.BaseURL, c.KeyCipher, c.Bearer, c.Priority,
		c.Enabled, c.Status, c.LastError, utcPtr(c.CheckedAt),
		utc(c.CreatedAt), utc(c.UpdatedAt), c.Source, c.KeyHash,
	)
	return db.MapError("provider_credential.save", err)
}

// Delete atomically soft-deletes a credential while preserving its key_hash.
func (s *providerCredentialStore) Delete(ctx context.Context, id string) error {
	cid, err := s.company(ctx)
	if err != nil {
		return err
	}
	_, err = s.q(ctx).Exec(ctx, `
		UPDATE provider_credential
		   SET deleted = TRUE, updated_at = $3
		 WHERE company_id = $1 AND id = $2 AND deleted = FALSE`,
		cid, id, utc(time.Now()),
	)
	return db.MapError("provider_credential.delete", err)
}

func scanProviderCredential(row rowScanner) (model.ProviderCredential, error) {
	var c model.ProviderCredential
	err := row.Scan(
		&c.ID, &c.ProviderKey, &c.Label, &c.BaseURL, &c.KeyCipher, &c.Bearer, &c.Priority, &c.Enabled,
		&c.Status, &c.LastError, &c.CheckedAt, &c.Deleted, &c.CreatedAt, &c.UpdatedAt, &c.Source, &c.KeyHash,
	)
	if err != nil {
		return model.ProviderCredential{}, err
	}
	if c.Source == "" {
		c.Source = model.CredSourceConsole
	}
	return c, nil
}
