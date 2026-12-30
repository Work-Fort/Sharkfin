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

func delegatedCtx() DelegatedContext {
	return DelegatedContext{
		Admins:      []Person{{Subject: "owner", Username: "owner"}, {Subject: "infra", Username: "infra", TokenGroups: []string{"sso-ops"}}},
		IsAdmin:     func(e string) bool { return e == "owner" || e == "infra" },
		HandleTaken: func(h string) bool { return h == "held" },
	}
}

func TestCheckDelegated(t *testing.T) {
	tests := []struct {
		name, old, new string // replaced in the base; empty old means no change
		refused        string // part of the reason, "" when it may be saved
	}{
		{"unchanged", "", "", ""},
		// Routine changes.
		{"add an ordinary member", `"devs": ["ann"]`, `"devs": ["ann", "bob"]`, ""},
		{"new group", `"devs": ["ann"]`, `"devs": ["ann"], "ops": ["bob"]`, ""},
		{"public channel rule", `{"channel": "secret"`, `{"channel": "random", "read": ["bob"], "write": ["bob"], "manage": ["bob"]}, {"channel": "secret"`, ""},
		{"change a public channel rule", `"write": ["group:devs"]`, `"write": ["group:devs", "bob"]`, ""},
		{"named dm rule", `"to": ["bob"]}`, `"to": ["bob"]}, {"from": ["cat"], "to": ["bob"]}`, ""},
		{"free handle", `"claim": ["ann"]}`, `"claim": ["ann"]}, {"handle": "newone", "claim": ["bob"]}`, ""},
		{"hide from autocomplete", `"other"`, `"autocomplete": {"hide": ["bot-x"]}, "other"`, ""},
		{"add a test", `"sharkfin_tests": [`, `"sharkfin_tests": [{"name": "new", "principal": "bob", "deny": ["policy_x"]}, `, ""},

		// Every channel rule, whatever the channel and whoever it names.
		{"pattern", `{"channel": "secret"`, `{"channel": "trellis-*", "read": ["bob"], "write": ["bob"], "manage": ["bob"]}, {"channel": "secret"`, ""},
		{"admin group in a rule", `{"channel": "secret"`, `{"channel": "trellis", "read": ["group:mixed"], "write": ["group:mixed"], "manage": ["group:mixed"]}, {"channel": "secret"`, ""},
		{"admin group in a pattern", `{"channel": "secret"`, `{"channel": "trellis-*", "read": ["group:mixed"], "write": ["group:mixed"]}, {"channel": "secret"`, ""},
		{"sign-in group of an admin", `{"channel": "secret"`, `{"channel": "trellis-*", "read": ["group:sso-ops"]}, {"channel": "secret"`, ""},
		{"an admin by name", `{"channel": "secret"`, `{"channel": "random", "read": ["infra", "owner"]}, {"channel": "secret"`, ""},
		{"locked groups in a rule", `{"channel": "secret"`, `{"channel": "trellis-*", "read": ["group:admin", "group:super_admin"]}, {"channel": "secret"`, ""},
		{"everyone in a rule", `{"channel": "secret"`, `{"channel": "random", "read": ["*"]}, {"channel": "secret"`, ""},
		{"private channel rule", `{"channel": "secret", "read": ["ann"]}`, `{"channel": "secret", "read": ["ann", "bob"]}`, ""},
		{"rule for all channels", `"manage": ["group:admin"]}`, `"manage": ["group:admin", "group:mixed"]}`, ""},
		{"remove a rule", `{"channel": "general", "read": ["group:devs"], "write": ["group:devs"]},`, ``, ""},

		// Rule 1: protected capabilities.
		{"grant by legacy name", `["sharkfin:message:send"]`, `["sharkfin:message:send", "manage_roles"]`, "super_admin"},
		{"grant *", `"sharkfin": [`, `"sharkfin": [{"id": "x", "principals": ["bob"], "capabilities": ["*"]},`, "protected capability *"},
		{"grant sharkfin:*", `"sharkfin": [`, `"sharkfin": [{"id": "x", "principals": ["bob"], "capabilities": ["sharkfin:*:admin"]},`, "protected capability"},
		{"grant by alias", `"sharkfin": [`, `"sharkfin": [{"id": "x", "principals": ["bob"], "capabilities": ["manage_roles"]},`, "protected capability manage_roles"},
		{"share", `{"channel": "secret"`, `{"channel": "random", "share": ["bob"]}, {"channel": "secret"`, "protected capability"},
		{"share on a pattern", `{"channel": "secret"`, `{"channel": "trellis-*", "read": ["bob"], "share": ["group:mixed"]}, {"channel": "secret"`, "protected capability"},
		{"wake", `"subscribers": ["ann"]`, `"subscribers": ["ann", "bob"]`, "super_admin"},
		{"take wake away", `"subscribers": ["ann"]`, `"subscribers": []`, "super_admin"},
		{"join a protected group", `"wake": {"subscribers": ["ann"]}`, `"wake": {"subscribers": ["ann", "group:devs"]}`, "super_admin"},

		// Rule 2: anything that applies to an administrator.
		{"add an admin to a group", `"devs": ["ann"]`, `"devs": ["ann", "infra"]`, "devs"},
		{"add the super admin to a group", `"devs": ["ann"]`, `"devs": ["ann", "owner"]`, "devs"},
		{"remove an admin from a group", `"mixed": ["infra", "ann"]`, `"mixed": ["ann"]`, "mixed"},
		{"change a group that has an admin", `"mixed": ["infra", "ann"]`, `"mixed": ["infra", "ann", "bob"]`, "mixed"},
		{"dm to an admin", `"to": ["bob"]`, `"to": ["bob", "infra"]`, "administrator"},

		// Rule 3: who is an administrator.
		{"new admin", `"admin": ["infra"]`, `"admin": ["infra", "bob"]`, "only super_admin can modify groups.admin"},
		{"new super admin", `"super_admin": ["owner"]`, `"super_admin": ["owner", "infra"]`, "only super_admin can modify groups.super_admin"},
		{"remove the admins' rule", `{"id": "admins", "principals": ["group:admin"], "capabilities": ["sharkfin:policy:delegate"]},`, ``, "super_admin"},

		// Outside the routine boundary.
		{"held handle", `"claim": ["ann"]}`, `"claim": ["ann"]}, {"handle": "held", "claim": ["bob"]}`, "held or reserved"},
		{"reserved handle", `"claim": ["ann"]}`, `"claim": ["ann", "bob"]}`, "reserved"},
		{"wildcard handle", `"claim": ["ann"]}`, `"claim": ["ann"]}, {"handle": "new-*", "claim": ["bob"]}`, "pattern"},
		{"wildcard dm", `"to": ["bob"]`, `"to": ["*"]`, "everyone"},
		{"public_channels", `"other"`, `"public_channels": {"read": ["*"], "write": []}, "other"`, "public_channels"},
		{"directory", `"other"`, `"directory": {"read": ["*"]}, "other"`, "directory"},
		{"strict_senders", `"other"`, `"strict_senders": [], "other"`, "strict_senders"},
		{"prompts.ask", `"other"`, `"prompts": {"ask": [{"from": ["bob"], "to": ["ann"]}]}, "other"`, "prompts"},
		{"prompts.untargeted", `"other"`, `"prompts": {"untargeted": ["bob"]}, "other"`, "prompts"},
		{"prompts", `"other"`, `"prompts": {"resolvers": ["bob"]}, "other"`, "prompts"},
		{"another service's key", `{"x": 1}`, `{"x": 2}`, "other"},
		{"ordinary rule", `"principals": ["type:user"]`, `"principals": ["type:user", "bob"]`, "super_admin"},
		{"change a test", `"allow": ["sharkfin:channel:write"]`, `"allow": ["sharkfin:channel:read"]`, "test"},
		{"remove a test", `{"name": "ann writes", "principal": "ann", "resource": {"channel": "general"}, "allow": ["sharkfin:channel:write"]}`, ``, "test"},
	}
	before, err := Parse([]byte(delegatedBase))
	require.NoError(t, err)
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			raw := delegatedBase
			if tc.old != "" {
				require.Contains(t, raw, tc.old)
				raw = strings.Replace(raw, tc.old, tc.new, 1)
			}
			after, _, err := ParseDraft([]byte(raw))
			require.NoError(t, err)
			err = CheckDelegated(before, []byte(delegatedBase), after, []byte(raw), delegatedCtx())
			if tc.refused == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			require.Contains(t, err.Error(), tc.refused)
		})
	}
	require.Error(t, CheckDelegated(nil, nil, before, []byte(delegatedBase), delegatedCtx()), "only a super admin saves the first policy")
}

