// SPDX-License-Identifier: Apache-2.0
package sqlitetest

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra/sqlite"
)

// A copied store starts out like a migrated one, and copies share no data.
func TestOpenMatchesAFreshStoreAndIsIsolated(t *testing.T) {
	names := func(s domain.Store) []string {
		t.Helper()
		chs, err := s.ListAllChannelsWithMembership("")
		require.NoError(t, err)
		var out []string
		for _, c := range chs {
			out = append(out, c.Name)
		}
		return out
	}
	fresh, err := sqlite.Open(":memory:")
	require.NoError(t, err)
	defer fresh.Close()
	a, err := Open(t)
	require.NoError(t, err)
	defer a.Close()
	b, err := Open(t)
	require.NoError(t, err)
	defer b.Close()

	want := names(fresh)
	require.Equal(t, []string{"general"}, want)
	require.Equal(t, want, names(a))

	_, err = a.CreateChannel("ops", true, nil, "channel")
	require.NoError(t, err)
	require.Equal(t, want, names(b))
}

func TestOpenAtRefusesAnExistingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.db")
	s, err := OpenAt(path)
	require.NoError(t, err)
	require.NoError(t, s.Close())
	_, err = OpenAt(path)
	require.Error(t, err)
}
