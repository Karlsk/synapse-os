// Package spi defines cross-module service provider interfaces and Phase-2
// extension hooks that invert same-layer and cross-layer dependencies into L0.
package spi

import (
	"context"
	"fmt"
	"log/slog"
)

// AuthPrincipal is the authenticated user identity produced by an Authenticator.
type AuthPrincipal struct {
	UserID             string
	CompanyID          string
	Username           string
	DisplayName        string
	Roles              []string // always includes "USER"; administrators include "ADMIN"
	MustChangePassword bool
}

// Credentials carries authentication input for local, OIDC, or LDAP authenticators.
// Password and Token MUST NEVER be logged or serialized.
type Credentials struct {
	Kind     string // "local" | "oidc" | "ldap"
	Org      string
	Username string
	Password string `json:"-"`
	Token    string `json:"-"` // OIDC ID Token / SSO extension slot
}

// String redacts Password and Token so %v and %+v never leak credentials.
func (c Credentials) String() string {
	return fmt.Sprintf("Credentials{kind=%q, org=%q, username=%q, password=<redacted>, token=<redacted>}",
		c.Kind, c.Org, c.Username)
}

// GoString redacts Password and Token so %#v never leaks credentials.
func (c Credentials) GoString() string {
	return c.String()
}

// LogValue redacts Password and Token for structured slog handlers (both Text and JSON).
func (c Credentials) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("kind", c.Kind),
		slog.String("org", c.Org),
		slog.String("username", c.Username),
		slog.String("password", "<redacted>"),
		slog.String("token", "<redacted>"),
	)
}

// Authenticator plugs enterprise identity backends into login authentication
// (V1: LocalAuthenticator; V2: OIDCAuthenticator / LDAPAuthenticator).
type Authenticator interface {
	Kind() string
	Authenticate(ctx context.Context, cred Credentials) (*AuthPrincipal, error)
}
