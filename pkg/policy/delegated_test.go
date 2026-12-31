// SPDX-License-Identifier: Apache-2.0
package policy

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const delegatedBase = `{
	"groups": {"super_admin": ["owner"], "admin": ["infra"], "devs": ["ann"], "mixed": ["infra", "ann"]},
	"channels": [
		{"channel": "*", "manage": ["group:admin"]},
		{"channel": "general", "read": ["group:devs"], "write": ["group:devs"]},
		{"channel": "secret", "read": ["ann"]}
	],
	"handles": [{"handle": "triage", "claim": ["ann"]}],
	"dms": [{"from": ["ann"], "to": ["bob"]}],
	"wake": {"subscribers": ["ann"]},
	"sharkfin": [
		{"id": "admins", "principals": ["group:admin"], "capabilities": ["sharkfin:policy:delegate"]},
		{"id": "users", "principals": ["type:user"], "capabilities": ["sharkfin:message:send"]}
	],
	"sharkfin_tests": [{"name": "ann writes", "principal": "ann", "resource": {"channel": "general"}, "allow": ["sharkfin:channel:write"]}],
	"other": {"x": 1}
}`

// An admin changes everything in the policy but who is a super admin.
func TestCheckDelegated(t *testing.T) {
	const (
		superRule = `{"id": "root", "principals": ["group:ops", "zoe"], "capabilities": ["sharkfin:policy:admin", "sharkfin:message:send"]}`
		noGroup   = "only super_admin can modify groups."
		noRule    = "only super_admin can add, change or remove a rule that gives sharkfin:policy:admin"
	)
	withRule := strings.Replace(strings.Replace(delegatedBase, `"sharkfin": [`, `"sharkfin": [`+superRule+`, `, 1), `"devs": ["ann"]`, `"devs": ["ann"], "ops": ["olga"]`, 1)
	grant := func(perm string) [2]string {
		return [2]string{`"sharkfin": [`, `"sharkfin": [{"id": "x", "principals": ["service-flow"], "capabilities": ["` + perm + `"]}, `}
	}
	type change struct {
		name, base string
		edit       [2]string // replaced in the base
		refused    string    // part of the reason, "" when it may be saved
	}
	tests := []change{
		{"unchanged", delegatedBase, [2]string{`"other"`, `"other"`}, ""},
		{"unchanged with a super admin rule", withRule, [2]string{`"other"`, `"other"`}, ""},

		// Groups, administrators included.
		{"new admin", delegatedBase, [2]string{`"admin": ["infra"]`, `"admin": ["infra", "bob"]`}, ""},
		{"removed admin", delegatedBase, [2]string{`"admin": ["infra"]`, `"admin": []`}, ""},
		{"new group", delegatedBase, [2]string{`"devs": ["ann"]`, `"devs": ["ann"], "ops": ["bob"]`}, ""},
		{"an admin in a group", delegatedBase, [2]string{`"devs": ["ann"]`, `"devs": ["ann", "infra", "owner"]`}, ""},
		{"wildcard member", delegatedBase, [2]string{`"devs": ["ann"]`, `"devs": ["ann", "dev-*"]`}, ""},
		{"another group beside a super admin rule", withRule, [2]string{`"devs": ["ann"]`, `"devs": ["ann", "bob"]`}, ""},
		{"same members in another order", strings.Replace(delegatedBase, `["owner"]`, `["owner", "olga"]`, 1), [2]string{`["owner", "olga"]`, `["olga", "owner"]`}, ""},

		// Every other section.
		{"share", delegatedBase, [2]string{`{"channel": "secret"`, `{"channel": "random", "share": ["bob"]}, {"channel": "secret"`}, ""},
		{"private channel rule", delegatedBase, [2]string{`"read": ["ann"]}`, `"read": ["ann", "bob"], "manage": ["*"]}`}, ""},
		{"remove a channel rule", delegatedBase, [2]string{`{"channel": "general", "read": ["group:devs"], "write": ["group:devs"]},`, ``}, ""},
		{"reserved handle", delegatedBase, [2]string{`"claim": ["ann"]}`, `"claim": ["bob"]}`}, ""},
		{"handle pattern first", delegatedBase, [2]string{`"handles": [`, `"handles": [{"handle": "new-*", "claim": ["*"]}, `}, ""},
		{"wildcard dm", delegatedBase, [2]string{`"to": ["bob"]`, `"to": ["*", "infra", "owner"]`}, ""},
		{"no dms section", delegatedBase, [2]string{`"dms": [{"from": ["ann"], "to": ["bob"]}],`, ``}, ""},
		{"agent_dms", delegatedBase, [2]string{`"other"`, `"agent_dms": [{"from": ["type:agent"], "to": ["type:agent"]}], "other"`}, ""},
		{"autocomplete", delegatedBase, [2]string{`"other"`, `"autocomplete": {"hide_handle_holders": true}, "other"`}, ""},
		{"public_channels", delegatedBase, [2]string{`"other"`, `"public_channels": {"read": ["*"], "write": []}, "other"`}, ""},
		{"public_channels_always", delegatedBase, [2]string{`"other"`, `"public_channels_always": {"read": ["group:devs"]}, "other"`}, ""},
		{"directory", delegatedBase, [2]string{`"other"`, `"directory": {"read": ["*"]}, "other"`}, ""},
		{"strict_senders", delegatedBase, [2]string{`"other"`, `"strict_senders": ["bot"], "other"`}, ""},
		{"prompts", delegatedBase, [2]string{`"other"`, `"prompts": {"resolvers": ["bob"], "untargeted": ["bob"]}, "other"`}, ""},
		{"wake", delegatedBase, [2]string{`"wake": {"subscribers": ["ann"]}`, `"wake": {"subscribers": ["bob"], "callers": ["group:devs"]}`}, ""},
		{"another service's key", delegatedBase, [2]string{`{"x": 1}`, `{"x": 2}`}, ""},
		{"add a test", delegatedBase, [2]string{`"sharkfin_tests": [`, `"sharkfin_tests": [{"name": "new", "principal": "bob", "deny": ["manage_roles"]}, `}, ""},
		{"change a test", delegatedBase, [2]string{`"allow": ["sharkfin:channel:write"]`, `"allow": ["sharkfin:channel:read"]`}, ""},
		{"remove a test", delegatedBase, [2]string{`{"name": "ann writes", "principal": "ann", "resource": {"channel": "general"}, "allow": ["sharkfin:channel:write"]}`, ``}, ""},

		// Rules without super admin rights.
		{"ordinary rule", delegatedBase, [2]string{`"principals": ["type:user"]`, `"principals": ["type:user", "bob"]`}, ""},
		{"remove the admins' rule", delegatedBase, [2]string{`{"id": "admins", "principals": ["group:admin"], "capabilities": ["sharkfin:policy:delegate"]},`, ``}, ""},
		{"harmless wildcard", delegatedBase, grant("sharkfin:*:read"), ""},
		{"rule beside a super admin rule", withRule, grant("sharkfin:key:admin"), ""},

		// Who is a super admin.
		{"new super admin", delegatedBase, [2]string{`"super_admin": ["owner"]`, `"super_admin": ["owner", "infra"]`}, noGroup + "super_admin"},
		{"removed super admin", delegatedBase, [2]string{`"super_admin": ["owner"]`, `"super_admin": []`}, noGroup + "super_admin"},
		{"no super_admin group", delegatedBase, [2]string{`"super_admin": ["owner"], `, ``}, noGroup + "super_admin"},
		{"join a group with a super admin rule", withRule, [2]string{`"ops": ["olga"]`, `"ops": ["olga", "infra"]`}, noGroup + "ops"},
		{"leave a group with a super admin rule", withRule, [2]string{`"ops": ["olga"]`, `"ops": []`}, noGroup + "ops"},
		{"define a group that a super admin rule names", strings.Replace(withRule, `, "ops": ["olga"]`, ``, 1), [2]string{`"devs": ["ann"]`, `"devs": ["ann"], "ops": ["infra"]`}, noGroup + "ops"},
		{"remove a super admin rule", withRule, [2]string{superRule + `, `, ``}, noRule},
		{"add a principal to a super admin rule", withRule, [2]string{`["group:ops", "zoe"]`, `["group:ops", "zoe", "infra"]`}, noRule},
		{"take super admin rights out of a rule", withRule, [2]string{`"sharkfin:policy:admin", `, ``}, noRule},
		{"another right in a super admin rule", withRule, [2]string{`"sharkfin:policy:admin", `, `"sharkfin:policy:admin", "sharkfin:channel:join", `}, noRule},
		{"copy a super admin rule", withRule, [2]string{superRule, superRule + `, ` + superRule}, noRule},
	}
	for i := range Capabilities {
		c := &Capabilities[i]
		if c.section != "" {
			continue
		}
		want := ""
		if c.Name == CapPolicyAdmin {
			want = noRule
		}
		for _, name := range append([]string{c.Name}, c.Aliases...) {
			tests = append(tests, change{"grant " + name, delegatedBase, grant(name), want})
		}
	}
	for _, perm := range []string{"*", "sharkfin:*", "sharkfin:policy:*", "*:policy:admin", "*:*:admin", "sharkfin:*:admin", "*:*:*", "*:*", "sharkfin:pol*:adm*"} {
		tests = append(tests, change{"grant " + perm, delegatedBase, grant(perm), noRule})
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			require.Contains(t, tc.base, tc.edit[0])
			before, _, err := ParseDraft([]byte(tc.base))
			require.NoError(t, err)
			after, _, err := ParseDraft([]byte(strings.Replace(tc.base, tc.edit[0], tc.edit[1], 1)))
			require.NoError(t, err)
			// Undoing a change, as a rollback does, needs the same right.
			for _, err := range []error{CheckDelegated(before, after), CheckDelegated(after, before)} {
				if tc.refused == "" {
					require.NoError(t, err)
				} else {
					require.ErrorContains(t, err, tc.refused)
				}
			}
		})
	}
}

