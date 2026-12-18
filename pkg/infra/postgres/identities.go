// SPDX-License-Identifier: Apache-2.0
package postgres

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
	err := s.db.QueryRow("SELECT id FROM identities WHERE auth_id = $1", authID).Scan(&existingID)
	if err != nil && err != sql.ErrNoRows {
		return nil, fmt.Errorf("upsert identity lookup by auth_id: %w", err)
	}

	// 2. If not found by auth_id, try by username.
	if err == sql.ErrNoRows {
		err = s.db.QueryRow("SELECT id FROM identities WHERE username = $1", username).Scan(&existingID)
		if err != nil && err != sql.ErrNoRows {
			return nil, fmt.Errorf("upsert identity lookup by username: %w", err)
		}
	}

	if existingID != "" {
		// Found existing identity — check if auth_id changed.
		var oldAuthID sql.NullString
		s.db.QueryRow("SELECT auth_id FROM identities WHERE id = $1", existingID).Scan(&oldAuthID)
		if oldAuthID.Valid && oldAuthID.String != authID {
			log.Warn("identity auth_id changed", "internal_id", existingID, "old_auth_id", oldAuthID.String, "new_auth_id", authID)
		}

		_, err = s.db.Exec(`
			UPDATE identities
			SET auth_id = $1, username = $2, display_name = $3, type = $4
			WHERE id = $5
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
		VALUES ($1, $2, $3, $4, $5, $6)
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
		"SELECT id, auth_id, username, display_name, type, role, created_at, deactivated_at, metadata FROM identities WHERE id = $1", id,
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
		"SELECT id, auth_id, username, display_name, type, role, created_at, deactivated_at, metadata FROM identities WHERE username = $1", username,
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
	if err := tx.QueryRow("SELECT id FROM identities WHERE username = $1", username).Scan(&identityID); err != nil {
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf("identity not found: %s", username)
		}
		return nil, fmt.Errorf("lookup identity: %w", err)
	}

	if deactivated {
		if _, err := tx.Exec("UPDATE identities SET deactivated_at = CURRENT_TIMESTAMP WHERE id = $1", identityID); err != nil {
			return nil, fmt.Errorf("deactivate identity: %w", err)
		}
		if _, err := tx.Exec("UPDATE sessions SET revoked_at = CURRENT_TIMESTAMP WHERE identity_id = $1 AND revoked_at IS NULL", identityID); err != nil {
			return nil, fmt.Errorf("revoke deactivated sessions: %w", err)
		}
	} else {
		if _, err := tx.Exec("UPDATE identities SET deactivated_at = NULL WHERE id = $1", identityID); err != nil {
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
	res, err := s.db.Exec("UPDATE identities SET metadata = $1 WHERE id = $2", metadata, id)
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
		if _, err := s.db.Exec("DELETE FROM " + t); err != nil {
			return fmt.Errorf("wipe %s: %w", t, err)
		}
	}
	// Remove custom roles and their permissions; keep built-in RBAC seeds.
	if _, err := s.db.Exec("DELETE FROM role_permissions WHERE role NOT IN (SELECT name FROM roles WHERE built_in = true)"); err != nil {
		return fmt.Errorf("wipe custom role_permissions: %w", err)
	}
	if _, err := s.db.Exec("DELETE FROM roles WHERE built_in = false"); err != nil {
		return fmt.Errorf("wipe custom roles: %w", err)
	}
	return nil
}
