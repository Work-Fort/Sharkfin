// SPDX-License-Identifier: Apache-2.0
package policy

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAutocompleteHidden(t *testing.T) {
	pol, err := Parse([]byte(`{
		"groups": {"subagents": ["flow-dev", "ci-*", "sub-123"], "other": ["kaz"]},
		"autocomplete": {
			"hide_handle_holders": true,
			"hide": ["type:service", "group:subagents", "agent-sharkfin-claude"], // trailing comma is fine
		},
	}`))
	require.NoError(t, err)
	require.True(t, pol.HideHandleHolders())

	for _, tt := range []struct {
		subject, username, typ string
		want                   bool
	}{
		{"", "agent-sharkfin-claude", "agent", true},
		{"", "agent-sharkfin-claude-2", "agent", false},
		{"", "Agent-Sharkfin-Claude", "agent", false},
		{"", "flow-dev", "agent", true},
		{"", "ci-7", "agent", true},
		{"sub-123", "ann", "user", true},
		{"", "web-dev", "agent", false}, // no naming heuristics
		{"", "service-flow", "service", true},
		{"", "legacy-bot", "bot", true},
		{"", "service-flow", "agent", false},
		{"", "kaz", "user", false},
	} {
		require.Equal(t, tt.want, pol.IsAutocompleteHidden(Person{Subject: tt.subject, Username: tt.username}, tt.typ), "%+v", tt)
	}

	users, err := Parse([]byte(`{"autocomplete": {"hide": ["type:user"]}}`))
	require.NoError(t, err)
	require.False(t, users.HideHandleHolders())
	for typ, want := range map[string]bool{"user": true, "id-token": true, "": true, "agent": false, "service": false} {
		require.Equal(t, want, users.IsAutocompleteHidden(Person{Subject: "", Username: "x"}, typ), "type %q", typ)
	}
}

func TestAutocompleteAbsent(t *testing.T) {
	policies := []*Policy{nil}
	for _, raw := range []string{`{}`, `{"autocomplete": null}`, `{"autocomplete": {}}`, `{"autocomplete": {"hide": []}}`} {
		pol, err := Parse([]byte(raw))
		require.NoError(t, err, raw)
		policies = append(policies, pol)
	}
	for _, pol := range policies {
		require.False(t, pol.HideHandleHolders())
		require.False(t, pol.IsAutocompleteHidden(Person{Subject: "", Username: "x"}, "service"))
	}
}

func TestAutocompleteValidation(t *testing.T) {
	for raw, want := range map[string]string{
		`{"hide": [""]}`:                  "must not be empty",
		`{"hide": ["  "]}`:                "must not be empty",
		`{"hide": [" ann"]}`:              "whitespace",
		`{"hide": ["group: subagents"]}`:  "whitespace",
		`{"hide": ["type:bot"]}`:          "want type:user, type:agent or type:service",
		`{"hide": ["type:"]}`:             "want type:user",
		`{"hide": ["type:Service"]}`:      "want type:user",
		`{"hide": ["group:"]}`:            "group name is required",
		`{"hide": ["ok", "team:core"]}`:   "teams are not supported here",
		`{"hide": ["team:"]}`:             "teams are not supported here",
		`{"hide": ["*-dev"]}`:             "wildcards are not supported",
		`{"hide": ["*"]}`:                 "wildcards are not supported",
		`{"hide": ["group:sub*"]}`:        "wildcards are not supported",
		`{"hidden": []}`:                  "unknown field",
		`{"hide": "type:service"}`:        "decode policy autocomplete",
		`{"hide_handle_holders": "true"}`: "decode policy autocomplete",
		`[]`:                              "decode policy autocomplete",
	} {
		_, err := Parse([]byte(`{"autocomplete": ` + raw + `}`))
		require.ErrorContains(t, err, want, raw)
	}
}
