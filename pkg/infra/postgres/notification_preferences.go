// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"database/sql"
	"errors"
	"fmt"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// GetNotificationPreferences returns identityID's notification modes, or the
// defaults when none are stored.
func (s *Store) GetNotificationPreferences(identityID string) (domain.NotificationPreferences, error) {
	var p domain.NotificationPreferences
	err := s.db.QueryRow(
		"SELECT desktop_mode, mobile_mode, default_channel_notify_level FROM identity_notification_preferences WHERE identity_id = $1",
		identityID,
	).Scan(&p.DesktopMode, &p.MobileMode, &p.DefaultChannelNotifyLevel)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.DefaultNotificationPreferences(), nil
	}
	if err != nil {
		return domain.NotificationPreferences{}, fmt.Errorf("get notification preferences: %w", err)
	}
	return p, nil
}

// SetNotificationPreferences validates and upserts identityID's preferences.
func (s *Store) SetNotificationPreferences(identityID string, prefs domain.NotificationPreferences) error {
	if err := prefs.Validate(); err != nil {
		return err
	}
	_, err := s.db.Exec(`INSERT INTO identity_notification_preferences (identity_id, desktop_mode, mobile_mode, default_channel_notify_level, updated_at)
		VALUES ($1, $2, $3, $4, CURRENT_TIMESTAMP)
		ON CONFLICT(identity_id) DO UPDATE SET
			desktop_mode = excluded.desktop_mode,
			mobile_mode = excluded.mobile_mode,
			default_channel_notify_level = excluded.default_channel_notify_level,
			updated_at = CURRENT_TIMESTAMP`,
		identityID, prefs.DesktopMode, prefs.MobileMode, prefs.DefaultChannelNotifyLevel)
	if err != nil {
		return fmt.Errorf("set notification preferences: %w", err)
	}
	return nil
}
