// SPDX-License-Identifier: Apache-2.0
package policy

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestParseHuJSONAndACLs(t *testing.T) {
	raw := []byte(`// Example policy with comments and trailing commas
	{
		"groups": {
			"admin": ["alice", "sub-admin"],
			"agent-operations": ["agent-example"],
			"agent-build": ["agent-builder"],
		},
		"channels": [
			{
				"channel": "*",
				"read": ["group:admin"],
				"write": ["group:admin"],
				"manage": ["group:admin"],
			},
			{
				"channel": "agent-*",
				"read": ["group:agent-operations"],
				"write": ["group:agent-operations", "agent-builder"],
			},
			{
				"channel": "general",
				"read": ["*"],
				"write": ["group:human", "group:agent-operations"],
			},
		],
	}`)

	pol, err := Parse(raw)
	require.NoError(t, err)

	// Admin by username or subject
	require.True(t, pol.CanChannel(Person{Username: "alice"}, "secret-room", "manage"))
	require.True(t, pol.CanChannel(Person{Subject: "sub-admin"}, "secret-room", "write"))
	require.Equal(t, "admin", pol.ResolvedRole(Person{Username: "alice"}, "user"))

	// Agent operations by policy group
	require.True(t, pol.CanChannel(Person{Username: "agent-example"}, "agent-foo", "read"))
	require.True(t, pol.CanChannel(Person{Username: "agent-example"}, "agent-foo", "write"))
	require.False(t, pol.CanChannel(Person{Username: "agent-example"}, "agent-foo", "manage"))
	require.Equal(t, "agent", pol.ResolvedRole(Person{Username: "agent-example"}, "agent"))

	// Untrusted build agent can write to agent-* but cannot read or manage
	require.False(t, pol.CanChannel(Person{Username: "agent-builder"}, "agent-foo", "read"))
	require.True(t, pol.CanChannel(Person{Username: "agent-builder"}, "agent-foo", "write"))

	// Token-supplied group (e.g. from IdP) works too
	require.True(t, pol.CanChannel(Person{Subject: "sub-bob", Username: "bob", TokenGroups: []string{"human"}}, "general", "write"))
	require.True(t, pol.CanChannel(Person{Subject: "sub-carol", Username: "carol"}, "general", "read"))
	require.False(t, pol.CanChannel(Person{Subject: "sub-carol", Username: "carol"}, "general", "write"))

	// Default deny on unmatched channel
	require.False(t, pol.CanChannel(Person{Subject: "sub-bob", Username: "bob", TokenGroups: []string{"human"}}, "private-ops", "read"))
}

func TestParseIgnoresUnknownTopLevelKeys(t *testing.T) {
	raw := []byte(`// Shared permissions file across services
	{
		"groups": {
			"admin": ["alice"],
		},
		"channels": [
			{
				"channel": "general",
				"read": ["group:admin"],
				"write": ["group:admin"],
			},
		],
		"hive": {
			"repos": {"*": ["group:admin"]},
		},
		"nexus": {
			"endpoints": ["*"],
		},
	}`)

	pol, err := Parse(raw)
	require.NoError(t, err)
	require.True(t, pol.CanChannel(Person{Username: "alice"}, "general", "write"))
	require.False(t, pol.CanChannel(Person{Username: "bob"}, "general", "read"))
}

func TestParseValidationErrors(t *testing.T) {
	// Unknown field inside a channel rule must still be rejected.
	_, err := Parse([]byte(`{"channels": [{"channel": "*", "unknown_field": ["alice"]}]}`))
	require.Error(t, err)

	// Invalid type inside groups must be rejected.
	_, err = Parse([]byte(`{"groups": {"admin": "not-an-array"}}`))
	require.Error(t, err)

	// Non-object top-level JSON must be rejected.
	_, err = Parse([]byte(`[]`))
	require.Error(t, err)
	_, err = Parse([]byte(`null`))
	require.Error(t, err)

	_, err = Parse([]byte(`{"channels": [{"channel": ""}]}`))
	require.Error(t, err)

	_, err = Parse([]byte(`{"channels": [{"channel": "["}]}`))
	require.Error(t, err)
}

