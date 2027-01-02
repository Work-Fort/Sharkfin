// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"database/sql"
	"fmt"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// maxUpsertAttempts bounds retries when sign-ins for one name race.
const maxUpsertAttempts = 5

// UpsertIdentity finds the identity for authID and refreshes its profile, or
// creates it. A username never links a new authID to an existing identity,
// except between the key and the certificate of the same agent; any other
// clash returns domain.ErrIdentityConflict and changes nothing.
func (s *Store) UpsertIdentity(authID, username, displayName, identityType, role string) (*domain.Identity, error) {
	return s.upsertIdentity(authID, username, displayName, identityType, role, false)
}

// UpsertExternalIdentity is UpsertIdentity for a caller of an additional OIDC
// issuer. The first identity becomes admin only when it isn't external.
func (s *Store) UpsertExternalIdentity(authID, username, displayName, identityType, role string) (*domain.Identity, error) {
	return s.upsertIdentity(authID, username, displayName, identityType, role, true)
}

func (s *Store) upsertIdentity(authID, username, displayName, identityType, role string, external bool) (*domain.Identity, error) {
	for range maxUpsertAttempts {
		id, err := s.tryUpsertIdentity(authID, username, displayName, identityType, role, external)
		if err != nil {
			return nil, err
		}
		if id != "" {
			return s.GetIdentityByID(id)
		}
	}
	return nil, fmt.Errorf("upsert identity %s: too many concurrent sign-ins", username)
}

// tryUpsertIdentity returns "" when a concurrent sign-in changed the row first.
func (s *Store) tryUpsertIdentity(authID, username, displayName, identityType, role string, external bool) (string, error) {
	// otherAuthID also matches the row, for the key and certificate of one agent.
	otherAuthID := domain.OtherAgentAuthID(authID, username)
	if otherAuthID == "" {
		otherAuthID = authID
	}

	var holder domain.Identity
	err := s.db.QueryRow("SELECT id, COALESCE(auth_id, ''), username, type FROM identities WHERE username = $1", username).
		Scan(&holder.ID, &holder.AuthID, &holder.Username, &holder.Type)
	if err != nil && err != sql.ErrNoRows {
		return "", fmt.Errorf("upsert identity lookup by username: %w", err)
	}
	if err == nil && !holder.AllowsSignIn(authID) {
		return "", fmt.Errorf("upsert identity: %w", domain.ErrIdentityConflict)
	}

	existingID := holder.ID
	if existingID == "" {
		err := s.db.QueryRow("SELECT id FROM identities WHERE auth_id = $1", authID).Scan(&existingID)
		if err != nil && err != sql.ErrNoRows {
			return "", fmt.Errorf("upsert identity lookup by auth_id: %w", err)
		}
	}

	if existingID != "" {
		res, err := s.db.Exec(`
			UPDATE identities
			SET auth_id = $1, username = $2, display_name = $3, type = $4, external = $5
			WHERE id = $6 AND (auth_id = $7 OR (auth_id = $8 AND type <> 'user'))
		`, authID, username, displayName, identityType, external, existingID, authID, otherAuthID)
		if err != nil {
			return "", fmt.Errorf("upsert identity update: %w", err)
		}
		return idIfChanged(res, existingID)
	}

	if role == "" {
		role = "user"
	}
	var count int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM identities").Scan(&count); err != nil {
		return "", fmt.Errorf("upsert identity count: %w", err)
	}
	if count == 0 && !external {
		role = "admin"
	} else if identityType == "service" && role != "admin" {
		role = "bot"
	}
	newID, err := newIdentityID()
	if err != nil {
		return "", err
	}
	res, err := s.db.Exec(`
		INSERT INTO identities (id, auth_id, username, display_name, type, role, external)
		VALUES ($1, $2, $3, $4, $5, $6, $7) ON CONFLICT DO NOTHING
	`, newID, authID, username, displayName, identityType, role, external)
	if err != nil {
		return "", fmt.Errorf("upsert identity insert: %w", err)
	}
	return idIfChanged(res, newID)
}

func idIfChanged(res sql.Result, id string) (string, error) {
	n, err := res.RowsAffected()
	if err != nil {
		return "", fmt.Errorf("upsert identity: %w", err)
	}
	if n == 0 {
		return "", nil
	}
	return id, nil
}

