// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"database/sql"
	"fmt"
	"strings"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// RenameChannel renames a non-DM channel by ID while keeping its ID and UUID
// stable. See RenameChannelFamily.
func (s *Store) RenameChannel(id int64, newName string) error {
	_, err := s.RenameChannelFamily(id, newName, nil)
	return err
}

// RenameChannelFamily renames a non-DM channel by ID, together with its
// sub-channels named "<old name>-...", while keeping IDs and UUIDs stable. It
// also rewrites matching auto_join_channels entries in settings. check, when not
// nil, sees each rename first, inside the transaction, and can refuse them all.
func (s *Store) RenameChannelFamily(id int64, newName string, check func(domain.ChannelRename) error) ([]domain.ChannelRename, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()

	first := domain.ChannelRename{ID: id, NewName: newName}
	var chType string
	var parentName sql.NullString
	err = tx.QueryRow(`
		SELECT c.uuid, c.name, c.public, c.type, p.name
		FROM channels c
		LEFT JOIN channels p ON c.parent_id = p.id
		WHERE c.id = $1
		FOR UPDATE OF c
	`, id).Scan(&first.UUID, &first.OldName, &first.Public, &chType, &parentName)
	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("%w: %d", domain.ErrChannelNotFound, id)
	}
	if err != nil {
		return nil, fmt.Errorf("get channel for rename: %w", err)
	}
	if chType != "channel" {
		return nil, domain.ErrCannotRenameDM
	}
	if first.OldName == newName {
		return nil, nil
	}

	// A sub-channel's display name follows its name; a top-level channel keeps its own.
	var displayName *string
	if parentName.Valid && parentName.String != "" {
		short := domain.SubChannelDisplayName(parentName.String, newName)
		displayName = &short
	}
	if check != nil {
		if err := check(first); err != nil {
			return nil, err
		}
	}
	if err := renameOne(tx, first, displayName); err != nil {
		return nil, err
	}
	renames := []domain.ChannelRename{first}

	subs, err := subChannels(tx, id)
	if err != nil {
		return nil, err
	}
	for _, sub := range subs {
		subName, ok := domain.RenamedSubChannel(first.OldName, newName, sub.OldName)
		if !ok {
			continue
		}
		sub.NewName = subName
		if check != nil {
			if err := check(sub); err != nil {
				return nil, err
			}
		}
		if err := domain.ValidateChannelName(subName); err != nil {
			return nil, err
		}
		if err := renameOne(tx, sub, nil); err != nil {
			return nil, err
		}
		renames = append(renames, sub)
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit rename: %w", err)
	}
	return renames, nil
}

// subChannels returns the sub-channels of a channel with OldName set.
func subChannels(tx *sql.Tx, parentID int64) ([]domain.ChannelRename, error) {
	rows, err := tx.Query("SELECT id, uuid, name, public FROM channels WHERE parent_id = $1 ORDER BY name FOR UPDATE", parentID)
	if err != nil {
		return nil, fmt.Errorf("list sub-channels: %w", err)
	}
	defer rows.Close()
	var subs []domain.ChannelRename
	for rows.Next() {
		var sub domain.ChannelRename
		if err := rows.Scan(&sub.ID, &sub.UUID, &sub.OldName, &sub.Public); err != nil {
			return nil, fmt.Errorf("scan sub-channel: %w", err)
		}
		subs = append(subs, sub)
	}
	return subs, rows.Err()
}

// renameOne renames a single channel inside a rename transaction. A nil
// displayName keeps the current one.
func renameOne(tx *sql.Tx, r domain.ChannelRename, displayName *string) error {
	var existingID int64
	err := tx.QueryRow("SELECT id FROM channels WHERE name = $1", r.NewName).Scan(&existingID)
	if err == nil {
		return fmt.Errorf("%w: %s", domain.ErrChannelExists, r.NewName)
	}
	if err != sql.ErrNoRows {
		return fmt.Errorf("check target channel name: %w", err)
	}
	if err := renameAliases(tx, r.ID, r.OldName, r.NewName); err != nil {
		return err
	}
	if _, err := tx.Exec("UPDATE channels SET name = $1, display_name = COALESCE($2::text, display_name) WHERE id = $3", r.NewName, displayName, r.ID); err != nil {
		if lower := strings.ToLower(err.Error()); strings.Contains(lower, "unique") || strings.Contains(lower, "23505") {
			return fmt.Errorf("%w: %s", domain.ErrChannelExists, r.NewName)
		}
		return fmt.Errorf("rename channel: %w", err)
	}
	if err := recordOldNameAlias(tx, r.ID, r.OldName, r.NewName); err != nil {
		return err
	}

	var autoJoinRaw string
	err = tx.QueryRow("SELECT value FROM settings WHERE key = $1", domain.SettingAutoJoinChannels).Scan(&autoJoinRaw)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read auto_join_channels: %w", err)
	}
	if updated, changed := domain.RewriteAutoJoinChannel(autoJoinRaw, r.OldName, r.NewName); changed {
		if _, err := tx.Exec("UPDATE settings SET value = $1 WHERE key = $2", updated, domain.SettingAutoJoinChannels); err != nil {
			return fmt.Errorf("update auto_join_channels: %w", err)
		}
	}
	return nil
}