func TestReloaderHotSwapAndInvalidRetention(t *testing.T) {
	dir := t.TempDir()
	pPath := filepath.Join(dir, "policy.hujson")

	v1 := []byte(`{
		"groups": {"admin": ["alice"]},
		"channels": [{"channel": "general", "read": ["alice"], "write": ["alice"]}]
	}`)
	require.NoError(t, os.WriteFile(pPath, v1, 0600))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	rel, err := NewReloader(ctx, pPath, 30*time.Millisecond)
	require.NoError(t, err)
	defer rel.Close()

	require.True(t, rel.Current().CanChannel(Person{Username: "alice"}, "general", "write"))
	require.False(t, rel.Current().CanChannel(Person{Username: "bob"}, "general", "read"))

	// Write invalid update — previous valid policy must remain active
	require.NoError(t, os.WriteFile(pPath, []byte(`{not valid`), 0600))
	require.Error(t, rel.Reload())
	require.True(t, rel.Current().CanChannel(Person{Username: "alice"}, "general", "write"))

	// Write valid v2 and verify automatic hot-reload
	v2 := []byte(`{
		"groups": {"admin": ["alice"]},
		"channels": [{"channel": "general", "read": ["alice", "bob"], "write": ["alice"]}]
	}`)
	require.NoError(t, os.WriteFile(pPath, v2, 0600))
	require.Eventually(t, func() bool {
		return rel.Current().CanChannel(Person{Username: "bob"}, "general", "read")
	}, 2*time.Second, 25*time.Millisecond)
}

func TestRunTests(t *testing.T) {
	pol, err := Parse([]byte(`{
		"groups": {"admin": ["alice"]},
		"channels": [{"channel": "*", "read": ["group:admin"], "write": ["group:admin"]}]
	}`))
	require.NoError(t, err)

	testsJSON := []byte(`{
		"tests": [
			{"name": "admin read", "username": "alice", "channel": "general", "action": "read", "expect": "allow"},
			{"name": "outsider deny", "username": "mallory", "channel": "general", "action": "write", "expect": "deny"},
			{"name": "failing expectation", "username": "mallory", "channel": "general", "action": "read", "expect": "allow"}
		]
	}`)

	results, err := RunTests(pol, testsJSON)
	require.NoError(t, err)
	require.Len(t, results, 3)
	require.True(t, results[0].Passed)
	require.True(t, results[1].Passed)
	require.False(t, results[2].Passed)
	require.Equal(t, "deny", results[2].Got)
}

