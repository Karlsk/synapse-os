package store

import (
	"context"
	"time"

	"github.com/Karlsk/synapse-os/internal/core/model"
)

// CompanyStore persists global enterprise tenant records (global table company).
type CompanyStore interface {
	List(ctx context.Context) ([]model.Company, error)
	Find(ctx context.Context, id string) (*model.Company, error)
	Save(ctx context.Context, c model.Company) (*model.Company, error)
}

// SessionStore persists server-side login sessions (global table user_session).
type SessionStore interface {
	Create(ctx context.Context, s model.UserSession) error
	Find(ctx context.Context, id string) (*model.UserSession, error)
	Touch(ctx context.Context, id string, passwordOK bool, expiresAt time.Time) error
	Delete(ctx context.Context, id string) error
	DeleteByUser(ctx context.Context, companyID, userID string) error
	DeleteExpired(ctx context.Context, now time.Time) (int64, error)
}

// UserStore persists tenant-scoped employee accounts (app_user).
type UserStore interface {
	ListUsers(ctx context.Context) ([]model.User, error)
	FindByID(ctx context.Context, id string) (*model.User, error)
	FindByUsername(ctx context.Context, username string) (*model.User, error)
	FindByPhone(ctx context.Context, phone string) (*model.User, error)
	FindByExternalID(ctx context.Context, externalID string) (*model.User, error)
	Save(ctx context.Context, u model.User) (*model.User, error)
	Delete(ctx context.Context, id string) error
}

// OrgStore persists reporting lines and team memberships (user_manager, user_team).
type OrgStore interface {
	Manager(ctx context.Context, userID string) (string, bool, error)
	Managers(ctx context.Context) (map[string]string, error)
	SetManager(ctx context.Context, userID, managerID string) error // empty managerID clears
	Teams(ctx context.Context, userID string) ([]string, error)
	Memberships(ctx context.Context) (map[string][]string, error)
	SetTeams(ctx context.Context, userID string, teams []string) error
}

// SystemSettingStore persists flat per-company KV settings (system_setting).
type SystemSettingStore interface {
	All(ctx context.Context) (map[string]string, error)
	Put(ctx context.Context, key, value string) error
}

// NoticeStore persists employee inbox notices (notice).
type NoticeStore interface {
	Save(ctx context.Context, n model.Notice) error
	Find(ctx context.Context, id string) (*model.Notice, error)
	FindByKey(ctx context.Context, owner, key string) (*model.Notice, error)
	List(ctx context.Context, owner string, limit int) ([]model.Notice, error) // must filter kind <> 'TRACK'
}
