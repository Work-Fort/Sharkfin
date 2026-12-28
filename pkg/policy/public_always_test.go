// SPDX-License-Identifier: Apache-2.0
package policy

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const alwaysSection = `"public_channels_always": {"read": ["group:ops", "viewer"], "write": ["group:ops"]}`

const alwaysPolicy = `{
	"groups": {"ops": ["olga"], "human": ["hal"]},
	"channels": [
		{"channel": "factory", "read": ["fay"], "write": ["fay"]},
		{"channel": "closed"}
	],
	` + alwaysSection + `,
	"sharkfin": [{"id": "read", "principals": ["type:user"], "capabilities": ["sharkfin:channel:read"]}]
}`

func TestPublicAlways(t *testing.T) {
	pol := parsePeople(t, alwaysPolicy)
	for _, ch := range []string{"factory", "closed", "lobby"} {
		for who, writes := range map[string]bool{"olga": true, "viewer": false} {
			require.True(t, pol.CanChannelAccess(user(who), "", ch, true, "read"), "%s %s", who, ch)
			require.Equal(t, writes, pol.CanChannelAccess(user(who), "", ch, true, "write"), "%s %s", who, ch)
			for _, action := range []string{"share", "manage"} {
				require.False(t, pol.CanChannelAccess(user(who), "", ch, true, action), "%s %s %s", who, ch, action)
			}
			// The same channel, once it is private.
			for _, action := range channelActions {
				require.False(t, pol.CanChannelAccess(user(who), "", ch, false, action), "%s %s %s", who, ch, action)
			}
		}
	}
	require.True(t, pol.HasAnyAccess(user("viewer")))
	require.True(t, pol.CanReadDirectory(user("viewer")), "named directly, as in public_channels")

	// Sign-in groups count, as for every read and write.
	require.True(t, pol.CanChannelAccess(Person{Username: "x", TokenGroups: []string{"ops"}}, "", "factory", true, "read"))

	read, write, ok := pol.PublicRules("lobby")
	require.True(t, ok)
	require.Contains(t, read, "viewer")
	require.NotContains(t, write, "viewer")
	require.NotContains(t, defaultPublicChannelGroups, "viewer")
	_, _, ok = pol.PublicRules("factory")
	require.False(t, ok, "its own rule still limits it")
}

// Nobody else gains or loses anything by the section.
func TestPublicAlwaysLeavesTheRestAlone(t *testing.T) {
	with := parsePeople(t, alwaysPolicy)
	without := parsePeople(t, strings.Replace(alwaysPolicy, alwaysSection+",", "", 1))
	require.Nil(t, without.PublicAlways)
	for _, who := range []string{"fay", "hal", "stranger"} {
		for _, ch := range []string{"factory", "closed", "lobby"} {
			for _, public := range []bool{true, false} {
				for _, action := range channelActions {
					require.Equal(t, without.CanChannelAccess(user(who), "", ch, public, action), with.CanChannelAccess(user(who), "", ch, public, action), "%s %s %v %s", who, ch, public, action)
				}
			}
		}
	}
	require.False(t, without.CanChannelAccess(user("olga"), "", "factory", true, "read"))
	require.True(t, with.CanChannelAccess(user("hal"), "", "lobby", true, "read"), "the default groups stay")
	require.True(t, with.HasExplicitChannelRule("", "factory"))
}

func TestPublicAlwaysDecide(t *testing.T) {
	pol := parsePeople(t, alwaysPolicy)
	people := fixedPeople{
		channels: map[string]ChannelInfo{
			"factory": {Name: "factory", Public: true},
			"hidden":  {Name: "hidden"},
			"members": {Name: "members", Public: true, Audience: "members"},
		},
		members: map[string][]string{"hidden": {"olga"}},
	}
	read := FindCapability(CapChannelRead)
	decide := func(ch string) *EvalDecision {
		return pol.Decide(people.Subject("olga"), read, map[string]string{ScopeChannel: ch}, false, people)
	}
	require.Equal(t, []GrantSource{{Kind: "rule", Rule: "public_channels_always", MatchedPrincipal: "group:ops", Grant: Grant{Permission: CapChannelRead}}}, decide("factory").Sources)
	require.Equal(t, deniedNoGrant, decide("hidden").DeniedReason, "even for a member")
	require.Equal(t, deniedNotMember, decide("members").DeniedReason, "an audience replaces the rules")
	require.True(t, pol.Decide(people.Subject("viewer"), read, nil, true, people).Allowed, "anywhere")
}

