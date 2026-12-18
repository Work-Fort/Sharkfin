// SPDX-License-Identifier: Apache-2.0
package sqlite

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

func TestChannelAliasesRenameAndResolve(t *testing.T) {
	s := newTestStore(t)

	chID, err := s.CreateChannel("agent-sharkfin", true, nil, "channel")
	require.NoError(t, err)

	require.NoError(t, s.RenameChannel(chID, "sharkfin"))

	// The old name resolves to the canonical channel through GetChannelByRef.
	ch, err := s.GetChannelByRef("agent-sharkfin")
	require.NoError(t, err)
	require.Equal(t, chID, ch.ID)
	require.Equal(t, "sharkfin", ch.Name)
	require.Equal(t, []string{"agent-sharkfin"}, ch.Aliases)

	// Case-insensitive alias lookup.
	ch, err = s.GetChannelByRef("Agent-Sharkfin")
	require.NoError(t, err)
	require.Equal(t, chID, ch.ID)

	// GetChannelByName stays exact (live names only).
	_, err = s.GetChannelByName("agent-sharkfin")
	require.ErrorIs(t, err, domain.ErrChannelNotFound)

	// Second rename accumulates aliases, sorted.
	require.NoError(t, s.RenameChannel(chID, "sharkfin-chat"))
	ch, err = s.GetChannelByID(chID)
	require.NoError(t, err)
	require.Equal(t, []string{"agent-sharkfin", "sharkfin"}, ch.Aliases)

	// Lists hydrate aliases.
	list, err := s.ListAllChannelsWithMembership("")
	require.NoError(t, err)
	var found bool
	for _, c := range list {
		if c.ID == chID {
			found = true
			require.Equal(t, []string{"agent-sharkfin", "sharkfin"}, c.Aliases)
		} else {
			require.Empty(t, c.Aliases)
		}
	}
	require.True(t, found)
	ulist, err := s.ListChannelsForUser("")
	require.NoError(t, err)
	for _, c := range ulist {
		if c.ID == chID {
			require.Equal(t, []string{"agent-sharkfin", "sharkfin"}, c.Aliases)
		}
	}

	// Round trip back to a previous name drops that self-alias.
	require.NoError(t, s.RenameChannel(chID, "sharkfin"))
	ch, err = s.GetChannelByRef("sharkfin")
	require.NoError(t, err)
	require.Equal(t, "sharkfin", ch.Name)
	require.Equal(t, []string{"agent-sharkfin", "sharkfin-chat"}, ch.Aliases)
}

func TestChannelAliasesCollisions(t *testing.T) {
	s := newTestStore(t)

	aID, err := s.CreateChannel("alpha", true, nil, "channel")
	require.NoError(t, err)
	bID, err := s.CreateChannel("beta", true, nil, "channel")
	require.NoError(t, err)

	require.NoError(t, s.RenameChannel(aID, "alpha2"))

	// Creating a channel with a name held as an alias is rejected.
	_, err = s.CreateChannel("alpha", true, nil, "channel")
	require.ErrorIs(t, err, domain.ErrChannelExists)
	_, err = s.CreateChannel("ALPHA", true, nil, "channel")
	require.ErrorIs(t, err, domain.ErrChannelExists)

	// Renaming another channel onto an alias of a different channel is rejected.
	require.ErrorIs(t, s.RenameChannel(bID, "alpha"), domain.ErrChannelExists)

	// Case-only rename does not record a colliding alias.
	require.NoError(t, s.RenameChannel(bID, "Beta"))
	b, err := s.GetChannelByID(bID)
	require.NoError(t, err)
	require.Empty(t, b.Aliases)
}

func TestChannelAliasesAdminCRUD(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertIdentity(t, s, "uuid-alice", "alice")
	bobID := upsertIdentity(t, s, "uuid-bob", "bob")

	aID, err := s.CreateChannel("infra", true, nil, "channel")
	require.NoError(t, err)
	_, err = s.CreateChannel("ops", true, nil, "channel")
	require.NoError(t, err)

	// Retroactive alias.
	require.NoError(t, s.AddChannelAlias(aID, "Agent-Infra"))
	// Idempotent for the same channel.
	require.NoError(t, s.AddChannelAlias(aID, "agent-infra"))
	ch, err := s.GetChannelByRef("agent-infra")
	require.NoError(t, err)
	require.Equal(t, aID, ch.ID)

	// Collisions: live channel names (any case) and other channels' aliases.
	require.ErrorIs(t, s.AddChannelAlias(aID, "ops"), domain.ErrChannelExists)
	require.ErrorIs(t, s.AddChannelAlias(aID, "OPS"), domain.ErrChannelExists)
	require.ErrorIs(t, s.AddChannelAlias(aID, "infra"), domain.ErrChannelExists)
	opsCh, err := s.GetChannelByName("ops")
	require.NoError(t, err)
	require.ErrorIs(t, s.AddChannelAlias(opsCh.ID, "agent-infra"), domain.ErrChannelExists)

	// Invalid names are rejected.
	require.Error(t, s.AddChannelAlias(aID, "bad name!"))

	// DMs cannot have aliases.
	dmName, _, err := s.OpenDM(aliceID, bobID, "bob")
	require.NoError(t, err)
	dm, err := s.GetChannelByName(dmName)
	require.NoError(t, err)
	require.ErrorIs(t, s.AddChannelAlias(dm.ID, "dm-alias"), domain.ErrCannotRenameDM)

	// Missing channel.
	require.ErrorIs(t, s.AddChannelAlias(999999, "ghost"), domain.ErrChannelNotFound)

	aliases, err := s.ListChannelAliases()
	require.NoError(t, err)
	require.Len(t, aliases, 1)
	require.Equal(t, "agent-infra", aliases[0].Alias)
	require.Equal(t, aID, aliases[0].ChannelID)
	require.Equal(t, "infra", aliases[0].ChannelName)
	require.NotEmpty(t, aliases[0].ChannelUUID)
	require.False(t, aliases[0].CreatedAt.IsZero())

	// Remove frees the name for reuse.
	require.NoError(t, s.RemoveChannelAlias("AGENT-INFRA"))
	require.ErrorIs(t, s.RemoveChannelAlias("agent-infra"), domain.ErrChannelAliasNotFound)
	_, err = s.GetChannelByRef("agent-infra")
	require.ErrorIs(t, err, domain.ErrChannelNotFound)
	_, err = s.CreateChannel("agent-infra", true, nil, "channel")
	require.NoError(t, err)
}
