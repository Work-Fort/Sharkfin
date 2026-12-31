// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

const userProfileQuery = `SELECT i.id, i.username, p.avatar_ref, p.avatar_content_type, p.avatar_bytes,
	p.status_text, p.status_emoji, p.status_custom_emoji_id, p.status_expires_at, p.appear_offline, p.auto_away_timeout_seconds
	FROM user_profiles p JOIN identities i ON i.id = p.identity_id `

func scanUserProfile(scan func(...any) error) (domain.UserProfile, error) {
	var p domain.UserProfile
	var expires sql.NullTime
	var timeout sql.NullInt64
	if err := scan(&p.IdentityID, &p.Username, &p.Avatar.Ref, &p.Avatar.ContentType, &p.Avatar.Bytes,
		&p.Status.Text, &p.Status.Emoji, &p.Status.CustomEmojiID, &expires, &p.AppearOffline, &timeout); err != nil {
		return p, err
	}
	if expires.Valid {
		at := expires.Time.UTC()
		p.Status.ExpiresAt = &at
	}
	if timeout.Valid {
		seconds := uint32(timeout.Int64)
		p.AutoAwayTimeout = &seconds
	}
	return p, nil
}

func (s *Store) userProfile(where, arg string) (domain.UserProfile, error) {
	p, err := scanUserProfile(s.db.QueryRow(userProfileQuery+where, arg).Scan)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return p, fmt.Errorf("get user profile: %w", err)
	}
	return p, err
}

// GetUserProfile implements domain.UserProfileStore.
func (s *Store) GetUserProfile(identityID string) (domain.UserProfile, error) {
	p, err := s.userProfile("WHERE p.identity_id = $1", identityID)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.UserProfile{IdentityID: identityID}, nil
	}
	return p, err
}

// GetUserProfileByUsername implements domain.UserProfileStore.
func (s *Store) GetUserProfileByUsername(username string) (domain.UserProfile, error) {
	p, err := s.userProfile("WHERE i.username = $1", username)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.UserProfile{Username: username}, nil
	}
	return p, err
}

// GetUserProfileByAvatar implements domain.UserProfileStore.
func (s *Store) GetUserProfileByAvatar(ref string) (domain.UserProfile, error) {
	p, err := s.userProfile("WHERE p.avatar_ref = $1 AND p.avatar_ref <> ''", ref)
	if errors.Is(err, sql.ErrNoRows) {
		return p, domain.ErrAvatarNotFound
	}
	return p, err
}

