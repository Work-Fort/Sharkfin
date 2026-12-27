// SPDX-License-Identifier: Apache-2.0
package teams_test

import (
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra/sqlite"
	"github.com/Work-Fort/sharkfin/pkg/teams"
	"github.com/Work-Fort/sharkfin/pkg/teams/teamstest"
)

var core = domain.Team{
	ID: "t1", Slug: "core", DisplayName: "Core", SharkfinHandle: "core",
	Members: []domain.TeamMember{
		{Kind: "agent", Principal: "mtls:core-lead", Username: "core-lead", CanHoldHandle: true},
		{Kind: "user", Principal: "sub-1", Username: "kaz"},
	},
}

func openStore(t *testing.T) domain.Store {
	t.Helper()
	s, err := sqlite.Open(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { s.Close() })
	return s
}

func newDirectory(t *testing.T, store domain.Store, hive *teamstest.Hive) *teams.Directory {
	t.Helper()
	d, err := teams.New(store, hive.Config)
	require.NoError(t, err)
	return d
}

func TestDirectory_ReservesName(t *testing.T) {
	store, hive := openStore(t), teamstest.New(t)
	hive.SetTeams(domain.Team{
		ID: "t1", Slug: "king", SharkfinHandle: "true-king",
		Members: []domain.TeamMember{
			{Kind: "agent", Principal: "mtls:king-id", Username: "true-king-lead"},
			{Kind: "user", Principal: "sub-1", Username: "kaz"},
		},
	})
	d := newDirectory(t, store, hive)
	reserved, err := d.ReservesName("true-king")
	require.False(t, reserved)
	require.ErrorIs(t, err, teams.ErrNoSnapshot, "nothing known yet")
	require.NoError(t, d.Poll(t.Context()))
	for _, name := range []string{"true-king", "True-King", "true-king-lead", "TRUE-KING-LEAD", "king-id", "king-team"} {
		reserved, err := d.ReservesName(name)
		require.NoError(t, err)
		require.True(t, reserved, name)
	}
	for _, name := range []string{"", "king", "kaz", "kevin"} {
		reserved, err := d.ReservesName(name)
		require.NoError(t, err)
		require.False(t, reserved, name)
	}
	reserved, err = (*teams.Directory)(nil).ReservesName("true-king")
	require.NoError(t, err, "Hive isn't configured")
	require.False(t, reserved)

	// An expired list still reserves its names, but can't clear any.
	snap, err := store.GetTeamSnapshot()
	require.NoError(t, err)
	snap.CheckedAt = time.Now().Add(-teams.MaxAge)
	require.NoError(t, store.SaveTeamSnapshot(*snap))
	expired := newDirectory(t, store, hive)
	for name, want := range map[string]bool{"true-king-lead": true, "kevin": false} {
		reserved, err := expired.ReservesName(name)
		require.ErrorIs(t, err, teams.ErrExpired)
		require.Equal(t, want, reserved, name)
	}

	// An external account with an agent's username is no member of its team.
	team := d.TeamByID("t1")
	idents := []domain.Identity{{AuthID: "tester:1", Username: "true-king-lead", External: true}, {AuthID: "sub-1", Username: "kaz"}}
	require.Equal(t, []string{"kaz"}, team.MemberUsernames(idents))
}

