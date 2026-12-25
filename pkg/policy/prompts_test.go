// SPDX-License-Identifier: Apache-2.0
package policy

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParsePromptRule(t *testing.T) {
	p, err := Parse([]byte(`{
		"groups": {"orchestrators": ["flow-bot"]},
		"prompts": {"resolvers": ["service-flow", "group:orchestrators", "flow-*", "team:workfort"]}
	}`))
	require.NoError(t, err)
	require.NotNil(t, p.Prompts)
	require.Equal(t, []string{"service-flow", "group:orchestrators", "flow-*", "team:workfort"}, p.Prompts.Resolvers)
	require.Equal(t, []string{"workfort"}, p.TeamRefs())

	p, err = Parse([]byte(`{"prompts": null}`))
	require.NoError(t, err)
	require.Nil(t, p.Prompts)
}

func TestParsePromptRuleRejects(t *testing.T) {
	cases := map[string]string{
		"unknown field": `{"prompts": {"resolver": ["x"]}}`,
		"bare star":     `{"prompts": {"resolvers": ["*"]}}`,
		"empty":         `{"prompts": {"resolvers": [""]}}`,
		"blank":         `{"prompts": {"resolvers": ["  "]}}`,
		"whitespace":    `{"prompts": {"resolvers": ["kaz w"]}}`,
		"middle glob":   `{"prompts": {"resolvers": ["a*b"]}}`,
		"double glob":   `{"prompts": {"resolvers": ["a**"]}}`,
		"question":      `{"prompts": {"resolvers": ["a?"]}}`,
		"group glob":    `{"prompts": {"resolvers": ["group:a*"]}}`,
		"empty group":   `{"prompts": {"resolvers": ["group:"]}}`,
		"bad team":      `{"prompts": {"resolvers": ["team:"]}}`,
		"team glob":     `{"prompts": {"resolvers": ["team:x*"]}}`,
		"type":          `{"prompts": {"resolvers": ["type:service"]}}`,
	}
	for name, doc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Parse([]byte(doc))
			require.Error(t, err)
			require.True(t, strings.Contains(err.Error(), "prompts"), err.Error())
		})
	}
}

func TestCanResolvePrompt(t *testing.T) {
	p, err := Parse([]byte(`{
		"groups": {"super_admin": ["root-sub"], "orchestrators": ["flow-bot"]},
		"prompts": {"resolvers": ["group:orchestrators", "svc-*", "sub-123", "team:ops"]}
	}`))
	require.NoError(t, err)
	p = p.WithTeams(fakeTeams{"ops": "opsie"})

	require.True(t, p.CanResolvePrompt(Person{Subject: "root-sub", Username: "root"}), "super_admin")
	require.True(t, p.CanResolvePrompt(Person{Username: "flow-bot"}), "policy group")
	require.True(t, p.CanResolvePrompt(Person{Username: "x", Granted: []string{"orchestrators"}}), "key scope")
	require.False(t, p.CanResolvePrompt(Person{Username: "x", TokenGroups: []string{"orchestrators"}}), "token group")
	require.True(t, p.CanResolvePrompt(Person{Username: "svc-flow"}), "prefix")
	require.True(t, p.CanResolvePrompt(Person{Subject: "sub-123", Username: "y"}), "subject")
	require.True(t, p.CanResolvePrompt(Person{Username: "opsie"}), "team")
	require.False(t, p.CanResolvePrompt(Person{Username: "worker", TokenGroups: []string{"agent-build"}}))

	var nilPol *Policy
	require.False(t, nilPol.CanResolvePrompt(Person{Subject: "root-sub", Username: "root", TokenGroups: []string{"super_admin"}}))

	none, err := Parse([]byte(`{"groups": {"super_admin": ["root-sub"]}}`))
	require.NoError(t, err)
	require.True(t, none.CanResolvePrompt(Person{Subject: "root-sub", Username: "root"}))
	require.False(t, none.CanResolvePrompt(Person{Username: "flow-bot"}))

	empty, err := Parse([]byte(`{"prompts": {"resolvers": []}}`))
	require.NoError(t, err)
	require.False(t, empty.CanResolvePrompt(Person{Username: "flow-bot"}))
}

func TestRunTestsResolvePrompt(t *testing.T) {
	p, err := Parse([]byte(`{
		"groups": {"orchestrators": ["flow-bot"]},
		"prompts": {"resolvers": ["group:orchestrators"]}
	}`))
	require.NoError(t, err)
	results, err := RunTests(p, []byte(`{"tests": [
		{"name": "flow resolves", "username": "flow-bot", "action": "resolve_prompt", "expect": "allow"},
		{"name": "worker cannot resolve", "username": "w", "action": "resolve_prompt", "expect": "deny"},
	]}`))
	require.NoError(t, err)
	require.Len(t, results, 2)
	for _, r := range results {
		require.True(t, r.Passed, "%s: got %s want %s", r.Name, r.Got, r.Want)
	}
}
