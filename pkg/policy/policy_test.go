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
	require.True(t, pol.CanChannel("", "alice", nil, "secret-room", "manage"))
	require.True(t, pol.CanChannel("sub-admin", "", nil, "secret-room", "write"))
	require.Equal(t, "admin", pol.ResolvedRole("", "alice", nil, "user"))

	// Agent operations by policy group
	require.True(t, pol.CanChannel("", "agent-example", nil, "agent-foo", "read"))
	require.True(t, pol.CanChannel("", "agent-example", nil, "agent-foo", "write"))
	require.False(t, pol.CanChannel("", "agent-example", nil, "agent-foo", "manage"))
	require.Equal(t, "agent", pol.ResolvedRole("", "agent-example", nil, "agent"))

	// Untrusted build agent can write to agent-* but cannot read or manage
	require.False(t, pol.CanChannel("", "agent-builder", nil, "agent-foo", "read"))
	require.True(t, pol.CanChannel("", "agent-builder", nil, "agent-foo", "write"))

	// Token-supplied group (e.g. from IdP) works too
	require.True(t, pol.CanChannel("sub-bob", "bob", []string{"human"}, "general", "write"))
	require.True(t, pol.CanChannel("sub-carol", "carol", nil, "general", "read"))
	require.False(t, pol.CanChannel("sub-carol", "carol", nil, "general", "write"))

	// Default deny on unmatched channel
	require.False(t, pol.CanChannel("sub-bob", "bob", []string{"human"}, "private-ops", "read"))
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
	require.True(t, pol.CanChannel("", "alice", nil, "general", "write"))
	require.False(t, pol.CanChannel("", "bob", nil, "general", "read"))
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

	require.True(t, rel.Current().CanChannel("", "alice", nil, "general", "write"))
	require.False(t, rel.Current().CanChannel("", "bob", nil, "general", "read"))

	// Write invalid update — previous valid policy must remain active
	require.NoError(t, os.WriteFile(pPath, []byte(`{not valid`), 0600))
	require.Error(t, rel.Reload())
	require.True(t, rel.Current().CanChannel("", "alice", nil, "general", "write"))

	// Write valid v2 and verify automatic hot-reload
	v2 := []byte(`{
		"groups": {"admin": ["alice"]},
		"channels": [{"channel": "general", "read": ["alice", "bob"], "write": ["alice"]}]
	}`)
	require.NoError(t, os.WriteFile(pPath, v2, 0600))
	require.Eventually(t, func() bool {
		return rel.Current().CanChannel("", "bob", nil, "general", "read")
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
