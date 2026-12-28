// SPDX-License-Identifier: Apache-2.0
package policy

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

// tess and t1-agent are teammates, and so are kaz and ops.
const strictBase = `
	"groups": {"human": ["kaz", "ops", "phone"], "super_admin": ["root"]},
	"channels": [{"channel": "*", "read": ["*"], "write": ["*"]}]`

func strictPolicy(t *testing.T, sections string) *Policy {
	t.Helper()
	return parsePeople(t, `{`+strictBase+`, `+sections+`}`)
}

func TestStrict_WhoIsStrict(t *testing.T) {
	for entry, who := range map[string]Person{
		`*`:           user("anyone"),
		`group:human`: user("kaz"),
		`group:sso`:   user("x", "sso"),
		`tess`:        user("tess"),
		`uuid-1`:      {Subject: "uuid-1", Username: "x"},
		`t1-*`:        user("t1-agent"),
	} {
		pol := strictPolicy(t, fmt.Sprintf(`"strict_senders": [%q]`, entry))
		require.True(t, pol.IsStrictSender(who), entry)
		require.Equal(t, entry == "*", pol.IsStrictSender(user("tim")), entry)
		require.False(t, pol.IsStrictSender(user("root")), entry)
		require.True(t, pol.CanMessage(user("root"), user("tim")))
		require.True(t, pol.CanAsk(user("root"), user("tim")))
		require.True(t, pol.CanAskUntargeted(user("root")))
	}
	require.False(t, strictPolicy(t, `"strict_senders": []`).IsStrictSender(user("tess")))
	var none *Policy
	require.False(t, none.IsStrictSender(user("tess")))
	require.True(t, none.CanAsk(user("tess"), user("tim")))
	require.True(t, none.CanAskUntargeted(user("tess")))

	// An outside user is named by its subject and groups, never by a username.
	outside := Person{Subject: "tester:1", Username: "tess", External: true, TokenGroups: []string{"tester:beta"}}
	require.False(t, strictPolicy(t, `"strict_senders": ["tess", "te*"]`).IsStrictSender(outside))
	require.True(t, strictPolicy(t, `"strict_senders": ["tester:1"]`).IsStrictSender(outside))
	require.True(t, strictPolicy(t, `"strict_senders": ["group:tester:beta"]`).IsStrictSender(outside))
}

func TestStrict_Rules(t *testing.T) {
	const all = `{"from": ["*"], "to": ["*"]}`
	strict, mate, other := user("t1-agent"), user("tess"), user("kaz")
	for _, tc := range []struct {
		name, sections   string
		dm, ask, openAsk bool // t1-agent to kaz, who isn't a teammate
	}{
		{"no rules", `"strict_senders": ["t1-agent"]`, false, false, false},
		{"empty lists", `"strict_senders": ["t1-agent"], "dms": [], "prompts": {"ask": [], "untargeted": []}`, false, false, false},
		{"dms gives no card", `"strict_senders": ["t1-agent"], "dms": [` + all + `]`, true, false, false},
		{"ask gives no dm", `"strict_senders": ["t1-agent"], "prompts": {"ask": [{"from": ["t1-agent"], "to": ["kaz"]}]}`, false, true, false},
		{"ask is directional", `"strict_senders": ["t1-agent"], "prompts": {"ask": [{"from": ["kaz"], "to": ["t1-agent"]}]}`, false, false, false},
		{"untargeted gives nothing else", `"strict_senders": ["t1-agent"], "prompts": {"untargeted": ["team:t1"]}`, false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pol := strictPolicy(t, tc.sections)
			require.Equal(t, tc.dm, pol.CanMessage(strict, other))
			require.Equal(t, tc.ask, pol.CanAsk(strict, other))
			require.Equal(t, tc.openAsk, pol.CanAskUntargeted(strict))
			require.Equal(t, tc.dm, pol.CanMessage(strict, mate), "being teammates doesn't count")
			require.False(t, pol.CanAsk(strict, mate))

			// Everybody else keeps what they had.
			require.True(t, pol.CanMessage(mate, strict))
			require.True(t, pol.CanAsk(mate, strict))
			require.True(t, pol.CanAskUntargeted(mate))
			before := strictPolicy(t, `"directory": {}`)
			before.DMs = pol.DMs
			require.Equal(t, before.CanMessage(other, mate), pol.CanMessage(other, mate))
			require.Equal(t, before.CanMessage(other, mate), pol.CanAsk(other, mate))
		})
	}

	// prompts.ask only adds for those who aren't strict.
	pol := strictPolicy(t, `"dms": [], "prompts": {"ask": [{"from": ["kaz"], "to": ["tim"]}], "untargeted": []}`)
	require.False(t, pol.CanMessage(user("kaz"), user("tim")))
	require.True(t, pol.CanAsk(user("kaz"), user("tim")))
	require.False(t, pol.CanAsk(user("kaz"), user("tess")))
	require.True(t, pol.CanAsk(user("kaz"), user("ops")))
	require.True(t, pol.CanAskUntargeted(user("tim")))
}

