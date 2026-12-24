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

	for user, want := range map[string]bool{"ann": true, "sam": true, "mia": true, "root": true, "bob": false, "t-ann": false} {
		require.Equal(t, want, pol.CanChannel("", user, nil, "dev", "share"), user)
		require.Equal(t, want, pol.CanChannelAccess("", user, nil, "", "dev", true, "share"), user)
	}
	require.False(t, pol.CanChannel("", "sam", nil, "dev", "manage"), "share doesn't give manage")
	require.False(t, pol.CanChannel("", "sam", nil, "other", "share"))

	_, err = Parse([]byte(`{"channels": [{"channel": "dev", "share": ["*x"]}]}`))
	require.Error(t, err)

	results, err := RunTests(pol, []byte(`{"tests": [
		{"name": "sam", "username": "sam", "channel": "dev", "action": "share", "expect": "allow"}
	]}`))
	require.NoError(t, err)
	require.True(t, results[0].Passed)
}

func TestShareRefusesOutsiders(t *testing.T) {
	pol, err := Parse([]byte(`{"channels": [{"channel": "dev", "read": ["ann"], "share": ["t-ann", "ann"]}]}`))
	require.NoError(t, err)
	cleaned, found := pol.withoutOutsiders([]OutsidePrefixes{DefaultOutsidePrefixes})
	require.Equal(t, []string{"t-ann"}, found)
	require.False(t, cleaned.CanChannel("", "t-ann", nil, "dev", "share"))
	require.True(t, cleaned.CanChannel("", "ann", nil, "dev", "share"))
}
