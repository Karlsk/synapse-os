// Package model defines zero-driver core domain entities, enums, value objects,
// and pure domain helpers shared across Synapse-OS layers.
package model

import (
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Karlsk/synapse-os/internal/core/apperror"
)

// Company represents an enterprise tenant stored in the global company table.
type Company struct {
	ID              string
	Name            string
	Enabled         bool
	DataKeyCipher   string `json:"-"` // v1:<sealedDEK>, empty until lazy initialization
	MaxUsers        *int   // nil inherits global default, 0 means unlimited
	MaxRunningTasks *int
	MonthlyTokens   *int64
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// QuotaOverrides carries optional per-tenant quota overrides (nil inherits
// global defaults; 0 means unlimited).
type QuotaOverrides struct {
	MaxUsers        *int
	MaxRunningTasks *int
	MonthlyTokens   *int64
}

// UserSession represents a persisted server-side login session in user_session.
type UserSession struct {
	ID         string `json:"-"` // 32-byte cryptographically random hex (64 chars); never serialize
	CompanyID  string
	UserID     string
	PasswordOK bool
	ExpiresAt  time.Time
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// UserSource identifies how a tenant user account was provisioned.
type UserSource string

const (
	UserSourceLocal  UserSource = "LOCAL"
	UserSourcePhone  UserSource = "PHONE"
	UserSourceSSO    UserSource = "SSO"
	UserSourceWeChat UserSource = "WECHAT"
)

// User represents a preprovisioned employee account scoped to a company.
type User struct {
	ID                 string // immutable UUID used as logical foreign key
	Username           string // unique login name within company
	DisplayName        string
	Roles              []string // bare role names (e.g. ["ADMIN"]; USER is implicit)
	Enabled            bool
	PasswordHash       string `json:"-"` // Argon2id / bcrypt hash; never serialized to external DTOs
	Phone              string
	ExternalID         string
	Source             UserSource
	CreatedAt          time.Time
	UpdatedAt          time.Time
	MustChangePassword bool
}

// IsAdmin reports whether u carries the ADMIN role.
func (u User) IsAdmin() bool {
	return slices.Contains(u.Roles, "ADMIN")
}

// NoticeKind classifies inbox/home notices shown to employees.
type NoticeKind string

const (
	NoticeKindConfirm NoticeKind = "CONFIRM"
	NoticeKindAction  NoticeKind = "ACTION"
	NoticeKindDone    NoticeKind = "DONE"
	NoticeKindNotice  NoticeKind = "NOTICE"
	NoticeKindTrack   NoticeKind = "TRACK" // internal tracking only; filtered out by NoticeStore.List
)

// NoticeState represents the lifecycle state of a Notice.
type NoticeState string

const (
	NoticeStateOpen    NoticeState = "OPEN"
	NoticeStateDone    NoticeState = "DONE"
	NoticeStateIgnored NoticeState = "IGNORED"
)

// Notice represents an actionable or informational notice for an employee.
type Notice struct {
	ID        string
	Owner     string
	Key       string
	Kind      NoticeKind
	State     NoticeState
	Title     string
	Body      string
	Actor     string
	LinkType  string // task | agent | superagent | todo
	LinkID    string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Team path validation bounds matching Java TeamPaths.
const (
	MaxTeamSegmentLen = 64
	MaxTeamDepth      = 8
)

// NormalizeTeamPath trims segments, collapses empty slashes ("a//b"), and
// rejects blank paths, excessive depth (>8), segments >64 runes, leading dots,
// '›', backslashes, and control characters.
func NormalizeTeamPath(raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", apperror.InvalidArg("Team path is empty")
	}
	parts := strings.Split(raw, "/")
	segments := make([]string, 0, len(parts))
	for _, p := range parts {
		s := strings.TrimSpace(p)
		if s == "" {
			continue
		}
		if utf8.RuneCountInString(s) > MaxTeamSegmentLen ||
			strings.HasPrefix(s, ".") ||
			strings.ContainsRune(s, '›') ||
			hasInvalidTeamRune(s) {
			return "", apperror.InvalidArg("Invalid team name: " + s)
		}
		segments = append(segments, s)
	}
	if len(segments) == 0 || len(segments) > MaxTeamDepth {
		return "", apperror.InvalidArg("Invalid team path: " + raw)
	}
	return strings.Join(segments, "/"), nil
}

func hasInvalidTeamRune(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f || r == '\\' {
			return true
		}
	}
	return false
}

// TeamAncestors returns team itself followed by every ancestor path:
// "a/b/c" -> ["a/b/c", "a/b", "a"].
func TeamAncestors(team string) []string {
	var out []string
	cur := team
	for cur != "" {
		out = append(out, cur)
		idx := strings.LastIndexByte(cur, '/')
		if idx < 0 {
			break
		}
		cur = cur[:idx]
	}
	return out
}

// TeamWithin reports whether team equals root or lies beneath it.
func TeamWithin(team, root string) bool {
	return team == root || strings.HasPrefix(team, root+"/")
}
