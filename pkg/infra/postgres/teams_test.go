// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

func TestTeamSnapshot(t *testing.T) {
	s := newTestStore(t)
	_, err := s.db.Exec("DELETE FROM hive_team_snapshot")
	require.NoError(t, err)
	got, err := s.GetTeamSnapshot()
	require.NoError(t, err)
	require.Nil(t, got)

	want := domain.TeamSnapshot{ETag: `W/"a"`, CheckedAt: time.Now(), Teams: []domain.Team{{
		ID: "1", Slug: "core", DisplayName: "Core", SharkfinHandle: "core",
		Members: []domain.TeamMember{{Kind: "agent", Principal: "p", Username: "u", CanHoldHandle: true}},
	}}}
	for range 2 { // insert, then replace
		want.ETag += "x"
		want.CheckedAt = want.CheckedAt.Add(time.Minute)
		require.NoError(t, s.SaveTeamSnapshot(want))
		got, err = s.GetTeamSnapshot()
		require.NoError(t, err)
		require.Equal(t, want.ETag, got.ETag)
		require.Equal(t, want.Teams, got.Teams)
		require.WithinDuration(t, want.CheckedAt, got.CheckedAt, time.Millisecond)
	}
	require.NoError(t, s.WipeAll())
	got, err = s.GetTeamSnapshot()
	require.NoError(t, err)
	require.Nil(t, got)
}

func TestReassignHandle(t *testing.T) {
	s := newTestStore(t)
	a, err := s.UpsertIdentity("auth-a", "a", "A", "agent", "agent")
	require.NoError(t, err)
	b, err := s.UpsertIdentity("auth-b", "b", "B", "agent", "agent")
	require.NoError(t, err)
	_, _, err = s.ClaimHandle("core", a.ID)
	require.NoError(t, err)
	get := func() *domain.MentionGroup {
		t.Helper()
		g, err := s.GetMentionGroup("core")
		require.NoError(t, err)
		return g
	}

	// Every claim invalidates a pending reassignment, even a no-op re-claim.
	stale := get()
	_, changed, err := s.ClaimHandle("core", a.ID)
	require.NoError(t, err)
	require.False(t, changed)
	moved, err := s.ReassignHandle(stale.ID, stale.ClaimSeq, b.ID)
	require.NoError(t, err)
	require.False(t, moved)
	require.Equal(t, []string{"a"}, get().Members)

	g := get()
	moved, err = s.ReassignHandle(g.ID, g.ClaimSeq, b.ID)
	require.NoError(t, err)
	require.True(t, moved)
	require.Equal(t, []string{"b"}, get().Members)
	moved, err = s.ReassignHandle(g.ID, g.ClaimSeq, a.ID)
	require.NoError(t, err)
	require.False(t, moved)

	// "" releases and remembers the holder; so does ReleaseHandle.
	g = get()
	moved, err = s.ReassignHandle(g.ID, g.ClaimSeq, "")
	require.NoError(t, err)
	require.True(t, moved)
	require.Empty(t, get().Members)
	require.Equal(t, "b", get().LastHolder)
	stale = get()
	_, err = s.ReleaseHandle("core")
	require.NoError(t, err)
	moved, err = s.ReassignHandle(stale.ID, stale.ClaimSeq, a.ID)
	require.NoError(t, err)
	require.False(t, moved)

	// Broadcast groups are never touched.
	id, err := s.CreateMentionGroup("everyone", a.ID)
	require.NoError(t, err)
	moved, err = s.ReassignHandle(id, 0, b.ID)
	require.NoError(t, err)
	require.False(t, moved)
}
