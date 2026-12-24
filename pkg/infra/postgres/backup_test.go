// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"os"
	"testing"
	"time"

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

func TestBackupKeepsArchivedChannel(t *testing.T) {
	s := newTestStore(t)
	upsertTestIdentity(t, s, "alice")
	oldID, err := s.CreateChannel("old", true, nil, "channel")
	require.NoError(t, err)
	_, err = s.CreateSubChannel(oldID, "old-ci", "ci", true, "", nil)
	require.NoError(t, err)
	_, err = s.SetChannelArchived(oldID, true, "alice")
	require.NoError(t, err)
	archivedAt := time.Date(2026, 3, 6, 12, 30, 0, 123456000, time.UTC)
	_, err = s.db.Exec("UPDATE channels SET archived_at = $1 WHERE id = $2", archivedAt, oldID)
	require.NoError(t, err)

	b, err := backup.ExportData(s)
	require.NoError(t, err)
	for i := range b.Channels { // a backup may carry any offset
		if at := b.Channels[i].ArchivedAt; at != nil {
			local := at.In(time.FixedZone("", 2*60*60))
			b.Channels[i].ArchivedAt = &local
		}
	}
	require.NoError(t, backup.ImportData(s, b, true))

	old, err := s.GetChannelByName("old")
	require.NoError(t, err)
	require.True(t, old.IsArchived(), "old stays archived")
	require.True(t, archivedAt.Equal(*old.ArchivedAt), "archived at %v, want %v", old.ArchivedAt, archivedAt)
	require.Equal(t, "alice", old.ArchivedBy)
	sub, err := s.GetChannelByName("old-ci")
	require.NoError(t, err)
	require.False(t, sub.IsArchived(), "old-ci stays open")
}

func TestBackupKeepsPrivateGeneral(t *testing.T) {
	src := newTestStore(t)
	upsertTestIdentity(t, src, "alice")
	generalID, err := src.CreateChannel("general", false, nil, "channel")
	require.NoError(t, err)
	general, err := src.GetChannelByID(generalID)
	require.NoError(t, err)
	b, err := backup.ExportData(src)
	require.NoError(t, err)

	// Opening an empty database seeds a public "general".
	require.NoError(t, src.WipeAll())
	dst, err := Open(os.Getenv("SHARKFIN_DB"))
	require.NoError(t, err)
	defer dst.Close()
	seeded, err := dst.GetChannelByName("general")
	require.NoError(t, err)
	require.True(t, seeded.Public)
	require.NoError(t, backup.ImportData(dst, b, false))

	got, err := dst.GetChannelByName("general")
	require.NoError(t, err)
	require.False(t, got.Public, "general stays private")
	require.Equal(t, general.UUID, got.UUID)
}
