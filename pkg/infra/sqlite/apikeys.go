// SPDX-License-Identifier: Apache-2.0
package sqlite

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

type execQuerier interface {
	Exec(query string, args ...any) (sql.Result, error)
	QueryRow(query string, args ...any) *sql.Row
}

func newIdentityID() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate identity id: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

// insertIdentityIfAbsent reports whether it inserted the identity.
func insertIdentityIfAbsent(q execQuerier, authID, username, displayName, identityType, role string) (bool, error) {
	id, err := newIdentityID()
	if err != nil {
		return false, err
	}
	res, err := q.Exec(
		`INSERT INTO identities (id, auth_id, username, display_name, type, role)
		 VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT (username) DO NOTHING`,
		id, authID, username, displayName, identityType, role,
	)
	if err != nil {
		return false, fmt.Errorf("insert identity %s: %w", username, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("insert identity %s: %w", username, err)
	}
	return n > 0, nil
}

// CreateIdentityIfAbsent inserts an identity with exactly the given role, or
// returns the existing identity with that username unchanged.
func (s *Store) CreateIdentityIfAbsent(authID, username, displayName, identityType, role string) (*domain.Identity, error) {
	if _, err := insertIdentityIfAbsent(s.db, authID, username, displayName, identityType, role); err != nil {
		return nil, err
	}
	return s.GetIdentityByUsername(username)
}

func insertAPIKey(q execQuerier, k domain.APIKey) error {
	if k.Scopes == nil {
		k.Scopes = []string{}
	}
	scopes, err := json.Marshal(k.Scopes)
	if err != nil {
		return fmt.Errorf("marshal key scopes: %w", err)
	}
	_, err = q.Exec(
		`INSERT INTO sessions (token_hash, identity_id, auth_method, groups_json, created_at, expires_at, last_used_at, key_id, name, key_prefix)
		 VALUES (?, ?, 'api_key', ?, ?, ?, ?, ?, ?, ?)`,
		k.TokenHash, k.IdentityID, string(scopes), k.CreatedAt.UTC(), k.ExpiresAt.UTC(), domain.KeyNeverUsed, k.ID, k.Name, k.KeyPrefix,
	)
	if err != nil {
		return fmt.Errorf("create api key: %w", err)
	}
	return nil
}

// CreateIdentityWithKey inserts a new identity and its first API key in one
// transaction. If the username is taken it returns domain.ErrIdentityExists.
func (s *Store) CreateIdentityWithKey(authID, username, displayName, identityType, role string, k domain.APIKey) (*domain.Identity, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, fmt.Errorf("begin create identity with key: %w", err)
	}
	defer tx.Rollback()

	created, err := insertIdentityIfAbsent(tx, authID, username, displayName, identityType, role)
	if err != nil {
		return nil, err
	}
	if !created {
		return nil, domain.ErrIdentityExists
	}
	if err := tx.QueryRow("SELECT id FROM identities WHERE username = ?", username).Scan(&k.IdentityID); err != nil {
		return nil, fmt.Errorf("get new identity %s: %w", username, err)
	}
	if err := insertAPIKey(tx, k); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit create identity with key: %w", err)
	}
	return s.GetIdentityByUsername(username)
}

// CreateAPIKey stores a new hashed, addressable key.
func (s *Store) CreateAPIKey(k domain.APIKey) error { return insertAPIKey(s.db, k) }

const apiKeySelect = `SELECT s.key_id, s.token_hash, s.identity_id, i.username, s.name, s.key_prefix, s.groups_json,
	s.created_at, s.expires_at, s.last_used_at, s.revoked_at
	FROM sessions s JOIN identities i ON i.id = s.identity_id WHERE s.key_id IS NOT NULL`

func scanAPIKey(scan func(dest ...any) error) (domain.APIKey, error) {
	var k domain.APIKey
	var scopes string
	var revoked sql.NullTime
	if err := scan(&k.ID, &k.TokenHash, &k.IdentityID, &k.Principal, &k.Name, &k.KeyPrefix, &scopes,
		&k.CreatedAt, &k.ExpiresAt, &k.LastUsedAt, &revoked); err != nil {
		return domain.APIKey{}, err
	}
	if revoked.Valid {
		t := revoked.Time
		k.RevokedAt = &t
	}
	if err := json.Unmarshal([]byte(scopes), &k.Scopes); err != nil {
		return domain.APIKey{}, fmt.Errorf("unmarshal key scopes: %w", err)
	}
	return k, nil
}

// ListAPIKeys returns keys oldest first, for one principal or all when "".
func (s *Store) ListAPIKeys(principal string) ([]domain.APIKey, error) {
	query, args := apiKeySelect, []any{}
	if principal != "" {
		query += " AND i.username = ?"
		args = append(args, principal)
	}
	rows, err := s.db.Query(query+" ORDER BY s.created_at, s.key_id", args...)
	if err != nil {
		return nil, fmt.Errorf("list api keys: %w", err)
	}
	defer rows.Close()

	keys := []domain.APIKey{}
	for rows.Next() {
		k, err := scanAPIKey(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("scan api key: %w", err)
		}
		keys = append(keys, k)
	}
	return keys, rows.Err()
}

