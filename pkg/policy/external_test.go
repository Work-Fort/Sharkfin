// SPDX-License-Identifier: Apache-2.0
package policy

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// externalTeams matches agents by username and people by subject, as Hive does.
type externalTeams struct{}

func (externalTeams) in(subject, username string) bool {
	return username == "true-king-lead" || subject == "tester:member"
}
func (e externalTeams) InTeam(slug, subject, username string) bool {
	return slug == "king" && e.in(subject, username)
}
func (e externalTeams) InTeamID(id, subject, username string) bool {
	return id == "tm" && e.in(subject, username)
}
func (e externalTeams) ShareTeam(sa, a, sb, b string) bool { return e.in(sa, a) && e.in(sb, b) }

// A policy that gives every right by username, by prefix and through a team
// gives an external caller of the same name nothing.
func TestExternalUsernameGivesNothing(t *testing.T) {
	internal := Person{Subject: "mtls:true-king-lead", Username: "true-king-lead"}
	external := Person{Subject: "tester:1", Username: "true-king-lead", External: true}
	other := Person{Subject: "sub-o", Username: "other"}
	for _, who := range []string{"true-king-lead", "true-king-*", "team:king"} {
		t.Run(who, func(t *testing.T) {
			groups := `"none": []`
			if who != "team:king" {
				groups = `"staff": ["` + who + `"], "admin": ["` + who + `"]`
			}
			pol, err := Parse([]byte(`{
				"groups": {` + groups + `},
				"channels": [
					{"channel": "x", "read": ["` + who + `"], "write": ["` + who + `"], "share": ["` + who + `"], "manage": ["` + who + `"]},
					{"channel": "g", "read": ["group:staff", "` + who + `"]}
				],
				"public_channels": {"read": ["` + who + `"], "write": ["` + who + `"]},
				"handles": [{"handle": "king", "claim": ["` + who + `"]}, {"handle": "open", "claim": ["*"]}],
				"wake": {"subscribers": ["` + who + `"], "callers": ["` + who + `"], "targets": ["` + who + `"]},
				"prompts": {"resolvers": ["` + who + `"]},
				"dms": [{"from": ["` + who + `"], "to": ["*"]}, {"from": ["other"], "to": ["` + who + `"]}],
				"directory": {"read": ["` + who + `"]},
				"sharkfin": [{"id": "r", "principals": ["` + who + `"], "capabilities": ["sharkfin:channel:create"]}]
			}`))
			require.NoError(t, err)
			pol = pol.WithTeams(externalTeams{})
			create := FindCapability("sharkfin:channel:create")
			claim := FindCapability(CapHandleClaim)
			for name, check := range map[string]func(Person) bool{
				"read":          func(p Person) bool { return pol.CanChannel(p, "x", "read") },
				"write":         func(p Person) bool { return pol.CanChannel(p, "x", "write") },
				"share":         func(p Person) bool { return pol.CanChannel(p, "x", "share") },
				"manage":        func(p Person) bool { return pol.CanChannel(p, "x", "manage") },
				"group":         func(p Person) bool { return pol.CanChannel(p, "g", "read") },
				"public read":   func(p Person) bool { return pol.CanChannelAccess(p, "", "open", true, "read") },
				"public write":  func(p Person) bool { return pol.CanChannelAccess(p, "", "open", true, "write") },
				"any access":    pol.HasAnyAccess,
				"protected":     pol.HasProtectedRight,
				"privileged":    pol.HasPrivilegedRight,
				"claim":         func(p Person) bool { return pol.CanClaimHandle(p, "king") },
				"claim for all": func(p Person) bool { return pol.CanClaimHandle(p, "open") },
				"decide claim":  func(p Person) bool { return len(pol.handleSources(Subject{Person: p}, "king", false)) > 0 },
				"claim anywhere": func(p Person) bool {
					return len(pol.ruleSources(Subject{Person: p}, claim, nil, true)) > 0 || len(pol.handleSources(Subject{Person: p}, "", true)) > 0
				},
				"wake subscribe": pol.CanSubscribeWake,
				"wake trigger":   pol.CanTriggerWake,
				"wake target":    func(p Person) bool { return pol.CanWakeTarget(p, "user") },
				"prompts":        pol.CanResolvePrompt,
				"dm from":        func(p Person) bool { return pol.CanMessage(p, other) },
				"dm to":          func(p Person) bool { return pol.CanMessage(other, p) },
				"directory":      pol.CanReadDirectory,
				"rule":           func(p Person) bool { return pol.Holds(Subject{Person: p}, create.Name, nil) },
				"teammate":       func(p Person) bool { return pol.ShareTeam(p, internal) || who != "team:king" && !p.External },
			} {
				require.True(t, check(internal), name)
				require.False(t, check(external), name)
			}
			require.Empty(t, pol.EffectiveGroups(external, nil))
			require.Equal(t, "user", pol.ResolvedRole(external, "user"))
			require.False(t, pol.IsAdmin(external))
		})
	}
}

