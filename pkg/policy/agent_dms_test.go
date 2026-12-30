// SPDX-License-Identifier: Apache-2.0
package policy

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func agent(name string, groups ...string) Person {
	return Person{Username: name, Type: "agent", TokenGroups: groups}
}

func person(name string, groups ...string) Person {
	return Person{Username: name, Type: "user", TokenGroups: groups}
}

const openToAll = `"channels": [{"channel": "*", "read": ["*"], "write": ["*"]}]`

func TestAgentDMs_BetweenAgents(t *testing.T) {
	a, b := agent("t1-agent"), agent("tess") // teammates in t1
	for name, tc := range map[string]struct {
		doc  string
		want bool
	}{
		"teammates, no dms section": {openToAll, false},
		"dms for everyone":          {openToAll + `, "dms": [{"from": ["*"], "to": ["*"]}]`, false},
		"dms that names both":       {openToAll + `, "dms": [{"from": ["t1-agent"], "to": ["tess"]}]`, false},
		"empty agent_dms":           {openToAll + `, "agent_dms": []`, false},
		"every agent":               {`"agent_dms": [{"from": ["type:agent"], "to": ["type:agent"]}]`, true},
		"names":                     {`"agent_dms": [{"from": ["t1-agent"], "to": ["tess"]}]`, true},
		"other direction":           {`"agent_dms": [{"from": ["tess"], "to": ["t1-agent"]}]`, false},
		"prefix and team":           {`"agent_dms": [{"from": ["t1-*"], "to": ["team:t1"]}]`, true},
		"policy group":              {`"groups": {"g": ["t1-agent"]}, "agent_dms": [{"from": ["group:g"], "to": ["tess"]}]`, true},
		"sign-in group":             {`"agent_dms": [{"from": ["group:sso"], "to": ["tess"]}]`, false},
		"super admin":               {`"groups": {"super_admin": ["t1-agent"]}`, true},
		"strict without its rule":   {`"strict_senders": ["t1-agent"], "agent_dms": [{"from": ["type:agent"], "to": ["type:agent"]}]`, false},
		"strict with its rule": {`"strict_senders": ["t1-agent"], "dms": [{"from": ["t1-agent"], "to": ["tess"]}],
			"agent_dms": [{"from": ["type:agent"], "to": ["type:agent"]}]`, true},
	} {
		t.Run(name, func(t *testing.T) {
			pol := parsePeople(t, `{`+tc.doc+`}`)
			from := a
			from.TokenGroups = []string{"sso"}
			require.Equal(t, tc.want, pol.CanMessage(from, b))
			// It is about agents only.
			for _, kind := range []string{"user", "service"} {
				plain, other := from, b
				plain.Type, other.Type = "", kind
				require.Equal(t, pol.mayMessage(from, b), pol.CanMessage(plain, other))
				plain.Type = "service"
				require.Equal(t, pol.mayMessage(from, b), pol.CanMessage(plain, b))
			}
		})
	}
	var none *Policy
	require.False(t, none.CanMessage(a, b), "nobody opted in")
	require.True(t, none.CanMessage(a, person("kaz")))
	require.True(t, none.CanMessage(person("kaz"), a))
	require.False(t, DenyAll().CanMessage(a, b))
}

