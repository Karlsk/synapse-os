package postgres

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/Karlsk/synapse-os/internal/core/model"
	"github.com/Karlsk/synapse-os/internal/core/store"
	"github.com/Karlsk/synapse-os/internal/infra/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	_ store.CompanyStore = (*companyStore)(nil)
	_ store.SessionStore = (*sessionStore)(nil)
	_ store.UserStore    = (*userStore)(nil)
	_ store.OrgStore     = (*orgStore)(nil)
)

// ==================== 1. CompanyStore [GLOBAL] ====================

type companyStore struct {
	baseStore
}

// NewCompanyStore constructs a PostgreSQL-backed global CompanyStore.
func NewCompanyStore(pool *pgxpool.Pool) store.CompanyStore {
	return &companyStore{baseStore: baseStore{pool: pool}}
}

func (s *companyStore) List(ctx context.Context) ([]model.Company, error) {
	rows, err := s.q(ctx).Query(ctx, `
		SELECT id, name, enabled, data_key_cipher, max_users, max_running_tasks,
		       monthly_tokens, created_at, updated_at
		  FROM company
		 ORDER BY created_at ASC`)
	if err != nil {
		return nil, db.MapError("company.list", err)
	}
	defer rows.Close()

	out := make([]model.Company, 0)
	for rows.Next() {
		var c model.Company
		if err := rows.Scan(
			&c.ID, &c.Name, &c.Enabled, &c.DataKeyCipher,
			&c.MaxUsers, &c.MaxRunningTasks, &c.MonthlyTokens,
			&c.CreatedAt, &c.UpdatedAt,
		); err != nil {
			return nil, db.MapError("company.list.scan", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, db.MapError("company.list.rows", err)
	}
	return out, nil
}

func (s *companyStore) Find(ctx context.Context, id string) (*model.Company, error) {
	var c model.Company
	err := s.q(ctx).QueryRow(ctx, `
		SELECT id, name, enabled, data_key_cipher, max_users, max_running_tasks,
		       monthly_tokens, created_at, updated_at
		  FROM company
		 WHERE id = $1`, id,
	).Scan(
		&c.ID, &c.Name, &c.Enabled, &c.DataKeyCipher,
		&c.MaxUsers, &c.MaxRunningTasks, &c.MonthlyTokens,
		&c.CreatedAt, &c.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, db.MapError("company.find", err)
	}
	return &c, nil
}

func (s *companyStore) Save(ctx context.Context, c model.Company) (*model.Company, error) {
	c.CreatedAt = utc(c.CreatedAt)
	c.UpdatedAt = utc(c.UpdatedAt)
	_, err := s.q(ctx).Exec(ctx, `
		INSERT INTO company (
			id, name, enabled, data_key_cipher, max_users, max_running_tasks,
			monthly_tokens, created_at, updated_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)
		ON CONFLICT (id) DO UPDATE SET
			name              = EXCLUDED.name,
			enabled           = EXCLUDED.enabled,
			data_key_cipher   = EXCLUDED.data_key_cipher,
			max_users         = EXCLUDED.max_users,
			max_running_tasks = EXCLUDED.max_running_tasks,
			monthly_tokens    = EXCLUDED.monthly_tokens,
			updated_at        = EXCLUDED.updated_at`,
		c.ID, c.Name, c.Enabled, c.DataKeyCipher,
		c.MaxUsers, c.MaxRunningTasks, c.MonthlyTokens,
		c.CreatedAt, c.UpdatedAt,
	)
	if err != nil {
		return nil, db.MapError("company.save", err)
	}
	return &c, nil
}

// ==================== 2. SessionStore [GLOBAL] ====================

type sessionStore struct {
	baseStore
}

// NewSessionStore constructs a PostgreSQL-backed global SessionStore.
func NewSessionStore(pool *pgxpool.Pool) store.SessionStore {
	return &sessionStore{baseStore: baseStore{pool: pool}}
}

func (s *sessionStore) Create(ctx context.Context, sess model.UserSession) error {
	_, err := s.q(ctx).Exec(ctx, `
		INSERT INTO user_session (
			id, company_id, user_id, password_ok, expires_at, created_at, updated_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7)`,
		sess.ID, sess.CompanyID, sess.UserID, sess.PasswordOK,
		utc(sess.ExpiresAt), utc(sess.CreatedAt), utc(sess.UpdatedAt),
	)
	return db.MapError("session.create", err)
}

func (s *sessionStore) Find(ctx context.Context, id string) (*model.UserSession, error) {
	if id == "" {
		return nil, nil
	}
	var out model.UserSession
	err := s.q(ctx).QueryRow(ctx, `
		SELECT id, company_id, user_id, password_ok, expires_at, created_at, updated_at
		  FROM user_session
		 WHERE id = $1 AND expires_at > NOW()`, id,
	).Scan(
		&out.ID, &out.CompanyID, &out.UserID, &out.PasswordOK,
		&out.ExpiresAt, &out.CreatedAt, &out.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, db.MapError("session.find", err)
	}
	return &out, nil
}

func (s *sessionStore) Touch(ctx context.Context, id string, passwordOK bool, expiresAt time.Time) error {
	_, err := s.q(ctx).Exec(ctx, `
		UPDATE user_session
		   SET password_ok = $2, expires_at = $3, updated_at = $4
		 WHERE id = $1`,
		id, passwordOK, utc(expiresAt), utc(time.Now()),
	)
	return db.MapError("session.touch", err)
}

func (s *sessionStore) Delete(ctx context.Context, id string) error {
	_, err := s.q(ctx).Exec(ctx, `DELETE FROM user_session WHERE id = $1`, id)
	return db.MapError("session.delete", err)
}

func (s *sessionStore) DeleteByUser(ctx context.Context, companyID, userID string) error {
	_, err := s.q(ctx).Exec(ctx,
		`DELETE FROM user_session WHERE company_id = $1 AND user_id = $2`,
		companyID, userID,
	)
	return db.MapError("session.delete_by_user", err)
}

func (s *sessionStore) DeleteExpired(ctx context.Context, now time.Time) (int64, error) {
	if now.IsZero() {
		return 0, nil
	}
	tag, err := s.q(ctx).Exec(ctx, `DELETE FROM user_session WHERE expires_at < $1`, utcExact(now))
	if err != nil {
		return 0, db.MapError("session.delete_expired", err)
	}
	return tag.RowsAffected(), nil
}

// ==================== 3. UserStore [TENANT] ====================

type userStore struct {
	baseStore
}

// NewUserStore constructs a tenant-scoped PostgreSQL UserStore.
func NewUserStore(pool *pgxpool.Pool) store.UserStore {
	return &userStore{baseStore: baseStore{pool: pool}}
}

func (s *userStore) ListUsers(ctx context.Context) ([]model.User, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.q(ctx).Query(ctx, `
		SELECT id, username, display_name, roles, enabled, password_hash,
		       phone, external_id, source, created_at, updated_at, must_change_password
		  FROM app_user
		 WHERE company_id = $1
		 ORDER BY created_at ASC`, cid,
	)
	if err != nil {
		return nil, db.MapError("user.list", err)
	}
	defer rows.Close()

	out := make([]model.User, 0)
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, db.MapError("user.list.scan", err)
		}
		out = append(out, u)
	}
	if err := rows.Err(); err != nil {
		return nil, db.MapError("user.list.rows", err)
	}
	return out, nil
}

