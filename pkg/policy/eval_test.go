// SPDX-License-Identifier: Apache-2.0
package policy

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
)

// fixedPeople resolves names without a store or a server.
type fixedPeople struct {
	channels map[string]ChannelInfo
	members  map[string][]string // by channel name
}

func (f fixedPeople) Subject(name string) Subject {
	return Subject{Person: Person{Subject: name, Username: name}, Kind: "user"}
}

func (f fixedPeople) Channel(ref string) (ChannelInfo, bool) {
	ch, ok := f.channels[ref]
	return ch, ok
}

func (f fixedPeople) IsMember(ch ChannelInfo, name string) bool {
	return slices.Contains(f.members[ch.Name], name)
}

const evalPolicy = `{
	"groups": {"super_admin": ["owner"], "devs": ["ann"]},
	"channels": [
		{"channel": "general", "read": ["group:devs"], "write": ["group:devs"]},
		{"channel": "secret", "read": ["ann", "bob"], "write": ["ann"]}
	],
	"handles": [{"handle": "triage", "claim": ["ann"]}],
	"dms": [{"from": ["ann"], "to": ["bob"]}],
	"wake": {"callers": ["ann"]},
	"sharkfin": [
		{"id": "send", "principals": ["type:user"], "capabilities": ["sharkfin:message:send"]},
		{"id": "read", "principals": ["type:user"], "capabilities": ["sharkfin:channel:read"]}
	],
	"sharkfin_tests": [
		{"name": "ann", "principal": "ann", "resource": {"channel": "general"}, "allow": ["sharkfin:channel:write"]},
		{"name": "bob", "principal": "bob", "resource": {"channel": "general"}, "deny": ["sharkfin:channel:write"]}
	]
}`

func evalPeople() fixedPeople {
	return fixedPeople{
		channels: map[string]ChannelInfo{
			"general": {Name: "general", Public: true},
			"secret":  {Name: "secret"},
			"closed":  {Name: "closed", Public: true, Audience: "members"},
		},
		members: map[string][]string{"secret": {"ann"}, "closed": {"bob"}},
	}
}

func TestDecide(t *testing.T) {
	p, err := Parse([]byte(evalPolicy))
	require.NoError(t, err)
	people := evalPeople()
	on := func(ch string) map[string]string { return map[string]string{ScopeChannel: ch} }
	rule := func(id, who, perm string, scope map[string]string) *GrantSource {
		return &GrantSource{Kind: "rule", Rule: id, MatchedPrincipal: who, Grant: Grant{Permission: perm, Scope: scope}}
	}
	super := &GrantSource{Kind: "super_admin", MatchedPrincipal: "group:super_admin", Grant: Grant{Permission: "*"}}

	for name, tc := range map[string]struct {
		who, permission string
		resource        map[string]string
		source          *GrantSource // nil when refused
		denied          string
	}{
		"channel rule":               {"ann", CapChannelRead, on("general"), rule("channels/general/read", "group:devs", CapChannelRead, on("general")), ""},
		"legacy name":                {"ann", "history", on("#general"), rule("channels/general/read", "group:devs", CapChannelRead, on("general")), ""},
		"not in the channel rule":    {"bob", CapChannelRead, on("general"), nil, deniedNoGrant},
		"member of private channel":  {"ann", CapChannelWrite, on("secret"), rule("channels/secret/write", "ann", CapChannelWrite, on("secret")), ""},
		"rule without membership":    {"bob", CapChannelRead, on("secret"), nil, deniedNotMember},
		"super admin reads private":  {"owner", CapChannelRead, on("secret"), super, ""},
		"super admin writes private": {"owner", CapChannelWrite, on("secret"), nil, deniedNotMember},
		"audience member":            {"bob", CapChannelWrite, on("closed"), &GrantSource{Kind: "audience", MatchedPrincipal: "bob", Grant: Grant{Permission: CapChannelWrite, Scope: on("closed")}}, ""},
		"outside the audience":       {"ann", CapChannelWrite, on("closed"), nil, deniedNotMember},
		"handle":                     {"ann", CapHandleClaim, map[string]string{ScopeHandle: "@triage"}, rule("handles/triage/claim", "ann", CapHandleClaim, map[string]string{ScopeHandle: "triage"}), ""},
		"somebody else's handle":     {"bob", CapHandleClaim, map[string]string{ScopeHandle: "triage"}, nil, deniedNoGrant},
		"direct message":             {"ann", CapDMSend, map[string]string{ScopeTo: "bob"}, rule("dms/0", "ann", CapDMSend, map[string]string{ScopeTo: "bob"}), ""},
		"wake":                       {"ann", CapWakeTrigger, nil, rule("wake/callers", "ann", CapWakeTrigger, nil), ""},
		"explicit only":              {"owner", CapWakeTrigger, nil, nil, deniedNoGrant},
		"sharkfin rule":              {"bob", CapMessageSend, nil, rule("send", "type:user", CapMessageSend, nil), ""},
		"privileged":                 {"ann", CapPolicyAdmin, nil, nil, deniedNoGrant},
	} {
		t.Run(name, func(t *testing.T) {
			c := FindCapability(tc.permission)
			require.NotNil(t, c)
			want := &EvalDecision{Principal: tc.who, Permission: c.Name, DeniedReason: tc.denied}
			if tc.source != nil {
				want.Allowed, want.Sources = true, []GrantSource{*tc.source}
			}
			require.Equal(t, want, p.Decide(people.Subject(tc.who), c, tc.resource, false, people))
		})
	}
}

func TestRunAssertions(t *testing.T) {
	p, err := Parse([]byte(evalPolicy))
	require.NoError(t, err)
	results, passed := p.RunAssertions(evalPeople())
	require.True(t, passed)
	require.Len(t, results, 2)
	require.Equal(t, "group:devs", results[0].Sources[0].MatchedPrincipal)
	require.Equal(t, AssertionResult{
		TestIndex: 1, TestName: "bob", Principal: "bob", Resource: map[string]string{ScopeChannel: "general"}, Permission: CapChannelWrite, Passed: true,
	}, results[1])

	p.Tests[1].Allow, p.Tests[1].Deny = p.Tests[1].Deny, nil
	results, passed = p.RunAssertions(evalPeople())
	require.False(t, passed)
	require.True(t, results[1].WantAllowed)
	require.False(t, results[1].Passed)
}

func TestParseDraftReportsIssues(t *testing.T) {
	_, issues, err := ParseDraft([]byte(`{"sharkfin": [{"id": "x", "principals": ["group:gone"], "capabilities": ["nope"]}]}`))
	require.NoError(t, err)
	require.Equal(t, []ValidationIssue{
		{Severity: "warning", Code: "unknown_group", Path: "sharkfin[0].principals", Message: `group "gone" has no members here; it matches sign-in groups only`},
		{Severity: "error", Code: "unknown_permission", Path: "sharkfin[0].capabilities[0]", Message: `unknown permission "nope"`},
	}, issues)
	require.True(t, HasErrors(issues))
	require.False(t, HasErrors(issues[:1]))
}