func TestDirectory_PollMatchAndNotModified(t *testing.T) {
	store, hive := openStore(t), teamstest.New(t)
	hive.SetTeams(core)
	d := newDirectory(t, store, hive)
	require.ErrorIs(t, d.Usable(), teams.ErrNoSnapshot)
	require.False(t, d.InTeam("core", "", "core-lead"))

	require.NoError(t, d.Poll(t.Context()))
	require.NoError(t, d.Usable())
	require.True(t, d.InTeam("core", "", "core-lead"))
	require.True(t, d.InTeam("core", "sub-1", "renamed"), "users match by subject")
	require.False(t, d.InTeam("core", "sub-2", "kaz"), "users never match by username")
	require.False(t, d.InTeam("core", "mtls:core-lead", "other"), "agents never match by subject")
	require.False(t, d.InTeam("other", "", "core-lead"))
	require.Len(t, d.HandleTeams(), 1)

	first, err := store.GetTeamSnapshot()
	require.NoError(t, err)
	require.NoError(t, d.Poll(t.Context())) // 304
	second, err := store.GetTeamSnapshot()
	require.NoError(t, err)
	require.True(t, second.CheckedAt.After(first.CheckedAt), "a 304 counts as a fresh check")
	require.Equal(t, first.Teams, second.Teams)
	require.Equal(t, []string{"", first.ETag}, hive.IfNoneMatch())

	hive.SetTeams()
	require.NoError(t, d.Poll(t.Context()))
	require.NoError(t, d.Usable())
	require.False(t, d.Exists("core"))
}

func TestDirectory_BadResponsesKeepSnapshot(t *testing.T) {
	store, hive := openStore(t), teamstest.New(t)
	hive.SetTeams(core)
	d := newDirectory(t, store, hive)
	require.NoError(t, d.Poll(t.Context()))
	before, err := store.GetTeamSnapshot()
	require.NoError(t, err)

	for name, r := range map[string]struct {
		status int
		body   string
	}{
		"server error":     {http.StatusInternalServerError, `{"teams":[]}`},
		"redirect":         {http.StatusFound, ``},
		"not json":         {http.StatusOK, `<html>`},
		"no teams":         {http.StatusOK, `{"etag":"x"}`},
		"no slug":          {http.StatusOK, `{"teams":[{"id":"1"}]}`},
		"duplicate slug":   {http.StatusOK, `{"teams":[{"id":"1","slug":"a"},{"id":"2","slug":"a"}]}`},
		"duplicate handle": {http.StatusOK, `{"teams":[{"id":"1","slug":"a","sharkfin_handle":"h"},{"id":"2","slug":"b","sharkfin_handle":"h"}]}`},
		"unknown kind":     {http.StatusOK, `{"teams":[{"id":"1","slug":"a","members":[{"kind":"x","username":"u","principal":"p"}]}]}`},
		"agent no name":    {http.StatusOK, `{"teams":[{"id":"1","slug":"a","members":[{"kind":"agent","principal":"p"}]}]}`},
		"user no subject":  {http.StatusOK, `{"teams":[{"id":"1","slug":"a","members":[{"kind":"user","username":"u"}]}]}`},
		"too large":        {http.StatusOK, `{"teams":[],"x":"` + strings.Repeat("a", 9<<20) + `"}`},
	} {
		hive.SetResponse(r.status, r.body)
		require.Error(t, d.Poll(t.Context()), name)
		require.True(t, d.InTeam("core", "", "core-lead"), name)
	}
	after, err := store.GetTeamSnapshot()
	require.NoError(t, err)
	require.Equal(t, before, after)

	// A null handle and unknown fields are fine; the body ETag is used when
	// there is no header.
	hive.SetResponse(http.StatusOK, `{"etag":"v7","extra":1,"teams":[{"id":"1","slug":"a","sharkfin_handle":null,"members":null}]}`)
	require.NoError(t, d.Poll(t.Context()))
	require.Empty(t, d.HandleTeams())
	require.NoError(t, d.Poll(t.Context()))
	seen := hive.IfNoneMatch()
	require.Equal(t, `"v7"`, seen[len(seen)-1])
}

