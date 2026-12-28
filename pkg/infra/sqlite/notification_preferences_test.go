// SPDX-License-Identifier: Apache-2.0
package sqlite

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

func TestNotificationPreferences(t *testing.T) {
	s := newTestStore(t)
	alice := upsertIdentity(t, s, "uuid-alice", "alice")

	// Unset returns the defaults.
	got, err := s.GetNotificationPreferences(alice)
	require.NoError(t, err)
	require.Equal(t, domain.DefaultNotificationPreferences(), got)
	require.Equal(t, domain.NotifyModeAll, got.DesktopMode)
	require.Equal(t, domain.NotifyModeStarredMentions, got.MobileMode)

	// Insert, then update (upsert).
	require.NoError(t, s.SetNotificationPreferences(alice, domain.NotificationPreferences{DesktopMode: "mentions", MobileMode: "none", DefaultChannelNotifyLevel: "mentions"}))
	got, err = s.GetNotificationPreferences(alice)
	require.NoError(t, err)
	require.Equal(t, domain.NotificationPreferences{DesktopMode: "mentions", MobileMode: "none", DefaultChannelNotifyLevel: "mentions"}, got)

	require.NoError(t, s.SetNotificationPreferences(alice, domain.NotificationPreferences{DesktopMode: "starred_mentions", MobileMode: "all", DefaultChannelNotifyLevel: "mentions"}))
	got, err = s.GetNotificationPreferences(alice)
	require.NoError(t, err)
	require.Equal(t, domain.NotificationPreferences{DesktopMode: "starred_mentions", MobileMode: "all", DefaultChannelNotifyLevel: "mentions"}, got)

	// Invalid modes are rejected and leave the stored row untouched.
	err = s.SetNotificationPreferences(alice, domain.NotificationPreferences{DesktopMode: "loud", MobileMode: "all", DefaultChannelNotifyLevel: "mentions"})
	require.True(t, errors.Is(err, domain.ErrInvalidNotificationMode), "got %v", err)
	err = s.SetNotificationPreferences(alice, domain.NotificationPreferences{DesktopMode: "all", MobileMode: "", DefaultChannelNotifyLevel: "mentions"})
	require.True(t, errors.Is(err, domain.ErrInvalidNotificationMode), "got %v", err)
	got, err = s.GetNotificationPreferences(alice)
	require.NoError(t, err)
	require.Equal(t, domain.NotificationPreferences{DesktopMode: "starred_mentions", MobileMode: "all", DefaultChannelNotifyLevel: "mentions"}, got)

	// Deleting the identity cascades.
	_, err = s.db.Exec("DELETE FROM identities WHERE id = ?", alice)
	require.NoError(t, err)
	var n int
	require.NoError(t, s.db.QueryRow("SELECT COUNT(*) FROM identity_notification_preferences WHERE identity_id = ?", alice).Scan(&n))
	require.Zero(t, n)
}
