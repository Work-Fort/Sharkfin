// SPDX-License-Identifier: Apache-2.0
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/log"
	"github.com/google/uuid"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

const DefaultSessionTTL = 30 * 24 * time.Hour

var (
	ErrInvalidSession = errors.New("invalid or expired session")
)

// SessionManager issues, validates, and revokes persistent Sharkfin session tokens.
type SessionManager struct {
	store    domain.Store
	ttl      time.Duration
	external ExternalSubjects
	onRevoke func(tokenHash string)
}

// NewSessionManager creates a SessionManager backed by store with the given TTL.
func NewSessionManager(store domain.Store, ttl time.Duration) *SessionManager {
	if ttl <= 0 {
		ttl = DefaultSessionTTL
	}
	return &SessionManager{store: store, ttl: ttl}
}

// SetExternalSubjects tells the manager whose sessions belong to callers of
// additional OIDC issuers.
func (m *SessionManager) SetExternalSubjects(e ExternalSubjects) { m.external = e }

// SetOnRevoke sets what to call after Revoke revoked a token, however the
// caller signed out.
func (m *SessionManager) SetOnRevoke(f func(tokenHash string)) { m.onRevoke = f }

// TTL returns the configured session lifetime, honoring any valid DB override.
func (m *SessionManager) TTL() time.Duration {
	if m == nil {
		return DefaultSessionTTL
	}
	if m.store != nil {
		if raw, err := m.store.GetSetting(domain.SettingSessionTTL); err == nil {
			if trimmed := strings.TrimSpace(raw); trimmed != "" {
				if d, err := time.ParseDuration(trimmed); err == nil && d >= time.Minute {
					return d
				}
			}
		}
	}
	return m.ttl
}

// HashToken returns the SHA-256 hex digest of a raw session token.
func HashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

const (
	// sessionTouchInterval limits how often last_used_at is rewritten.
	sessionTouchInterval = time.Minute
	keyDisplayChars      = 12
)

// NewAPIKey generates an addressable "sfk_" key for an identity. The caller
// stores the returned record; the raw key is not recoverable from it.
func NewAPIKey(identityID, name string, scopes []string, expiresAt time.Time) (string, domain.APIKey, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", domain.APIKey{}, fmt.Errorf("generate api key: %w", err)
	}
	raw := KeyTokenPrefix + hex.EncodeToString(buf)
	return raw, APIKeyRecord(raw, identityID, name, scopes, expiresAt), nil
}

// APIKeyRecord builds the stored form of a raw key. A zero expiresAt means the
// key never expires.
func APIKeyRecord(raw, identityID, name string, scopes []string, expiresAt time.Time) domain.APIKey {
	if expiresAt.IsZero() {
		expiresAt = domain.NoExpiry
	}
	return domain.APIKey{
		ID:         uuid.NewString(),
		TokenHash:  HashToken(raw),
		IdentityID: identityID,
		Name:       name,
		KeyPrefix:  raw[:min(len(raw), keyDisplayChars)],
		Scopes:     scopes,
		CreatedAt:  time.Now().UTC().Truncate(time.Second),
		ExpiresAt:  expiresAt.UTC(),
		LastUsedAt: domain.KeyNeverUsed,
	}
}

// Create mints a new session token and stores its hash in the database.
func (m *SessionManager) Create(identityID, authMethod string, groups []string) (rawToken string, expiresAt time.Time, err error) {
	return m.create(domain.Session{IdentityID: identityID, AuthMethod: authMethod, Groups: groups}, SessionTokenPrefix)
}

// CreateFor is Create for a signed-in caller; the session remembers the
// caller's issuer, whether a person signed in and, after an OIDC sign-in, the
// token's verified issuer and subject.
func (m *SessionManager) CreateFor(caller Identity, identityID string, groups []string) (rawToken string, expiresAt time.Time, err error) {
	sess := domain.Session{IdentityID: identityID, AuthMethod: caller.AuthMethod, Issuer: caller.Issuer, Person: caller.Person, Groups: groups}
	if caller.AuthMethod == "oidc" && caller.OIDCIssuer != "" && caller.OIDCSubject != "" {
		sess.OIDCIssuer, sess.OIDCSubject = caller.OIDCIssuer, caller.OIDCSubject
	}
	return m.create(sess, SessionTokenPrefix)
}

