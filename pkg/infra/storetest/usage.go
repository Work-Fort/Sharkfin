// SPDX-License-Identifier: Apache-2.0
package storetest

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// CountSenders checks the counts behind the usage ranges. open returns an empty
// store.
func CountSenders(t *testing.T, open func(t *testing.T) domain.Store) {
	at := func(s string) time.Time {
		v, err := time.Parse(time.RFC3339, s)
		require.NoError(t, err)
		return v
	}
	s := open(t).(domain.BackupStore)
	count := func(from, to string) domain.SenderCounts {
		t.Helper()
		n, err := s.CountSenders(t.Context(), at(from), at(to))
		require.NoError(t, err)
		return n
	}
	const since, until = "2026-12-14T00:00:00Z", "2026-12-21T00:00:00Z"
	require.Zero(t, count(since, until))

	ident := func(name, typ string) string {
		i, err := s.UpsertIdentity("sub-"+name, name, name, typ, "user")
		require.NoError(t, err)
		return i.ID
	}
	person, agent, service := ident("person", "user"), ident("agent", "agent"), ident("service", "service")
	legacy, early, late, atStart := ident("legacy", "id-token"), ident("early", "user"), ident("late", "user"), ident("at-start", "agent")
	ident("silent", "user")
	tester, err := s.UpsertExternalIdentity("tester:1", "t-ann", "Ann", "user", "user")
	require.NoError(t, err)
	require.True(t, tester.External)

	public, err := s.CreateChannel("open", true, []string{person}, "channel")
	require.NoError(t, err)
	private, err := s.CreateChannel("secret", false, []string{person}, "channel")
	require.NoError(t, err)
	dmName, _, err := s.OpenDM(person, agent, "agent")
	require.NoError(t, err)
	dm, err := s.GetChannelByName(dmName)
	require.NoError(t, err)

	for _, m := range []struct {
		channel  int64
		from, at string
	}{
		// The same senders in several places count once.
		{public, person, "2026-12-15T10:00:00Z"},
		{public, person, "2026-12-15T10:00:01Z"},
		{private, person, "2026-12-16T10:00:00Z"},
		{dm.ID, person, "2026-12-17T10:00:00Z"},
		{dm.ID, agent, "2026-12-17T10:00:00Z"},
		{private, agent, "2026-12-17T10:00:00Z"},
		{public, service, "2026-12-15T10:00:00Z"},
		{public, legacy, "2026-12-15T10:00:00Z"},
		{public, tester.ID, "2026-12-16T12:00:00Z"},
		{public, early, "2026-12-13T23:59:59Z"},
		{public, atStart, since},
		{public, late, until},
	} {
		_, err := s.ImportMessage(m.channel, m.from, "x", nil, nil, at(m.at), 0, false)
		require.NoError(t, err)
	}

	require.Equal(t, domain.SenderCounts{People: 3, Agents: 2}, count(since, until), "person, legacy and the tester; agent and at-start")
	require.Equal(t, domain.SenderCounts{People: 3, Agents: 2}, count("2026-12-13T17:00:00-07:00", "2026-12-20T17:00:00-07:00"), "another zone")
	require.Equal(t, domain.SenderCounts{People: 4, Agents: 2}, count("2026-12-13T23:59:59Z", until))
	require.Equal(t, domain.SenderCounts{People: 4, Agents: 2}, count(since, "2026-12-21T00:00:01Z"))
	require.Equal(t, domain.SenderCounts{People: 2, Agents: 1}, count("2026-12-16T11:00:00Z", until), "consent in the middle of the week")
	// Bounds within a second: nothing from before the start counts.
	require.Equal(t, domain.SenderCounts{People: 3, Agents: 1}, count("2026-12-14T00:00:00.5Z", until))
	require.Equal(t, domain.SenderCounts{People: 4, Agents: 2}, count(since, "2026-12-21T00:00:00.5Z"))

	// A message stored with the database's own clock.
	before := time.Now().Add(-time.Minute)
	_, _, err = s.SendMessage(public, late, "now", nil, nil, nil)
	require.NoError(t, err)
	n, err := s.CountSenders(t.Context(), before, before.Add(time.Hour))
	require.NoError(t, err)
	require.Equal(t, domain.SenderCounts{People: 1}, n)

	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = s.CountSenders(canceled, at(since), at(until))
	require.ErrorIs(t, err, context.Canceled)
}
