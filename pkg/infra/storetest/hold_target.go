// SPDX-License-Identifier: Apache-2.0
package storetest

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// HoldTargetChannels checks the lookup of the channels where a held agent
// posted. open returns an empty store.
func HoldTargetChannels(t *testing.T, open func(t *testing.T) domain.Store) {
	s := open(t)
	agent, err := s.UpsertIdentity("sub-a", "agent", "Agent", "agent", "agent")
	require.NoError(t, err)
	person, err := s.UpsertIdentity("sub-p", "person", "Person", "user", "user")
	require.NoError(t, err)
	work, err := s.CreateChannel("work", true, []string{agent.ID}, "channel")
	require.NoError(t, err)
	secret, err := s.CreateChannel("secret", false, []string{agent.ID}, "channel")
	require.NoError(t, err)
	dm, err := s.CreateChannel("dm-1", false, []string{agent.ID, person.ID}, "dm")
	require.NoError(t, err)

	say := func(channel int64, metadata string) {
		_, _, err := s.SendMessage(channel, agent.ID, "hi", nil, nil, &metadata)
		require.NoError(t, err)
	}
	for range 2 { // each channel is listed once
		say(work, `{"sender_metadata":{"hold_target":"worker:w1"}}`)
	}
	say(secret, `{"sender_metadata":{"hold_target":"worker:w1"}}`)
	say(dm, `{"sender_metadata":{"hold_target":"agent:w1"}}`)
	say(dm, `{"hold_target":"worker:w1"}`) // not the sender's
	say(dm, `{"sender_metadata":{"hold_target":"worker:*"}}`)
	say(dm, `not JSON "hold_target"`)
	_, _, err = s.SendMessage(dm, agent.ID, "no metadata", nil, nil, nil)
	require.NoError(t, err)

	ids := func(target string) (out []int64) {
		channels, err := s.ListChannelsByHoldTarget(target)
		require.NoError(t, err)
		for _, ch := range channels {
			want, err := s.GetChannelByID(ch.ID)
			require.NoError(t, err)
			require.Equal(t, []any{want.UUID, want.Name, want.Type, want.Public}, []any{ch.UUID, ch.Name, ch.Type, ch.Public})
			out = append(out, ch.ID)
		}
		return out
	}
	require.Equal(t, []int64{work, secret}, ids("worker:w1"))
	require.Equal(t, []int64{dm}, ids("agent:w1"))
	require.Empty(t, ids("worker:*"))
	require.Empty(t, ids("worker:w2"))
	require.Empty(t, ids(""))
}
