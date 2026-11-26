// Package spi defines cross-module service provider interfaces and Phase-2
// extension hooks that invert same-layer and cross-layer dependencies into L0.
package spi

import "context"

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
type Credentials struct {
	Kind     string // "local" | "oidc" | "ldap"
	Org      string
	Username string
	Password string
	Token    string // OIDC ID Token / SSO extension slot
}

// Authenticator plugs enterprise identity backends into login authentication
// (V1: LocalAuthenticator; V2: OIDCAuthenticator / LDAPAuthenticator).
type Authenticator interface {
	Kind() string
	Authenticate(ctx context.Context, cred Credentials) (*AuthPrincipal, error)
}