// Every way to write a protected grant is recognized, whatever the name.
func TestMayGrantProtected(t *testing.T) {
	for _, p := range []string{"*", "sharkfin:*:admin", "sharkfin:policy:admin", "manage_roles", "sharkfin:policy:delegate", "sharkfin:policy:*", "sharkfin:*", "*:key:admin", "share_media", "agent_control:hold"} {
		require.True(t, mayGrantProtected(p), p)
	}
	for _, p := range []string{"sharkfin:message:send", "send_message", "history"} {
		require.False(t, mayGrantProtected(p), p)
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

// Membership of a group that the card and strict sender rules name is as
// protected as the rules.
func TestCheckDelegated_StrictGroups(t *testing.T) {
	for name, section := range map[string]string{
		"strict_senders":     `"strict_senders": ["group:devs"]`,
		"prompts.ask from":   `"prompts": {"ask": [{"from": ["group:devs"], "to": ["bob"]}]}`,
		"prompts.ask to":     `"prompts": {"ask": [{"from": ["bob"], "to": ["group:devs"]}]}`,
		"prompts.untargeted": `"prompts": {"untargeted": ["group:devs"]}`,
	} {
		base := strings.Replace(delegatedBase, `"other"`, section+`, "other"`, 1)
		before, err := Parse([]byte(base))
		require.NoError(t, err)
		for _, members := range []string{`[]`, `["ann", "bob"]`} {
			raw := strings.Replace(base, `"devs": ["ann"]`, `"devs": `+members, 1)
			after, err := Parse([]byte(raw))
			require.NoError(t, err)
			err = CheckDelegated(before, []byte(base), after, []byte(raw), delegatedCtx())
			require.ErrorContains(t, err, "only super_admin can modify groups.devs", "%s %s", name, members)
			require.ErrorContains(t, err, strings.Fields(name)[0])
		}
	}
}

// A dms rule is all that lets a strict sender message somebody, so a delegated
// admin may not touch those of strict senders, nor the groups they name.
func TestCheckDelegated_StrictDMs(t *testing.T) {
	const (
		groups = `"groups": {"super_admin": ["owner"], "restricted": ["bot"], "devs": ["ann"], "crew": ["cat", "bot"], "globs": ["agent-x*"], "to": ["bob"]}`
		refuse = "only super_admin can change a dms rule for a strict sender"
	)
	ctx := delegatedCtx()
	ctx.TeamsKnown = true
	ctx.People = []Person{
		{Subject: "uuid-bot", Username: "bot"}, {Subject: "uuid-ann", Username: "ann"}, {Subject: "uuid-eve", Username: "eve", TokenGroups: []string{"restricted"}},
		{Subject: "uuid-key", Username: "key", Granted: []string{"restricted"}},
	}
	check := func(t *testing.T, before, after string) error {
		t.Helper()
		b, a := parsePeople(t, before), parsePeople(t, after)
		return CheckDelegated(b, []byte(before), a, []byte(after), ctx)
	}
	for _, tc := range []struct{ name, strict, from, refused string }{
		{"direct", `"bot"`, `"bot"`, refuse + " (bot)"},
		{"one of several", `"bot"`, `"ann", "bot"`, refuse + " (bot)"},
		{"through a group of the rule", `"bot"`, `"group:crew"`, refuse + " (group:crew)"},
		{"prefix", `"agent-*"`, `"agent-1"`, refuse + " (agent-1)"},
		{"group member in a prefix", `"b*"`, `"group:crew"`, refuse},
		{"overlapping prefixes", `"agent-*"`, `"group:globs"`, refuse},
		{"member of a strict group", `"group:restricted"`, `"bot"`, refuse},
		{"strict group itself", `"group:restricted"`, `"group:restricted"`, refuse},
		{"group sharing a member with a strict group", `"group:restricted"`, `"group:crew"`, refuse},
		{"everyone is strict", `"*"`, `"ann"`, refuse},
		{"team", `"bot"`, `"team:t1"`, refuse + " (team:t1)"},
		{"sign-in group in the rule", `"bot"`, `"group:sso"`, refuse + " (group:sso)"},
		{"strict sign-in group", `"group:sso"`, `"ann"`, refuse},
		{"username of a strict subject", `"uuid-bot"`, `"bot"`, refuse},
		{"subject of a strict username", `"bot"`, `"uuid-bot"`, refuse},
		{"strict through a sign-in", `"group:restricted"`, `"eve"`, refuse},
		{"strict through an API key", `"group:restricted"`, `"key"`, refuse},

		{"unrelated name", `"bot", "agent-*", "group:restricted"`, `"ann"`, ""},
		{"unrelated group", `"bot", "agent-*", "group:restricted"`, `"group:devs"`, ""},
		{"nobody is strict", ``, `"bot"`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			without := `{` + groups + `, "strict_senders": [` + tc.strict + `], "dms": []}`
			with := strings.Replace(without, `"dms": []`, `"dms": [{"from": [`+tc.from+`], "to": ["bob"]}]`, 1)
			for _, err := range []error{check(t, without, with), check(t, with, without)} {
				if tc.refused == "" {
					require.NoError(t, err)
				} else {
					require.ErrorContains(t, err, tc.refused)
				}
			}
		})
	}

	// Changing a group in a rule has the same effect as changing the rule.
	doc := `{` + groups + `, "strict_senders": ["bot"], "dms": [{"from": ["group:devs"], "to": ["bob"]}, {"from": ["bot"], "to": ["group:to"]}]}`
	for _, tc := range []struct{ name, old, new, refused string }{
		{"strict sender joins the from group", `"devs": ["ann"]`, `"devs": ["ann", "bot"]`, "only super_admin can modify groups.devs"},
		{"new target for a strict sender", `"to": ["bob"]}`, `"to": ["bob", "cat"]}`, "only super_admin can modify groups.to"},
		{"others may still join", `"devs": ["ann"]`, `"devs": ["ann", "cat"]`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Contains(t, doc, tc.old)
			err := check(t, doc, strings.Replace(doc, tc.old, tc.new, 1))
			if tc.refused == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tc.refused)
			require.ErrorContains(t, err, "strict sender")
		})
	}
}

