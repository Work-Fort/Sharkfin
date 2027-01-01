// SPDX-License-Identifier: Apache-2.0
package policy

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
)

// parityPolicy makes ops and root administrators by one rule each, and by
// nothing else. Everything else in it leaves them out.
const parityPolicy = `{
	"groups": {"super_admin": ["owner"], "admin": ["infra"], "devs": ["ann"]},
	"channels": [
		{"channel": "general", "read": ["ann"], "write": ["ann"]},
		{"channel": "secret", "read": ["ann"], "write": ["ann"]}
	],
	"public_channels": {"read": ["ann"], "write": ["ann"]},
	"handles": [{"handle": "triage", "claim": ["ann"]}],
	"dms": [{"from": ["ann"], "to": ["ann"]}],
	"directory": {"read": ["ann"]},
	"strict_senders": ["ops", "root", "bob"],
	"wake": {"subscribers": ["ann"], "callers": ["ann"]},
	"prompts": {"resolvers": ["ann"]},
	"sharkfin": [
		{"id": "ops", "principals": ["ops"], "capabilities": ["sharkfin:policy:delegate"]},
		{"id": "root", "principals": ["root"], "capabilities": ["sharkfin:policy:admin"]},
		{"id": "emoji", "principals": ["ann"], "capabilities": ["sharkfin:emoji:use", "sharkfin:emoji:upload"]}
	]
}`

func parity(t *testing.T) *Policy {
	t.Helper()
	p, err := Parse([]byte(parityPolicy))
	require.NoError(t, err)
	return p
}

func named(name string) Subject {
	return Subject{Person: Person{Subject: name, Username: name}, Kind: "user"}
}

// parityResource is a resource that only an administrator gets.
func parityResource(c *Capability) map[string]string {
	switch c.ScopeKey {
	case ScopeChannel:
		return map[string]string{ScopeChannel: "general"}
	case ScopeHandle:
		return map[string]string{ScopeHandle: "triage"}
	case ScopeTo:
		return map[string]string{ScopeTo: "bob"}
	}
	return nil
}

// withFutureCapability adds a capability that no rule can know of.
func withFutureCapability(t *testing.T) {
	t.Helper()
	was, byName := Capabilities, capabilityByName
	t.Cleanup(func() { Capabilities, capabilityByName = was, byName })
	Capabilities = append(slices.Clone(was), Capability{Name: "sharkfin:future:launch", Label: "Launch", Category: "Administration", Sensitive: true})
	capabilityByName = map[string]*Capability{}
	for i := range Capabilities {
		c := &Capabilities[i]
		capabilityByName[c.Name] = c
		for _, a := range c.Aliases {
			capabilityByName[a] = c
		}
	}
}

// Whoever a rule makes an administrator has every capability there is, except
// those that must be granted by name. Going over Capabilities covers new ones.
func TestRuleAdminsHoldEveryCapability(t *testing.T) {
	withFutureCapability(t)
	p := parity(t)
	for who, rule := range map[string]string{"ops": CapPolicyDelegate, "root": CapPolicyAdmin} {
		s := named(who)
		for i := range Capabilities {
			c := &Capabilities[i]
			want := !c.ExplicitOnly && (who == "root" || c.Name != CapPolicyAdmin)
			require.Equal(t, want, p.Holds(s, c.Name, nil), "%s %s", who, c.Name)
			require.Equal(t, want, p.Holds(s, c.Name, &ChannelInfo{Name: "other"}), "%s %s on a channel", who, c.Name)
			require.Nil(t, p.GrantedChannels(s, c.Name), "%s %s", who, c.Name)
			for _, anywhere := range []bool{false, true} {
				d := p.Decide(s, c, parityResource(c), anywhere, evalPeople())
				require.Equal(t, want, d.Allowed, "%s %s anywhere=%t", who, c.Name, anywhere)
				if want {
					require.Equal(t, []GrantSource{{Kind: "rule", Rule: who, MatchedPrincipal: who, Grant: Grant{Permission: rule}}}, d.Sources, "%s %s", who, c.Name)
				}
			}
			if c.ScopeKey != ScopeTo { // everyone may message in principle
				require.False(t, p.Holds(named("bob"), c.Name, nil) && c.Sensitive, c.Name)
			}
		}
	}
	require.False(t, p.Holds(named("bob"), "sharkfin:future:launch", nil))
	require.True(t, p.Holds(named("infra"), "sharkfin:future:launch", nil))
	require.True(t, p.Holds(named("owner"), "sharkfin:future:launch", nil))
}