func TestCheckDelegated_FirstPolicy(t *testing.T) {
	for raw, ok := range map[string]bool{
		`{"groups": {"admin": ["infra"], "devs": ["ann"]}, "sharkfin": [{"id": "a", "principals": ["group:admin"], "capabilities": ["sharkfin:policy:delegate"]}]}`: true,
		`{"groups": {"super_admin": []}}`:        true,
		`{"groups": {"super_admin": ["infra"]}}`: false,
		`{"sharkfin": [{"id": "a", "principals": ["infra"], "capabilities": ["sharkfin:policy:admin"]}]}`: false,
	} {
		err := CheckDelegated(nil, parsePeople(t, raw))
		require.Equal(t, ok, err == nil, "%s: %v", raw, err)
	}
}

func TestSuperAdminPrincipals(t *testing.T) {
	p := parsePeople(t, `{"groups": {"super_admin": ["owner"], "ops": ["olga", "zoe"]}, "sharkfin": [
		{"id": "a", "principals": ["group:ops", "group:sso", "zoe", "group:super_admin"], "capabilities": ["sharkfin:policy:admin"]},
		{"id": "b", "principals": ["infra"], "capabilities": ["sharkfin:policy:delegate"]}
	]}`)
	require.Equal(t, []string{"group:sso", "olga", "zoe"}, p.SuperAdminPrincipals())
}