func TestExternalUsernameIsNoGrantOfItsOwn(t *testing.T) {
	pol := parsePeople(t, `{"groups": {"super_admin": ["kazw"]}, "channels": [{"channel": "x", "read": ["kevin", "kev*"]}]}`)
	kevin := Person{Subject: "tester:1", Username: "kevin", External: true}
	require.True(t, pol.HasOwnGrant(user("kevin")))
	require.False(t, pol.HasOwnGrant(kevin))
	require.False(t, pol.CanReadDirectory(kevin))
	require.False(t, pol.CanMessage(kevin, user("tim")))
	require.True(t, pol.IsSuperAdmin(user("kazw")))
	require.False(t, pol.IsSuperAdmin(Person{Subject: "tester:2", Username: "kazw", External: true}))
	require.False(t, pol.HasOwnGrant(Person{Subject: "tester:2", Username: "kazw", External: true}))
}

// The subject and the namespaced groups still name external callers.
func TestExternalSubjectStillCounts(t *testing.T) {
	pol, err := Parse([]byte(`{
		"channels": [{"channel": "x", "read": ["team:king"]}],
		"dms": [{"from": ["tester:1", "group:tester:beta"], "to": ["*"]}]
	}`))
	require.NoError(t, err)
	rel := NewDynamicReloader(pol, nil)
	rel.SetTeams(externalTeams{})
	pol = rel.Current()
	member := Person{Subject: "tester:member", Username: "kevin", External: true}
	require.True(t, pol.CanChannel(member, "x", "read"))
	require.True(t, rel.InTeamID("tm", member))
	require.True(t, pol.ShareTeam(member, Person{Username: "true-king-lead"}))
	require.False(t, rel.InTeamID("tm", Person{Subject: "tester:1", Username: "true-king-lead", External: true}))
	require.True(t, pol.CanMessage(Person{Subject: "tester:1", External: true}, user("tim")))
	require.True(t, pol.CanMessage(Person{Subject: "tester:2", External: true, TokenGroups: []string{"tester:beta"}}, user("tim")))
	require.False(t, pol.CanMessage(Person{Subject: "tester:2", Username: "tester:1", External: true}, user("tim")))
}

func TestRunTests_External(t *testing.T) {
	pol := parsePeople(t, `{"channels": [{"channel": "x", "read": ["kevin"]}]}`)
	tests := []byte(`{"tests": [
		{"name": "internal", "username": "kevin", "channel": "x", "action": "read", "expect": "allow"},
		{"name": "flag", "username": "kevin", "external": true, "channel": "x", "action": "read", "expect": "deny"},
		{"name": "default prefix", "subject": "tester:1", "username": "kevin", "channel": "x", "action": "read", "expect": "deny"},
		{"name": "own prefix", "subject": "g:1", "username": "kevin", "channel": "x", "action": "read", "expect": "deny"}
	]}`)
	results, err := NewDynamicReloader(nil, nil, bare).RunTests(pol, tests)
	require.NoError(t, err)
	for _, r := range results {
		require.True(t, r.Passed, r.Name)
	}
}
