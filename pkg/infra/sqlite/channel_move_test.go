// SPDX-License-Identifier: Apache-2.0
package sqlite

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

func upsertMoveIdentity(t *testing.T, s *Store, username string) string {
	t.Helper()
	ident, err := s.UpsertIdentity("auth-"+username, username, username, "user", "user")
	require.NoError(t, err)
	return ident.ID
}

func TestMoveChannel(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertMoveIdentity(t, s, "alice")
	bobID := upsertMoveIdentity(t, s, "bob")
	create := func(name string, public bool) int64 {
		t.Helper()
		id, err := s.CreateChannel(name, public, []string{aliceID, bobID}, "channel")
		require.NoError(t, err)
		return id
	}
	parentID := create("show", true)
	id := create("show-writers", true)
	privateID := create("closed", false)
	archivedID := create("old", true)
	_, err := s.SetChannelArchived(archivedID, true, "alice")
	require.NoError(t, err)
	require.NoError(t, s.SetChannelTeam(parentID, "tm-1"))
	require.NoError(t, s.SetChannelTeam(id, "tm-2"))
	require.NoError(t, s.SetChannelNotifyLevel(id, bobID, domain.NotifyNone))
	require.NoError(t, s.AddChannelAlias(id, "writers"))
	msgID, _, err := s.SendMessage(id, aliceID, "kept", nil, nil, nil)
	require.NoError(t, err)
	require.NoError(t, s.MarkRead(bobID, id, &msgID))
	before, err := s.GetChannelByID(id)
	require.NoError(t, err)

	require.ErrorIs(t, s.MoveChannel(id, &parentID, false), domain.ErrMoveChangesTeam)
	kept, err := s.GetChannelByID(id)
	require.NoError(t, err)
	require.Nil(t, kept.ParentID)
	require.Equal(t, "tm-2", kept.TeamID)
	require.NoError(t, s.MoveChannel(id, &parentID, true))
	require.NoError(t, s.MoveChannel(id, &parentID, false)) // idempotent
	sub, err := s.GetChannelByID(id)
	require.NoError(t, err)
	require.Equal(t, before.UUID, sub.UUID)
	require.Equal(t, "show-writers", sub.Name)
	require.Equal(t, "writers", sub.DisplayName)
	require.Equal(t, "show", sub.ParentName)
	require.Equal(t, []string{"writers"}, sub.Aliases)
	require.Equal(t, "tm-1", sub.TeamID)
	msgs, err := s.GetMessages(id, nil, nil, 10, nil)
	require.NoError(t, err)
	require.Len(t, msgs, 1)
	_, level, err := s.GetChannelNotifyLevel(id, bobID)
	require.NoError(t, err)
	require.Equal(t, domain.NotifyNone, level)
	unread, err := s.GetUnreadCounts(bobID)
	require.NoError(t, err)
	require.Empty(t, unread)

	dmName, _, err := s.OpenDM(aliceID, bobID, "bob")
	require.NoError(t, err)
	dm, err := s.GetChannelByName(dmName)
	require.NoError(t, err)
	looseID := create("loose", true)
	missing := looseID + 1000
	for _, tc := range []struct {
		id     int64
		parent *int64
		want   error
	}{
		{looseID, &id, domain.ErrMaxChannelDepth},
		{parentID, &looseID, domain.ErrChannelHasSubChannels},
		{looseID, &looseID, domain.ErrParentIsSelf},
		{looseID, &privateID, domain.ErrPublicSubChannel},
		{looseID, &archivedID, domain.ErrChannelArchived},
		{archivedID, &parentID, domain.ErrChannelArchived},
		{looseID, &dm.ID, domain.ErrInvalidParentChannel},
		{dm.ID, &parentID, domain.ErrCannotMoveDM},
		{looseID, &missing, domain.ErrChannelNotFound},
		{missing, nil, domain.ErrChannelNotFound},
	} {
		require.ErrorIs(t, s.MoveChannel(tc.id, tc.parent, true), tc.want)
	}

	require.NoError(t, s.MoveChannel(id, nil, false)) // keeps the team, so nothing to allow
	top, err := s.GetChannelByID(id)
	require.NoError(t, err)
	require.Nil(t, top.ParentID)
	require.Empty(t, top.DisplayName)
	require.Equal(t, "show-writers", top.Name)
	require.Equal(t, "tm-1", top.TeamID)
}

