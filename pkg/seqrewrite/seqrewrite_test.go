// SPDX-License-Identifier: Apache-2.0
package seqrewrite

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

func testMap() *Map {
	return FromEntries(5000, []domain.SeqMapEntry{
		{Channel: "sharkfin", ID: 4631, Seq: 120},
		{Channel: "sharkfin", ID: 4649, Seq: 125},
		{Channel: "general", ID: 2437, Seq: 7},
		{Channel: "human-needed", ID: 12, Seq: 3},
	})
}

func TestRewrite(t *testing.T) {
	m := testMap()
	cases := []struct {
		in, want string
		n        int
	}{
		{"see #sharkfin#4649.", "see #sharkfin#125.", 1},
		{"#sharkfin#4631, #sharkfin/4649 and #general#2437", "#sharkfin#120, #sharkfin/125 and #general#7", 3},
		{"(#human-needed#12)", "(#human-needed#3)", 1},
		// Unknown ids / channels and longer numbers stay untouched.
		{"#sharkfin#9999 #nexus#4649 #sharkfin#46490", "#sharkfin#9999 #nexus#4649 #sharkfin#46490", 0},
		// Not a reference: part of a path or word.
		{"a/#sharkfin#4649 x#sharkfin#4649 ##sharkfin#4649", "a/#sharkfin#4649 x#sharkfin#4649 ##sharkfin#4649", 0},
		{"https://comms.example/?channel=sharkfin&message_id=4631", "https://comms.example/?channel=sharkfin&seq=120", 1},
		{"/chat?x=1&channel=general&message_id=2437#frag", "/chat?x=1&channel=general&seq=7#frag", 1},
		{"?channel=sharkfin&message_id=1", "?channel=sharkfin&message_id=1", 0},
		{"#sharkfin#4649\n#sharkfin#4631", "#sharkfin#125\n#sharkfin#120", 2},
		// An id that already equals its seq is not counted as a change.
		{"#human-needed#3 #human-needed#12", "#human-needed#3 #human-needed#3", 1},
	}
	for _, tc := range cases {
		got, n := m.Rewrite(tc.in)
		require.Equal(t, tc.want, got, tc.in)
		require.Equal(t, tc.n, n, tc.in)
	}
}

func TestMapJSONRoundTrip(t *testing.T) {
	b, err := json.Marshal(testMap())
	require.NoError(t, err)
	require.Contains(t, string(b), `"cutoff_max_id":5000`)
	require.Contains(t, string(b), `"4649":125`)
	var back Map
	require.NoError(t, json.Unmarshal(b, &back))
	seq, ok := back.Lookup("sharkfin", "4649")
	require.True(t, ok)
	require.Equal(t, int64(125), seq)
	var nilMap *Map
	_, ok = nilMap.Lookup("sharkfin", "1")
	require.False(t, ok)
}
