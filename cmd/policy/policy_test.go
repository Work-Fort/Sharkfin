// SPDX-License-Identifier: Apache-2.0
package policy

import (
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/config"
)

func runCheck(t *testing.T, policyJSON string, flags ...string) error {
	t.Helper()
	file := filepath.Join(t.TempDir(), "policy.hujson")
	require.NoError(t, os.WriteFile(file, []byte(policyJSON), 0o600))
	cmd := NewPolicyCmd()
	cmd.SilenceUsage = true
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	cmd.SetArgs(append([]string{"check", file}, flags...))
	return cmd.Execute()
}

func TestCheckRefusesOutsideUsersInChannelRules(t *testing.T) {
	for _, entry := range []string{"tester:123", "group:tester:beta"} {
		err := runCheck(t, `{"channels": [{"channel": "beta", "read": ["`+entry+`"]}]}`)
		require.EqualError(t, err, entry+": outside users get channels only through team:<slug>; "+
			"naming them directly lifts their DM and directory limits")
	}
	require.NoError(t, runCheck(t, `{
		"channels": [{"channel": "beta", "read": ["team:testers", "tim", "t-ann", "t*", "group:human"]}],
		"dms": [{"from": ["tester:1"], "to": ["tester:123"]}],
		"directory": {"read": ["group:tester:beta"]}
	}`))
}

func TestCheckUsesIssuersFilePrefixes(t *testing.T) {
	issuers := filepath.Join(t.TempDir(), "issuers.hujson")
	// The secret file need not exist where the policy is checked.
	require.NoError(t, os.WriteFile(issuers, []byte(`{"issuers": [{
		"issuer": "https://id.example", "client_id": "x", "client_secret_file": "/nonexistent",
		"hosts": ["x.example"], "username_prefix": "ext-", "principal_prefix": "ext:", "group_prefix": "extg:",
	}]}`), 0o600))
	rule := func(entry string) string { return `{"public_channels": {"write": ["` + entry + `"]}}` }

	for _, entry := range []string{"ext-ann", "ext:123", "group:extg:beta"} {
		require.ErrorContains(t, runCheck(t, rule(entry), "--oidc-issuers-file", issuers), entry+": outside users")
		require.NoError(t, runCheck(t, rule(entry)))
	}
	require.NoError(t, runCheck(t, rule("t-ann"), "--oidc-issuers-file", issuers))

	config.InitViper()
	t.Setenv("SHARKFIN_OIDC_ISSUERS_FILE", issuers)
	require.ErrorContains(t, runCheck(t, rule("ext-ann")), "ext-ann: outside users")
}

func TestCheckRefusesOutsideUsersInGroupsAndPatterns(t *testing.T) {
	group := func(entry string) string { return `{"groups": {"staff": ["tim", "` + entry + `"]}}` }
	channel := func(entry string) string {
		return `{"channels": [{"channel": "beta", "read": ["` + entry + `"]}]}`
	}
	issuers := filepath.Join(t.TempDir(), "issuers.hujson")
	require.NoError(t, os.WriteFile(issuers, []byte(`{"issuers": [{"issuer": "https://id.example", "username_prefix": "t-"}]}`), 0o600))
	for _, entry := range []string{"t-ann", "tester:123", "t-*", "t*"} {
		require.ErrorContains(t, runCheck(t, group(entry), "--oidc-issuers-file", issuers), entry+": outside users", "group")
	}
	require.ErrorContains(t, runCheck(t, channel("t*"), "--oidc-issuers-file", issuers), "t*: outside users")
	require.NoError(t, runCheck(t, group("agent-*")))
	require.NoError(t, runCheck(t, channel("agent-*")))
}

func TestCheckRefusesGroupsNamedForOutsideUsers(t *testing.T) {
	group := func(name string) string { return `{"groups": {"` + name + `": ["tim"]}}` }
	require.ErrorContains(t, runCheck(t, group("tester:beta")), "group:tester:beta: outside users")
	require.NoError(t, runCheck(t, group("beta")))
}