func TestAgentDMs_PersonDecides(t *testing.T) {
	bot := agent("bot", "human")
	for name, tc := range map[string]struct {
		doc  string
		who  Person
		want bool // the agent may write
		they bool // the person may write
	}{
		"open install":            {openToAll, person("kaz"), true, true},
		"person in a group":       {peopleBase, person("kaz"), true, true},
		"no rights, agent has":    {peopleBase + `, "wake": {"callers": ["bot"]}`, person("stranger"), false, false},
		"empty dms section":       {`"dms": []`, person("tess"), false, false},
		"rule of the person":      {`"dms": [{"from": ["kaz"], "to": ["bot"]}]`, person("kaz"), true, true},
		"rule for another agent":  {`"dms": [{"from": ["kaz"], "to": ["other"]}]`, person("kaz"), false, false},
		"rule of the agent alone": {`"dms": [{"from": ["bot"], "to": ["kaz"]}]`, person("kaz"), false, false},
		"sign-in group default":   {peopleBase, person("new", "human"), false, true},
		"sign-in group in a rule": {`"dms": [{"from": ["group:sso"], "to": ["*"]}]`, person("kaz", "sso"), false, true},
		"scope of an API key":     {`"dms": [{"from": ["group:sso"], "to": ["*"]}]`, Person{Username: "kaz", Granted: []string{"sso"}}, false, true},
		"stored super admin":      {`"dms": []`, Person{Username: "kaz", Granted: []string{"super_admin"}}, true, true},
		"strict person":           {openToAll + `, "strict_senders": ["kaz"]`, person("kaz"), false, false},
		"strict through sign-in":  {openToAll + `, "strict_senders": ["group:sso"]`, person("kaz", "sso"), false, false},
		"maybe strict":            {openToAll + `, "strict_senders": ["group:sso"]`, person("kaz"), false, true},
		"maybe strict, own rule": {openToAll + `, "strict_senders": ["group:sso"], "dms": [{"from": ["kaz"], "to": ["bot"]}]`,
			person("kaz", "sso"), true, true},
		"maybe strict, super admin": {openToAll + `, "strict_senders": ["group:sso"], "groups": {"super_admin": ["kaz"]}`, person("kaz"), true, true},
		"strict to others":          {openToAll + `, "strict_senders": ["someone"]`, person("kaz"), true, true},
		"strict agent":              {openToAll + `, "strict_senders": ["bot"]`, person("kaz"), false, true},
		"strict agent, own rule":    {openToAll + `, "strict_senders": ["bot"], "dms": [{"from": ["bot"], "to": ["kaz"]}, {"from": ["kaz"], "to": ["bot"]}]`, person("kaz"), true, true},
		"strict agent, no right of the person": {openToAll + `, "strict_senders": ["bot"], "dms": [{"from": ["bot"], "to": ["kaz"]}]`,
			person("kaz"), false, false},
	} {
		t.Run(name, func(t *testing.T) {
			pol := parsePeople(t, `{`+tc.doc+`}`)
			require.Equal(t, tc.want, pol.CanMessage(bot, tc.who))
			require.Equal(t, tc.they, pol.CanMessage(tc.who, bot))
		})
	}
	pol := parsePeople(t, `{"dms": []}`)
	require.True(t, pol.CanMessage(agent("t1-agent"), person("tess")), "a team of both is known without a sign-in")
}

// Cards in channels don't follow the limits on direct messages of agents.
func TestAgentDMs_CardsUnaffected(t *testing.T) {
	for _, doc := range []string{openToAll, `"dms": []`, `"dms": [{"from": ["t1-agent"], "to": ["kaz"]}]`, openToAll + `, "strict_senders": ["group:sso"]`} {
		pol := parsePeople(t, `{`+doc+`}`)
		for _, to := range []string{"tess", "kaz", "tim"} {
			want := pol.CanAsk(user("t1-agent"), user(to))
			require.Equal(t, pol.mayMessage(user("t1-agent"), user(to)), want)
			require.Equal(t, want, pol.CanAsk(agent("t1-agent"), agent(to)), "%s %s", doc, to)
			require.Equal(t, want, pol.CanAsk(agent("t1-agent"), person(to)), "%s %s", doc, to)
		}
		require.True(t, pol.CanAskUntargeted(agent("t1-agent")))
	}
}