func TestUUIDPolicyRulesAndSurvivingRename(t *testing.T) {
	require.True(t, IsUUID("550e8400-e29b-41d4-a716-446655440000"))
	require.False(t, IsUUID("sharkfin"))
	require.False(t, IsUUID("agent-*"))
	require.False(t, IsUUID("*"))

	chUUID := "550e8400-e29b-41d4-a716-446655440000"
	otherUUID := "660e8400-e29b-41d4-a716-446655440001"
	pol, err := Parse([]byte(`{
		"groups": {
			"team": ["alice", "agent-sharkfin-claude"]
		},
		"channels": [
			{"channel": "` + chUUID + `", "read": ["group:team"], "write": ["group:team"], "manage": ["alice"]},
			{"channel": "legacy-*", "read": ["bob"]}
		]
	}`))
	require.NoError(t, err)

	// Matches by UUID regardless of channel name before or after rename.
	require.True(t, pol.CanChannelRef(Person{Username: "alice"}, chUUID, "agent-sharkfin-antigravity", "manage"))
	require.True(t, pol.CanChannelRef(Person{Username: "alice"}, chUUID, "sharkfin", "manage"))
	require.True(t, pol.CanChannelRef(Person{Username: "agent-sharkfin-claude"}, chUUID, "sharkfin", "write"))
	require.False(t, pol.CanChannelRef(Person{Username: "agent-sharkfin-claude"}, chUUID, "sharkfin", "manage"))

	// UUID rule never grants access when channel UUID differs, even if name matches legacy string.
	require.False(t, pol.CanChannelRef(Person{Username: "alice"}, otherUUID, chUUID, "read"))

	// Legacy glob rules still match non-UUID channel names during migration.
	require.True(t, pol.CanChannelRef(Person{Username: "bob"}, otherUUID, "legacy-ops", "read"))
	require.False(t, pol.CanChannelRef(Person{Username: "bob"}, otherUUID, "sharkfin", "read"))

	// RunTests honors channel_uuid.
	results, err := RunTests(pol, []byte(`{
		"tests": [
			{"name": "uuid write after rename", "username": "agent-sharkfin-claude", "channel_uuid": "`+chUUID+`", "channel": "sharkfin", "action": "write", "expect": "allow"},
			{"name": "wrong uuid denied", "username": "agent-sharkfin-claude", "channel_uuid": "`+otherUUID+`", "channel": "sharkfin", "action": "read", "expect": "deny"}
		]
	}`))
	require.NoError(t, err)
	require.Len(t, results, 2)
	require.True(t, results[0].Passed)
	require.True(t, results[1].Passed)
}

func TestHasExplicitChannelRule(t *testing.T) {
	chUUID := "550e8400-e29b-41d4-a716-446655440000"
	otherUUID := "660e8400-e29b-41d4-a716-446655440001"
	pol, err := Parse([]byte(`{
		"channels": [
			{"channel": "*", "read": ["group:admin"], "write": ["group:admin"], "manage": ["group:admin"]},
			{"channel": "general", "read": ["*"]},
			{"channel": "agent-*", "read": ["group:agent-operations"]},
			{"channel": "` + chUUID + `", "read": ["alice"]}
		]
	}`))
	require.NoError(t, err)

	// Unmatched public channel like "human-needed" only matches "*", so no explicit rule.
	require.False(t, pol.HasExplicitChannelRule(otherUUID, "human-needed"))
	// Exact name matches.
	require.True(t, pol.HasExplicitChannelRule(otherUUID, "general"))
	// Glob matches.
	require.True(t, pol.HasExplicitChannelRule(otherUUID, "agent-foo"))
	// UUID rule matches by UUID regardless of channel name.
	require.True(t, pol.HasExplicitChannelRule(chUUID, "renamed"))
	// Nil policy returns false safely.
	var nilPol *Policy
	require.False(t, nilPol.HasExplicitChannelRule(chUUID, "general"))
}

