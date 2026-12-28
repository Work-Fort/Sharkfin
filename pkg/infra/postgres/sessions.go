// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// CreateSession stores a new hashed session token for an identity.
func (s *Store) CreateSession(sess domain.Session) error {
	groups := sess.Groups
	if groups == nil {
		groups = []string{}
	}
	groupsJSON, err := json.Marshal(groups)
	if err != nil {
		return fmt.Errorf("marshal session groups: %w", err)
	}
	authMethod := sess.AuthMethod
	if authMethod == "" {
		authMethod = "oidc"
	}
	_, err = s.db.Exec(
		`INSERT INTO sessions (token_hash, identity_id, auth_method, issuer, oidc_issuer, oidc_subject, person, groups_json, expires_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		sess.TokenHash, sess.IdentityID, authMethod, sess.Issuer, sess.OIDCIssuer, sess.OIDCSubject, sess.Person, string(groupsJSON), sess.ExpiresAt.UTC(),
	)
	if err != nil {
		return fmt.Errorf("create session: %w", err)
	}
	return nil
}

// GetSession retrieves a session by its token hash.
func (s *Store) GetSession(tokenHash string) (*domain.Session, error) {
	var sess domain.Session
	var groupsJSON string
	var revoked sql.NullTime
	err := s.db.QueryRow(
		`SELECT token_hash, identity_id, auth_method, issuer, oidc_issuer, oidc_subject, person, groups_json, created_at, expires_at, last_used_at, revoked_at
		 FROM sessions WHERE token_hash = $1`,
		tokenHash,
	).Scan(&sess.TokenHash, &sess.IdentityID, &sess.AuthMethod, &sess.Issuer, &sess.OIDCIssuer, &sess.OIDCSubject, &sess.Person, &groupsJSON, &sess.CreatedAt, &sess.ExpiresAt, &sess.LastUsedAt, &revoked)
	if err == sql.ErrNoRows {
		return nil, domain.ErrSessionNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get session: %w", err)
	}
	if revoked.Valid {
		t := revoked.Time
		sess.RevokedAt = &t
	}
	if groupsJSON != "" {
		if err := json.Unmarshal([]byte(groupsJSON), &sess.Groups); err != nil {
			return nil, fmt.Errorf("unmarshal session groups: %w", err)
		}
	}
	return &sess, nil
}

// RevokeSession marks a single session revoked.
// Push registrations made in it end with it.
func (s *Store) RevokeSession(tokenHash string) error {
	return s.revokeWithPush("session",
		`UPDATE sessions SET revoked_at = NOW() WHERE token_hash = $1 AND revoked_at IS NULL`,
		`DELETE FROM push_registrations WHERE session_hash = $1 AND session_hash != ''`, tokenHash)
}

// RevokeSessionsForIdentity marks all active sessions for an identity revoked
// and removes all of its push registrations.
func (s *Store) RevokeSessionsForIdentity(identityID string) error {
	return s.revokeWithPush("identity sessions",
		`UPDATE sessions SET revoked_at = NOW() WHERE identity_id = $1 AND revoked_at IS NULL`,
		`DELETE FROM push_registrations WHERE identity_id = $1`, identityID)
}

// revokeWithPush runs both statements with arg, or neither: whoever is signed
// out is no longer woken.
func (s *Store) revokeWithPush(what, revoke, unregister, arg string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("revoke %s: %w", what, err)
	}
	defer tx.Rollback()
	for _, stmt := range []string{revoke, unregister} {
		if _, err := tx.Exec(stmt, arg); err != nil {
			return fmt.Errorf("revoke %s: %w", what, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("revoke %s: %w", what, err)
	}
	return nil
}

// CredentialStates returns the state of each ref, in the same order, with one
// query however many there are.
func (s *Store) CredentialStates(ctx context.Context, refs []domain.CredentialRef) ([]domain.CredentialState, error) {
	if len(refs) == 0 {
		return nil, nil
	}
	raw, err := json.Marshal(refs)
	if err != nil {
		return nil, fmt.Errorf("marshal credential refs: %w", err)
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT r.n - 1, i.id IS NOT NULL AND i.deactivated_at IS NULL, s.token_hash IS NOT NULL AND s.revoked_at IS NULL, s.expires_at
		 FROM jsonb_array_elements($1::jsonb) WITH ORDINALITY r(value, n)
		 LEFT JOIN identities i ON i.id = r.value ->> 'i'
		 LEFT JOIN sessions s ON s.token_hash = r.value ->> 't'`,
		string(raw),
	)
	if err != nil {
		return nil, fmt.Errorf("credential states: %w", err)
	}
	defer rows.Close()
	out := make([]domain.CredentialState, len(refs))
	for rows.Next() {
		var n int
		var st domain.CredentialState
		var expires sql.NullTime
		if err := rows.Scan(&n, &st.IdentityActive, &st.TokenActive, &expires); err != nil {
			return nil, fmt.Errorf("scan credential state: %w", err)
		}
		st.ExpiresAt = expires.Time
		out[n] = st
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("credential states: %w", err)
	}
	return out, nil
}

// PruneExpiredSessions deletes expired or revoked sessions older than now.
func (s *Store) PruneExpiredSessions(now time.Time) error {
	_, err := s.db.Exec(
		`DELETE FROM sessions WHERE expires_at <= $1 OR (revoked_at IS NOT NULL AND revoked_at <= $2)`,
		now.UTC(), now.UTC().Add(-24*time.Hour),
	)
	if err != nil {
		return fmt.Errorf("prune expired sessions: %w", err)
	}
	return nil
}

// ListSessionGroups returns the groups of every session and key active at now,
// by identity ID.
func (s *Store) ListSessionGroups(now time.Time) (map[string][]string, error) {
	rows, err := s.db.Query("SELECT identity_id, groups_json FROM sessions WHERE revoked_at IS NULL AND expires_at > $1", now.UTC())
	if err != nil {
		return nil, fmt.Errorf("list session groups: %w", err)
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var id, raw string
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, fmt.Errorf("scan session groups: %w", err)
		}
		var groups []string
		if err := json.Unmarshal([]byte(raw), &groups); err != nil {
			return nil, fmt.Errorf("decode session groups: %w", err)
		}
		out[id] = append(out[id], groups...)
	}
	return out, rows.Err()
}