func TestAgentDMs_Document(t *testing.T) {
	for _, bad := range []string{
		`{}`, `[{"from": ["a"]}]`, `[{"to": ["a"]}]`, `[{"from": ["a"], "to": ["b"], "x": 1}]`, `[{"from": ["type:user"], "to": ["b"]}]`,
		`[{"from": ["a b"], "to": ["b"]}]`, `[{"from": ["a"], "to": [""]}]`, `[{"from": ["group:"], "to": ["b"]}]`, `[{"from": ["a"], "to": ["team:t*"]}]`,
	} {
		_, err := Parse([]byte(`{"agent_dms": ` + bad + `}`))
		require.ErrorContains(t, err, "agent_dms", bad)
	}
	for _, bad := range []string{`{"from": ["*"], "to": ["a"]}`, `{"from": ["a"], "to": ["*"]}`} {
		_, err := Parse([]byte(`{"agent_dms": [` + bad + `]}`))
		require.ErrorContains(t, err, `use "type:agent" for every agent`)
	}
	require.Equal(t, []string{"a", "b"}, parsePeople(t, `{"agent_dms": [{"from": ["team:b"], "to": ["team:a"]}]}`).TeamRefs())

	// Missing, null, empty and set stay apart, also after a structured save.
	for doc, want := range map[string]any{
		`{}`: nil, `{"agent_dms": null}`: nil, `{"agent_dms": []}`: []any{},
		`{"agent_dms": [{"from": ["type:agent"], "to": ["b"]}]}`: []any{map[string]any{"from": []any{"type:agent"}, "to": []any{"b"}}},
	} {
		pol, err := Parse([]byte(doc))
		require.NoError(t, err)
		shared, err := pol.Shared()
		require.NoError(t, err)
		require.Equal(t, want, shared.GetServiceSettings().AsMap()["agent_dms"], doc)
		out, _, issues, err := pol.ApplyShared([]byte(doc), shared)
		require.NoError(t, err)
		require.Empty(t, issues)
		again, err := Parse(out)
		require.NoError(t, err)
		require.Equal(t, pol.AgentDMs, again.AgentDMs, doc)
	}
}

func TestAgentDMs_OnlySuperAdminChanges(t *testing.T) {
	const base = `{"groups": {"super_admin": ["owner"], "devs": ["ann"]}, "dms": []%s}`
	check := func(before, after string) error {
		return CheckDelegated(parsePeople(t, before), []byte(before), parsePeople(t, after), []byte(after), delegatedCtx())
	}
	without, empty := fmt.Sprintf(base, ""), fmt.Sprintf(base, `, "agent_dms": []`)
	with := fmt.Sprintf(base, `, "agent_dms": [{"from": ["group:devs"], "to": ["type:agent"]}]`)
	for _, pair := range [][2]string{{without, empty}, {empty, with}, {with, without}} {
		require.ErrorContains(t, check(pair[0], pair[1]), `only super_admin can change "agent_dms"`)
	}
	more := func(doc string) string { return strings.Replace(doc, `["ann"]`, `["ann", "bob"]`, 1) }
	require.ErrorContains(t, check(with, more(with)), "only super_admin can modify groups.devs: agent_dms names it")
	require.NoError(t, check(without, more(without)))
}

func TestAgentDMs_Suite(t *testing.T) {
	pol := parsePeople(t, `{`+openToAll+`, "agent_dms": [{"from": ["a"], "to": ["b"]}]}`)
	results, err := RunTests(pol, []byte(`{"tests": [
		{"name": "opted in", "username": "a", "type": "agent", "action": "dm", "target": "b", "target_type": "agent", "expect": "allow"},
		{"name": "not back", "username": "b", "type": "agent", "action": "dm", "target": "a", "target_type": "agent", "expect": "deny"},
		{"name": "person", "username": "b", "type": "agent", "action": "dm", "target": "kaz", "target_type": "user", "expect": "allow"},
		{"name": "service", "username": "b", "type": "agent", "action": "dm", "target": "flow", "target_type": "service", "expect": "allow"},
		{"name": "no types", "username": "x", "action": "dm", "target": "y", "expect": "allow"},
		{"name": "card", "username": "b", "type": "agent", "action": "ask", "target": "a", "expect": "allow"}
	]}`))
	require.NoError(t, err)
	require.Len(t, results, 6)
	for _, r := range results {
		require.True(t, r.Passed, "%+v", r)
	}
	for bad, want := range map[string]string{
		`"type": "robot", "target": "b"`: "invalid type", `"target": "b", "target_type": "robot"`: "invalid type",
		`"type": "agent", "target": "b"`: "needs a target_type",
	} {
		_, err := RunTests(pol, []byte(`{"tests": [{"name": "x", "username": "a", "action": "dm", `+bad+`, "expect": "deny"}]}`))
		require.ErrorContains(t, err, want)
	}
}

