// SPDX-License-Identifier: Apache-2.0
package policy

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestShareAction(t *testing.T) {
	pol, err := Parse([]byte(`{
		"groups": {"tester": ["t-ann"]},
		"channels": [
			{"channel": "dev", "read": ["*"], "share": ["team:core", "sam"], "manage": ["mia"]},
			{"channel": "*", "manage": ["root"]}
		]
	}`))
	require.NoError(t, err)
	require.Equal(t, []string{"core"}, pol.TeamRefs())
	pol = pol.WithTeams(fakeTeams{"core": "ann"})

	for user, want := range map[string]bool{"ann": true, "sam": true, "mia": false, "root": false, "bob": false, "t-ann": false} {
		require.Equal(t, want, pol.CanChannel(Person{Username: user}, "dev", "share"), user)
		require.Equal(t, want, pol.CanChannelAccess(Person{Username: user}, "", "dev", true, "share"), user)
	}
	require.False(t, pol.CanChannel(Person{Username: "sam"}, "dev", "manage"), "share doesn't give manage")
	require.True(t, pol.CanChannel(Person{Username: "mia"}, "dev", "manage"))
	require.True(t, pol.HasProtectedRight(Person{Username: "mia"}), "manage is still a protected right")
	require.False(t, pol.HasPrivilegedRight(Person{Username: "mia"}), "but not a privileged one")
	require.True(t, pol.HasPrivilegedRight(Person{Username: "sam"}), "share is privileged")
	require.False(t, pol.CanChannel(Person{Username: "sam"}, "other", "share"))

	_, err = Parse([]byte(`{"channels": [{"channel": "dev", "share": ["*x"]}]}`))
	require.Error(t, err)

	results, err := RunTests(pol, []byte(`{"tests": [
		{"name": "sam", "username": "sam", "channel": "dev", "action": "share", "expect": "allow"},
		{"name": "mia", "username": "mia", "channel": "dev", "action": "share", "expect": "deny"}
	]}`))
	require.NoError(t, err)
	require.True(t, results[0].Passed)
	require.True(t, results[1].Passed)
}

func TestShareRefusesOutsiders(t *testing.T) {
	pol, err := Parse([]byte(`{"channels": [{"channel": "dev", "read": ["ann"], "share": ["t-ann", "ann"]}]}`))
	require.NoError(t, err)
	cleaned, found := pol.withoutOutsiders([]OutsidePrefixes{DefaultOutsidePrefixes})
	require.Equal(t, []string{"t-ann"}, found)
	require.False(t, cleaned.CanChannel(Person{Username: "t-ann"}, "dev", "share"))
	require.True(t, cleaned.CanChannel(Person{Username: "ann"}, "dev", "share"))
}