// GetAPIKey returns one key by its ID.
func (s *Store) GetAPIKey(id string) (*domain.APIKey, error) {
	k, err := scanAPIKey(s.db.QueryRow(apiKeySelect+" AND s.key_id = ?", id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, domain.ErrAPIKeyNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get api key: %w", err)
	}
	return &k, nil
}

// RevokeAPIKey marks a key revoked; already revoked keys are left as they are.
func (s *Store) RevokeAPIKey(id string) error {
	return s.revokeWithPush("api key",
		`UPDATE sessions SET revoked_at = CURRENT_TIMESTAMP WHERE key_id = ? AND revoked_at IS NULL`,
		`DELETE FROM push_registrations WHERE session_hash IN (SELECT token_hash FROM sessions WHERE key_id = ?)`, id)
}

// TouchSession records that a session or key was used.
func (s *Store) TouchSession(tokenHash string, now time.Time) error {
	if _, err := s.db.Exec(`UPDATE sessions SET last_used_at = ? WHERE token_hash = ?`, now.UTC(), tokenHash); err != nil {
		return fmt.Errorf("touch session: %w", err)
	}
	return nil
}

// ImportSeed applies a local-mode seed in one transaction, provided no policy
// revision exists yet.
func (s *Store) ImportSeed(seed domain.SeedImport) error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("begin seed import: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var revisions int
	if err := tx.QueryRow("SELECT COUNT(*) FROM policy_revisions").Scan(&revisions); err != nil {
		return fmt.Errorf("check policy revisions: %w", err)
	}
	if revisions > 0 {
		return domain.ErrSeedAlreadyInitialized
	}

	identityIDs := make([]string, 0, len(seed.Identities))
	for _, ident := range seed.Identities {
		var id string
		err := tx.QueryRow("SELECT id FROM identities WHERE auth_id = ?", ident.AuthID).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			if _, err := insertIdentityIfAbsent(tx, ident.AuthID, ident.Username, ident.DisplayName, ident.Type, ident.Role); err != nil {
				return err
			}
			err = tx.QueryRow("SELECT id FROM identities WHERE username = ?", ident.Username).Scan(&id)
		}
		if err != nil {
			return fmt.Errorf("seed identity %s: %w", ident.Username, err)
		}
		if _, err := tx.Exec("UPDATE identities SET role = ? WHERE id = ?", ident.Role, id); err != nil {
			return fmt.Errorf("seed role for %s: %w", ident.Username, err)
		}
		if ident.ClaimAuthID {
			if _, err := tx.Exec("UPDATE identities SET auth_id = ? WHERE id = ?", ident.AuthID, id); err != nil {
				return fmt.Errorf("seed auth id for %s: %w", ident.Username, err)
			}
		}
		for _, k := range ident.Keys {
			k.IdentityID = id
			if err := insertAPIKey(tx, k); err != nil {
				return fmt.Errorf("seed key for %s: %w", ident.Username, err)
			}
		}
		identityIDs = append(identityIDs, id)
	}

	if err := seedChannels(tx, seed.Channels, identityIDs); err != nil {
		return err
	}

	for key, value := range seed.Settings {
		if _, err := tx.Exec(
			`INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value`,
			key, value,
		); err != nil {
			return fmt.Errorf("seed setting %s: %w", key, err)
		}
	}

	if _, err := tx.Exec(
		"INSERT INTO policy_revisions (policy_json, updated_by, note) VALUES (?, ?, ?)",
		seed.PolicyJSON, seed.UpdatedBy, seed.Note,
	); err != nil {
		return fmt.Errorf("seed policy: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit seed import: %w", err)
	}
	return nil
}

// seedChannels creates each public channel if absent and adds every seeded
// identity to it, inside the seed transaction.
func seedChannels(tx *sql.Tx, names, identityIDs []string) error {
	for _, name := range names {
		var chID int64
		err := tx.QueryRow("SELECT id FROM channels WHERE name = ?", name).Scan(&chID)
		if errors.Is(err, sql.ErrNoRows) {
			if err := rejectAliasName(tx, name); err != nil {
				return fmt.Errorf("seed channel %s: %w", name, err)
			}
			res, insErr := tx.Exec("INSERT INTO channels (uuid, name, public, type, default_level) VALUES (?, ?, 1, 'channel', 'all')", uuid.New().String(), name)
			if insErr != nil {
				return fmt.Errorf("seed channel %s: %w", name, insErr)
			}
			chID, err = res.LastInsertId()
		}
		if err != nil {
			return fmt.Errorf("seed channel %s: %w", name, err)
		}
		for _, id := range identityIDs {
			if _, err := tx.Exec(
				"INSERT INTO channel_members (channel_id, identity_id) VALUES (?, ?) ON CONFLICT DO NOTHING", chID, id,
			); err != nil {
				return fmt.Errorf("seed member of %s: %w", name, err)
			}
		}
	}
	return nil
}