// MoveChannel makes a channel a sub-channel of parentID, or a top-level channel
// when parentID is nil. Only the parent, the display name and the stored team
// change: sub-channels read as their parent's team, so the stored one is
// cleared under a parent and taken over from the parent at the top level. Without
// allowTeamChange, a move that would change the team it reads as is refused.
func (s *Store) MoveChannel(id int64, parentID *int64, allowTeamChange bool) error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()

	var name, chType string
	var public bool
	var curParent sql.NullInt64
	var archivedAt sql.NullTime
	err = tx.QueryRow("SELECT name, type, public, parent_id, archived_at FROM channels WHERE id = $1 FOR UPDATE", id).
		Scan(&name, &chType, &public, &curParent, &archivedAt)
	if err == sql.ErrNoRows {
		return fmt.Errorf("%w: %d", domain.ErrChannelNotFound, id)
	}
	if err != nil {
		return fmt.Errorf("get channel for move: %w", err)
	}
	if chType != "channel" {
		return domain.ErrCannotMoveDM
	}
	if archivedAt.Valid {
		return domain.ErrChannelArchived
	}

	if parentID == nil {
		if !curParent.Valid {
			return nil
		}
		if _, err := tx.Exec(
			"UPDATE channels SET parent_id = NULL, display_name = '', team_id = (SELECT p.team_id FROM channels p WHERE p.id = $1) WHERE id = $2",
			curParent.Int64, id,
		); err != nil {
			return fmt.Errorf("move channel to the top level: %w", err)
		}
		return commitMove(tx)
	}

	if *parentID == id {
		return domain.ErrParentIsSelf
	}
	if curParent.Valid && curParent.Int64 == *parentID {
		return nil
	}
	var pName, pType string
	var pPublic bool
	var pParent sql.NullInt64
	var pArchivedAt sql.NullTime
	err = tx.QueryRow("SELECT name, type, public, parent_id, archived_at FROM channels WHERE id = $1 FOR UPDATE", *parentID).
		Scan(&pName, &pType, &pPublic, &pParent, &pArchivedAt)
	if err == sql.ErrNoRows {
		return fmt.Errorf("%w: %d", domain.ErrChannelNotFound, *parentID)
	}
	if err != nil {
		return fmt.Errorf("get parent channel: %w", err)
	}
	switch {
	case pType != "channel":
		return domain.ErrInvalidParentChannel
	case pParent.Valid:
		return domain.ErrMaxChannelDepth
	case pArchivedAt.Valid:
		return domain.ErrChannelArchived
	case public && !pPublic:
		return domain.ErrPublicSubChannel
	}
	var children int
	if err := tx.QueryRow("SELECT COUNT(*) FROM channels WHERE parent_id = $1", id).Scan(&children); err != nil {
		return fmt.Errorf("count sub-channels: %w", err)
	}
	if children > 0 {
		return domain.ErrChannelHasSubChannels
	}
	if !allowTeamChange {
		var sameTeam bool
		if err := tx.QueryRow(`
			SELECT COALESCE(CASE WHEN c.parent_id IS NULL THEN c.team_id ELSE p.team_id END, '') =
				COALESCE((SELECT n.team_id FROM channels n WHERE n.id = $1), '')
			FROM channels c
			LEFT JOIN channels p ON c.parent_id = p.id
			WHERE c.id = $2
		`, *parentID, id).Scan(&sameTeam); err != nil {
			return fmt.Errorf("compare teams: %w", err)
		}
		if !sameTeam {
			return domain.ErrMoveChangesTeam
		}
	}
	if _, err := tx.Exec(
		"UPDATE channels SET parent_id = $1, display_name = $2, team_id = NULL WHERE id = $3",
		*parentID, domain.SubChannelDisplayName(pName, name), id,
	); err != nil {
		return fmt.Errorf("move channel: %w", err)
	}
	return commitMove(tx)
}

// ImportChannelParent restores a sub-channel's parent and label from a backup.
// The stored team is cleared because a sub-channel reads as its parent's.
func (s *Store) ImportChannelParent(id, parentID int64, displayName string) error {
	res, err := s.db.Exec("UPDATE channels SET parent_id = $1, display_name = $2, team_id = NULL WHERE id = $3 AND type = 'channel'", parentID, displayName, id)
	if err != nil {
		return fmt.Errorf("import channel parent: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("import channel parent rows: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("%w: %d", domain.ErrChannelNotFound, id)
	}
	return nil
}

func commitMove(tx *sql.Tx) error {
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit move: %w", err)
	}
	return nil
}
