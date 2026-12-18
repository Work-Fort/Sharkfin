// SPDX-License-Identifier: Apache-2.0
package sqlite

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/charmbracelet/log"
)

func (s *Store) UpsertIdentity(authID, username, displayName, identityType, role string) (*domain.Identity, error) {
	if role == "" {
		role = "user"
	}
	var count int
	s.db.QueryRow("SELECT COUNT(*) FROM identities").Scan(&count)
	if count == 0 {
		role = "admin"
	} else if identityType == "service" && role != "admin" {
		role = "bot"
	}

	// 1. Look up existing identity by auth_id.
	var existingID string
	err := s.db.QueryRow("SELECT id FROM identities WHERE auth_id = ?", authID).Scan(&existingID)
	if err != nil && err != sql.ErrNoRows {
		return nil, fmt.Errorf("upsert identity lookup by auth_id: %w", err)
	}

	// 2. If not found by auth_id, try by username.
	if err == sql.ErrNoRows {
		err = s.db.QueryRow("SELECT id FROM identities WHERE username = ?", username).Scan(&existingID)
		if err != nil && err != sql.ErrNoRows {
			return nil, fmt.Errorf("upsert identity lookup by username: %w", err)
		}
	}

	if existingID != "" {
		// Found existing identity — check if auth_id changed.
		var oldAuthID sql.NullString
		s.db.QueryRow("SELECT auth_id FROM identities WHERE id = ?", existingID).Scan(&oldAuthID)
		if oldAuthID.Valid && oldAuthID.String != authID {
			log.Warn("identity auth_id changed", "internal_id", existingID, "old_auth_id", oldAuthID.String, "new_auth_id", authID)
		}

		_, err = s.db.Exec(`
			UPDATE identities
			SET auth_id = ?, username = ?, display_name = ?, type = ?
			WHERE id = ?
		`, authID, username, displayName, identityType, existingID)
		if err != nil {
			return nil, fmt.Errorf("upsert identity update: %w", err)
		}
		return s.GetIdentityByID(existingID)
	}

	// Not found — generate a new internal UUID and INSERT.
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return nil, fmt.Errorf("upsert identity generate id: %w", err)
	}
	newID := hex.EncodeToString(buf)

	_, err = s.db.Exec(`
		INSERT INTO identities (id, auth_id, username, display_name, type, role)
		VALUES (?, ?, ?, ?, ?, ?)
	`, newID, authID, username, displayName, identityType, role)
	if err != nil {
		return nil, fmt.Errorf("upsert identity insert: %w", err)
	}
	return s.GetIdentityByID(newID)
}

func scanIdentity(scan func(dest ...any) error) (domain.Identity, error) {
	var i domain.Identity
	var deactivatedAt sql.NullTime
	if err := scan(&i.ID, &i.AuthID, &i.Username, &i.DisplayName, &i.Type, &i.Role, &i.CreatedAt, &deactivatedAt, &i.Metadata); err != nil {
		return domain.Identity{}, err
	}
	if deactivatedAt.Valid {
		t := deactivatedAt.Time
		i.DeactivatedAt = &t
	}
	return i, nil
}

func (s *Store) GetIdentityByID(id string) (*domain.Identity, error) {
	row := s.db.QueryRow(
		"SELECT id, auth_id, username, display_name, type, role, created_at, deactivated_at, metadata FROM identities WHERE id = ?", id,
	)
	i, err := scanIdentity(row.Scan)
	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("identity not found: %s", id)
	}
	if err != nil {
		return nil, fmt.Errorf("get identity: %w", err)
	}
	return &i, nil
}

func (s *Store) GetIdentityByUsername(username string) (*domain.Identity, error) {
	row := s.db.QueryRow(
		"SELECT id, auth_id, username, display_name, type, role, created_at, deactivated_at, metadata FROM identities WHERE username = ?", username,
	)
	i, err := scanIdentity(row.Scan)
	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("identity not found: %s", username)
	}
	if err != nil {
		return nil, fmt.Errorf("get identity: %w", err)
	}
	return &i, nil
}