// CreateKey mints a new revocable agent/service key with the KeyTokenPrefix ("sfk_")
// and stores its hash in the database.
func (m *SessionManager) CreateKey(identityID, authMethod string, groups []string) (rawToken string, expiresAt time.Time, err error) {
	return m.create(domain.Session{IdentityID: identityID, AuthMethod: authMethod, Groups: groups}, KeyTokenPrefix)
}

func (m *SessionManager) create(sess domain.Session, prefix string) (rawToken string, expiresAt time.Time, err error) {
	if m == nil || m.store == nil {
		return "", time.Time{}, errors.New("session store unavailable")
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", time.Time{}, fmt.Errorf("generate session token: %w", err)
	}
	rawToken = prefix + hex.EncodeToString(buf)
	expiresAt = time.Now().UTC().Add(m.TTL())
	sess.TokenHash, sess.ExpiresAt = HashToken(rawToken), expiresAt
	if err := m.store.CreateSession(sess); err != nil {
		return "", time.Time{}, err
	}
	return rawToken, expiresAt, nil
}

// Validate checks a raw session token or key against the store, ensuring it is
// neither revoked nor expired, and returns the resolved Identity.
func (m *SessionManager) Validate(rawToken string) (Identity, *domain.Session, error) {
	if m == nil || m.store == nil {
		return Identity{}, nil, ErrInvalidSession
	}
	validPrefix := (strings.HasPrefix(rawToken, SessionTokenPrefix) && len(rawToken) > len(SessionTokenPrefix)) ||
		(strings.HasPrefix(rawToken, KeyTokenPrefix) && len(rawToken) > len(KeyTokenPrefix))
	if !validPrefix {
		return Identity{}, nil, ErrInvalidSession
	}
	sess, err := m.store.GetSession(HashToken(rawToken))
	if err != nil {
		return Identity{}, nil, ErrInvalidSession
	}
	if sess.RevokedAt != nil || !time.Now().UTC().Before(sess.ExpiresAt) {
		return Identity{}, nil, ErrInvalidSession
	}
	ident, err := m.store.GetIdentityByID(sess.IdentityID)
	if err != nil || ident.IsDeactivated() {
		return Identity{}, nil, ErrInvalidSession
	}
	if now := time.Now().UTC(); now.Sub(sess.LastUsedAt) >= sessionTouchInterval {
		if err := m.store.TouchSession(sess.TokenHash, now); err != nil {
			log.Warn("session: record last use failed", "err", err)
		}
	}
	// A session's groups were copied from a sign-in, so they may be token
	// claims. A key's are the scopes an administrator gave it.
	var granted []string
	if strings.HasPrefix(rawToken, KeyTokenPrefix) {
		granted = slices.Clone(sess.Groups)
	}
	groups := make([]string, 0, len(sess.Groups)+1)
	external := ident.External || m.external.Has(ident.AuthID)
	hasSuper := false
	for _, g := range sess.Groups {
		groups = append(groups, g)
		if g == domain.RoleSuperAdmin {
			hasSuper = true
		}
	}
	if ident.Role == domain.RoleSuperAdmin && !external {
		granted = append(granted, domain.RoleSuperAdmin)
		if !hasSuper {
			groups = append(groups, domain.RoleSuperAdmin)
		}
	}
	return Identity{
		ID:          ident.AuthID,
		Username:    ident.Username,
		DisplayName: ident.DisplayName,
		Type:        ident.Type,
		Groups:      groups,
		Granted:     granted,
		AuthMethod:  "session",
		Issuer:      sess.Issuer,
		OIDCIssuer:  sess.OIDCIssuer,
		OIDCSubject: sess.OIDCSubject,
		External:    external,

		Person:        sess.Person,
		SessionMethod: sess.AuthMethod,
	}, sess, nil
}

// issuerOf returns the OIDC issuer that signed the session in, or "".
func (m *SessionManager) issuerOf(rawToken string) string {
	if m == nil || m.store == nil {
		return ""
	}
	sess, err := m.store.GetSession(HashToken(rawToken))
	if err != nil {
		return ""
	}
	return sess.Issuer
}

// Revoke marks a raw session token as revoked.
func (m *SessionManager) Revoke(rawToken string) error {
	if m == nil || m.store == nil || rawToken == "" {
		return nil
	}
	hash := HashToken(rawToken)
	if err := m.store.RevokeSession(hash); err != nil {
		return err
	}
	if m.onRevoke != nil {
		m.onRevoke(hash)
	}
	return nil
}