// MarkExternalIdentities marks the identities whose auth ID matches as external
// and returns how many it changed. It never unmarks one.
func (s *Store) MarkExternalIdentities(match func(authID string) bool) (int, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()

	rows, err := tx.Query("SELECT id, auth_id FROM identities WHERE auth_id IS NOT NULL AND NOT external")
	if err != nil {
		return 0, fmt.Errorf("mark external identities: %w", err)
	}
	defer rows.Close()
	matched := make(map[string]string) // auth ID by ID
	for rows.Next() {
		var id, authID string
		if err := rows.Scan(&id, &authID); err != nil {
			return 0, fmt.Errorf("mark external identities: %w", err)
		}
		if match(authID) {
			matched[id] = authID
		}
	}
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("mark external identities: %w", err)
	}
	for id, authID := range matched {
		if _, err := tx.Exec("UPDATE identities SET external = TRUE WHERE id = $1 AND auth_id = $2", id, authID); err != nil {
			return 0, fmt.Errorf("mark external identities: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit external identities: %w", err)
	}
	return len(matched), nil
}

// RebindIdentity links username's identity to a new auth ID and returns the
// previous one. Only the admin CLI calls it.
func (s *Store) RebindIdentity(username, authID string) (string, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return "", fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()

	var id, oldAuthID string
	err = tx.QueryRow("SELECT id, COALESCE(auth_id, '') FROM identities WHERE username = $1", username).Scan(&id, &oldAuthID)
	if err == sql.ErrNoRows {
		return "", fmt.Errorf("identity not found: %s", username)
	}
	if err != nil {
		return "", fmt.Errorf("rebind identity: %w", err)
	}
	var other string
	err = tx.QueryRow("SELECT username FROM identities WHERE auth_id = $1 AND id <> $2", authID, id).Scan(&other)
	if err == nil {
		return "", fmt.Errorf("auth ID %q already belongs to identity %q", authID, other)
	}
	if err != sql.ErrNoRows {
		return "", fmt.Errorf("rebind identity: %w", err)
	}
	if _, err := tx.Exec("UPDATE identities SET auth_id = $1 WHERE id = $2", authID, id); err != nil {
		return "", fmt.Errorf("rebind identity: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return "", fmt.Errorf("commit identity rebind: %w", err)
	}
	return oldAuthID, nil
}

func scanIdentity(scan func(dest ...any) error) (domain.Identity, error) {
	var i domain.Identity
	var deactivatedAt sql.NullTime
	if err := scan(&i.ID, &i.AuthID, &i.Username, &i.DisplayName, &i.Type, &i.Role, &i.CreatedAt, &deactivatedAt, &i.Metadata, &i.External); err != nil {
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
		"SELECT id, auth_id, username, display_name, type, role, created_at, deactivated_at, metadata, external FROM identities WHERE id = $1", id,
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
		"SELECT id, auth_id, username, display_name, type, role, created_at, deactivated_at, metadata, external FROM identities WHERE username = $1", username,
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
		"SELECT id, auth_id, username, display_name, type, role, created_at, deactivated_at, metadata, external FROM identities ORDER BY username",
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
		if _, err := tx.Exec("DELETE FROM push_registrations WHERE identity_id = $1", identityID); err != nil {
			return nil, fmt.Errorf("remove push registrations: %w", err)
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
		"media_share_links",
		"live_designs",
		"link_preview_cache",
		"user_profiles",
		"user_preferences",
		"auto_away_policy",
		"attachments",
		"attachment_prune_previews",
		"attachment_prune_runs",
		"attachment_retention_policies",
		"unused_files",
		"message_reactions",
		"message_mentions",
		"message_custom_emojis",
		"message_stickers",
		"custom_media",
		"custom_media_limits",
		"read_cursors",
		"messages",
		"channel_stars",
		"channel_members",
		"channel_aliases",
		"channel_provisionings",
		"setup_grant_changes",
		"setup_grants",
		"setup_grant_rules",
		"channels",
		"settings",
		"hive_team_snapshot",
		"identity_webhooks",
		"push_registrations",
		"external_sign_ins",
		"sessions",
		"identity_notification_preferences",
		"identities",
	}
	for _, t := range tables {
		if _, err := s.db.Exec("DELETE FROM " + t); err != nil {
			return fmt.Errorf("wipe %s: %w", t, err)
		}
	}
	if _, err := s.db.Exec("UPDATE setup_grant_state SET revision = 0"); err != nil {
		return fmt.Errorf("wipe setup grant revision: %w", err)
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