func (s *Store) ListIdentities() ([]domain.Identity, error) {
	rows, err := s.db.Query(
		"SELECT id, auth_id, username, display_name, type, role, created_at, deactivated_at, metadata FROM identities ORDER BY username",
	)
	if err != nil {
		return nil, fmt.Errorf("list identities: %w", err)
	}
	defer rows.Close()

	var identities []domain.Identity
	for rows.Next() {
		i, err := scanIdentity(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("scan identity: %w", err)
		}
		identities = append(identities, i)
	}
	return identities, rows.Err()
}

// SetIdentityDeactivated marks an identity deactivated (revoking active sessions)
// or clears deactivated_at when reactivated.
func (s *Store) SetIdentityDeactivated(username string, deactivated bool) (*domain.Identity, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()

	var identityID string
	if err := tx.QueryRow("SELECT id FROM identities WHERE username = ?", username).Scan(&identityID); err != nil {
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf("identity not found: %s", username)
		}
		return nil, fmt.Errorf("lookup identity: %w", err)
	}

	if deactivated {
		if _, err := tx.Exec("UPDATE identities SET deactivated_at = CURRENT_TIMESTAMP WHERE id = ?", identityID); err != nil {
			return nil, fmt.Errorf("deactivate identity: %w", err)
		}
		if _, err := tx.Exec("UPDATE sessions SET revoked_at = CURRENT_TIMESTAMP WHERE identity_id = ? AND revoked_at IS NULL", identityID); err != nil {
			return nil, fmt.Errorf("revoke deactivated sessions: %w", err)
		}
	} else {
		if _, err := tx.Exec("UPDATE identities SET deactivated_at = NULL WHERE id = ?", identityID); err != nil {
			return nil, fmt.Errorf("reactivate identity: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit identity deactivation: %w", err)
	}
	return s.GetIdentityByID(identityID)
}

// SetIdentityMetadata stores an identity's metadata JSON; nil clears it.
func (s *Store) SetIdentityMetadata(id string, metadata *string) error {
	res, err := s.db.Exec("UPDATE identities SET metadata = ? WHERE id = ?", metadata, id)
	if err != nil {
		return fmt.Errorf("set identity metadata: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("set identity metadata: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("identity not found: %s", id)
	}
	return nil
}

// IsEmpty reports whether the identities table has no rows.
// Used by backup import to prevent importing into a non-empty database.
func (s *Store) IsEmpty() (bool, error) {
	var count int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM identities").Scan(&count); err != nil {
		return false, fmt.Errorf("is empty: %w", err)
	}
	return count == 0, nil
}

// validWipeTables is the allowlist of tables that WipeAll may truncate.
var validWipeTables = map[string]bool{
	"mention_group_members":             true,
	"mention_groups":                    true,
	"attachments":                       true,
	"message_reactions":                 true,
	"message_mentions":                  true,
	"read_cursors":                      true,
	"messages":                          true,
	"channel_stars":                     true,
	"channel_members":                   true,
	"channel_aliases":                   true,
	"channels":                          true,
	"settings":                          true,
	"hive_team_snapshot":                true,
	"identity_webhooks":                 true,
	"sessions":                          true,
	"identity_notification_preferences": true,
	"identities":                        true,
}

// WipeAll deletes all user data, preserving schema and built-in RBAC seeds.
func (s *Store) WipeAll() error {
	tables := []string{
		"mention_group_members",
		"mention_groups",
		"attachments",
		"message_reactions",
		"message_mentions",
		"read_cursors",
		"messages",
		"channel_stars",
		"channel_members",
		"channel_aliases",
		"channels",
		"settings",
		"hive_team_snapshot",
		"identity_webhooks",
		"sessions",
		"identity_notification_preferences",
		"identities",
	}
	for _, t := range tables {
		if !validWipeTables[t] {
			return fmt.Errorf("wipe rejected: %q is not an allowed table", t)
		}
		if _, err := s.db.Exec("DELETE FROM " + t); err != nil {
			return fmt.Errorf("wipe %s: %w", t, err)
		}
	}
	// Remove custom roles and their permissions; keep built-in RBAC seeds.
	if _, err := s.db.Exec("DELETE FROM role_permissions WHERE role NOT IN (SELECT name FROM roles WHERE built_in = 1)"); err != nil {
		return fmt.Errorf("wipe custom role_permissions: %w", err)
	}
	if _, err := s.db.Exec("DELETE FROM roles WHERE built_in = 0"); err != nil {
		return fmt.Errorf("wipe custom roles: %w", err)
	}
	return nil
}