func TestDirectory_RestartAndExpiry(t *testing.T) {
	store, hive := openStore(t), teamstest.New(t)
	hive.SetTeams(core)
	require.NoError(t, newDirectory(t, store, hive).Poll(t.Context()))

	// Restart while Hive is down: the saved snapshot is used.
	hive.SetResponse(http.StatusBadGateway, "")
	d := newDirectory(t, store, hive)
	require.Error(t, d.Poll(t.Context()))
	require.True(t, d.InTeam("core", "", "core-lead"))

	snap, err := store.GetTeamSnapshot()
	require.NoError(t, err)
	snap.CheckedAt = time.Now().Add(-teams.MaxAge + time.Minute)
	require.NoError(t, store.SaveTeamSnapshot(*snap))
	require.NoError(t, newDirectory(t, store, hive).Usable())

	snap.CheckedAt = time.Now().Add(-teams.MaxAge - time.Second)
	require.NoError(t, store.SaveTeamSnapshot(*snap))
	d = newDirectory(t, store, hive)
	require.ErrorIs(t, d.Usable(), teams.ErrExpired)
	require.False(t, d.InTeam("core", "", "core-lead"))
	require.False(t, d.Exists("core"))
	require.Empty(t, d.HandleTeams())
	require.NotNil(t, d.HandleTeam("core"), "still known to be a team handle")

	// Hive coming back makes teams usable again.
	hive.SetTeams(core)
	require.NoError(t, d.Poll(t.Context()))
	require.True(t, d.InTeam("core", "", "core-lead"))
}

func TestDirectory_DisabledAndConfig(t *testing.T) {
	var d *teams.Directory
	require.ErrorIs(t, d.Usable(), teams.ErrDisabled)
	require.False(t, d.InTeam("core", "", "core-lead"))
	require.Nil(t, d.HandleTeam("core"))
	d.Close()

	store, good := openStore(t), teamstest.New(t).Config
	for name, mutate := range map[string]func(*teams.Config){
		"plain http":  func(c *teams.Config) { c.URL = "http://hive.example" },
		"no cert":     func(c *teams.Config) { c.CertFile = "" },
		"missing key": func(c *teams.Config) { c.KeyFile = "/nonexistent" },
		"bad CA":      func(c *teams.Config) { c.CAFile = c.KeyFile },
	} {
		cfg := good
		mutate(&cfg)
		_, err := teams.New(store, cfg)
		require.Error(t, err, name)
	}
}

// Rotated certificates are used without a restart, and a half-written rotation
// keeps the previous ones.
func TestDirectory_ReloadsCertificates(t *testing.T) {
	store, hive, other := openStore(t), teamstest.New(t), teamstest.New(t)
	d := newDirectory(t, store, hive)
	require.NoError(t, d.Poll(t.Context()))

	key, err := os.ReadFile(hive.Config.KeyFile)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(hive.Config.KeyFile, []byte("partial"), 0o600))
	require.NoError(t, d.Poll(t.Context()))
	require.NoError(t, os.WriteFile(hive.Config.KeyFile, key, 0o600))

	otherCA, err := os.ReadFile(other.Config.CAFile)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(hive.Config.CAFile, otherCA, 0o600))
	require.Error(t, d.Poll(t.Context()), "the new CA does not trust this Hive")
}

func TestDirectory_StartPollsInBackground(t *testing.T) {
	store, hive := openStore(t), teamstest.New(t)
	hive.SetTeams(core)
	d := newDirectory(t, store, hive)
	polled := make(chan bool, 1)
	d.Start(func() { polled <- d.InTeam("core", "", "core-lead") })
	select {
	case ok := <-polled:
		require.True(t, ok)
	case <-time.After(5 * time.Second):
		t.Fatal("no poll")
	}
	d.Close()
	d.Close()
}

func TestDirectory_Health(t *testing.T) {
	var nilDir *teams.Directory
	require.ErrorIs(t, nilDir.Health().Usable, teams.ErrDisabled)

	store, hive := openStore(t), teamstest.New(t)
	hive.SetResponse(http.StatusBadGateway, "down")
	d := newDirectory(t, store, hive)
	h := d.Health()
	require.True(t, h.LastPollAt.IsZero())
	require.ErrorIs(t, h.Usable, teams.ErrNoSnapshot)

	polled := make(chan struct{}, 4)
	d.Start(func() { polled <- struct{}{} })
	defer d.Close()
	select {
	case <-polled:
	case <-time.After(5 * time.Second):
		t.Fatal("no poll")
	}
	h = d.Health()
	require.False(t, h.LastPollAt.IsZero())
	require.Error(t, h.LastPollErr)
	require.ErrorIs(t, h.Usable, teams.ErrNoSnapshot)
}

