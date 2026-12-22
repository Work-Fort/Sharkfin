// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

func TestSetChannelPublic(t *testing.T) {
	s := newTestStore(t)
	aliceID := upsertTestIdentity(t, s, "alice")
	id, err := s.CreateChannel("ops", false, []string{aliceID}, "channel")
	require.NoError(t, err)

	for _, public := range []bool{true, false} {
		require.NoError(t, s.SetChannelPublic(id, public))
		ch, err := s.GetChannelByID(id)
		require.NoError(t, err)
		require.Equal(t, public, ch.Public)
	}
	require.ErrorIs(t, s.SetChannelPublic(id+1000, true), domain.ErrChannelNotFound)
}