// ListUserProfiles implements domain.UserProfileStore.
func (s *Store) ListUserProfiles() ([]domain.UserProfile, error) {
	rows, err := s.db.Query(userProfileQuery)
	if err != nil {
		return nil, fmt.Errorf("list user profiles: %w", err)
	}
	defer rows.Close()
	var out []domain.UserProfile
	for rows.Next() {
		p, err := scanUserProfile(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("scan user profile: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// SetAvatar implements domain.UserProfileStore.
func (s *Store) SetAvatar(identityID string, a domain.Avatar) (domain.Avatar, error) {
	var old domain.Avatar
	tx, err := s.db.Begin()
	if err != nil {
		return old, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()
	// The row must exist to be locked, so that of two uploads at once the later
	// one gets the earlier one's avatar to delete.
	if _, err := tx.Exec("INSERT INTO user_profiles (identity_id) VALUES ($1) ON CONFLICT (identity_id) DO NOTHING", identityID); err != nil {
		return old, fmt.Errorf("add user profile: %w", err)
	}
	if err := tx.QueryRow("SELECT avatar_ref, avatar_content_type, avatar_bytes FROM user_profiles WHERE identity_id = $1 FOR UPDATE", identityID).
		Scan(&old.Ref, &old.ContentType, &old.Bytes); err != nil {
		return old, fmt.Errorf("get avatar: %w", err)
	}
	if _, err := tx.Exec("UPDATE user_profiles SET avatar_ref = $1, avatar_content_type = $2, avatar_bytes = $3 WHERE identity_id = $4",
		a.Ref, a.ContentType, a.Bytes, identityID); err != nil {
		return old, fmt.Errorf("set avatar: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return old, fmt.Errorf("commit: %w", err)
	}
	return old, nil
}

// SetUserStatus implements domain.UserProfileStore.
func (s *Store) SetUserStatus(identityID string, st domain.UserStatus, appearOffline *bool) error {
	var expires any
	if st.ExpiresAt != nil {
		expires = st.ExpiresAt.UTC()
	}
	if _, err := s.db.Exec(`INSERT INTO user_profiles (identity_id, status_text, status_emoji, status_custom_emoji_id, status_expires_at, appear_offline)
		VALUES ($1, $2, $3, $4, $5, COALESCE($6::boolean, FALSE))
		ON CONFLICT (identity_id) DO UPDATE SET status_text = excluded.status_text, status_emoji = excluded.status_emoji,
			status_custom_emoji_id = excluded.status_custom_emoji_id, status_expires_at = excluded.status_expires_at,
			appear_offline = COALESCE($6::boolean, user_profiles.appear_offline)`,
		identityID, st.Text, st.Emoji, st.CustomEmojiID, expires, appearOffline); err != nil {
		return fmt.Errorf("set user status: %w", err)
	}
	return nil
}

// ClearExpiredStatuses implements domain.UserProfileStore.
func (s *Store) ClearExpiredStatuses(now time.Time) ([]string, error) {
	now = now.UTC()
	// Most of the time there is nothing to write.
	var due int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM user_profiles WHERE status_expires_at <= $1", now).Scan(&due); err != nil {
		return nil, fmt.Errorf("find expired statuses: %w", err)
	}
	if due == 0 {
		return nil, nil
	}
	rows, err := s.db.Query(`UPDATE user_profiles SET status_text = '', status_emoji = '', status_custom_emoji_id = '', status_expires_at = NULL
		WHERE status_expires_at <= $1 RETURNING (SELECT i.username FROM identities i WHERE i.id = identity_id)`, now)
	if err != nil {
		return nil, fmt.Errorf("clear expired statuses: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("scan expired status: %w", err)
		}
		out = append(out, name)
	}
	return out, rows.Err()
}

// SetAutoAwayPreference implements domain.UserProfileStore.
func (s *Store) SetAutoAwayPreference(identityID string, seconds *uint32) (bool, error) {
	var timeout any
	if seconds != nil {
		timeout = int64(*seconds)
	}
	res, err := s.db.Exec(`INSERT INTO user_profiles (identity_id, auto_away_timeout_seconds)
		SELECT $1::text, $2::bigint WHERE NOT EXISTS (SELECT 1 FROM auto_away_policy WHERE locked)
		ON CONFLICT (identity_id) DO UPDATE SET auto_away_timeout_seconds = excluded.auto_away_timeout_seconds`, identityID, timeout)
	if err != nil {
		return false, fmt.Errorf("set auto-away preference: %w", err)
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// GetAutoAwayPolicy implements domain.UserProfileStore.
func (s *Store) GetAutoAwayPolicy() (domain.AutoAwayPolicy, error) {
	p := domain.AutoAwayPolicy{DefaultTimeout: domain.DefaultAutoAwayTimeout}
	var timeout int64
	var at time.Time
	err := s.db.QueryRow("SELECT default_timeout_seconds, locked, updated_at FROM auto_away_policy WHERE id = 1").Scan(&timeout, &p.Locked, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return p, nil
	}
	if err != nil {
		return p, fmt.Errorf("get auto-away policy: %w", err)
	}
	at = at.UTC()
	p.DefaultTimeout, p.UpdatedAt = uint32(timeout), &at
	return p, nil
}

// SetAutoAwayPolicy implements domain.UserProfileStore.
func (s *Store) SetAutoAwayPolicy(p domain.AutoAwayPolicy, byID string) error {
	if _, err := s.db.Exec(`INSERT INTO auto_away_policy (id, default_timeout_seconds, locked, updated_at, updated_by) VALUES (1, $1, $2, $3, $4)
		ON CONFLICT (id) DO UPDATE SET default_timeout_seconds = excluded.default_timeout_seconds, locked = excluded.locked,
			updated_at = excluded.updated_at, updated_by = excluded.updated_by`,
		int64(p.DefaultTimeout), p.Locked, p.UpdatedAt.UTC(), byID); err != nil {
		return fmt.Errorf("set auto-away policy: %w", err)
	}
	return nil
}