func TestStrict_RoundTrip(t *testing.T) {
	settings := func(doc string) map[string]any {
		pol, err := Parse([]byte(doc))
		require.NoError(t, err)
		shared, err := pol.Shared()
		require.NoError(t, err)
		return shared.GetServiceSettings().AsMap()
	}
	for _, doc := range []string{`{}`, `{"strict_senders": null, "prompts": null}`, `{"prompts": {"ask": null, "untargeted": null, "resolvers": null}}`} {
		require.Empty(t, settings(doc), doc)
	}
	empty := []any{}
	require.Equal(t, map[string]any{
		"strict_senders": empty,
		"prompts":        map[string]any{"ask": empty, "untargeted": empty, "resolvers": empty},
	}, settings(`{"strict_senders": [], "prompts": {"ask": [], "untargeted": [], "resolvers": []}}`))
	require.Equal(t, map[string]any{"prompts": map[string]any{"ask": empty}}, settings(`{"prompts": {"ask": []}}`))
	require.Equal(t, map[string]any{
		"strict_senders": []any{"a"},
		"prompts": map[string]any{
			"ask":        []any{map[string]any{"from": []any{"a"}, "to": []any{"b"}}},
			"untargeted": []any{"c"}, "resolvers": []any{"d"},
		},
	}, settings(`{"strict_senders": ["a"], "prompts": {"ask": [{"from": ["a"], "to": ["b"]}], "untargeted": ["c"], "resolvers": ["d"]}}`))

	pol, err := Parse([]byte(`{"strict_senders": [], "prompts": {"ask": []}}`))
	require.NoError(t, err)
	require.NotNil(t, pol.StrictSenders)
	require.NotNil(t, pol.Prompts.Ask)
	require.Nil(t, pol.Prompts.Untargeted)
	require.Nil(t, pol.Prompts.Resolvers)

	// Saving the structured form leaves the sections as they are.
	raw := []byte(`{"strict_senders": [], "prompts": {"ask": [], "untargeted": ["c"], "resolvers": ["d"]}}`)
	pol, err = Parse(raw)
	require.NoError(t, err)
	shared, err := pol.Shared()
	require.NoError(t, err)
	out, _, issues, err := pol.ApplyShared(raw, shared)
	require.NoError(t, err)
	require.Empty(t, issues)
	again, err := Parse(out)
	require.NoError(t, err)
	require.Equal(t, pol.StrictSenders, again.StrictSenders)
	require.Equal(t, pol.Prompts, again.Prompts)
}

func TestStrict_InvalidAndTeamRefs(t *testing.T) {
	// A restriction must not lapse whenever team members are unknown.
	_, err := Parse([]byte(`{"strict_senders": ["a", "team:t1"]}`))
	require.ErrorContains(t, err, `strict_senders: "team:t1" is not allowed`)
	for _, bad := range []string{
		`{"strict_senders": "a"}`, `{"strict_senders": [""]}`, `{"strict_senders": ["a b"]}`, `{"strict_senders": ["type:agent"]}`,
		`{"strict_senders": ["team:"]}`, `{"strict_senders": ["group:"]}`, `{"strict_senders": ["a*b"]}`,
		`{"prompts": {"ask": [{"from": ["a"]}]}}`, `{"prompts": {"ask": [{"to": ["a"]}]}}`,
		`{"prompts": {"ask": [{"from": ["a"], "to": ["b"], "x": 1}]}}`, `{"prompts": {"ask": [{"from": ["type:agent"], "to": ["b"]}]}}`,
		`{"prompts": {"untargeted": ["*"]}}`, `{"prompts": {"untargeted": ["type:agent"]}}`, `{"prompts": {"untargeted": ["team:t*"]}}`,
	} {
		_, err := Parse([]byte(bad))
		require.Error(t, err, bad)
	}
	pol := parsePeople(t, `{"prompts": {"ask": [{"from": ["team:c"], "to": ["team:b"]}], "untargeted": ["team:a"]}}`)
	require.Equal(t, []string{"a", "b", "c"}, pol.TeamRefs())
}

