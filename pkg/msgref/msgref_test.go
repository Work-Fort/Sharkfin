// SPDX-License-Identifier: Apache-2.0
package msgref

import (
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestParseContract(t *testing.T) {
	raw, err := os.ReadFile("../daemon/testdata/sharkfin_message_references.json")
	require.NoError(t, err)
	var v struct {
		Parses []struct {
			ID, Body   string
			References []string
		}
	}
	require.NoError(t, json.Unmarshal(raw, &v))
	require.NotEmpty(t, v.Parses)
	for _, p := range v.Parses {
		got := []string{}
		for _, r := range Parse(p.Body) {
			got = append(got, fmt.Sprintf("%s#%d", r.Channel, r.Seq))
		}
		require.Equal(t, p.References, got, p.ID)
	}
}

func TestParseMarkdown(t *testing.T) {
	ref := []Ref{{Channel: "general", Seq: 12}}
	for body, want := range map[string][]Ref{
		"> quoted #general#12":                 ref,
		"- item\n- #general/12":                ref,
		"**#general#12**":                      ref,
		"[text #general#12](https://x.test/a)": ref,
		"> ```\n> #general#12\n> ```":          nil,
		"- item\n  ```\n  #general#12\n  ```":  nil,
		"```#general#12\ntext\n```":            nil,
		"| a |\n|---|\n| `#general#12` |":      nil,
		"https://x.test/#general#12":           nil,
		"x#general#12 ##general#12":            nil,
		"é `code` #general#12":                 ref,
	} {
		require.Equal(t, want, Parse(body), body)
	}
}

func TestDiff(t *testing.T) {
	e := Diff("#a#1 #b#2 #c#3", "#c/3 #a#1 #d#4")
	require.Equal(t, Edit{
		Added:   []Ref{{"d", 4}},
		Removed: []Ref{{"b", 2}},
		Kept:    []Ref{{"c", 3}, {"a", 1}},
	}, e)
}

func TestHistory(t *testing.T) {
	at := func(day int) time.Time { return time.Date(2026, 1, day, 0, 0, 0, 0, time.UTC) }
	h := NewHistory([]Name{
		{Name: "general", ChannelID: 1},
		// 2 was "first" until day 10, "second" until day 20 and "now" since.
		{Name: "now", ChannelID: 2},
		{Name: "first", ChannelID: 2, AliasSince: at(10)},
		{Name: "second", ChannelID: 2, AliasSince: at(20)},
		// A restore records all aliases at once.
		{Name: "restored", ChannelID: 3},
		{Name: "one", ChannelID: 3, AliasSince: at(15)},
		{Name: "two", ChannelID: 3, AliasSince: at(15)},
	}, map[string]int64{"00000000-0000-4000-8000-00000000000a": 2})
	for _, tc := range []struct {
		name string
		day  int
		want int64
	}{
		{"general", 1, 1},
		{"first", 5, 2},
		{"First", 5, 2},
		{"first", 25, 2},
		{"second", 5, 0}, // another channel may have had the name then
		{"second", 10, 0},
		{"second", 15, 2},
		{"now", 15, 0},
		{"now", 21, 2},
		{"one", 5, 0},
		{"two", 5, 0},
		{"restored", 5, 0},
		{"restored", 16, 3},
		{"00000000-0000-4000-8000-00000000000A", 1, 2},
		{"nowhere", 1, 0},
	} {
		got, ok := h.Resolve(tc.name, at(tc.day))
		require.Equal(t, tc.want, got, "%s on day %d", tc.name, tc.day)
		require.Equal(t, tc.want != 0, ok, "%s on day %d", tc.name, tc.day)
	}
}
