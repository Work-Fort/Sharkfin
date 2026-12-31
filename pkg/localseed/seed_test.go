// SPDX-License-Identifier: Apache-2.0
package localseed

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra/sqlite"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

var testKey = "sfk_" + strings.Repeat("0f", 32)

func validSeed() string {
	return `{
		"schema": "workfort.local-seed/v1", "service": "sharkfin", "future_field": true,
		"oidc": {"issuer": "http://127.0.0.1:16180", "jwks_url": "http://pylon:18000/jwks", "audience": "workfort-local"},
		"human": {"sub": "human-sub", "username": "jane.doe", "role": "super_admin"},
		"identities": [{"username": "flow", "type": "service", "role": "admin", "keys": ["` + testKey + `"]}],
		"worker_policy": {"principal_prefix": "local-worker-", "role": "local-worker"},
		"peers": {}
	}`
}

func writeSeed(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "seed.json")
	require.NoError(t, os.WriteFile(path, []byte(body), 0400))
	return path
}

func openStore(t *testing.T) domain.Store {
	t.Helper()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "s.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func TestLoadRejectsInvalidSeeds(t *testing.T) {
	for name, edit := range map[string][2]string{
		"schema":             {"local-seed/v1", "local-seed/v2"},
		"service":            {`"service": "sharkfin"`, `"service": "hive"`},
		"issuer":             {"http://127.0.0.1:16180", "not-a-url"},
		"audience":           {`"audience": "workfort-local"`, `"audience": ""`},
		"wildcard sub":       {`"sub": "human-sub"`, `"sub": "*"`},
		"human role":         {`"role": "super_admin"`, `"role": "root"`},
		"identity role":      {`"role": "admin"`, `"role": "super_admin"`},
		"identity type":      {`"type": "service"`, `"type": "user"`},
		"duplicate of human": {`"username": "flow"`, `"username": "jane.doe"`},
		"short key":          {testKey, "sfk_0f0f"},
		"uppercase key":      {testKey, "sfk_" + strings.Repeat("0F", 32)},
		"duplicate key":      {`["` + testKey + `"]`, `["` + testKey + `", "` + testKey + `"]`},
		"empty prefix":       {`"principal_prefix": "local-worker-"`, `"principal_prefix": ""`},
		"wildcard prefix":    {`"principal_prefix": "local-worker-"`, `"principal_prefix": "*"`},
		"worker role":        {`"role": "local-worker"}`, `"role": "admin"}`},
	} {
		body := strings.Replace(validSeed(), edit[0], edit[1], 1)
		require.NotEqual(t, validSeed(), body, "%s: edit did not apply", name)
		_, err := Load(writeSeed(t, body))
		require.Error(t, err, name)
		require.NotContains(t, err.Error(), testKey, name)
	}
}

func TestLoadRejectsExposedFile(t *testing.T) {
	path := writeSeed(t, validSeed())
	_, err := Load(path)
	require.NoError(t, err)
	for _, mode := range []os.FileMode{0440, 0404, 0420, 0401} {
		require.NoError(t, os.Chmod(path, mode))
		_, err := Load(path)
		require.ErrorContains(t, err, "group or others", "%04o", mode)
	}
}

