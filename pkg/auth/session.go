// SPDX-License-Identifier: Apache-2.0
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

const DefaultSessionTTL = 30 * 24 * time.Hour

var (
	ErrInvalidSession = errors.New("invalid or expired session")
)

// SessionManager issues, validates, and revokes persistent Sharkfin session tokens.
type SessionManager struct {
	store domain.Store
	ttl   time.Duration
}

// NewSessionManager creates a SessionManager backed by store with the given TTL.
func NewSessionManager(store domain.Store, ttl time.Duration) *SessionManager {
	if ttl <= 0 {
		ttl = DefaultSessionTTL
	}
	return &SessionManager{store: store, ttl: ttl}
}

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

// Create mints a new session token and stores its hash in the database.
func (m *SessionManager) Create(identityID, authMethod string, groups []string) (rawToken string, expiresAt time.Time, err error) {
	return m.createWithPrefix(identityID, authMethod, groups, SessionTokenPrefix)
}

// CreateKey mints a new revocable agent/service key with the KeyTokenPrefix ("sfk_")
// and stores its hash in the database.
func (m *SessionManager) CreateKey(identityID, authMethod string, groups []string) (rawToken string, expiresAt time.Time, err error) {
	return m.createWithPrefix(identityID, authMethod, groups, KeyTokenPrefix)
}

func (m *SessionManager) createWithPrefix(identityID, authMethod string, groups []string, prefix string) (rawToken string, expiresAt time.Time, err error) {
	if m == nil || m.store == nil {
		return "", time.Time{}, errors.New("session store unavailable")
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", time.Time{}, fmt.Errorf("generate session token: %w", err)
	}
	rawToken = prefix + hex.EncodeToString(buf)
	expiresAt = time.Now().UTC().Add(m.TTL())
	if err := m.store.CreateSession(HashToken(rawToken), identityID, authMethod, groups, expiresAt); err != nil {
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
	groups := make([]string, 0, len(sess.Groups)+1)
	hasSuper := false
	for _, g := range sess.Groups {
		groups = append(groups, g)
		if g == domain.RoleSuperAdmin {
			hasSuper = true
		}
	}
	if ident.Role == domain.RoleSuperAdmin && !hasSuper {
		groups = append(groups, domain.RoleSuperAdmin)
	}
	return Identity{
		ID:          ident.AuthID,
		Username:    ident.Username,
		DisplayName: ident.DisplayName,
		Type:        ident.Type,
		Groups:      groups,
		AuthMethod:  "session",
	}, sess, nil
}

// Revoke marks a raw session token as revoked.
func (m *SessionManager) Revoke(rawToken string) error {
	if m == nil || m.store == nil || rawToken == "" {
		return nil
	}
	return m.store.RevokeSession(HashToken(rawToken))
}
