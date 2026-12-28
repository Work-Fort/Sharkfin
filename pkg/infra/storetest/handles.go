// SPDX-License-Identifier: Apache-2.0
package storetest

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// DeleteUnheldHandle checks that only unheld exclusive handles are deleted, also
// while somebody claims them. open returns an empty store.
func DeleteUnheldHandle(t *testing.T, open func(t *testing.T) domain.Store) {
	s := open(t)
	ident := func(name string) string {
		i, err := s.UpsertIdentity("sub-"+name, name, name, "agent", "agent")
		require.NoError(t, err)
		return i.ID
	}
	alice, bob := ident("alice"), ident("bob")

	_, err := s.DeleteUnheldHandle("missing")
	require.ErrorIs(t, err, domain.ErrHandleNotFound)

	// Held: refused, and the holder stays.
	_, _, err = s.ClaimHandle("lead", alice)
	require.NoError(t, err)
	_, _, err = s.ClaimHandle("other", bob)
	require.NoError(t, err)
	_, err = s.DeleteUnheldHandle("lead")
	require.ErrorIs(t, err, domain.ErrHandleHeld)
	g, err := s.GetMentionGroup("lead")
	require.NoError(t, err)
	require.Equal(t, []string{"alice"}, g.Members)

	// Broadcast groups are refused, with and without members.
	id, err := s.CreateMentionGroup("team", alice)
	require.NoError(t, err)
	_, err = s.DeleteUnheldHandle("team")
	require.ErrorIs(t, err, domain.ErrMentionGroupNotExclusive)
	require.NoError(t, s.AddMentionGroupMember(id, bob))
	_, err = s.DeleteUnheldHandle("team")
	require.ErrorIs(t, err, domain.ErrMentionGroupNotExclusive)
	g, err = s.GetMentionGroup("team")
	require.NoError(t, err)
	require.Equal(t, []string{"bob"}, g.Members)

	// Released: deleted, and nothing else is.
	_, err = s.ReleaseHandle("lead")
	require.NoError(t, err)
	last, err := s.DeleteUnheldHandle("lead")
	require.NoError(t, err)
	require.Equal(t, "alice", last)
	_, err = s.GetMentionGroup("lead")
	require.Error(t, err)
	_, err = s.DeleteUnheldHandle("lead")
	require.ErrorIs(t, err, domain.ErrHandleNotFound)
	held, err := s.ListHeldHandles(bob)
	require.NoError(t, err)
	require.Equal(t, []string{"other"}, held)

	// Never held.
	_, err = s.CreateMentionGroupWithMode("fresh", alice, domain.MentionGroupModeExclusive)
	require.NoError(t, err)
	last, err = s.DeleteUnheldHandle("fresh")
	require.NoError(t, err)
	require.Empty(t, last)

	// A new claim starts over, without the last holder of the deleted handle.
	prev, changed, err := s.ClaimHandle("lead", bob)
	require.NoError(t, err)
	require.True(t, changed)
	require.Empty(t, prev)

	// A claim always wins or comes after the delete; it is never lost.
	for i := range 40 {
		slug := fmt.Sprintf("race-%d", i)
		_, err := s.CreateMentionGroupWithMode(slug, alice, domain.MentionGroupModeExclusive)
		require.NoError(t, err)
		var claimErr, deleteErr error
		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Go(func() { <-start; _, _, claimErr = s.ClaimHandle(slug, bob) })
		wg.Go(func() { <-start; _, deleteErr = s.DeleteUnheldHandle(slug) })
		close(start)
		wg.Wait()
		require.NoError(t, claimErr)
		if deleteErr != nil && !errors.Is(deleteErr, domain.ErrHandleHeld) {
			t.Fatalf("delete during a claim: %v", deleteErr)
		}
		g, err := s.GetMentionGroup(slug)
		require.NoError(t, err)
		require.Equal(t, []string{"bob"}, g.Members)
	}
}