func (s *userStore) FindByID(ctx context.Context, id string) (*model.User, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	return s.findOne(ctx, "user.find_by_id", `
		SELECT id, username, display_name, roles, enabled, password_hash,
		       phone, external_id, source, created_at, updated_at, must_change_password
		  FROM app_user
		 WHERE company_id = $1 AND id = $2`, cid, id)
}

func (s *userStore) FindByUsername(ctx context.Context, username string) (*model.User, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	return s.findOne(ctx, "user.find_by_username", `
		SELECT id, username, display_name, roles, enabled, password_hash,
		       phone, external_id, source, created_at, updated_at, must_change_password
		  FROM app_user
		 WHERE company_id = $1 AND username = $2`, cid, username)
}

func (s *userStore) FindByPhone(ctx context.Context, phone string) (*model.User, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	if phone == "" {
		return nil, nil
	}
	return s.findOne(ctx, "user.find_by_phone", `
		SELECT id, username, display_name, roles, enabled, password_hash,
		       phone, external_id, source, created_at, updated_at, must_change_password
		  FROM app_user
		 WHERE company_id = $1 AND phone <> '' AND phone = $2`, cid, phone)
}

func (s *userStore) FindByExternalID(ctx context.Context, externalID string) (*model.User, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	if externalID == "" {
		return nil, nil
	}
	return s.findOne(ctx, "user.find_by_external_id", `
		SELECT id, username, display_name, roles, enabled, password_hash,
		       phone, external_id, source, created_at, updated_at, must_change_password
		  FROM app_user
		 WHERE company_id = $1 AND external_id <> '' AND external_id = $2`, cid, externalID)
}