func TestStrict_Outsiders(t *testing.T) {
	pol := parsePeople(t, `{"strict_senders": ["tester:1", "group:tester:beta"],
		"prompts": {"ask": [{"from": ["tester:1"], "to": ["kaz"]}], "untargeted": ["tester:1"]}}`)
	require.NoError(t, pol.CheckOutsiders())

	// A stored policy loses outside members of its groups, not their limits.
	pol = parsePeople(t, `{"groups": {"limited": ["tester:1"], "tester:beta": ["tester:2"]},
		"strict_senders": ["group:limited", "group:tester:beta"]}`)
	got, found := pol.withoutOutsiders(nil)
	require.NotEmpty(t, found)
	for _, subject := range []string{"tester:1", "tester:2"} {
		who := Person{Subject: subject, External: true}
		require.True(t, pol.IsStrictSender(who), subject)
		require.True(t, got.IsStrictSender(who), subject)
	}
	require.Len(t, pol.StrictSenders, 2, "the original is unchanged")
}

func TestStrict_SuiteAndEval(t *testing.T) {
	pol := strictPolicy(t, `"strict_senders": ["t1-agent"], "prompts": {"ask": [{"from": ["t1-agent"], "to": ["kaz"]}]}`)
	results, err := RunTests(pol, []byte(`{"tests": [
		{"name": "a", "username": "t1-agent", "action": "ask", "target": "kaz", "expect": "allow"},
		{"name": "b", "username": "t1-agent", "action": "ask", "target": "tess", "expect": "deny"},
		{"name": "c", "username": "t1-agent", "action": "dm", "target": "kaz", "expect": "deny"},
		{"name": "d", "username": "t1-agent", "action": "ask_untargeted", "expect": "deny"},
		{"name": "e", "username": "tess", "action": "ask_untargeted", "expect": "allow"},
		{"name": "f", "username": "tess", "action": "ask", "target": "t1-agent", "expect": "allow"}
	]}`))
	require.NoError(t, err)
	require.Len(t, results, 6)
	for _, r := range results {
		require.True(t, r.Passed, "%+v", r)
	}
	_, err = RunTests(pol, []byte(`{"tests": [{"name": "a", "username": "x", "action": "ask", "expect": "deny"}]}`))
	require.ErrorContains(t, err, "ask needs a target")

	// The explanation agrees with the decision, with and without a person.
	res := strictResolver{}
	send := FindCapability(CapDMSend)
	allowed := func(p *Policy, who, to string, anywhere bool) bool {
		scope := map[string]string{}
		if to != "" {
			scope[ScopeTo] = to
		}
		d := p.Decide(res.Subject(who), send, scope, anywhere, res)
		require.Equal(t, d.Allowed, len(d.Sources) > 0)
		return d.Allowed
	}
	require.False(t, allowed(pol, "t1-agent", "tess", false))
	require.False(t, allowed(pol, "t1-agent", "", false), "no default for a strict sender")
	require.False(t, allowed(pol, "t1-agent", "", true))
	require.True(t, allowed(pol, "tess", "t1-agent", false))
	require.True(t, allowed(pol, "tess", "", true))
	named := strictPolicy(t, `"strict_senders": ["t1-agent"], "dms": [{"from": ["t1-agent"], "to": ["kaz"]}]`)
	require.True(t, allowed(named, "t1-agent", "kaz", false))
	require.False(t, allowed(named, "t1-agent", "tess", false))
	require.True(t, allowed(named, "t1-agent", "", true))
}

type strictResolver struct{}

func (strictResolver) Subject(name string) Subject        { return Subject{Person: user(name)} }
func (strictResolver) Channel(string) (ChannelInfo, bool) { return ChannelInfo{}, false }
func (strictResolver) IsMember(ChannelInfo, string) bool  { return false }