func TestCanChannelAccess_PublicFallbackAndRestrictedGroups(t *testing.T) {
	pol, err := Parse([]byte(`{
		"groups": {
			"admin": ["alice"],
			"human": ["kazw"],
			"agent-operations": ["agent-ops"],
			"agent-build": ["agent-builder"],
			"test-devices": ["phone-tester"],
			"agent-sandbox": ["sandbox-1"]
		},
		"channels": [
			{"channel": "*", "read": ["group:admin"], "write": ["group:admin"], "manage": ["group:admin"]},
			{"channel": "general", "read": ["group:human", "group:agent-operations", "group:agent-build", "group:test-devices"], "write": ["group:human", "group:agent-operations"]},
			{"channel": "ops-restricted", "read": ["nobody"]}
		]
	}`))
	require.NoError(t, err)

	// Un-ruled public channel ("human-needed", isPublic=true):
	// standard workspace groups get read & write, never manage.
	for _, user := range []string{"kazw", "agent-ops", "agent-builder", "alice"} {
		require.True(t, pol.CanChannelAccess(Person{Username: user}, "uuid-hn", "human-needed", true, "read"), user)
		require.True(t, pol.CanChannelAccess(Person{Username: user}, "uuid-hn", "human-needed", true, "write"), user)
	}
	require.False(t, pol.CanChannelAccess(Person{Username: "agent-builder"}, "uuid-hn", "human-needed", true, "manage"))
	require.True(t, pol.CanChannelAccess(Person{Username: "alice"}, "uuid-hn", "human-needed", true, "manage"))

	// Restricted identities ("test-devices", "agent-sandbox", unknown) stay strictly DENIED on un-ruled public channels.
	for _, restricted := range []string{"phone-tester", "sandbox-1", "stranger"} {
		require.False(t, pol.CanChannelAccess(Person{Username: restricted}, "uuid-hn", "human-needed", true, "read"), restricted)
		require.False(t, pol.CanChannelAccess(Person{Username: restricted}, "uuid-hn", "human-needed", true, "write"), restricted)
	}
	require.True(t, pol.CanChannelAccess(Person{Username: "phone-tester"}, "uuid-gen", "general", true, "read"))

	// Private channel (isPublic=false) remains default-deny for non-admins.
	require.False(t, pol.CanChannelAccess(Person{Username: "agent-builder"}, "uuid-priv", "secret", false, "read"))
	require.False(t, pol.CanChannelAccess(Person{Username: "kazw"}, "uuid-priv", "secret", false, "write"))
	require.True(t, pol.CanChannelAccess(Person{Username: "alice"}, "uuid-priv", "secret", false, "read"))

	// Explicitly ruled public channels stay strictly bound by their rule.
	require.False(t, pol.CanChannelAccess(Person{Username: "kazw"}, "uuid-ops", "ops-restricted", true, "read"))
	require.False(t, pol.CanChannelAccess(Person{Username: "agent-builder"}, "uuid-gen", "general", true, "write"))

	// Offline sharkfin policy check RunTests honors optional public flag consistently.
	results, err := RunTests(pol, []byte(`{
		"tests": [
			{"name": "public builder write allowed", "username": "agent-builder", "channel": "human-needed", "public": true, "action": "write", "expect": "allow"},
			{"name": "private builder read denied", "username": "agent-builder", "channel": "human-needed", "action": "read", "expect": "deny"},
			{"name": "phone-tester never widens onto public", "username": "phone-tester", "channel": "human-needed", "public": true, "action": "read", "expect": "deny"}
		]
	}`))
	require.NoError(t, err)
	for _, r := range results {
		require.True(t, r.Passed, "test %q failed: got=%s want=%s", r.Name, r.Got, r.Want)
	}

	// Custom public_channels override can restrict or disable fallback cleanly.
	disabledPol, err := Parse([]byte(`{
		"groups": {"agent-build": ["agent-builder"]},
		"channels": [{"channel": "*", "read": ["group:admin"]}],
		"public_channels": {"read": [], "write": []}
	}`))
	require.NoError(t, err)
	require.False(t, disabledPol.CanChannelAccess(Person{Username: "agent-builder"}, "uuid-hn", "human-needed", true, "read"))

	customPol, err := Parse([]byte(`{
		"groups": {"agent-build": ["agent-builder"]},
		"public_channels": {"read": ["group:agent-build"], "write": []}
	}`))
	require.NoError(t, err)
	require.True(t, customPol.CanChannelAccess(Person{Username: "agent-builder"}, "uuid-hn", "human-needed", true, "read"))
	require.False(t, customPol.CanChannelAccess(Person{Username: "agent-builder"}, "uuid-hn", "human-needed", true, "write"))
}