func (s *userStore) findOne(ctx context.Context, op, query, cid, arg string) (*model.User, error) {
	u, err := scanUser(s.q(ctx).QueryRow(ctx, query, cid, arg))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, db.MapError(op, err)
	}
	return &u, nil
}

// Save atomically upserts by (company_id, id) only.
// Never uses ON CONFLICT (company_id, username) so duplicate usernames fail with Conflict (23505).
func (s *userStore) Save(ctx context.Context, u model.User) (*model.User, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	u.CreatedAt = utc(u.CreatedAt)
	u.UpdatedAt = utc(u.UpdatedAt)
	rolesCSV := joinCSV(u.Roles)

	_, err = s.q(ctx).Exec(ctx, `
		INSERT INTO app_user (
			company_id, id, username, display_name, roles, enabled,
			password_hash, phone, external_id, source, created_at, updated_at, must_change_password
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)
		ON CONFLICT (company_id, id) DO UPDATE SET
			username             = EXCLUDED.username,
			display_name         = EXCLUDED.display_name,
			roles                = EXCLUDED.roles,
			enabled              = EXCLUDED.enabled,
			password_hash        = EXCLUDED.password_hash,
			phone                = EXCLUDED.phone,
			external_id          = EXCLUDED.external_id,
			source               = EXCLUDED.source,
			updated_at           = EXCLUDED.updated_at,
			must_change_password = EXCLUDED.must_change_password`,
		cid, u.ID, u.Username, u.DisplayName, rolesCSV, u.Enabled,
		u.PasswordHash, u.Phone, u.ExternalID, string(u.Source),
		u.CreatedAt, u.UpdatedAt, u.MustChangePassword,
	)
	if err != nil {
		return nil, db.MapError("user.save", err)
	}
	return &u, nil
}

func (s *userStore) Delete(ctx context.Context, id string) error {
	cid, err := s.company(ctx)
	if err != nil {
		return err
	}
	_, err = s.q(ctx).Exec(ctx, `DELETE FROM app_user WHERE company_id = $1 AND id = $2`, cid, id)
	return db.MapError("user.delete", err)
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanUser(row rowScanner) (model.User, error) {
	var u model.User
	var rolesCSV, source string
	err := row.Scan(
		&u.ID, &u.Username, &u.DisplayName, &rolesCSV, &u.Enabled, &u.PasswordHash,
		&u.Phone, &u.ExternalID, &source, &u.CreatedAt, &u.UpdatedAt, &u.MustChangePassword,
	)
	if err != nil {
		return model.User{}, err
	}
	u.Roles = splitCSV(rolesCSV)
	u.Source = model.UserSource(source)
	return u, nil
}

// ==================== 4. OrgStore [TENANT] ====================

type orgStore struct {
	baseStore
	tx store.TxManager
}

// NewOrgStore constructs a tenant-scoped PostgreSQL OrgStore reusing L0 TxManager.
func NewOrgStore(pool *pgxpool.Pool, tx store.TxManager) store.OrgStore {
	return &orgStore{baseStore: baseStore{pool: pool}, tx: tx}
}

func (s *orgStore) Manager(ctx context.Context, userID string) (string, bool, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return "", false, err
	}
	var mgr string
	err = s.q(ctx).QueryRow(ctx,
		`SELECT manager FROM user_manager WHERE company_id = $1 AND username = $2`,
		cid, userID,
	).Scan(&mgr)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, db.MapError("org.manager", err)
	}
	if mgr == "" {
		return "", false, nil
	}
	return mgr, true, nil
}

