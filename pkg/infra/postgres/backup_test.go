// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/backup"
)

func TestBackupKeepsChannelParent(t *testing.T) {
	s := newTestStore(t)
	upsertTestIdentity(t, s, "alice")
	devID, err := s.CreateChannel("dev", true, nil, "channel")
	require.NoError(t, err)
	require.NoError(t, s.SetChannelTeam(devID, "tm-dev"))
	// Listed before its parent, with a label that does not follow from its name.
	_, err = s.CreateSubChannel(devID, "a-ci", "ci", true, "", nil)
	require.NoError(t, err)
	// Making a parent private leaves its sub-channels public.
	require.NoError(t, s.SetChannelPublic(devID, false))

	b, err := backup.ExportData(s)
	require.NoError(t, err)
	require.NoError(t, backup.ImportData(s, b, true))

	dev, err := s.GetChannelByName("dev")
	require.NoError(t, err)
	require.Nil(t, dev.ParentID)
	sub, err := s.GetChannelByName("a-ci")
	require.NoError(t, err)
	require.NotNil(t, sub.ParentID)
	require.Equal(t, dev.ID, *sub.ParentID)
	require.Equal(t, "ci", sub.DisplayName)
	require.True(t, sub.Public)
	require.Equal(t, "tm-dev", sub.TeamID)
}