func TestApplyImportsOnce(t *testing.T) {
	store := openStore(t)
	require.ErrorContains(t, Apply(store, filepath.Join(t.TempDir(), "absent")), "no seed")

	require.NoError(t, Apply(store, writeSeed(t, validSeed())))

	human, err := store.GetIdentityByUsername("jane.doe")
	require.NoError(t, err)
	require.Equal(t, "human-sub", human.AuthID)
	require.Equal(t, domain.RoleSuperAdmin, human.Role)

	flow, err := store.GetIdentityByUsername("flow")
	require.NoError(t, err)
	require.Equal(t, domain.RoleAdmin, flow.Role)
	require.Equal(t, "service", flow.Type)

	keys, err := store.ListAPIKeys("flow")
	require.NoError(t, err)
	require.Len(t, keys, 1)
	require.Equal(t, []string{"admin"}, keys[0].Scopes)
	require.Equal(t, auth.HashToken(testKey), keys[0].TokenHash)
	require.False(t, keys[0].ExpiresAt.Before(domain.NoExpiry), "seeded keys do not expire")

	jwks, err := store.GetSetting(domain.SettingLocalOIDCJWKSURL)
	require.NoError(t, err)
	require.Equal(t, "http://pylon:18000/jwks", jwks)

	rev, err := store.GetLatestPolicyRevision()
	require.NoError(t, err)
	pol, err := policy.Parse([]byte(rev.PolicyJSON))
	require.NoError(t, err)
	require.True(t, pol.IsSuperAdmin(policy.Person{Subject: "human-sub", Username: "anything"}))
	require.False(t, pol.IsSuperAdmin(policy.Person{Username: "flow"}))
	for _, ch := range []struct {
		name   string
		public bool
	}{{"general", true}, {"dm-a-b", false}} {
		require.True(t, pol.CanChannelAccess(policy.Person{Username: "local-worker-wi-1"}, "", ch.name, ch.public, "write"), ch.name)
		require.False(t, pol.CanChannelAccess(policy.Person{Username: "stranger"}, "", ch.name, ch.public, "read"), ch.name)
	}
	require.False(t, pol.CanChannelAccess(policy.Person{Username: "local-worker-wi-1"}, "", "secret", false, "read"))

	// Initialized: the seed is not read again, even if it is now invalid.
	require.NoError(t, Apply(store, writeSeed(t, "not json")))
	require.ErrorIs(t, store.ImportSeed(domain.SeedImport{PolicyJSON: "{}"}), domain.ErrSeedAlreadyInitialized)
}

func TestSeededPolicyLetsOnlyAdminsManageChannels(t *testing.T) {
	seed, err := Load(writeSeed(t, validSeed()))
	require.NoError(t, err)
	raw, err := seed.policyJSON()
	require.NoError(t, err)
	pol, err := policy.Parse([]byte(raw))
	require.NoError(t, err)

	can := func(username, group, channel string, public bool, action string) bool {
		return pol.CanChannelAccess(policy.Person{Username: username, Granted: []string{group}}, "", channel, public, action)
	}
	for _, channel := range []string{"general", "new-project", "secret"} {
		for _, public := range []bool{true, false} {
			require.True(t, can("flow", "admin", channel, public, "manage"), channel)
			require.False(t, can("local-worker-wi-1", "agent-build", channel, public, "manage"), channel)
		}
		for _, action := range []string{"read", "write"} {
			require.True(t, can("flow", "admin", channel, true, action), "%s public %s", channel, action)
			require.True(t, can("local-worker-wi-1", "agent-build", channel, true, action), "%s public %s", channel, action)
			require.False(t, can("stranger", "other", channel, true, action), "%s public %s", channel, action)
			require.True(t, can("flow", "admin", channel, false, action), "%s private %s", channel, action)
			require.False(t, can("local-worker-wi-1", "agent-build", channel, false, action), "%s private %s", channel, action)
		}
	}
}