// The admin group has what super admins have, except for making them, and what
// both need by name.
func TestAdminGroupHoldsEverythingElse(t *testing.T) {
	p := parsePeople(t, `{"groups": {"super_admin": ["owner"], "admin": ["infra", "uuid-out"]}, "strict_senders": ["infra"], "dms": [], "directory": {"read": []},
		"sharkfin": [{"id": "users", "principals": ["type:user"], "capabilities": ["sharkfin:message:send"]}]}`)
	infra, owner := Subject{Person: user("infra")}, Subject{Person: user("owner")}
	for i := range Capabilities {
		c := &Capabilities[i]
		require.Equal(t, !c.ExplicitOnly, p.Holds(owner, c.Name, nil), c.Name)
		require.Equal(t, !c.ExplicitOnly && c.Name != CapPolicyAdmin, p.Holds(infra, c.Name, nil), c.Name)
		d := p.Decide(infra, c, nil, true, strictResolver{})
		require.Equal(t, p.Holds(infra, c.Name, nil), d.Allowed, c.Name)
		if d.Allowed {
			require.Equal(t, "group:admin", d.Sources[0].MatchedPrincipal, c.Name)
		}
	}
	ann := user("ann")
	require.True(t, p.CanMessage(infra.Person, ann))
	require.True(t, p.CanReadDirectory(infra.Person))
	require.True(t, p.CanSubscribeWake(infra.Person))
	require.False(t, p.CanTriggerWake(infra.Person))
	require.True(t, p.CanResolvePrompt(infra.Person))
	for _, action := range []string{"read", "write", "manage", "share"} {
		require.True(t, p.CanChannel(infra.Person, "secret", action), action)
		require.False(t, p.CanChannel(ann, "secret", action), action)
	}
	// Neither a sign-in group nor an account of another issuer counts.
	for _, who := range []Person{{Username: "eve", TokenGroups: []string{"admin"}}, {Subject: "uuid-out", Username: "infra", External: true}} {
		require.False(t, p.HoldsEverything(who))
		require.False(t, p.CanChannel(who, "secret", "read"))
		require.False(t, p.Holds(Subject{Person: who}, CapStorageView, nil))
	}
}

// Every way to write a sensitive grant is recognized, whatever the name.
func TestMayGrantSensitive(t *testing.T) {
	for _, p := range []string{"*", "sharkfin:*:admin", "sharkfin:policy:admin", "manage_roles", "sharkfin:policy:delegate", "sharkfin:policy:*", "sharkfin:*", "*:key:admin", "share_media", "agent_control:hold"} {
		require.True(t, mayGrantSensitive(p), p)
	}
	for _, p := range []string{"sharkfin:message:send", "send_message", "history"} {
		require.False(t, mayGrantSensitive(p), p)
	}
}