func TestSuperAdminPolicyAccess(t *testing.T) {
	pol, err := Parse([]byte(`{
		"groups": {
			"super_admin": ["owner"],
			"admin": ["infra"]
		},
		"channels": [
			{"channel": "ops-restricted", "read": ["nobody"]}
		]
	}`))
	require.NoError(t, err)

	require.True(t, pol.IsSuperAdmin(Person{Username: "owner"}))
	require.False(t, pol.IsSuperAdmin(Person{Username: "infra"}))
	require.Equal(t, "super_admin", pol.ResolvedRole(Person{Username: "owner"}, "user"))
	require.Equal(t, "admin", pol.ResolvedRole(Person{Username: "infra"}, "user"))

	// super_admin cannot be locked out of any channel even when channels has no rule or restrictive rule.
	for _, act := range []string{"read", "write", "manage"} {
		require.True(t, pol.CanChannelRef(Person{Username: "owner"}, "u1", "ops-restricted", act))
		require.True(t, pol.CanChannelAccess(Person{Username: "owner"}, "u2", "secret", false, act))
		// An admin reaches every channel too: only super_admin rights are kept from admins.
		require.True(t, pol.CanChannelRef(Person{Username: "infra"}, "u1", "ops-restricted", act))
		require.False(t, pol.CanChannelRef(Person{Username: "someone"}, "u1", "ops-restricted", act))
	}

	// Token-supplied super_admin group (e.g. from DB role hydration on sessions) grants full access.
	require.True(t, pol.CanChannelAccess(Person{Subject: "sub-other", Username: "owner-session", Granted: []string{"super_admin"}}, "u2", "secret", false, "manage"))
	require.False(t, pol.CanChannelAccess(Person{Subject: "sub-other", Username: "owner-session", TokenGroups: []string{"super_admin"}}, "u2", "secret", false, "manage"))
}

func TestDynamicReloaderSetPolicyAndSources(t *testing.T) {
	rel := NewDynamicReloader(nil, nil)
	require.Equal(t, "none", rel.Source())
	require.Nil(t, rel.Current())
	require.Nil(t, rel.Raw())
	require.NoError(t, rel.Reload())
	rel.Close()

	raw1 := []byte(`{"channels":[{"channel":"general","read":["*"]}]}`)
	pol1, err := Parse(raw1)
	require.NoError(t, err)
	rel.SetPolicy(pol1, raw1)
	require.Equal(t, "db", rel.Source())
	require.True(t, rel.Current().CanChannel(Person{Username: "bob"}, "general", "read"))
	require.Equal(t, raw1, rel.Raw())

	raw2 := []byte(`{"channels":[{"channel":"general","read":["alice"]}]}`)
	pol2, err := Parse(raw2)
	require.NoError(t, err)
	rel.SetPolicy(pol2, raw2)
	require.False(t, rel.Current().CanChannel(Person{Username: "bob"}, "general", "read"))
	require.True(t, rel.Current().CanChannel(Person{Username: "alice"}, "general", "read"))
	rel.Close()
}

func TestPrefixPrincipals(t *testing.T) {
	p, err := Parse([]byte(`{
		"groups": {"agent-build": ["local-worker-*"]},
		"channels": [{"channel": "ops", "read": ["ci-*"], "write": ["group:agent-build"]}]
	}`))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}

	for _, tc := range []struct {
		subject, username string
		want              bool
	}{
		{"", "local-worker-wi-1", true},
		{"", "local-worker-", true},
		{"", "local-worker", false},
		{"", "xlocal-worker-wi-1", false},
		// Prefixes never match the external subject.
		{"local-worker-wi-1", "mallory", false},
		{"", "", false},
	} {
		got := p.CanChannel(Person{Subject: tc.subject, Username: tc.username}, "ops", "write")
		if got != tc.want {
			t.Errorf("write subject=%q username=%q = %v, want %v", tc.subject, tc.username, got, tc.want)
		}
	}
	if !p.CanChannel(Person{Username: "ci-runner"}, "ops", "read") {
		t.Error("prefix principal in a channel rule did not match")
	}
	if p.CanChannel(Person{Username: "cd-runner"}, "ops", "read") {
		t.Error("prefix principal matched an unrelated username")
	}
}