func (s *orgStore) Managers(ctx context.Context) (map[string]string, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.q(ctx).Query(ctx,
		`SELECT username, manager FROM user_manager WHERE company_id = $1`, cid)
	if err != nil {
		return nil, db.MapError("org.managers", err)
	}
	defer rows.Close()

	out := make(map[string]string)
	for rows.Next() {
		var u, m string
		if err := rows.Scan(&u, &m); err != nil {
			return nil, db.MapError("org.managers.scan", err)
		}
		if m != "" {
			out[u] = m
		}
	}
	if err := rows.Err(); err != nil {
		return nil, db.MapError("org.managers.rows", err)
	}
	return out, nil
}

func (s *orgStore) SetManager(ctx context.Context, userID, managerID string) error {
	cid, err := s.company(ctx)
	if err != nil {
		return err
	}
	if strings.TrimSpace(managerID) == "" {
		_, err = s.q(ctx).Exec(ctx,
			`DELETE FROM user_manager WHERE company_id = $1 AND username = $2`,
			cid, userID,
		)
		return db.MapError("org.clear_manager", err)
	}
	_, err = s.q(ctx).Exec(ctx, `
		INSERT INTO user_manager (company_id, username, manager, updated_at)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (company_id, username) DO UPDATE SET
			manager    = EXCLUDED.manager,
			updated_at = EXCLUDED.updated_at`,
		cid, userID, managerID, utc(time.Now()),
	)
	return db.MapError("org.set_manager", err)
}

func (s *orgStore) Teams(ctx context.Context, userID string) ([]string, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.q(ctx).Query(ctx,
		`SELECT team_path FROM user_team WHERE company_id = $1 AND username = $2 ORDER BY team_path ASC`,
		cid, userID,
	)
	if err != nil {
		return nil, db.MapError("org.teams", err)
	}
	defer rows.Close()

	out := make([]string, 0)
	for rows.Next() {
		var tp string
		if err := rows.Scan(&tp); err != nil {
			return nil, db.MapError("org.teams.scan", err)
		}
		out = append(out, tp)
	}
	if err := rows.Err(); err != nil {
		return nil, db.MapError("org.teams.rows", err)
	}
	return out, nil
}

func (s *orgStore) Memberships(ctx context.Context) (map[string][]string, error) {
	cid, err := s.company(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.q(ctx).Query(ctx,
		`SELECT username, team_path FROM user_team WHERE company_id = $1 ORDER BY username ASC, team_path ASC`,
		cid,
	)
	if err != nil {
		return nil, db.MapError("org.memberships", err)
	}
	defer rows.Close()

	out := make(map[string][]string)
	for rows.Next() {
		var u, tp string
		if err := rows.Scan(&u, &tp); err != nil {
			return nil, db.MapError("org.memberships.scan", err)
		}
		out[u] = append(out[u], tp)
	}
	if err := rows.Err(); err != nil {
		return nil, db.MapError("org.memberships.rows", err)
	}
	return out, nil
}

func (s *orgStore) SetTeams(ctx context.Context, userID string, teams []string) error {
	cid, err := s.company(ctx)
	if err != nil {
		return err
	}
	replace := func(txCtx context.Context) error {
		q := s.q(txCtx)
		if _, err := q.Exec(txCtx,
			`DELETE FROM user_team WHERE company_id = $1 AND username = $2`,
			cid, userID,
		); err != nil {
			return db.MapError("org.clear_teams", err)
		}
		for _, tp := range teams {
			if tp == "" {
				continue
			}
			if _, err := q.Exec(txCtx, `
				INSERT INTO user_team (company_id, username, team_path)
				VALUES ($1, $2, $3)
				ON CONFLICT (company_id, username, team_path) DO NOTHING`,
				cid, userID, tp,
			); err != nil {
				return db.MapError("org.insert_team", err)
			}
		}
		return nil
	}
	if s.tx != nil {
		return s.tx.WithinTx(ctx, replace)
	}
	return replace(ctx)
}