type typedResolver map[string]Person

func (r typedResolver) Subject(name string) Subject {
	return Subject{Person: r[name], Kind: r[name].Type}
}
func (typedResolver) Channel(string) (ChannelInfo, bool) { return ChannelInfo{}, false }
func (typedResolver) IsMember(ChannelInfo, string) bool  { return false }

func TestAgentDMs_Explain(t *testing.T) {
	res := typedResolver{
		"bot": agent("bot"), "aide": agent("aide"), "strict": agent("strict"), "flow": {Username: "flow", Type: "service"},
		"kaz": person("kaz"), "ann": person("ann", "sso"), "root": {Username: "root", Type: "user", Granted: []string{"super_admin"}},
	}
	const rules = `"strict_senders": ["strict"], "agent_dms": [{"from": ["bot"], "to": ["type:agent"]}],
		"dms": [{"from": ["kaz"], "to": ["bot", "strict"]}, {"from": ["group:sso"], "to": ["*"]}, {"from": ["strict"], "to": ["kaz"]}]`
	pol := parsePeople(t, `{`+openToAll+`, `+rules+`}`)
	decide := func(p *Policy, who, to string, anywhere bool) []string {
		scope := map[string]string{}
		if to != "" {
			scope[ScopeTo] = to
		}
		d := p.Decide(res.Subject(who), FindCapability(CapDMSend), scope, anywhere, res)
		require.Equal(t, d.Allowed, len(d.Sources) > 0)
		if to != "" && to != who {
			require.Equal(t, p.CanMessage(res[who], res[to]), d.Allowed, "%s to %s", who, to)
		}
		var out []string
		for _, s := range d.Sources {
			out = append(out, s.Kind+" "+s.Rule+" "+s.MatchedPrincipal)
		}
		return out
	}
	require.Equal(t, []string{"rule agent_dms/0 bot"}, decide(pol, "bot", "aide", false))
	require.Empty(t, decide(pol, "aide", "bot", false))
	require.Equal(t, []string{"rule dms/0 kaz"}, decide(pol, "bot", "kaz", false), "the person's rule")
	require.Empty(t, decide(pol, "bot", "ann", false), "only her sign-in would tell")
	require.NotEmpty(t, decide(pol, "ann", "bot", false))
	require.Equal(t, []string{"super_admin  group:super_admin"}, decide(pol, "bot", "root", false))
	require.Equal(t, []string{"rule dms/2 strict", "rule dms/0 kaz"}, decide(pol, "strict", "kaz", false))
	require.Empty(t, decide(pol, "strict", "root", false))
	require.Empty(t, decide(pol, "bot", "", false), "no agent may message everyone")
	require.Equal(t, []string{"rule agent_dms/0 bot", "rule dms/0 bot", "rule dms/1 *"}, decide(pol, "bot", "", true))
	require.Equal(t, []string{"rule dms/1 *"}, decide(pol, "aide", "", true))
	require.Equal(t, []string{"rule dms/2 strict"}, decide(pol, "strict", "", true))

	open := parsePeople(t, `{`+openToAll+`}`)
	require.Equal(t, []string{"rule default kaz"}, decide(open, "bot", "kaz", false))
	require.Equal(t, []string{"rule default bot"}, decide(open, "bot", "flow", false))
	require.Empty(t, decide(open, "bot", "aide", false))
	require.Equal(t, []string{"rule default bot"}, decide(open, "bot", "", true))
	for _, p := range []*Policy{pol, open} {
		for who := range res {
			for to := range res {
				decide(p, who, to, false)
			}
		}
	}

	// The document's own tests use the stored types.
	pol.Tests = []AssertionTest{
		{Name: "bot", Principal: "bot", Resource: map[string]string{ScopeTo: "aide"}, Allow: []string{CapDMSend}},
		{Name: "aide", Principal: "aide", Resource: map[string]string{ScopeTo: "bot"}, Deny: []string{CapDMSend}},
	}
	_, passed := pol.RunAssertions(res)
	require.True(t, passed)
}