func TestRulesNeverGivePrivilegedToEveryone(t *testing.T) {
	for _, who := range []string{"*", "type:user"} {
		for _, perm := range []string{"*", "manage_roles", "sharkfin:policy:admin", "sharkfin:*:admin"} {
			_, err := Parse([]byte(`{"sharkfin": [{"id": "x", "principals": ["` + who + `"], "capabilities": ["` + perm + `"]}]}`))
			require.Error(t, err, who+" "+perm)
		}
	}
	for _, perm := range []string{"sharkfin:*", "sharkfin:policy:*"} {
		_, err := Parse([]byte(`{"sharkfin": [{"id": "x", "principals": ["bob"], "capabilities": ["` + perm + `"]}]}`))
		require.ErrorContains(t, err, "wildcard", perm)
	}
}

// Whoever may create accounts could pick a name that a prefix matches.
func TestRulesNeverGivePrivilegedToPrefixes(t *testing.T) {
	doc := func(principal, member, perm string) string {
		return `{"groups": {"g": ["ann", "` + member + `"]}, "sharkfin": [{"id": "x", "principals": ["bob", "` + principal + `"], "capabilities": ["sharkfin:message:send", "` + perm + `"]}]}`
	}
	for _, perm := range []string{"*", "manage_roles", "sharkfin:key:admin", "sharkfin:settings:admin", "*:key:admin", "agent_control:hold"} {
		for name, raw := range map[string]string{"direct": doc("infra-*", "carl", perm), "group": doc("group:g", "infra-*", perm)} {
			_, issues, err := ParseDraft([]byte(raw))
			require.NoError(t, err)
			i := slices.IndexFunc(issues, func(i ValidationIssue) bool { return i.Code == "privileged_principal" })
			require.GreaterOrEqual(t, i, 0, "%s %s", name, perm)
			require.Equal(t, "sharkfin[0].capabilities[1]", issues[i].Path)
			require.Contains(t, issues[i].Message, `rule "x"`)
			require.Contains(t, issues[i].Message, "infra-*")
			_, err = Parse([]byte(raw))
			require.ErrorContains(t, err, `rule "x"`, "a refused start must name the rule")
		}
		_, err := Parse([]byte(doc("group:g", "carl", perm)))
		require.NoError(t, err, "exact members: %s", perm)
		_, err = Parse([]byte(doc("dave", "infra-*", perm)))
		require.NoError(t, err, "a group the rule doesn't name: %s", perm)
	}
	for _, raw := range []string{doc("local-worker-*", "carl", "sharkfin:channel:join"), doc("group:g", "local-worker-*", "sharkfin:channel:join")} {
		_, err := Parse([]byte(raw))
		require.NoError(t, err, "ordinary rules")
	}
}

func TestLoginGroupsNeverGivePrivileged(t *testing.T) {
	p, err := Parse([]byte(`{"sharkfin": [{"id": "x", "principals": ["group:ops"], "capabilities": ["sharkfin:policy:admin", "sharkfin:message:send"]}]}`))
	require.NoError(t, err)
	s := Subject{Person: Person{Username: "bob", TokenGroups: []string{"ops"}}}
	require.False(t, p.Holds(s, CapPolicyAdmin, nil))
	require.True(t, p.Holds(s, CapMessageSend, nil))
}

func TestApplySharedKeepsCommentsAndOtherKeys(t *testing.T) {
	raw := `{
	// who builds
	"groups": {"devs": ["ann"] /* the team */},
	"channels": [
		// everybody's
		{"channel": "general", "read": ["group:devs"]},
	],
	"public_channels": {"read": ["group:human"], "write": []},
	"nexus": {"limits": 3}, // not ours
}`
	p, err := Parse([]byte(raw))
	require.NoError(t, err)
	draft, err := p.Shared()
	require.NoError(t, err)

	same, dropped, issues, err := p.ApplyShared([]byte(raw), draft)
	require.NoError(t, err)
	require.False(t, HasErrors(issues))
	require.Zero(t, dropped)
	again, err := Parse(same)
	require.NoError(t, err)
	require.True(t, sameJSON(p, again), "%s", same)

	draft.Groups[0].Members = append(draft.Groups[0].Members, "bob")
	draft.ServiceSettings = nil // ignored in a structured draft
	out, dropped, _, err := p.ApplyShared([]byte(raw), draft)
	require.NoError(t, err)
	require.Zero(t, dropped)
	for _, want := range []string{"// who builds", "/* the team */", "// everybody's", "// not ours", `"limits": 3`, `"bob"`, `"public_channels"`} {
		require.Contains(t, string(out), want)
	}

	draft.Rules = nil
	out, dropped, _, err = p.ApplyShared([]byte(raw), draft)
	require.NoError(t, err)
	require.EqualValues(t, 1, dropped)
	require.NotContains(t, string(out), "general")
}
