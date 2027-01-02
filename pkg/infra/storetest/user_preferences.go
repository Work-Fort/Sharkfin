// SPDX-License-Identifier: Apache-2.0
package storetest

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// UserPreferences checks the users' preferences. open returns an empty store.
func UserPreferences(t *testing.T, open func(t *testing.T) domain.Store) {
	s := open(t)
	identity := func(name string) string {
		i, err := s.UpsertIdentity("sub-"+name, name, name, "user", "user")
		require.NoError(t, err)
		return i.ID
	}
	ana, bo := identity("ana"), identity("bo")
	requireNewest := func(who string, want bool) {
		t.Helper()
		got, err := s.GetUserPreferences(who)
		require.NoError(t, err)
		require.Equal(t, domain.UserPreferences{DecisionsNewestFirst: want}, got)
	}
	update := func(who string, newest *bool, want bool) {
		t.Helper()
		got, err := s.UpdateUserPreferences(who, domain.UserPreferencesPatch{DecisionsNewestFirst: newest})
		require.NoError(t, err)
		require.Equal(t, domain.UserPreferences{DecisionsNewestFirst: want}, got)
		requireNewest(who, want)
	}
	on, off := true, false

	requireNewest(ana, true)
	update(ana, nil, true)
	update(ana, &off, false)
	update(ana, &off, false)
	update(ana, nil, false)
	requireNewest(bo, true)
	update(ana, &on, true)
	update(bo, &off, false)
	requireNewest(ana, true)

	_, err := s.UpdateUserPreferences("nobody", domain.UserPreferencesPatch{DecisionsNewestFirst: &off})
	require.Error(t, err, "preferences belong to an identity")

	require.NoError(t, s.(domain.BackupStore).WipeAll())
	requireNewest(bo, true)
}