// The lookups that only show teams keep working on an expired list; the one
// that picks a team for a channel does not.
func TestDirectory_ShowLookups(t *testing.T) {
	store, hive := openStore(t), teamstest.New(t)
	hive.SetTeams(core, domain.Team{ID: "t2", Slug: "other"})
	d := newDirectory(t, store, hive)
	_, err := d.TeamBySlug("core")
	require.ErrorIs(t, err, teams.ErrNoSnapshot)
	require.Nil(t, d.TeamByID("t1"))
	require.NoError(t, d.Poll(t.Context()))

	check := func(d *teams.Directory) {
		t.Helper()
		require.Equal(t, "core", d.TeamByID("t1").Slug)
		require.Nil(t, d.TeamByID("gone"))
		require.Nil(t, d.TeamByID(""))
		mine := d.TeamsOf("sub-1", "renamed")
		require.Len(t, mine, 1)
		require.Equal(t, "t1", mine[0].ID)
		require.Empty(t, d.TeamsOf("sub-2", "kaz"))
	}
	check(d)
	got, err := d.TeamBySlug("core")
	require.NoError(t, err)
	require.Equal(t, "t1", got.ID)
	got, err = d.TeamBySlug("nope")
	require.NoError(t, err)
	require.Nil(t, got)

	snap, err := store.GetTeamSnapshot()
	require.NoError(t, err)
	snap.CheckedAt = time.Now().Add(-teams.MaxAge)
	require.NoError(t, store.SaveTeamSnapshot(*snap))
	expired := newDirectory(t, store, hive)
	check(expired)
	_, err = expired.TeamBySlug("core")
	require.ErrorIs(t, err, teams.ErrExpired)

	var off *teams.Directory
	require.Nil(t, off.TeamByID("t1"))
	require.Empty(t, off.TeamsOf("sub-1", "kaz"))
	_, err = off.TeamBySlug("core")
	require.ErrorIs(t, err, teams.ErrDisabled)
}

func TestDirectory_Projects(t *testing.T) {
	store, hive := openStore(t), teamstest.New(t)
	agent := domain.TeamMember{Kind: "agent", Principal: "mtls:lead", Username: "lead"}
	user := domain.TeamMember{Kind: "user", Principal: "sub-1", Username: "kaz"}
	hive.SetTeams(
		domain.Team{ID: "t1", Slug: "one", SharkfinHandle: "one", Members: []domain.TeamMember{agent, user}, Projects: []domain.Project{
			{ID: "p1", Name: "two", SharkfinHandle: "orbit", EligibleHolderAgentIDs: []string{"lead"}},
			{ID: "p2", Name: "clash", SharkfinHandle: "two", EligibleHolderAgentIDs: []string{"lead"}},
		}},
		domain.Team{ID: "t2", Slug: "two", SharkfinHandle: "two"},
	)
	d := newDirectory(t, store, hive)
	_, err := d.ProjectTeam("p1")
	require.Error(t, err, "not read yet")
	require.NoError(t, d.Poll(t.Context()))

	team, err := d.ProjectTeam("p1")
	require.NoError(t, err)
	require.Equal(t, "t1", team.ID)
	team, err = d.ProjectTeam("nope")
	require.NoError(t, err)
	require.Nil(t, team)

	require.Equal(t, "t2", d.HandleTeam("two").ID, "a team wins over a project")
	require.Len(t, d.HandleTeams(), 3)
	orbit := d.HandleTeam("orbit")
	require.True(t, orbit.CanHoldHandle("mtls:lead", "lead"))
	require.False(t, orbit.CanHoldHandle("sub-1", "kaz"))
	require.True(t, d.HandleVisibleTo("orbit", "sub-1", "kaz"), "the team of the project")
	require.False(t, d.HandleVisibleTo("orbit", "sub-2", "x"))
	require.False(t, d.InTeam("two", "", "lead"), "a project's name is not a team")
	require.True(t, d.InTeamID("t1", "sub-1", "kaz"))
	require.False(t, d.InTeamID("p1", "", "lead"))
}
