// SPDX-License-Identifier: Apache-2.0
package policy

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCheckOutsiders(t *testing.T) {
	a := OutsidePrefixes{Subject: "a:", Username: "a-", Group: "ag:"}
	b := OutsidePrefixes{Subject: "b:", Username: "b-", Group: "bg:"}
	for _, tc := range []struct {
		entry   string
		outside []OutsidePrefixes
		refused bool
	}{
		{"t-ann", nil, true},
		{"t-*", nil, true},
		{"tester:1", nil, true},
		{"group:tester:beta", nil, true},
		{"*", nil, false},
		{"tim", nil, false},
		{"group:t-shirts", nil, false},
		{"team:t-a", nil, false},
		{"a-ann", []OutsidePrefixes{a, b}, true},
		{"b:1", []OutsidePrefixes{a, b}, true},
		{"group:bg:x", []OutsidePrefixes{a, b}, true},
		{"group:b:x", []OutsidePrefixes{a, b}, false},
		{"t-ann", []OutsidePrefixes{a, b}, false},
	} {
		for _, doc := range []string{
			`{"channels": [{"channel": "x", "read": ["` + tc.entry + `"]}]}`,
			`{"channels": [{"channel": "x", "write": ["` + tc.entry + `"]}]}`,
			`{"channels": [{"channel": "x", "manage": ["` + tc.entry + `"]}]}`,
			`{"public_channels": {"read": ["` + tc.entry + `"]}}`,
			`{"public_channels": {"write": ["` + tc.entry + `"]}}`,
		} {
			err := parsePeople(t, doc).CheckOutsiders(tc.outside...)
			if tc.refused {
				require.ErrorContains(t, err, tc.entry+": outside users get channels only through team:<slug>", doc)
			} else {
				require.NoError(t, err, doc)
			}
		}
		// Naming them here is how an admin widens their reach on purpose.
		require.NoError(t, parsePeople(t, `{"dms": [{"from": ["`+tc.entry+`"], "to": ["`+tc.entry+`"]}],
			"directory": {"read": ["`+tc.entry+`"]}}`).CheckOutsiders(tc.outside...))
	}
}

// A policy that already names outside users loads, from a file or the database.
// Those entries grant nothing; dms and directory entries still do.
func TestReloader_IgnoresOutsiders(t *testing.T) {
	raw := []byte(`{
		"channels": [{"channel": "x", "read": ["t-ann", "tim"], "manage": ["group:tester:beta"]}],
		"public_channels": {"read": ["tester:1"]}
	}`)
	path := filepath.Join(t.TempDir(), "policy.hujson")
	require.NoError(t, os.WriteFile(path, raw, 0o600))
	file, err := NewReloader(t.Context(), path, 0)
	require.NoError(t, err)
	defer file.Close()
	pol, err := Parse(raw)
	require.NoError(t, err)

	ann := Person{Subject: "tester:1", Username: "t-ann", Groups: []string{"tester:beta"}}
	for name, rel := range map[string]*Reloader{"file": file, "db": NewDynamicReloader(pol, raw)} {
		t.Run(name, func(t *testing.T) {
			rel.SetTeams(rosterTeams{})
			got := rel.Current()
			for _, action := range []string{"read", "manage"} {
				require.False(t, got.CanChannelAccess(ann.Subject, ann.Username, ann.Groups, "", "x", true, action))
			}
			require.False(t, got.CanChannelAccess(ann.Subject, ann.Username, ann.Groups, "", "open", true, "read"))
			require.True(t, got.CanChannel("", "tim", nil, "x", "read"))
			require.False(t, got.CanMessage(ann, user("tim")))
			require.False(t, got.CanReadDirectory(ann))
			require.True(t, got.CanMessage(user("tim"), ann))
			require.Equal(t, raw, rel.Raw(), "the stored document is untouched")
		})
	}
	require.Equal(t, []string{"t-ann", "tim"}, pol.Channels[0].Read, "the caller's policy is untouched")

	wide := parsePeople(t, `{"dms": [{"from": ["t-ann"], "to": ["*"]}], "directory": {"read": ["group:tester:beta"]}}`)
	got := NewDynamicReloader(wide, nil).Current()
	require.True(t, got.CanMessage(ann, user("tim")))
	require.True(t, got.CanReadDirectory(ann))
}
