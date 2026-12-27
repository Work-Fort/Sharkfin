// SPDX-License-Identifier: Apache-2.0
package policy

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseWakeRule(t *testing.T) {
	p, err := Parse([]byte(`{
		"groups": {"flow": ["flow-bot"], "human": ["kaz-sub"]},
		"wake": {
			"subscribers": ["group:flow", "flow-*", "team:workfort"],
			"callers": ["group:human", "kazw", "team:leads"],
			"targets": ["type:agent", "agent-*", "group:flow", "team:builders", "*"]
		}
	}`))
	require.NoError(t, err)
	require.NotNil(t, p.Wake)
	require.Equal(t, []string{"group:flow", "flow-*", "team:workfort"}, p.Wake.Subscribers)
	require.Equal(t, []string{"group:human", "kazw", "team:leads"}, p.Wake.Callers)
	require.Len(t, p.Wake.Targets, 5)
	require.Equal(t, []string{"builders", "leads", "workfort"}, p.TeamRefs())

	p, err = Parse([]byte(`{"wake": null}`))
	require.NoError(t, err)
	require.Nil(t, p.Wake)
}

func TestParseWakeRuleRejects(t *testing.T) {
	cases := map[string]string{
		"unknown field":         `{"wake": {"subscriber": ["x"]}}`,
		"bare star subscribers": `{"wake": {"subscribers": ["*"]}}`,
		"bare star callers":     `{"wake": {"callers": ["*"]}}`,
		"empty subscriber":      `{"wake": {"subscribers": [""]}}`,
		"whitespace caller":     `{"wake": {"callers": ["kaz w"]}}`,
		"blank target":          `{"wake": {"targets": ["  "]}}`,
		"middle glob":           `{"wake": {"callers": ["a*b"]}}`,
		"double glob":           `{"wake": {"subscribers": ["a**"]}}`,
		"group glob":            `{"wake": {"callers": ["group:a*"]}}`,
		"bad team":              `{"wake": {"targets": ["team:"]}}`,
		"team glob":             `{"wake": {"subscribers": ["team:x*"]}}`,
		"bad type":              `{"wake": {"targets": ["type:robot"]}}`,
		"type in callers":       `{"wake": {"callers": ["type:user"]}}`,
		"empty group":           `{"wake": {"callers": ["group:"]}}`,
	}
	for name, doc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Parse([]byte(doc))
			require.Error(t, err)
			require.True(t, strings.Contains(err.Error(), "wake"), err.Error())
		})
	}
}

func TestCanSubscribeWake(t *testing.T) {
	p, err := Parse([]byte(`{
		"groups": {"super_admin": ["root-sub"], "flow": ["flow-bot"]},
		"wake": {"subscribers": ["group:flow", "watch-*", "sub-123", "team:ops"]}
	}`))
	require.NoError(t, err)
	p = p.WithTeams(fakeTeams{"ops": "opsie"})

	require.True(t, p.CanSubscribeWake(Person{Subject: "root-sub", Username: "root"}), "super_admin")
	require.True(t, p.CanSubscribeWake(Person{Username: "flow-bot"}), "policy group")
	require.True(t, p.CanSubscribeWake(Person{Username: "x", Granted: []string{"flow"}}), "key scope")
	require.False(t, p.CanSubscribeWake(Person{Username: "x", TokenGroups: []string{"flow"}}), "token group")
	require.True(t, p.CanSubscribeWake(Person{Username: "watch-1"}), "prefix")
	require.True(t, p.CanSubscribeWake(Person{Subject: "sub-123", Username: "y"}), "subject")
	require.True(t, p.CanSubscribeWake(Person{Username: "opsie"}), "team")
	require.False(t, p.CanSubscribeWake(Person{Username: "worker", TokenGroups: []string{"agent-build"}}))

	var nilPol *Policy
	require.False(t, nilPol.CanSubscribeWake(Person{Subject: "root-sub", Username: "root", TokenGroups: []string{"super_admin"}}))

	noWake, err := Parse([]byte(`{"groups": {"super_admin": ["root-sub"]}}`))
	require.NoError(t, err)
	require.True(t, noWake.CanSubscribeWake(Person{Subject: "root-sub", Username: "root"}))
	require.False(t, noWake.CanSubscribeWake(Person{Username: "flow-bot", TokenGroups: []string{"flow"}}))
}

