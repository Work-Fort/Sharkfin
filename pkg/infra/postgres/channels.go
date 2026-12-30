// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// insertNewMember is the statement that makes identity $2 a member of channel $1.
// The membership starts at the level the identity chose for new channels, or
// at "mentions"; in a DM it is always "all".
const insertNewMember = `
	INSERT INTO channel_members (channel_id, identity_id, notify_level)
	VALUES ($1, $2, CASE
		WHEN (SELECT type FROM channels WHERE id = $1) = 'dm' THEN '` + domain.NotifyAll + `'
		ELSE COALESCE(
			(SELECT default_channel_notify_level FROM identity_notification_preferences WHERE identity_id = $2),
			'` + domain.NotifyMentions + `')
		END)`

// CreateChannel creates a channel with the given members in a transaction.
// channelType should be "channel" or "dm".
func (s *Store) CreateChannel(name string, public bool, memberIDs []string, channelType string) (int64, error) {
	if channelType == "" {
		channelType = "channel"
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()

	if channelType == "channel" {
		if err := rejectAliasName(tx, name); err != nil {
			return 0, err
		}
	}

	var chID int64
	err = tx.QueryRow(
		"INSERT INTO channels (uuid, name, public, type) VALUES ($1, $2, $3, $4) RETURNING id",
		uuid.New().String(), name, public, channelType,
	).Scan(&chID)
	if err != nil {
		return 0, fmt.Errorf("insert channel: %w", err)
	}

	for _, id := range memberIDs {
		if _, err := tx.Exec(insertNewMember, chID, id); err != nil {
			return 0, fmt.Errorf("insert member %s: %w", id, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit: %w", err)
	}
	return chID, nil
}

// CreateSubChannel creates a depth-2 sub-channel under parentID. Members
// start at the level they chose for new channels, and parent watchers are not
// auto-subscribed.
func (s *Store) CreateSubChannel(parentID int64, name string, displayName string, public bool, creatorID string, memberIDs []string) (int64, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()

	var pType string
	var pParentID sql.NullInt64
	var pArchivedAt sql.NullTime
	err = tx.QueryRow("SELECT type, parent_id, archived_at FROM channels WHERE id = $1 FOR UPDATE", parentID).Scan(&pType, &pParentID, &pArchivedAt)
	if err == sql.ErrNoRows {
		return 0, fmt.Errorf("%w: %d", domain.ErrChannelNotFound, parentID)
	}
	if err != nil {
		return 0, fmt.Errorf("get parent channel: %w", err)
	}
	if pType != "channel" {
		return 0, domain.ErrInvalidParentChannel
	}
	if pParentID.Valid {
		return 0, domain.ErrMaxChannelDepth
	}
	if pArchivedAt.Valid {
		return 0, domain.ErrChannelArchived
	}

	if err := rejectAliasName(tx, name); err != nil {
		return 0, err
	}

	var chID int64
	err = tx.QueryRow(
		"INSERT INTO channels (uuid, name, display_name, public, type, parent_id) VALUES ($1, $2, $3, $4, 'channel', $5) RETURNING id",
		uuid.New().String(), name, displayName, public, parentID,
	).Scan(&chID)
	if err != nil {
		lower := strings.ToLower(err.Error())
		if strings.Contains(lower, "unique") || strings.Contains(err.Error(), "23505") {
			return 0, fmt.Errorf("%w: %s", domain.ErrChannelExists, name)
		}
		return 0, fmt.Errorf("insert sub-channel: %w", channelUseError(err))
	}

	seen := make(map[string]bool)
	if creatorID != "" {
		seen[creatorID] = true
		if _, err := tx.Exec(insertNewMember, chID, creatorID); err != nil {
			return 0, fmt.Errorf("insert creator %s: %w", creatorID, err)
		}
	}
	for _, id := range memberIDs {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		if _, err := tx.Exec(insertNewMember, chID, id); err != nil {
			return 0, fmt.Errorf("insert member %s: %w", id, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit: %w", err)
	}
	return chID, nil
}

const channelSelectCols = `c.id, c.uuid, c.name, c.display_name, c.parent_id, COALESCE(p.uuid, ''), COALESCE(p.name, ''), c.public, c.type, c.created_at, c.archived_at, c.archived_by, COALESCE(CASE WHEN c.parent_id IS NULL THEN c.team_id ELSE p.team_id END, ''), COALESCE(c.default_level, ''), COALESCE(c.audience_mode, ''), COALESCE(c.audience_team_id, ''), COALESCE(c.project_id, ''), c.revision`

func scanChannel(scan func(dest ...any) error) (domain.Channel, error) {
	var ch domain.Channel
	var parentID sql.NullInt64
	var archivedAt sql.NullTime
	if err := scan(&ch.ID, &ch.UUID, &ch.Name, &ch.DisplayName, &parentID, &ch.ParentUUID, &ch.ParentName, &ch.Public, &ch.Type, &ch.CreatedAt, &archivedAt, &ch.ArchivedBy, &ch.TeamID, &ch.DefaultLevel, &ch.Audience, &ch.AudienceTeamID, &ch.ProjectID, &ch.Revision); err != nil {
		return domain.Channel{}, err
	}
	if parentID.Valid {
		pid := parentID.Int64
		ch.ParentID = &pid
	}
	if archivedAt.Valid {
		t := archivedAt.Time
		ch.ArchivedAt = &t
	}
	return ch, nil
}

// GetChannelByID returns a channel by its ID.
func (s *Store) GetChannelByID(id int64) (*domain.Channel, error) {
	row := s.db.QueryRow(
		"SELECT "+channelSelectCols+" FROM channels c LEFT JOIN channels p ON c.parent_id = p.id WHERE c.id = $1",
		id,
	)
	ch, err := scanChannel(row.Scan)
	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("%w: %d", domain.ErrChannelNotFound, id)
	}
	if err != nil {
		return nil, fmt.Errorf("get channel: %w", err)
	}
	return s.withAliases(&ch)
}

// GetChannelByUUID returns a channel by its immutable UUID.
func (s *Store) GetChannelByUUID(chUUID string) (*domain.Channel, error) {
	row := s.db.QueryRow(
		"SELECT "+channelSelectCols+" FROM channels c LEFT JOIN channels p ON c.parent_id = p.id WHERE c.uuid = $1",
		strings.ToLower(chUUID),
	)
	ch, err := scanChannel(row.Scan)
	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("%w: %s", domain.ErrChannelNotFound, chUUID)
	}
	if err != nil {
		return nil, fmt.Errorf("get channel by uuid: %w", err)
	}
	return s.withAliases(&ch)
}

// GetChannelByName returns a channel by its name.
func (s *Store) GetChannelByName(name string) (*domain.Channel, error) {
	row := s.db.QueryRow(
		"SELECT "+channelSelectCols+" FROM channels c LEFT JOIN channels p ON c.parent_id = p.id WHERE c.name = $1",
		name,
	)
	ch, err := scanChannel(row.Scan)
	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("%w: %s", domain.ErrChannelNotFound, name)
	}
	if err != nil {
		return nil, fmt.Errorf("get channel: %w", err)
	}
	return s.withAliases(&ch)
}

// GetChannelByRef resolves a channel by UUID (when ref parses as a UUID), by
// live name, then by alias (a former name, matched case-insensitively).
func (s *Store) GetChannelByRef(ref string) (*domain.Channel, error) {
	if _, err := uuid.Parse(ref); err == nil {
		ch, err := s.GetChannelByUUID(ref)
		if err == nil {
			return ch, nil
		}
		if !errors.Is(err, domain.ErrChannelNotFound) {
			return nil, err
		}
	}
	ch, err := s.GetChannelByName(ref)
	if err == nil || !errors.Is(err, domain.ErrChannelNotFound) {
		return ch, err
	}
	return s.getChannelByAlias(ref)
}

// SetChannelUUID updates a channel's stored UUID (used by backup restore).
func (s *Store) SetChannelUUID(id int64, chUUID string) error {
	if chUUID == "" {
		return nil
	}
	res, err := s.db.Exec("UPDATE channels SET uuid = $1 WHERE id = $2", strings.ToLower(chUUID), id)
	if err != nil {
		return fmt.Errorf("set channel uuid: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("set channel uuid rows: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("%w: %d", domain.ErrChannelNotFound, id)
	}
	return nil
}

// SetChannelDisplayName sets a top-level channel's display name; "" clears it.
func (s *Store) SetChannelDisplayName(id int64, displayName string) error {
	res, err := s.db.Exec("UPDATE channels SET display_name = $1 WHERE id = $2 AND type = 'channel' AND parent_id IS NULL", displayName, id)
	if err != nil {
		return fmt.Errorf("set channel display name: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("set channel display name rows: %w", err)
	}
	if n == 1 {
		return nil
	}
	ch, err := s.GetChannelByID(id)
	if err != nil {
		return err
	}
	if ch.ParentID != nil {
		return domain.ErrSubChannelDisplayName
	}
	return domain.ErrCannotRenameDM
}

// SetChannelPublic sets a non-DM channel's visibility and ends its audience. It never touches the
// channel's sub-channels, members or messages.
func (s *Store) SetChannelPublic(id int64, public bool) error {
	res, err := s.db.Exec("UPDATE channels SET public = $1, audience_mode = NULL, audience_team_id = NULL WHERE id = $2 AND type = 'channel'", public, id)
	if err != nil {
		return fmt.Errorf("set channel visibility: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("set channel visibility rows: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("%w: %d", domain.ErrChannelNotFound, id)
	}
	return nil
}

// SetChannelTeam sets the Hive team ID of a top-level channel, or clears it when
// teamID is empty. Sub-channels always read as their parent's team.
func (s *Store) SetChannelTeam(id int64, teamID string) error {
	res, err := s.db.Exec("UPDATE channels SET team_id = NULLIF($1, '') WHERE id = $2 AND type = 'channel' AND parent_id IS NULL", teamID, id)
	if err != nil {
		return fmt.Errorf("set channel team: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("set channel team rows: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("%w: %d", domain.ErrChannelNotFound, id)
	}
	return nil
}

// SetChannelDefault makes new users join a non-DM channel at the given
// notification level, or stops that when level is empty.
func (s *Store) SetChannelDefault(id int64, level string) error {
	return setChannelDefault(s.db, id, level)
}

// ReplaceDefaultChannels makes exactly the given channels (ID to notification
// level) the default channels. The same transaction records that the flags are
// migrated, so the one-time migration never runs over them.
func (s *Store) ReplaceDefaultChannels(levels map[int64]string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec("UPDATE channels SET default_level = NULL WHERE default_level IS NOT NULL"); err != nil {
		return fmt.Errorf("clear default channels: %w", err)
	}
	for id, level := range levels {
		if err := setChannelDefault(tx, id, level); err != nil {
			return err
		}
	}
	if err := setSetting(tx, domain.SettingDefaultChannelsMigrated, "true"); err != nil {
		return fmt.Errorf("record default channel migration: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit default channels: %w", err)
	}
	return nil
}

func setChannelDefault(db interface {
	Exec(query string, args ...any) (sql.Result, error)
}, id int64, level string) error {
	res, err := db.Exec("UPDATE channels SET default_level = NULLIF($1, '') WHERE id = $2 AND type = 'channel'", level, id)
	if err != nil {
		return fmt.Errorf("set default channel: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("set default channel rows: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("%w: %d", domain.ErrChannelNotFound, id)
	}
	return nil
}

// HasJoinedDefaults reports whether the identity already got the default channels.
func (s *Store) HasJoinedDefaults(identityID string) (bool, error) {
	var joined bool
	if err := s.db.QueryRow("SELECT defaults_joined FROM identities WHERE id = $1", identityID).Scan(&joined); err != nil {
		return false, fmt.Errorf("get defaults joined: %w", err)
	}
	return joined, nil
}

// MarkDefaultsJoined records that the identity got the default channels.
func (s *Store) MarkDefaultsJoined(identityID string) error {
	if _, err := s.db.Exec("UPDATE identities SET defaults_joined = TRUE WHERE id = $1", identityID); err != nil {
		return fmt.Errorf("mark defaults joined: %w", err)
	}
	return nil
}

// SetChannelArchived sets or clears archived_at / archived_by for a non-DM channel.
func (s *Store) SetChannelArchived(id int64, archived bool, archivedBy string) (*domain.Channel, error) {
	var name, chType string
	if err := s.db.QueryRow("SELECT name, type FROM channels WHERE id = $1", id).Scan(&name, &chType); err != nil {
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf("%w: %d", domain.ErrChannelNotFound, id)
		}
		return nil, fmt.Errorf("get channel for archive: %w", err)
	}
	if chType != "channel" {
		return nil, domain.ErrCannotArchiveDM
	}
	if archived && strings.EqualFold(name, "general") {
		return nil, domain.ErrCannotArchiveGeneral
	}

	if archived {
		if _, err := s.db.Exec(
			"UPDATE channels SET archived_at = CURRENT_TIMESTAMP, archived_by = $1 WHERE id = $2",
			archivedBy, id,
		); err != nil {
			return nil, fmt.Errorf("archive channel: %w", err)
		}
	} else {
		if _, err := s.db.Exec(
			"UPDATE channels SET archived_at = NULL, archived_by = '' WHERE id = $1",
			id,
		); err != nil {
			return nil, fmt.Errorf("unarchive channel: %w", err)
		}
	}
	return s.GetChannelByID(id)
}

// ImportChannelArchived restores a channel's archived state from a backup.
func (s *Store) ImportChannelArchived(id int64, archivedAt time.Time, archivedBy string) error {
	res, err := s.db.Exec("UPDATE channels SET archived_at = $1, archived_by = $2 WHERE id = $3 AND type = 'channel'", archivedAt.UTC(), archivedBy, id)
	if err != nil {
		return fmt.Errorf("import channel archived: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("import channel archived rows: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("%w: %d", domain.ErrChannelNotFound, id)
	}
	return nil
}

// ListChannelsForUser returns non-DM channels visible to an identity:
// all public channels plus private channels where the identity is a member.
// Each result includes whether the identity is a member.
func (s *Store) ListChannelsForUser(identityID string) ([]domain.ChannelWithMembership, error) {
	rows, err := s.db.Query(`
		SELECT DISTINCT `+channelSelectCols+`,
			CASE WHEN cm.identity_id IS NOT NULL THEN TRUE ELSE FALSE END AS member,
			COALESCE(`+effectiveNotifyLevel("cm", time.Now())+`, '') AS notify_level,
			COALESCE(cm.notify_critical, FALSE) AS notify_critical,
			CASE WHEN cs.identity_id IS NOT NULL THEN TRUE ELSE FALSE END AS starred
		FROM channels c
		LEFT JOIN channels p ON c.parent_id = p.id
		LEFT JOIN channel_members cm ON c.id = cm.channel_id AND cm.identity_id = $1
		LEFT JOIN channel_stars cs ON c.id = cs.channel_id AND cs.identity_id = $2
		WHERE c.type = 'channel' AND (c.public = TRUE OR cm.identity_id IS NOT NULL)
		ORDER BY c.name
	`, identityID, identityID)
	if err != nil {
		return nil, fmt.Errorf("list channels: %w", err)
	}
	defer rows.Close()

	var channels []domain.ChannelWithMembership
	for rows.Next() {
		var ch domain.ChannelWithMembership
		var parentID sql.NullInt64
		var archivedAt sql.NullTime
		if err := rows.Scan(&ch.ID, &ch.UUID, &ch.Name, &ch.DisplayName, &parentID, &ch.ParentUUID, &ch.ParentName, &ch.Public, &ch.Type, &ch.CreatedAt, &archivedAt, &ch.ArchivedBy, &ch.TeamID, &ch.DefaultLevel, &ch.Audience, &ch.AudienceTeamID, &ch.ProjectID, &ch.Revision, &ch.Member, &ch.NotifyLevel, &ch.NotifyCritical, &ch.Starred); err != nil {
			return nil, fmt.Errorf("scan channel: %w", err)
		}
		if parentID.Valid {
			pid := parentID.Int64
			ch.ParentID = &pid
		}
		if archivedAt.Valid {
			t := archivedAt.Time
			ch.ArchivedAt = &t
		}
		channels = append(channels, ch)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	if err := s.hydrateListAliases(channels); err != nil {
		return nil, err
	}
	return channels, nil
}

// ListAllChannelsWithMembership returns all non-DM channels with membership status for the given identity.
func (s *Store) ListAllChannelsWithMembership(identityID string) ([]domain.ChannelWithMembership, error) {
	rows, err := s.db.Query(`
		SELECT `+channelSelectCols+`,
			CASE WHEN cm.identity_id IS NOT NULL THEN TRUE ELSE FALSE END AS member,
			COALESCE(`+effectiveNotifyLevel("cm", time.Now())+`, '') AS notify_level,
			COALESCE(cm.notify_critical, FALSE) AS notify_critical,
			CASE WHEN cs.identity_id IS NOT NULL THEN TRUE ELSE FALSE END AS starred
		FROM channels c
		LEFT JOIN channels p ON c.parent_id = p.id
		LEFT JOIN channel_members cm ON c.id = cm.channel_id AND cm.identity_id = $1
		LEFT JOIN channel_stars cs ON c.id = cs.channel_id AND cs.identity_id = $2
		WHERE c.type = 'channel'
		ORDER BY c.name
	`, identityID, identityID)
	if err != nil {
		return nil, fmt.Errorf("list all channels: %w", err)
	}
	defer rows.Close()

	var channels []domain.ChannelWithMembership
	for rows.Next() {
		var ch domain.ChannelWithMembership
		var parentID sql.NullInt64
		var archivedAt sql.NullTime
		if err := rows.Scan(&ch.ID, &ch.UUID, &ch.Name, &ch.DisplayName, &parentID, &ch.ParentUUID, &ch.ParentName, &ch.Public, &ch.Type, &ch.CreatedAt, &archivedAt, &ch.ArchivedBy, &ch.TeamID, &ch.DefaultLevel, &ch.Audience, &ch.AudienceTeamID, &ch.ProjectID, &ch.Revision, &ch.Member, &ch.NotifyLevel, &ch.NotifyCritical, &ch.Starred); err != nil {
			return nil, fmt.Errorf("scan channel: %w", err)
		}
		if parentID.Valid {
			pid := parentID.Int64
			ch.ParentID = &pid
		}
		if archivedAt.Valid {
			t := archivedAt.Time
			ch.ArchivedAt = &t
		}
		channels = append(channels, ch)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	if err := s.hydrateListAliases(channels); err != nil {
		return nil, err
	}
	return channels, nil
}

// AddChannelMember adds an identity to a channel, at the notify level it chose
// for new channels.
func (s *Store) AddChannelMember(channelID int64, identityID string) error {
	_, err := s.db.Exec(insertNewMember, channelID, identityID)
	if err != nil {
		return fmt.Errorf("add member: %w", channelUseError(err))
	}
	return nil
}

// ChannelMemberUsernames returns the usernames of all members of a channel.
func (s *Store) ChannelMemberUsernames(channelID int64) ([]string, error) {
	rows, err := s.db.Query(`
		SELECT i.username FROM channel_members cm
		JOIN identities i ON cm.identity_id = i.id
		WHERE cm.channel_id = $1
		ORDER BY i.username
	`, channelID)
	if err != nil {
		return nil, fmt.Errorf("channel member usernames: %w", err)
	}
	defer rows.Close()

	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("scan username: %w", err)
		}
		names = append(names, name)
	}
	return names, rows.Err()
}

// ChannelMemberIdentities returns the identities of all members of a channel.
func (s *Store) ChannelMemberIdentities(channelID int64) ([]domain.Identity, error) {
	rows, err := s.db.Query(`
		SELECT i.id, i.auth_id, i.username, i.display_name, i.type, i.role, i.created_at, i.deactivated_at, i.metadata, i.external
		FROM channel_members cm
		JOIN identities i ON cm.identity_id = i.id
		WHERE cm.channel_id = $1
		ORDER BY i.username
	`, channelID)
	if err != nil {
		return nil, fmt.Errorf("channel member identities: %w", err)
	}
	defer rows.Close()

	var members []domain.Identity
	for rows.Next() {
		ident, err := scanIdentity(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("scan identity: %w", err)
		}
		members = append(members, ident)
	}
	return members, rows.Err()
}

// GetServiceMemberUsernames returns usernames of service-type members of a channel.
func (s *Store) GetServiceMemberUsernames(channelID int64) ([]string, error) {
	rows, err := s.db.Query(`
		SELECT i.username FROM channel_members cm
		JOIN identities i ON cm.identity_id = i.id
		WHERE cm.channel_id = $1 AND i.type = 'service'
		ORDER BY i.username
	`, channelID)
	if err != nil {
		return nil, fmt.Errorf("service member usernames: %w", err)
	}
	defer rows.Close()

	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("scan username: %w", err)
		}
		names = append(names, name)
	}
	return names, rows.Err()
}

// IsChannelMember returns true if the identity is a member of the channel.
func (s *Store) IsChannelMember(channelID int64, identityID string) (bool, error) {
	var count int
	err := s.db.QueryRow(
		"SELECT COUNT(*) FROM channel_members WHERE channel_id = $1 AND identity_id = $2",
		channelID, identityID,
	).Scan(&count)
	if err != nil {
		return false, fmt.Errorf("check membership: %w", err)
	}
	return count > 0, nil
}

// SetChannelNotifyLevel upserts membership and sets the notification level for identityID on channelID.
func (s *Store) SetChannelNotifyLevel(channelID int64, identityID string, level string) error {
	if !domain.ValidNotifyLevel(level) {
		return fmt.Errorf("invalid notify level %q", level)
	}
	_, err := s.db.Exec(`
		INSERT INTO channel_members (channel_id, identity_id, notify_level)
		VALUES ($1, $2, $3)
		ON CONFLICT (channel_id, identity_id) DO UPDATE SET notify_level = EXCLUDED.notify_level,
			notify_expires_at = NULL, notify_revert_level = NULL
	`, channelID, identityID, level)
	if err != nil {
		return fmt.Errorf("set channel notify level: %w", channelUseError(err))
	}
	return nil
}

// GetChannelNotifyLevel reports membership and the configured notification level for identityID on channelID.
func (s *Store) GetChannelNotifyLevel(channelID int64, identityID string) (bool, string, error) {
	n, err := s.GetChannelNotify(channelID, identityID)
	return n.Member, n.Level, err
}

// GetChannelNotify returns identityID's notification settings for channelID.
func (s *Store) GetChannelNotify(channelID int64, identityID string) (domain.ChannelNotify, error) {
	n := domain.ChannelNotify{Member: true}
	err := s.db.QueryRow(
		"SELECT "+effectiveNotifyLevel("cm", time.Now())+", cm.notify_critical FROM channel_members cm WHERE cm.channel_id = $1 AND cm.identity_id = $2",
		channelID, identityID,
	).Scan(&n.Level, &n.Critical)
	if err == sql.ErrNoRows {
		return domain.ChannelNotify{}, nil
	}
	if err != nil {
		return domain.ChannelNotify{}, fmt.Errorf("get channel notify: %w", err)
	}
	return n, nil
}

// SetChannelNotifyCritical marks a channel or DM critical for a member, or not.
func (s *Store) SetChannelNotifyCritical(channelID int64, identityID string, critical bool) error {
	res, err := s.db.Exec("UPDATE channel_members SET notify_critical = $1 WHERE channel_id = $2 AND identity_id = $3", critical, channelID, identityID)
	if err != nil {
		return fmt.Errorf("set channel notify critical: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("set channel notify critical rows: %w", err)
	}
	if n == 0 {
		return domain.ErrNotChannelMember
	}
	return nil
}

// ListCriticalMembers returns the members who marked a channel or DM critical.
func (s *Store) ListCriticalMembers(channelID int64) ([]domain.CriticalMember, error) {
	rows, err := s.db.Query(`
		SELECT i.username,
			CASE WHEN cm.notify_expires_at IS NULL THEN cm.notify_level ELSE COALESCE(cm.notify_revert_level, 'mentions') END
		FROM channel_members cm
		JOIN identities i ON cm.identity_id = i.id
		WHERE cm.channel_id = $1 AND cm.notify_critical
		ORDER BY i.username
	`, channelID)
	if err != nil {
		return nil, fmt.Errorf("list critical members: %w", err)
	}
	defer rows.Close()
	var members []domain.CriticalMember
	for rows.Next() {
		var m domain.CriticalMember
		if err := rows.Scan(&m.Username, &m.Level); err != nil {
			return nil, fmt.Errorf("scan critical member: %w", err)
		}
		members = append(members, m)
	}
	return members, rows.Err()
}

// ListChannelWatches returns all non-DM channels where identityID is a member along with notify_level.
func (s *Store) ListChannelWatches(identityID string) ([]domain.ChannelWatch, error) {
	now := time.Now()
	rows, err := s.db.Query(`
		SELECT c.id, c.uuid, c.name, c.type, c.public, COALESCE(c.audience_mode, ''), COALESCE(c.audience_team_id, ''), `+effectiveNotifyLevel("cm", now)+`, cm.notify_critical,
			CASE WHEN cm.notify_expires_at > `+strconv.FormatInt(now.Unix(), 10)+` THEN cm.notify_expires_at END
		FROM channels c
		JOIN channel_members cm ON c.id = cm.channel_id AND cm.identity_id = $1
		WHERE c.type = 'channel'
		ORDER BY c.name
	`, identityID)
	if err != nil {
		return nil, fmt.Errorf("list channel watches: %w", err)
	}
	defer rows.Close()

	var watches []domain.ChannelWatch
	for rows.Next() {
		var w domain.ChannelWatch
		var expires sql.NullInt64
		if err := rows.Scan(&w.ChannelID, &w.ChannelUUID, &w.Channel, &w.ChannelType, &w.Public, &w.Audience, &w.AudienceTeamID, &w.NotifyLevel, &w.NotifyCritical, &expires); err != nil {
			return nil, fmt.Errorf("scan channel watch: %w", err)
		}
		if expires.Valid {
			t := time.Unix(expires.Int64, 0).UTC()
			w.ExpiresAt = &t
		}
		watches = append(watches, w)
	}
	return watches, rows.Err()
}

// SetChannelStarred stars or unstars a channel for an identity. Both directions
// are idempotent.
func (s *Store) SetChannelStarred(channelID int64, identityID string, starred bool) error {
	query := "INSERT INTO channel_stars (identity_id, channel_id) VALUES ($1, $2) ON CONFLICT DO NOTHING"
	if !starred {
		query = "DELETE FROM channel_stars WHERE identity_id = $1 AND channel_id = $2"
	}
	if _, err := s.db.Exec(query, identityID, channelID); err != nil {
		return fmt.Errorf("set channel starred: %w", err)
	}
	return nil
}

// IsChannelStarred reports whether identityID has starred channelID.
func (s *Store) IsChannelStarred(channelID int64, identityID string) (bool, error) {
	var n int
	if err := s.db.QueryRow(
		"SELECT COUNT(*) FROM channel_stars WHERE identity_id = $1 AND channel_id = $2",
		identityID, channelID,
	).Scan(&n); err != nil {
		return false, fmt.Errorf("is channel starred: %w", err)
	}
	return n > 0, nil
}

// ListDMsForUser returns all DM channels the identity is a member of,
// with the other participant's info.
func (s *Store) ListDMsForUser(identityID string) ([]domain.DMInfo, error) {
	rows, err := s.db.Query(`
		SELECT c.id, c.uuid, c.name, i.username,
			`+effectiveNotifyLevel("cm1", time.Now())+`, cm1.notify_critical,
			CASE WHEN cs.identity_id IS NOT NULL THEN TRUE ELSE FALSE END AS starred
		FROM channels c
		JOIN channel_members cm1 ON c.id = cm1.channel_id AND cm1.identity_id = $1
		JOIN channel_members cm2 ON c.id = cm2.channel_id AND cm2.identity_id != $2
		JOIN identities i ON cm2.identity_id = i.id
		LEFT JOIN channel_stars cs ON c.id = cs.channel_id AND cs.identity_id = $3
		WHERE c.type = 'dm'
		ORDER BY i.username
	`, identityID, identityID, identityID)
	if err != nil {
		return nil, fmt.Errorf("list dms: %w", err)
	}
	defer rows.Close()

	var dms []domain.DMInfo
	for rows.Next() {
		var dm domain.DMInfo
		if err := rows.Scan(&dm.ChannelID, &dm.ChannelUUID, &dm.ChannelName, &dm.OtherUsername, &dm.NotifyLevel, &dm.NotifyCritical, &dm.Starred); err != nil {
			return nil, fmt.Errorf("scan dm: %w", err)
		}
		dms = append(dms, dm)
	}
	return dms, rows.Err()
}

// ListAllDMs returns all DM channels with both participants (admin view).
func (s *Store) ListAllDMs() ([]domain.AllDMInfo, error) {
	rows, err := s.db.Query(`
		SELECT c.id, c.uuid, c.name, i.username
		FROM channels c
		JOIN channel_members cm ON c.id = cm.channel_id
		JOIN identities i ON cm.identity_id = i.id
		WHERE c.type = 'dm'
		ORDER BY c.name, i.username
	`)
	if err != nil {
		return nil, fmt.Errorf("list all dms: %w", err)
	}
	defer rows.Close()

	// Build map preserving insertion order.
	type entry struct {
		info  domain.AllDMInfo
		index int
	}
	dmMap := make(map[string]*entry)
	var order []string
	for rows.Next() {
		var chID int64
		var chUUID, chName string
		var username string
		if err := rows.Scan(&chID, &chUUID, &chName, &username); err != nil {
			return nil, fmt.Errorf("scan dm: %w", err)
		}
		e, ok := dmMap[chName]
		if !ok {
			e = &entry{
				info: domain.AllDMInfo{
					ChannelID:   chID,
					ChannelUUID: chUUID,
					ChannelName: chName,
				},
				index: len(order),
			}
			dmMap[chName] = e
			order = append(order, chName)
		}
		// Fill User1 then User2 in order of appearance (sorted by username).
		if e.info.User1Username == "" {
			e.info.User1Username = username
		} else {
			e.info.User2Username = username
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	dms := make([]domain.AllDMInfo, 0, len(order))
	for _, name := range order {
		dms = append(dms, dmMap[name].info)
	}
	return dms, nil
}

// OpenDM finds or creates a DM channel between two identities.
// Returns the channel name and whether it was newly created.
//
// Concurrency: wrapped in a transaction. The unique index on channels(name)
// with deterministic dm-<lower>-<higher> naming prevents duplicates.
func (s *Store) OpenDM(identityID, otherIdentityID string, otherUsername string) (string, bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return "", false, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()

	// Look for existing DM between the two identities.
	var name string
	err = tx.QueryRow(`
		SELECT c.name FROM channels c
		JOIN channel_members cm1 ON c.id = cm1.channel_id AND cm1.identity_id = $1
		JOIN channel_members cm2 ON c.id = cm2.channel_id AND cm2.identity_id = $2
		WHERE c.type = 'dm'
		LIMIT 1
	`, identityID, otherIdentityID).Scan(&name)
	if err == nil {
		// Found existing DM — commit read-only tx and return.
		tx.Commit()
		return name, false, nil
	}
	if err != sql.ErrNoRows {
		return "", false, fmt.Errorf("find dm: %w", err)
	}

	// Create a new DM channel.
	// Use a deterministic name: dm-<lower-username>-<higher-username>
	var callerUsername string
	if err := tx.QueryRow("SELECT username FROM identities WHERE id = $1", identityID).Scan(&callerUsername); err != nil {
		return "", false, fmt.Errorf("get caller username: %w", err)
	}

	first, second := callerUsername, otherUsername
	if first > second {
		first, second = second, first
	}
	dmName := fmt.Sprintf("dm-%s-%s", first, second)

	var chID int64
	err = tx.QueryRow(
		"INSERT INTO channels (uuid, name, public, type) VALUES ($1, $2, FALSE, 'dm') RETURNING id",
		uuid.New().String(), dmName,
	).Scan(&chID)
	if err != nil {
		return "", false, fmt.Errorf("insert dm channel: %w", err)
	}

	for _, id := range []string{identityID, otherIdentityID} {
		if _, err := tx.Exec(
			"INSERT INTO channel_members (channel_id, identity_id) VALUES ($1, $2)",
			chID, id,
		); err != nil {
			return "", false, fmt.Errorf("insert dm member %s: %w", id, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return "", false, fmt.Errorf("commit: %w", err)
	}
	return dmName, true, nil
}

// effectiveNotifyLevel is the SQL expression for a membership's notify level at
// now: an expired temporary watch reads as its revert level even before the
// cleanup sweep has rewritten the row. It is NULL when there is no membership.
func effectiveNotifyLevel(alias string, now time.Time) string {
	return fmt.Sprintf("CASE WHEN %[1]s.notify_expires_at <= %[2]d THEN COALESCE(%[1]s.notify_revert_level, '%[3]s') ELSE %[1]s.notify_level END",
		alias, now.Unix(), domain.NotifyMentions)
}

// SetTemporaryChannelNotifyLevel upserts membership and applies level until
// expiresAt. Afterwards the level reverts to the standing "all" or "mentions"
// level held before, or "mentions" otherwise, so @mentions still arrive.
// Re-applying refreshes the expiry and keeps the original revert level.
func (s *Store) SetTemporaryChannelNotifyLevel(channelID int64, identityID string, level string, expiresAt time.Time) error {
	if level != domain.NotifyAll && level != domain.NotifyMentions {
		return fmt.Errorf("invalid temporary notify level %q", level)
	}
	// The revert level is derived from the row being replaced, inside the same
	// statement, so concurrent refreshes cannot record a temporary level.
	prior := "CASE WHEN channel_members.notify_expires_at IS NULL THEN channel_members.notify_level ELSE channel_members.notify_revert_level END"
	_, err := s.db.Exec(`
		INSERT INTO channel_members (channel_id, identity_id, notify_level, notify_expires_at, notify_revert_level)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (channel_id, identity_id) DO UPDATE SET
			notify_level = EXCLUDED.notify_level,
			notify_expires_at = EXCLUDED.notify_expires_at,
			notify_revert_level = CASE WHEN `+prior+` = 'all' THEN 'all' ELSE 'mentions' END
	`, channelID, identityID, level, expiresAt.Unix(), domain.NotifyMentions)
	if err != nil {
		return fmt.Errorf("set temporary channel notify level: %w", err)
	}
	return nil
}

// ExpireChannelWatches reverts temporary watches that expired at or before now.
// Membership is never removed.
func (s *Store) ExpireChannelWatches(now time.Time) (int64, error) {
	res, err := s.db.Exec(`
		UPDATE channel_members
		SET notify_level = COALESCE(notify_revert_level, 'mentions'),
			notify_expires_at = NULL, notify_revert_level = NULL
		WHERE notify_expires_at <= $1
	`, now.Unix())
	if err != nil {
		return 0, fmt.Errorf("expire channel watches: %w", err)
	}
	return res.RowsAffected()
}

// ListChannelsByHoldTarget returns the channels with a message naming target.
// See domain.ChannelStore.
func (s *Store) ListChannelsByHoldTarget(target string) ([]domain.Channel, error) {
	rows, err := s.db.Query(`
		SELECT `+channelSelectCols+`
		FROM channels c LEFT JOIN channels p ON c.parent_id = p.id
		WHERE c.id IN (SELECT channel_id FROM messages WHERE hold_target = $1)
		ORDER BY c.id`, target)
	if err != nil {
		return nil, fmt.Errorf("list channels by hold target: %w", err)
	}
	defer rows.Close()
	var out []domain.Channel
	for rows.Next() {
		ch, err := scanChannel(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("scan channel: %w", err)
		}
		out = append(out, ch)
	}
	return out, rows.Err()
}