func TestRuleAdminsPassEverySection(t *testing.T) {
	p := parity(t)
	bob := named("bob").Person
	for _, name := range []string{"infra", "ops", "root"} {
		who := named(name).Person
		require.True(t, p.HoldsEverything(who), name)
		require.True(t, p.IsAdmin(who), name)
		require.True(t, p.HasAnyAccess(who), name)
		require.True(t, p.HasOwnGrant(who), name)
		require.Equal(t, "admin", p.ResolvedRole(who, "user"), name)
		for _, action := range []string{"read", "write", "manage", "share"} {
			require.True(t, p.CanChannelRef(who, "", "other", action), "%s %s", name, action)
		}
		require.True(t, p.CanSubscribeWake(who), name)
		require.False(t, p.CanTriggerWake(who), "%s: only by name", name)
		require.True(t, p.CanResolvePrompt(who), name)
		require.True(t, p.CanReadDirectory(who), name)
		require.False(t, p.IsStrictSender(who), name)
		require.True(t, p.CanAsk(who, bob), name)
		agent := who
		agent.Type = "agent"
		require.True(t, p.CanMessage(agent, Person{Subject: "bot", Username: "bot", Type: "agent"}), name)

		secret := FindCapability(CapChannelRead)
		require.True(t, p.Decide(named(name), secret, map[string]string{ScopeChannel: "secret"}, false, evalPeople()).Allowed, "%s reads private channels", name)
		closed := map[string]string{ScopeChannel: "closed"}
		require.True(t, p.Decide(named(name), secret, closed, false, evalPeople()).Allowed, "%s reads channels with an audience", name)
		require.False(t, p.Decide(named(name), FindCapability(CapChannelWrite), map[string]string{ScopeChannel: "secret"}, false, evalPeople()).Allowed, "%s joins to write", name)
	}
	require.False(t, p.HoldsEverything(bob))
	require.False(t, p.HasAnyAccess(bob))
	require.Equal(t, "user", p.ResolvedRole(bob, "user"))
	require.False(t, p.ManagesSuperAdmins(named("ops").Person))
	require.True(t, p.ManagesSuperAdmins(named("root").Person))
}

func TestRuleAdminsNeverExternal(t *testing.T) {
	p := parity(t)
	for _, name := range []string{"ops", "root"} {
		s := named(name)
		s.External = true
		require.False(t, p.HoldsEverything(s.Person), name)
		require.False(t, p.Holds(s, CapStorageView, nil), name)
		require.False(t, p.CanChannelRef(s.Person, "", "other", "read"), name)
		require.Equal(t, "user", p.ResolvedRole(s.Person, "user"), name)
	}
}

// Capabilities that need a name still work with one.
func TestRuleAdminExplicitOnlyByName(t *testing.T) {
	p := parity(t)
	p = p.WithRules(append(slices.Clone(p.Rules), Rule{ID: "check", Principals: []string{"ops"}, Capabilities: []Grant{{Permission: CapAttachmentCheckAccess}}}))
	require.True(t, p.Holds(named("ops"), CapAttachmentCheckAccess, nil))
	require.False(t, p.Holds(named("ops"), CapLiveDesignCheckAccess, nil))
}

func TestRuleAdminThroughGroupAndTeam(t *testing.T) {
	doc := `{"groups": {"leads": ["ann"]}, "sharkfin": [{"id": "leads", "principals": ["group:leads", "team:core"], "capabilities": ["sharkfin:policy:delegate"]}]}`
	p, err := Parse([]byte(doc))
	require.NoError(t, err)
	p = p.WithTeams(coreTeam{})
	require.True(t, p.HoldsEverything(named("ann").Person))
	require.Equal(t, "admin", p.ResolvedRole(named("ann").Person, "user"))
	claimed := named("bob")
	claimed.TokenGroups = []string{"leads"}
	require.False(t, p.HoldsEverything(claimed.Person), "login-token groups don't count")

	require.True(t, p.HoldsEverything(named("tom").Person))
	require.Equal(t, "user", p.ResolvedRole(named("tom").Person, "user"), "a stored role would outlast the team")
	require.Contains(t, p.TeamsGranted(FindCapability(CapStorageView)), "team:core")
	require.NotContains(t, p.TeamsGranted(FindCapability(CapPolicyAdmin)), "team:core")
	require.NotContains(t, p.TeamsGranted(FindCapability(CapWakeTrigger)), "team:core")
}

// coreTeam has tom in the team core.
type coreTeam struct{}

func (coreTeam) InTeam(slug, _, username string) bool          { return slug == "core" && username == "tom" }
func (coreTeam) ShareTeam(string, string, string, string) bool { return false }

// An admin of either kind can't change who is a super admin.
func TestRuleAdminCannotMakeSuperAdmins(t *testing.T) {
	before := parity(t)
	for _, change := range []func(p *Policy){
		func(p *Policy) { p.Groups = map[string][]string{"super_admin": {"ops"}} },
		func(p *Policy) {
			p.Rules = append(slices.Clone(p.Rules), Rule{ID: "me", Principals: []string{"ops"}, Capabilities: []Grant{{Permission: CapPolicyAdmin}}})
		},
	} {
		after := *before
		change(&after)
		require.Error(t, CheckDelegated(before, &after))
	}
}

// Until somebody activates the rules, they make no administrators.
func TestPendingRulesMakeNoAdmins(t *testing.T) {
	r := NewDynamicReloader(parity(t), []byte(parityPolicy))
	check := func(want bool) {
		t.Helper()
		for _, name := range []string{"ops", "root"} {
			who := named(name).Person
			require.Equal(t, want, r.Current().HoldsEverything(who), name)
			require.Equal(t, want, r.Current().CanChannelRef(who, "", "other", "read"), name)
			require.Equal(t, want, r.Current().Holds(named(name), CapStorageView, nil), name)
			require.Equal(t, want, r.Current().ResolvedRole(who, "user") == "admin", name)
		}
		require.True(t, r.Current().HoldsEverything(named("infra").Person), "the admin group counts either way")
	}
	check(false)
	r.SetUnified(true)
	check(true)
	r.SetPolicy(parity(t), []byte(parityPolicy))
	check(true)
	r.SetUnified(false)
	check(false)
}