func TestPublicAlwaysOutsiders(t *testing.T) {
	// The username of an outside user is up to their issuer.
	pol := parsePeople(t, `{"channels": [{"channel": "x"}], "public_channels_always": {"read": ["kev*", "kevin", "team:t1"], "write": ["kevin"]}}`)
	outside := Person{Subject: "tester:1", Username: "kevin", External: true}
	require.True(t, pol.CanChannelAccess(user("kevin"), "", "x", true, "read"))
	for _, action := range []string{"read", "write"} {
		require.False(t, pol.CanChannelAccess(outside, "", "x", true, action))
	}
	require.False(t, pol.HasAnyAccess(outside))
	require.False(t, pol.CanReadDirectory(outside))
	require.Equal(t, []string{"t1"}, pol.TeamRefs())
	require.True(t, pol.CanChannelAccess(user("tess"), "", "x", true, "read"), "through the team")
	require.False(t, pol.CanReadDirectory(user("tess")), "a team is no grant of one's own")

	for _, list := range []string{"read", "write"} {
		for _, entry := range []string{"tester:1", "group:tester:beta"} {
			raw := []byte(`{"channels": [{"channel": "x"}], "public_channels_always": {"` + list + `": ["` + entry + `"]}}`)
			named := parsePeople(t, string(raw))
			require.ErrorContains(t, named.CheckOutsiders(), entry)
			loaded := NewDynamicReloader(named, raw).Current()
			require.False(t, loaded.CanChannelAccess(Person{Subject: "tester:1", External: true, TokenGroups: []string{"tester:beta"}}, "", "x", true, list))
			require.Equal(t, []string{entry}, slices.Concat(named.PublicAlways.Read, named.PublicAlways.Write), "the caller's policy is untouched")
		}
	}
}

func TestPublicAlwaysInvalid(t *testing.T) {
	for _, bad := range []string{`{"read": ["*"]}`, `{"write": ["*"]}`, `{"read": ["a*b"]}`, `{"read": ["group:o*"]}`, `{"read": ["team:"]}`, `{"manage": ["ann"]}`, `[]`} {
		_, err := Parse([]byte(`{"public_channels_always": ` + bad + `}`))
		require.ErrorContains(t, err, "public_channels_always", bad)
	}
	pol := parsePeople(t, `{"public_channels_always": null}`)
	require.Nil(t, pol.PublicAlways)
}

func TestPublicAlwaysSharedRoundTrip(t *testing.T) {
	raw := strings.Replace(alwaysPolicy, alwaysSection, "// operations\n"+alwaysSection, 1)
	pol := parsePeople(t, raw)
	draft, err := pol.Shared()
	require.NoError(t, err)
	require.Equal(t, map[string]any{"public_channels_always": map[string]any{"read": []any{"group:ops", "viewer"}, "write": []any{"group:ops"}}}, draft.GetServiceSettings().AsMap())
	out, dropped, issues, err := pol.ApplyShared([]byte(raw), draft)
	require.NoError(t, err)
	require.Zero(t, dropped)
	require.False(t, HasErrors(issues))
	require.True(t, sameJSON(pol, parsePeople(t, string(out))), "%s", out)
}

func TestPublicAlwaysNeedsSuperAdmin(t *testing.T) {
	const section = `"public_channels_always": {"read": ["group:devs"]}, "other"`
	with := strings.Replace(delegatedBase, `"other"`, section, 1)
	for name, tc := range map[string]struct{ before, after, reason string }{
		"add":            {delegatedBase, with, "public_channels_always"},
		"remove":         {with, delegatedBase, "public_channels_always"},
		"change":         {with, strings.Replace(with, `{"read": ["group:devs"]}`, `{"read": ["group:devs", "bob"]}`, 1), "public_channels_always"},
		"join its group": {with, strings.Replace(with, `"devs": ["ann"]`, `"devs": ["ann", "bob"]`, 1), "every public channel"},
		"routine change": {with, strings.Replace(with, `{"channel": "secret"`, `{"channel": "random", "read": ["bob"]}, {"channel": "secret"`, 1), ""},
	} {
		t.Run(name, func(t *testing.T) {
			require.NotEqual(t, tc.before, tc.after)
			err := CheckDelegated(parsePeople(t, tc.before), []byte(tc.before), parsePeople(t, tc.after), []byte(tc.after), delegatedCtx())
			if tc.reason == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tc.reason)
		})
	}
}
