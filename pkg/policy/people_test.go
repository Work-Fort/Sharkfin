// SPDX-License-Identifier: Apache-2.0
package policy

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
)

type rosterTeams map[string][]string // team slug → member usernames

func (r rosterTeams) InTeam(slug, _, username string) bool {
	return slices.Contains(r[slug], username)
}

func (r rosterTeams) ShareTeam(_, a, _, b string) bool {
	for _, members := range r {
		if slices.Contains(members, a) && slices.Contains(members, b) {
			return true
		}
	}
	return false
}

func user(name string, groups ...string) Person { return Person{Username: name, TokenGroups: groups} }

func parsePeople(t *testing.T, doc string) *Policy {
	t.Helper()
	pol, err := Parse([]byte(doc))
	require.NoError(t, err)
	return pol.WithTeams(rosterTeams{"t1": {"tess", "t1-agent"}, "t2": {"tim"}, "staff": {"kaz", "ops"}})
}

const peopleBase = `
	"groups": {"human": ["kaz"], "devices": ["phone"], "super_admin": ["root"]},
	"channels": [
		{"channel": "t1-room", "read": ["team:t1"]},
		{"channel": "lobby", "read": ["*", "named", "worker-*", "group:sso"]}
	]`

func TestPeople_Defaults(t *testing.T) {
	pol := parsePeople(t, `{`+peopleBase+`}`)
	for _, p := range []Person{
		user("kaz"), user("phone"), user("root"), user("named"), user("worker-1"), user("x", "sso"), user("x", "agent-build"),
	} {
		require.True(t, pol.CanMessage(p, user("tim")), "%v", p)
		require.True(t, pol.CanReadDirectory(p), "%v", p)
	}
	for _, p := range []Person{user("tess"), user("stranger"), user("tess", "made-up")} {
		require.False(t, pol.CanMessage(p, user("tim")), "%v", p)
		require.False(t, pol.CanMessage(p, user("kaz")), "%v", p)
		require.False(t, pol.CanReadDirectory(p), "%v", p)
	}
	require.True(t, pol.CanMessage(user("tess"), user("t1-agent")), "teammates")

	var none *Policy
	require.True(t, none.CanMessage(user("tess"), user("tim")), "no policy: unchanged")
	require.True(t, none.CanReadDirectory(user("tess")))
}

// Only "*" reading every channel makes an install open to all; see hasOwnGrant.
func TestPeople_OpenToAll(t *testing.T) {
	const open = `{"channel": "*", "read": ["*"], "write": ["*"], "manage": ["*"]}`
	for name, tc := range map[string]struct {
		doc     string
		limited bool
	}{
		"every channel":           {`{"channels": [` + open + `]}`, false},
		"every channel, read":     {`{"channels": [{"channel": "*", "read": ["*"]}]}`, false},
		"beside a team rule":      {`{"channels": [{"channel": "t1-room", "read": ["team:t1"]}, ` + open + `]}`, false},
		"named channel":           {`{"channels": [{"channel": "welcome", "read": ["*"], "write": ["*"]}]}`, true},
		"narrower pattern":        {`{"channels": [{"channel": "welcome-*", "read": ["*"]}]}`, true},
		"every channel, no read":  {`{"channels": [{"channel": "*", "write": ["*"], "manage": ["*"]}]}`, true},
		"every channel, one team": {`{"channels": [{"channel": "*", "read": ["team:t1"]}]}`, true},
		"public channels":         {`{"public_channels": {"read": ["*"], "write": ["*"]}}`, true},
	} {
		t.Run(name, func(t *testing.T) {
			pol := parsePeople(t, tc.doc)
			require.Equal(t, !tc.limited, pol.CanMessage(user("tess"), user("tim")))
			require.Equal(t, !tc.limited, pol.CanReadDirectory(user("tess")))
		})
	}

	dms := parsePeople(t, `{"channels": [`+open+`], "dms": []}`)
	require.False(t, dms.CanMessage(user("tess"), user("tim")), "an explicit dms section wins")
	require.True(t, dms.CanReadDirectory(user("tess")), "the directory default is separate")
	dir := parsePeople(t, `{"channels": [`+open+`], "directory": {"read": ["kaz"]}}`)
	require.False(t, dir.CanReadDirectory(user("tess")), "an explicit directory section wins")
	require.True(t, dir.CanMessage(user("tess"), user("tim")))
}