func TestSeededPolicyWake(t *testing.T) {
	seed, err := Load(writeSeed(t, validSeed()))
	require.NoError(t, err)
	raw, err := seed.policyJSON()
	require.NoError(t, err)
	pol, err := policy.Parse([]byte(raw))
	require.NoError(t, err)

	// Flow (seeded API key in group admin) subscribes; the local human, by
	// subject, does not need to but may as super_admin.
	require.True(t, pol.CanSubscribeWake(policy.Person{Subject: "key:flow", Username: "flow", Granted: []string{"admin"}}))
	require.False(t, pol.CanSubscribeWake(policy.Person{Subject: "key:flow", Username: "flow", TokenGroups: []string{"admin"}}))
	require.True(t, pol.CanSubscribeWake(policy.Person{Subject: "human-sub", Username: "jane.doe"}))
	require.False(t, pol.CanSubscribeWake(policy.Person{Subject: "key:local-worker-wi-1", Username: "local-worker-wi-1", Granted: []string{"agent-build"}}))
	require.False(t, pol.CanSubscribeWake(policy.Person{Username: "local-worker-wi-2"}))

	require.True(t, pol.CanTriggerWake(policy.Person{Subject: "human-sub", Username: "jane.doe"}), "seeded human (super_admin)")
	require.True(t, pol.CanTriggerWake(policy.Person{Username: "someone", Granted: []string{"super_admin"}}))
	require.False(t, pol.CanTriggerWake(policy.Person{Username: "someone", TokenGroups: []string{"super_admin"}}))
	require.True(t, pol.CanTriggerWake(policy.Person{Subject: "key:flow", Username: "flow", Granted: []string{"admin"}}))
	require.False(t, pol.CanTriggerWake(policy.Person{Subject: "key:flow", Username: "flow", TokenGroups: []string{"admin"}}))
	require.True(t, pol.CanTriggerWake(policy.Person{Username: "person", Granted: []string{"human"}}))
	require.False(t, pol.CanTriggerWake(policy.Person{Username: "person", TokenGroups: []string{"human"}}))
	require.False(t, pol.CanTriggerWake(policy.Person{Subject: "key:local-worker-wi-1", Username: "local-worker-wi-1", Granted: []string{"agent-build"}}))
	require.False(t, pol.CanTriggerWake(policy.Person{Username: "local-worker-wi-2"}))

	require.True(t, pol.CanWakeTarget(policy.Person{Subject: "", Username: "local-worker-wi-1"}, "agent"))
}

func TestImportSeedIsAtomic(t *testing.T) {
	store := openStore(t)
	key := auth.APIKeyRecord(testKey, "", "k", []string{"admin"}, domain.NoExpiry)
	dup := key
	dup.ID = "other"
	err := store.ImportSeed(domain.SeedImport{
		PolicyJSON: "{}",
		Settings:   map[string]string{domain.SettingLocalOIDCIssuer: "x"},
		Identities: []domain.SeedIdentity{{
			AuthID: "key:flow", Username: "flow", Type: "service", Role: domain.RoleAdmin,
			Keys: []domain.APIKey{key, dup},
		}},
	})
	require.Error(t, err)

	_, err = store.GetIdentityByUsername("flow")
	require.Error(t, err)
	rev, err := store.GetLatestPolicyRevision()
	require.NoError(t, err)
	require.Nil(t, rev)
}

// seedWithAgents adds an admin onboarding agent and a local-worker agent.
func seedWithAgents() string {
	return strings.Replace(validSeed(), `"identities": [`,
		`"identities": [{"username": "onboarding", "type": "agent", "role": "admin"},
			{"username": "builder", "type": "agent", "role": "local-worker"},`, 1)
}

func TestApplyJoinsSeededIdentitiesToGeneral(t *testing.T) {
	store := openStore(t)
	outsider, err := store.UpsertIdentity("auth-outsider", "outsider", "Outsider", "user", "user")
	require.NoError(t, err)

	require.NoError(t, Apply(store, writeSeed(t, seedWithAgents())))

	general, err := store.GetChannelByName("general")
	require.NoError(t, err)
	require.True(t, general.Public)
	members, err := store.ChannelMemberUsernames(general.ID)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"jane.doe", "flow", "onboarding", "builder"}, members)
	isMember, err := store.IsChannelMember(general.ID, outsider.ID)
	require.NoError(t, err)
	require.False(t, isMember)

	// Restart: the seed is not applied again and nothing changes.
	require.NoError(t, Apply(store, writeSeed(t, seedWithAgents())))
	again, err := store.ChannelMemberUsernames(general.ID)
	require.NoError(t, err)
	require.ElementsMatch(t, members, again)
}

func TestBuildSeedsGeneralChannel(t *testing.T) {
	seed, err := Load(writeSeed(t, seedWithAgents()))
	require.NoError(t, err)
	imp, err := seed.build()
	require.NoError(t, err)
	require.Equal(t, []string{"general"}, imp.Channels)
}