// Adding, changing and removing channel rules is the same routine change, and
// so is editing the members of a group that those rules name.
func TestCheckDelegated_ChannelRules(t *testing.T) {
	const anchor = `{"channel": "secret"`
	doc := func(rules string) string { return strings.Replace(delegatedBase, anchor, rules+anchor, 1) }
	check := func(before, after string) error {
		return CheckDelegated(parsePeople(t, before), []byte(before), parsePeople(t, after), []byte(after), delegatedCtx())
	}
	for _, channel := range []string{"trellis", "trellis-*", "secret", "*"} {
		t.Run(channel, func(t *testing.T) {
			without := doc("")
			with := doc(`{"channel": "` + channel + `", "read": ["group:mixed", "group:devs"], "write": ["group:mixed"], "manage": ["group:devs"]}, `)
			changed := strings.Replace(with, `"write": ["group:mixed"]`, `"write": ["group:mixed", "bob"]`, 1)
			require.NotEqual(t, with, changed)
			require.NoError(t, check(without, with), "add")
			require.NoError(t, check(with, changed), "change")
			require.NoError(t, check(with, without), "remove")
			require.NoError(t, check(with, strings.Replace(with, `"devs": ["ann"]`, `"devs": ["ann", "bob"]`, 1)), "member of a group it names")
		})
	}

	// Who may share stays, but the rest of such a rule may change.
	shared := doc(`{"channel": "trellis-*", "read": ["ann"], "share": ["group:devs"]}, `)
	require.NoError(t, check(shared, strings.Replace(shared, `"read": ["ann"], "share"`, `"read": ["ann", "group:mixed"], "share"`, 1)))
	for name, after := range map[string]string{
		"remove the rule":       doc(""),
		"take share away":       strings.Replace(shared, `"share": ["group:devs"]`, `"share": []`, 1),
		"give share to more":    strings.Replace(shared, `"share": ["group:devs"]`, `"share": ["group:devs", "bob"]`, 1),
		"widen the pattern":     strings.Replace(shared, `"trellis-*"`, `"t*"`, 1),
		"join the shared group": strings.Replace(shared, `"devs": ["ann"]`, `"devs": ["ann", "bob"]`, 1),
	} {
		require.NotEqual(t, shared, after, name)
		require.ErrorContains(t, check(shared, after), "protected capability "+CapChannelShare, name)
	}
}