func TestPeople_Sections(t *testing.T) {
	pol := parsePeople(t, `{`+peopleBase+`,
		"dms": [{"from": ["team:t1"], "to": ["group:human"]}, {"from": ["group:human"], "to": ["*"]}],
		"directory": {"read": ["group:human"]}}`)
	require.Equal(t, []string{"t1"}, pol.TeamRefs())
	require.True(t, pol.CanMessage(user("tess"), user("kaz")))
	require.False(t, pol.CanMessage(user("tess"), user("tim")))
	require.True(t, pol.CanMessage(user("kaz"), user("tim")))
	require.False(t, pol.CanMessage(user("phone"), user("tim")), "a section replaces the default")
	require.True(t, pol.CanMessage(user("root"), user("tim")))
	require.False(t, pol.CanReadDirectory(user("phone")))
	require.True(t, pol.CanReadDirectory(user("kaz")))

	empty := parsePeople(t, `{`+peopleBase+`, "dms": [], "directory": {}}`)
	require.False(t, empty.CanMessage(user("kaz"), user("tim")), "empty dms: teammates only")
	require.True(t, empty.CanMessage(user("kaz"), user("ops")))
	require.False(t, empty.CanReadDirectory(user("kaz")))
}

func TestPeople_Invalid(t *testing.T) {
	for _, bad := range []string{
		`{"dms": [{"from": ["a"]}]}`,
		`{"dms": [{"to": ["a"]}]}`,
		`{"dms": [{"from": ["a"], "to": ["team:"]}]}`,
		`{"dms": [{"from": ["a*b"], "to": ["b"]}]}`,
		`{"dms": [{"from": ["a"], "to": ["b"], "x": 1}]}`,
		`{"dms": {}}`,
		`{"directory": {"read": ["team:t*"]}}`,
		`{"directory": {"write": ["a"]}}`,
	} {
		_, err := Parse([]byte(bad))
		require.Error(t, err, bad)
	}
}

func TestPeople_TestSuite(t *testing.T) {
	pol := parsePeople(t, `{`+peopleBase+`}`)
	results, err := RunTests(pol, []byte(`{"tests": [
		{"name": "a", "username": "kaz", "target": "tim", "action": "dm", "expect": "allow"},
		{"name": "b", "username": "tess", "target": "tim", "action": "dm", "expect": "deny"},
		{"name": "c", "username": "tess", "action": "directory", "expect": "deny"}
	]}`))
	require.NoError(t, err)
	for _, r := range results {
		require.True(t, r.Passed, r.Name)
	}
	_, err = RunTests(pol, []byte(`{"tests": [{"name": "a", "username": "kaz", "action": "dm", "expect": "allow"}]}`))
	require.ErrorContains(t, err, "needs a target")
}

func TestReloader_Require(t *testing.T) {
	r := NewDynamicReloader(nil, nil)
	require.Nil(t, r.Current())
	r.Require()
	pol := r.Current()
	require.True(t, pol.DeniesAll())
	require.False(t, pol.HasAnyAccess(Person{Subject: "s", Username: "pat", TokenGroups: []string{"human", "super_admin"}}))
	require.Equal(t, "none", r.Source())

	real, err := Parse([]byte(`{"groups": {"human": ["pat"]}}`))
	require.NoError(t, err)
	r.SetPolicy(real, nil)
	require.False(t, r.Current().DeniesAll())
	require.True(t, r.Current().HasAnyAccess(Person{Subject: "s", Username: "pat"}))
}