func TestWildcardPrincipalValidation(t *testing.T) {
	for name, doc := range map[string]string{
		"bare star in group":    `{"groups": {"agent-build": ["*"]}}`,
		"leading star":          `{"groups": {"agent-build": ["*-worker"]}}`,
		"mid-string star":       `{"groups": {"agent-build": ["local-*-wi"]}}`,
		"double trailing star":  `{"groups": {"agent-build": ["local-**"]}}`,
		"prefix in super_admin": `{"groups": {"super_admin": ["admin-*"]}}`,
		"bare in super_admin":   `{"groups": {"super_admin": ["*"]}}`,
		"mid-string in rule":    `{"channels": [{"channel": "a", "read": ["a*b"]}]}`,
		"group glob in rule":    `{"channels": [{"channel": "a", "write": ["group:agent-*"]}]}`,
		"public_channels mid":   `{"public_channels": {"read": ["a*b"]}}`,
		"manage mid-string":     `{"channels": [{"channel": "a", "manage": ["*x"]}]}`,
	} {
		if _, err := Parse([]byte(doc)); err == nil {
			t.Errorf("%s: parse succeeded, want error", name)
		}
	}

	for name, doc := range map[string]string{
		"bare star in rule":            `{"channels": [{"channel": "a", "read": ["*"]}]}`,
		"bare star in public_channels": `{"public_channels": {"write": ["*"]}}`,
		"handle claim glob":            `{"handles": [{"handle": "x", "claim": ["agent-*-x", "a?*"]}]}`,
	} {
		if _, err := Parse([]byte(doc)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

type fakeTeams map[string]string // team slug → member username

func (f fakeTeams) InTeam(slug, _, username string) bool {
	member, ok := f[slug]
	return ok && member == username
}

func (f fakeTeams) ShareTeam(_, usernameA, _, usernameB string) bool {
	for _, member := range f {
		if member == usernameA && member == usernameB {
			return true
		}
	}
	return false
}

func TestTeamPrincipals(t *testing.T) {
	raw := `{
		"channels": [{"channel": "dev", "read": ["team:core"], "write": ["team:core"], "manage": ["team:leads"]}],
		"public_channels": {"read": ["team:guests"], "write": []},
		"handles": [{"handle": "ops", "claim": ["team:core"]}]
	}`
	pol, err := Parse([]byte(raw))
	require.NoError(t, err)
	require.Equal(t, []string{"core", "guests", "leads"}, pol.TeamRefs())
	require.False(t, pol.CanChannel(Person{Username: "ann"}, "dev", "read"), "no matcher: grants nothing")

	pol = pol.WithTeams(fakeTeams{"core": "ann", "guests": "gus"})
	require.True(t, pol.CanChannel(Person{Username: "ann"}, "dev", "read"))
	require.True(t, pol.CanChannel(Person{Username: "ann"}, "dev", "write"))
	require.False(t, pol.CanChannel(Person{Username: "ann"}, "dev", "manage"), "unknown team grants nothing")
	require.True(t, pol.CanClaimHandle(Person{Username: "ann"}, "ops"))
	require.True(t, pol.HasAnyAccess(Person{Username: "ann"}))
	require.True(t, pol.HasAnyAccess(Person{Username: "gus"}))
	require.True(t, pol.CanChannelAccess(Person{Username: "gus"}, "", "lobby", true, "read"))
	require.False(t, pol.CanChannelAccess(Person{Username: "gus"}, "", "lobby", true, "write"))
	require.False(t, pol.HasAnyAccess(Person{Username: "bob"}))

	// Groups asserted by a login token never count as teams, and a name that
	// looks like a team principal does not either.
	tokenGroups := []string{"core", "team:core"}
	require.False(t, pol.CanChannel(Person{Username: "bob", TokenGroups: tokenGroups}, "dev", "read"))
	require.False(t, pol.CanClaimHandle(Person{Username: "bob", TokenGroups: tokenGroups}, "ops"))
	require.False(t, pol.CanChannel(Person{Subject: "team:core", Username: "team:core"}, "dev", "read"))

	for _, bad := range []string{
		`{"groups": {"super_admin": ["team:core"]}}`,
		`{"groups": {"human": ["ann", "team:core"]}}`,
		`{"channels": [{"channel": "x", "read": ["team:"]}]}`,
		`{"channels": [{"channel": "x", "write": ["team:co*"]}]}`,
		`{"public_channels": {"read": ["team:*"]}}`,
		`{"handles": [{"handle": "x", "claim": ["team:c?"]}]}`,
	} {
		_, err := Parse([]byte(bad))
		require.Error(t, err, bad)
	}
}

func TestReloader_BindsTeams(t *testing.T) {
	raw := []byte(`{"channels": [{"channel": "dev", "read": ["team:core"]}]}`)
	pol, err := Parse(raw)
	require.NoError(t, err)
	rel := NewDynamicReloader(pol, raw)
	rel.SetTeams(fakeTeams{"core": "ann"})
	require.True(t, rel.Current().CanChannel(Person{Username: "ann"}, "dev", "read"), "already active policy")
	rel.SetPolicy(pol, raw)
	require.True(t, rel.Current().CanChannel(Person{Username: "ann"}, "dev", "read"), "later policy")
}

func TestResolvedRoleIdentityTypeNeverGrantsAdmin(t *testing.T) {
	pol, err := Parse([]byte(`{"groups": {"admin": ["alice"], "super_admin": ["owner"]}, "channels": []}`))
	require.NoError(t, err)

	for typ, want := range map[string]string{
		"admin":       "user",
		"super_admin": "user",
		"":            "user",
		"user":        "user",
		"agent":       "agent",
		"service":     "bot",
	} {
		require.Equal(t, want, pol.ResolvedRole(Person{Subject: "sub-m", Username: "mallory"}, typ), "%q", typ)
	}

	// Saved policy groups still decide.
	require.Equal(t, "admin", pol.ResolvedRole(Person{Username: "alice"}, "user"))
	require.Equal(t, "super_admin", pol.ResolvedRole(Person{Username: "owner"}, "admin"))
}

func TestPolicyReadGroups(t *testing.T) {
	parse := func(doc string) *Policy {
		pol, err := Parse([]byte(doc))
		require.NoError(t, err)
		return pol
	}
	require.Empty(t, (*Policy)(nil).ReadGroups())
	require.Equal(t, []string{"admin", "agent-build", "agent-operations", "designers", "human"}, parse(`{
		"channels": [{"channel": "studio", "read": ["group:designers", "ann", "team:core"], "write": ["group:writers"], "manage": ["group:leads"]}]
	}`).ReadGroups())
	require.Equal(t, []string{"everywhere", "public"}, parse(`{
		"public_channels": {"read": ["group:public"], "write": ["group:writers"]},
		"public_channels_always": {"read": ["group:everywhere"], "write": ["group:writers"]}
	}`).ReadGroups())
}

func TestReloaderAssumingTeams(t *testing.T) {
	pol, err := Parse([]byte(`{"channels": [{"channel": "crew", "read": ["team:crew"]}, {"channel": "studio", "read": ["bob"]}]}`))
	require.NoError(t, err)
	r := NewDynamicReloader(pol, nil)
	r.SetTeams(fakeTeams{})
	r.SetUnified(true)
	ann := Person{Subject: "sub-ann", Username: "ann"}
	all := r.AssumingTeams()
	require.True(t, all.Unified())
	require.True(t, all.Current().CanChannel(ann, "crew", "read"))
	require.True(t, all.InTeamID("tm-1", ann))
	require.False(t, all.Current().CanChannel(ann, "studio", "read"), "only teams are assumed")
	require.False(t, r.Current().CanChannel(ann, "crew", "read"), "r stays as it is")
	require.False(t, r.InTeamID("tm-1", ann))
	require.Nil(t, NewDynamicReloader(nil, nil).AssumingTeams().Current())
}