func TestCanTriggerWakeFailsClosed(t *testing.T) {
	p, err := Parse([]byte(`{
		"groups": {"super_admin": ["root-sub"], "human": ["kaz-sub"]},
		"wake": {"callers": ["group:human", "group:admin", "lead-*"]}
	}`))
	require.NoError(t, err)
	require.True(t, p.CanTriggerWake(Person{Subject: "kaz-sub", Username: "kazw"}))
	require.True(t, p.CanTriggerWake(Person{Username: "flow", Granted: []string{"admin"}}))
	require.False(t, p.CanTriggerWake(Person{Username: "flow", TokenGroups: []string{"admin"}}))
	require.True(t, p.CanTriggerWake(Person{Username: "lead-sharkfin"}))
	require.False(t, p.CanTriggerWake(Person{Username: "worker", TokenGroups: []string{"agent-build"}}))
	require.False(t, p.CanTriggerWake(Person{Subject: "root-sub", Username: "root"}), "super_admin is not an implicit caller")

	for _, doc := range []string{
		`{"groups": {"super_admin": ["root-sub"]}}`,
		`{"groups": {"super_admin": ["root-sub"]}, "wake": {"subscribers": ["root-sub"]}}`,
		`{"groups": {"super_admin": ["root-sub"]}, "wake": {"callers": []}}`,
	} {
		q, err := Parse([]byte(doc))
		require.NoError(t, err)
		require.False(t, q.CanTriggerWake(Person{Subject: "root-sub", Username: "root", TokenGroups: []string{"super_admin"}}), doc)
	}
	var nilPol *Policy
	require.False(t, nilPol.CanTriggerWake(Person{Subject: "a", Username: "b"}))
}

func TestCanWakeTarget(t *testing.T) {
	var nilPol *Policy
	require.False(t, nilPol.CanWakeTarget(Person{Subject: "s", Username: "u"}, "agent"))

	noWake, err := Parse([]byte(`{}`))
	require.NoError(t, err)
	require.False(t, noWake.CanWakeTarget(Person{Subject: "s", Username: "u"}, "agent"))

	all, err := Parse([]byte(`{"wake": {"callers": ["kazw"]}}`))
	require.NoError(t, err)
	require.True(t, all.CanWakeTarget(Person{Subject: "s", Username: "u"}, "user"))
	require.True(t, all.CanWakeTarget(Person{Subject: "s", Username: "u"}, "agent"))

	agents, err := Parse([]byte(`{
		"groups": {"pinned": ["kazw"]},
		"wake": {"callers": ["kazw"], "targets": ["type:agent", "bot-*", "group:pinned", "team:t", "svc-sub"]}
	}`))
	require.NoError(t, err)
	agents = agents.WithTeams(fakeTeams{"t": "teamie"})
	require.True(t, agents.CanWakeTarget(Person{Subject: "", Username: "a"}, "agent"))
	require.False(t, agents.CanWakeTarget(Person{Subject: "", Username: "u"}, "user"))
	require.False(t, agents.CanWakeTarget(Person{Subject: "", Username: "u"}, "id-token"))
	require.True(t, agents.CanWakeTarget(Person{Subject: "", Username: "bot-1"}, "service"))
	require.True(t, agents.CanWakeTarget(Person{Subject: "", Username: "kazw"}, "user"))
	require.True(t, agents.CanWakeTarget(Person{Subject: "", Username: "teamie"}, "user"))
	require.True(t, agents.CanWakeTarget(Person{Subject: "svc-sub", Username: "x"}, "service"))

	users, err := Parse([]byte(`{"wake": {"callers": ["kazw"], "targets": ["type:user", "type:service"]}}`))
	require.NoError(t, err)
	require.True(t, users.CanWakeTarget(Person{Subject: "", Username: "u"}, "id-token"), "id-token is a user")
	require.True(t, users.CanWakeTarget(Person{Subject: "", Username: "b"}, "bot"), "bot is a service")
	require.False(t, users.CanWakeTarget(Person{Subject: "", Username: "a"}, "agent"))

	star, err := Parse([]byte(`{"wake": {"callers": ["kazw"], "targets": ["*"]}}`))
	require.NoError(t, err)
	require.True(t, star.CanWakeTarget(Person{Subject: "", Username: "anyone"}, "agent"))
}

func TestRunTestsWakeActions(t *testing.T) {
	p, err := Parse([]byte(`{
		"groups": {"flow": ["flow-bot"], "human": ["kazw"]},
		"wake": {"subscribers": ["group:flow"], "callers": ["group:human"]}
	}`))
	require.NoError(t, err)
	results, err := RunTests(p, []byte(`{"tests": [
		{"name": "flow subscribes", "username": "flow-bot", "action": "wake_subscribe", "expect": "allow"},
		{"name": "worker cannot subscribe", "username": "w", "groups": ["agent-build"], "action": "wake_subscribe", "expect": "deny"},
		{"name": "kaz triggers", "username": "kazw", "action": "wake_trigger", "expect": "allow"},
		{"name": "flow cannot trigger", "username": "flow-bot", "action": "wake_trigger", "expect": "deny"},
	]}`))
	require.NoError(t, err)
	for _, r := range results {
		require.True(t, r.Passed, "%s: got %s want %s", r.Name, r.Got, r.Want)
	}

	_, err = RunTests(p, []byte(`{"tests": [{"name": "bad", "action": "wake", "expect": "allow"}]}`))
	require.Error(t, err)
}
