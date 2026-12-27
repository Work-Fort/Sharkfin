// SPDX-License-Identifier: Apache-2.0
package policy

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// prefixed is an issuer that puts a prefix before usernames, unlike the default
// and bare.
var (
	prefixed = OutsidePrefixes{Subject: "tester:", Username: "t-", Group: "tester:"}
	bare     = OutsidePrefixes{Subject: "g:", Group: "gg:"}
)

func TestCheckOutsiders(t *testing.T) {
	a := OutsidePrefixes{Subject: "a:", Username: "a-", Group: "ag:"}
	b := OutsidePrefixes{Subject: "b:", Username: "b-", Group: "bg:"}
	for _, tc := range []struct {
		entry   string
		outside []OutsidePrefixes
		refused bool
	}{
		{"t-ann", nil, false},
		{"t*", nil, false},
		{"t-ann", []OutsidePrefixes{prefixed}, true},
		{"t-*", []OutsidePrefixes{prefixed}, true},
		{"t-a*", []OutsidePrefixes{prefixed}, true},
		{"t*", []OutsidePrefixes{prefixed}, true},
		{"tim*", []OutsidePrefixes{prefixed}, false},
		{"tim", []OutsidePrefixes{bare}, false},
		{"t*", []OutsidePrefixes{bare}, false},
		{"g:1", []OutsidePrefixes{bare}, true},
		{"group:gg:x", []OutsidePrefixes{bare}, true},
		{"tim*", nil, false},
		{"agent-*", nil, false},
		{"tester:1", nil, true},
		{"group:tester:beta", nil, true},
		{"*", nil, false},
		{"tim", nil, false},
		{"group:t-shirts", nil, false},
		{"team:t-a", nil, false},
		{"a-ann", []OutsidePrefixes{a, b}, true},
		{"b:1", []OutsidePrefixes{a, b}, true},
		{"b*", []OutsidePrefixes{a, b}, true},
		{"t*", []OutsidePrefixes{a, b}, false},
		{"group:bg:x", []OutsidePrefixes{a, b}, true},
		{"group:b:x", []OutsidePrefixes{a, b}, false},
		{"t-ann", []OutsidePrefixes{a, b}, false},
	} {
		docs := []string{
			`{"channels": [{"channel": "x", "read": ["` + tc.entry + `"]}]}`,
			`{"channels": [{"channel": "x", "write": ["` + tc.entry + `"]}]}`,
			`{"channels": [{"channel": "x", "manage": ["` + tc.entry + `"]}]}`,
			`{"public_channels": {"read": ["` + tc.entry + `"]}}`,
			`{"public_channels": {"write": ["` + tc.entry + `"]}}`,
		}
		// The policy format itself refuses these as group members.
		if tc.entry != "*" && !strings.HasPrefix(tc.entry, teamPrefix) {
			docs = append(docs, `{"groups": {"staff": ["tim", "`+tc.entry+`"]}}`)
		}
		for _, doc := range docs {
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
	file, err := NewReloader(t.Context(), path, 0, prefixed)
	require.NoError(t, err)
	defer file.Close()
	pol, err := Parse(raw)
	require.NoError(t, err)

	ann := Person{Subject: "tester:1", Username: "t-ann", External: true, TokenGroups: []string{"tester:beta"}}
	for name, rel := range map[string]*Reloader{"file": file, "db": NewDynamicReloader(pol, raw, prefixed)} {
		t.Run(name, func(t *testing.T) {
			rel.SetTeams(rosterTeams{})
			got := rel.Current()
			for _, action := range []string{"read", "manage"} {
				require.False(t, got.CanChannelAccess(ann, "", "x", true, action))
			}
			require.False(t, got.CanChannelAccess(ann, "", "open", true, "read"))
			require.True(t, got.CanChannel(Person{Username: "tim"}, "x", "read"))
			require.False(t, got.CanMessage(ann, user("tim")))
			require.False(t, got.CanReadDirectory(ann))
			require.True(t, got.CanMessage(user("tim"), ann))
			require.Equal(t, raw, rel.Raw(), "the stored document is untouched")
		})
	}
	require.Equal(t, []string{"t-ann", "tim"}, pol.Channels[0].Read, "the caller's policy is untouched")

	wide := parsePeople(t, `{"dms": [{"from": ["tester:1"], "to": ["*"]}], "directory": {"read": ["group:tester:beta"]}}`)
	got := NewDynamicReloader(wide, nil).Current()
	require.True(t, got.CanMessage(ann, user("tim")))
	require.True(t, got.CanReadDirectory(ann))
}

// Group members and patterns that take in outside users give them neither the
// group nor a grant of their own. Everyone else keeps the group.
func TestReloader_IgnoresOutsidersInGroupsAndPatterns(t *testing.T) {
	// Not marked external, so only the removal of the entries keeps ann out.
	ann := Person{Subject: "tester:1", Username: "t-ann"}
	for _, entry := range []string{"t-ann", "tester:1", "t-*", "t*"} {
		for section, doc := range map[string]string{
			"group":   `{"groups": {"admin": ["` + entry + `", "tim", "agent-*"]}, "channels": [{"channel": "x", "read": ["group:admin"]}]}`,
			"channel": `{"channels": [{"channel": "x", "read": ["` + entry + `", "tim", "agent-*"]}]}`,
		} {
			t.Run(section+" "+entry, func(t *testing.T) {
				pol := parsePeople(t, doc)
				got := NewDynamicReloader(pol, []byte(doc), prefixed).Current()
				require.Empty(t, got.EffectiveGroups(ann, nil))
				require.Equal(t, "user", got.ResolvedRole(Person{Subject: ann.Subject, Username: ann.Username}, "user"))
				require.False(t, got.CanChannel(Person{Subject: ann.Subject, Username: ann.Username}, "x", "read"))
				require.False(t, got.CanMessage(ann, user("tim")))
				require.False(t, got.CanReadDirectory(ann))
				for _, name := range []string{"tim", "agent-1"} {
					require.True(t, got.CanChannel(Person{Username: name}, "x", "read"), name)
					require.True(t, got.CanReadDirectory(user(name)), name)
				}
				require.Equal(t, parsePeople(t, doc), pol, "the caller's policy is untouched")
			})
		}
	}

	// A group left without members stays an empty list for API clients.
	got := NewDynamicReloader(parsePeople(t, `{"groups": {"beta": ["t-ann"]}}`), nil, prefixed).Current()
	require.Equal(t, map[string][]string{"beta": {}}, got.Groups)
}

// Login tokens of outside users carry prefixed groups, so a policy group of that
// name would be a grant of their own.
func TestCheckOutsiders_GroupNames(t *testing.T) {
	a := OutsidePrefixes{Subject: "a:", Username: "a-", Group: "ag:"}
	b := OutsidePrefixes{Subject: "b:", Username: "b-", Group: "bg:"}
	for _, tc := range []struct {
		name    string
		outside []OutsidePrefixes
		refused bool
	}{
		{"tester:beta", nil, true},
		{"testers", nil, false},
		{"t-shirts", nil, false},
		{"ag:x", []OutsidePrefixes{a, b}, true},
		{"bg:x", []OutsidePrefixes{a, b}, true},
		{"b:x", []OutsidePrefixes{a, b}, false},
		{"tester:beta", []OutsidePrefixes{a, b}, false},
	} {
		for _, members := range []string{`[]`, `["tim"]`} {
			err := parsePeople(t, `{"groups": {"`+tc.name+`": `+members+`}}`).CheckOutsiders(tc.outside...)
			if tc.refused {
				require.ErrorContains(t, err, "group:"+tc.name+": outside users get channels only through team:<slug>")
			} else {
				require.NoError(t, err, tc.name)
			}
		}
	}
}

func TestReloader_DropsGroupsNamedForOutsiders(t *testing.T) {
	const doc = `{"groups": {"tester:beta": ["tim"], "staff": ["nia"]}}`
	pol := parsePeople(t, doc)
	got := NewDynamicReloader(pol, []byte(doc)).Current()

	ann := Person{Subject: "tester:1", Username: "t-ann", External: true, TokenGroups: []string{"tester:beta"}}
	require.False(t, got.CanMessage(ann, user("tim")))
	require.False(t, got.CanReadDirectory(ann))
	require.Equal(t, map[string][]string{"staff": {"nia"}}, got.Groups)
	require.True(t, got.CanReadDirectory(user("nia")))
	require.Empty(t, got.EffectiveGroups(user("tim"), nil), "members lose the group too")
	require.Equal(t, parsePeople(t, doc), pol, "the caller's policy is untouched")
}
