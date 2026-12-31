// SPDX-License-Identifier: Apache-2.0
package auth

import (
	"context"
	"strings"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

// Identity types.
const (
	TypeUser    = domain.IdentityTypeUser
	TypeAgent   = domain.IdentityTypeAgent
	TypeService = domain.IdentityTypeService
)

// Auth schemes and session constants.
const (
	SchemeBearer       = "Bearer"
	SchemeApiKeyV1     = "ApiKey-v1"
	SessionTokenPrefix = "sf_sess_"
	KeyTokenPrefix     = "sfk_"
	SessionCookieName  = "sharkfin_session"
)

// IsSessionOrKeyToken reports whether tok carries a Sharkfin session or agent key prefix.
func IsSessionOrKeyToken(tok string) bool {
	return strings.HasPrefix(tok, SessionTokenPrefix) || strings.HasPrefix(tok, KeyTokenPrefix)
}

// Identity represents an authenticated caller — human user, agent, or service.
type Identity struct {
	ID          string
	Username    string
	Name        string
	DisplayName string
	Type        string // TypeUser, TypeAgent, or TypeService
	// Groups are all groups known for the caller, for display and ordinary
	// access. They include login-token claims, so no protected right may
	// depend on them.
	Groups []string
	// Granted are the groups Sharkfin itself vouches for: API key scopes and
	// the super_admin group of a stored super admin.
	Granted []string
	// StoredAdmin says that the stored role was admin when no policy was loaded.
	// It counts only while there is none: a policy's groups say who is an admin,
	// also for connections older than the policy.
	StoredAdmin bool
	AuthMethod  string // "oidc", "session", "mtls", "passport-jwt", "passport-apikey"
	Issuer      string // OIDC issuer that vouched for the caller, if any
	// OIDCIssuer and OIDCSubject are the exact "iss" and "sub" of the verified
	// OIDC token, also in a session made from it. ID may have a prefix that
	// "sub" doesn't, and Issuer is the configured URL. Empty for any other
	// sign-in, which can't be passed on to another service.
	OIDCIssuer  string
	OIDCSubject string
	External    bool // from an additional OIDC issuer: its username gives no rights, never the first or a super admin, no handles or webhooks

	// Person means the sign-in itself showed a person: a token with an explicit
	// "user" type, or a browser sign-in. Type alone doesn't, because it
	// defaults to TypeUser. API keys and certificates never set it.
	Person bool
	// SessionMethod is the AuthMethod a session was made with, when AuthMethod
	// is "session".
	SessionMethod string
}

// Principal returns the caller as policy checks see it.
func (i Identity) Principal() policy.Person {
	return policy.Person{Subject: i.ID, Username: i.Username, Type: i.Type, External: i.External, TokenGroups: i.Groups, Granted: i.Granted}
}

// Validator validates a raw credential token and returns the authenticated Identity.
type Validator interface {
	Validate(ctx context.Context, token string) (Identity, error)
}

type contextKey int

const (
	identityContextKey contextKey = iota
	sessionTokenContextKey
)

// ContextWithIdentity stores an authenticated Identity in ctx.
func ContextWithIdentity(ctx context.Context, id Identity) context.Context {
	return context.WithValue(ctx, identityContextKey, id)
}

// IdentityFromContext retrieves the authenticated Identity from ctx.
func IdentityFromContext(ctx context.Context) (Identity, bool) {
	id, ok := ctx.Value(identityContextKey).(Identity)
	return id, ok
}

// ContextWithSessionToken stores the raw session token in ctx for revocation/inspection.
func ContextWithSessionToken(ctx context.Context, token string) context.Context {
	return context.WithValue(ctx, sessionTokenContextKey, token)
}

// SessionTokenFromContext retrieves the raw session token from ctx if present.
func SessionTokenFromContext(ctx context.Context) (string, bool) {
	tok, ok := ctx.Value(sessionTokenContextKey).(string)
	return tok, ok && tok != ""
}