func TestRenameChannelFamily(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertMoveIdentity(t, s, "alice")
	parentID, err := s.CreateChannel("show", true, []string{aliceID}, "channel")
	require.NoError(t, err)
	subID, err := s.CreateSubChannel(parentID, "show-editor", "The editor", true, aliceID, nil)
	require.NoError(t, err)
	_, err = s.CreateSubChannel(parentID, "loose", "loose", true, aliceID, nil)
	require.NoError(t, err)
	require.NoError(t, s.SetSetting(domain.SettingAutoJoinChannels, "show:all,show-editor:mentions"))

	// check sees every rename and can refuse them all.
	refused := errors.New("refused")
	var checked []string
	_, err = s.RenameChannelFamily(parentID, "studio", func(r domain.ChannelRename) error {
		checked = append(checked, r.OldName+" -> "+r.NewName)
		if r.ID == subID {
			return refused
		}
		return nil
	})
	require.ErrorIs(t, err, refused)
	require.Equal(t, []string{"show -> studio", "show-editor -> studio-editor"}, checked)
	unchanged, err := s.GetChannelByID(parentID)
	require.NoError(t, err)
	require.Equal(t, "show", unchanged.Name)

	renames, err := s.RenameChannelFamily(parentID, "studio", nil)
	require.NoError(t, err)
	require.Len(t, renames, 2)
	require.Equal(t, "studio", renames[0].NewName)
	require.Equal(t, subID, renames[1].ID)
	require.Equal(t, "show-editor", renames[1].OldName)
	require.Equal(t, "studio-editor", renames[1].NewName)
	require.True(t, renames[1].Public)
	sub, err := s.GetChannelByRef("show-editor")
	require.NoError(t, err)
	require.Equal(t, subID, sub.ID)
	require.Equal(t, renames[1].UUID, sub.UUID)
	require.Equal(t, "studio-editor", sub.Name)
	require.Equal(t, "The editor", sub.DisplayName)
	autoJoin, err := s.GetSetting(domain.SettingAutoJoinChannels)
	require.NoError(t, err)
	require.Equal(t, "studio:all,studio-editor:mentions", autoJoin)

	// A taken sub-channel name undoes the whole rename.
	_, err = s.CreateChannel("film-editor", true, nil, "channel")
	require.NoError(t, err)
	_, err = s.RenameChannelFamily(parentID, "film", nil)
	require.ErrorIs(t, err, domain.ErrChannelExists)
	parent, err := s.GetChannelByID(parentID)
	require.NoError(t, err)
	require.Equal(t, "studio", parent.Name)
}

func TestSetChannelDisplayName(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertMoveIdentity(t, s, "alice")
	bobID := upsertMoveIdentity(t, s, "bob")
	id, err := s.CreateChannel("tangledcubed", true, []string{aliceID}, "channel")
	require.NoError(t, err)
	subID, err := s.CreateSubChannel(id, "tangledcubed-ci", "ci", true, aliceID, nil)
	require.NoError(t, err)
	display := func(id int64) string {
		t.Helper()
		ch, err := s.GetChannelByID(id)
		require.NoError(t, err)
		return ch.DisplayName
	}
	require.NoError(t, s.SetChannelDisplayName(id, "Tangled³"))
	require.Equal(t, "Tangled³", display(id))
	require.ErrorIs(t, s.SetChannelDisplayName(subID, "CI"), domain.ErrSubChannelDisplayName)
	require.ErrorIs(t, s.SetChannelDisplayName(99999, "X"), domain.ErrChannelNotFound)
	dmName, _, err := s.OpenDM(aliceID, bobID, "bob")
	require.NoError(t, err)
	dm, err := s.GetChannelByName(dmName)
	require.NoError(t, err)
	require.ErrorIs(t, s.SetChannelDisplayName(dm.ID, "X"), domain.ErrCannotRenameDM)

	// It stays when the channel is renamed; a sub-channel's follows its own name.
	require.NoError(t, s.RenameChannel(id, "tangled"))
	require.Equal(t, "Tangled³", display(id))
	require.Equal(t, "ci", display(subID))
	require.NoError(t, s.RenameChannel(subID, "tangled-builds"))
	require.Equal(t, "builds", display(subID))

	require.NoError(t, s.SetChannelDisplayName(id, ""))
	require.Empty(t, display(id))
}
