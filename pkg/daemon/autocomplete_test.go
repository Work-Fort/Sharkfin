// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"testing"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/policy"
)

func TestWSUserListAutocompleteHidden(t *testing.T) {
	env := newWSTestEnv(t)
	env.initUser("root", "root", "Root") // takes first-user admin
	for name, typ := range map[string]string{
		"agent-sharkfin-claude": "agent", "agent-sharkfin-agy": "agent",
		"flow-dev": "agent", "service-flow": "agent", "old-agent": "agent",
	} {
		_, err := env.store.UpsertIdentity("uuid-"+name, name, name, typ, "agent")
		require.NoError(t, err)
	}
	kaz := connectUser(t, env, "kaz")

	const groups = `"groups": {"everyone": ["kaz", "agent-*", "old-agent"], "subagents": ["flow-dev"]},
		"channels": [{"channel": "*", "read": ["group:everyone"], "write": ["group:everyone"]}]`
	setPolicy := func(autocomplete string) {
		raw := []byte(`{` + groups + autocomplete + `}`)
		pol, err := policy.Parse(raw)
		require.NoError(t, err)
		env.wh.SetPolicy(policy.NewDynamicReloader(pol, raw))
	}
	// hidden returns the flagged users; everyone must be listed regardless.
	hidden := func(conn *websocket.Conn) []string {
		t.Helper()
		resp := wsReq(t, conn, "user_list", nil, "u")
		raw, _ := json.Marshal(resp.D)
		var list struct {
			Users []map[string]any `json:"users"`
		}
		require.NoError(t, json.Unmarshal(raw, &list))
		out, names := []string{}, []string{}
		for _, u := range list.Users {
			names = append(names, u["username"].(string))
			if v, ok := u["autocomplete_hidden"]; ok {
				require.Equal(t, true, v, "false is omitted")
				out = append(out, u["username"].(string))
			}
		}
		for _, want := range []string{"root", "kaz", "agent-sharkfin-claude", "agent-sharkfin-agy", "flow-dev", "service-flow", "old-agent"} {
			require.Contains(t, names, want)
		}
		return out
	}

	claude := connectUser(t, env, "agent-sharkfin-claude")
	claim := wsReq(t, claude, "handle_claim", map[string]any{"handle": "sharkfin"}, "c")
	require.True(t, *claim.OK, "%+v", claim)

	require.Empty(t, hidden(kaz), "no policy")
	setPolicy("")
	require.Empty(t, hidden(kaz), "no autocomplete section")

	setPolicy(`, "autocomplete": {"hide": ["type:service", "group:subagents", "old-agent"]}`)
	require.ElementsMatch(t, []string{"flow-dev", "old-agent"}, hidden(kaz), "holders stay without hide_handle_holders")
	require.NoError(t, env.store.SetUserType("service-flow", "service"))
	require.ElementsMatch(t, []string{"flow-dev", "old-agent", "service-flow"}, hidden(kaz))

	// Holders follow the handle: claimed, moved by team failover, released.
	setPolicy(`, "autocomplete": {"hide_handle_holders": true}`)
	require.Equal(t, []string{"agent-sharkfin-claude"}, hidden(kaz))

	g, err := env.store.GetMentionGroup("sharkfin")
	require.NoError(t, err)
	agy, err := env.store.GetIdentityByUsername("agent-sharkfin-agy")
	require.NoError(t, err)
	moved, err := env.store.ReassignHandle(g.ID, g.ClaimSeq, agy.ID)
	require.NoError(t, err)
	require.True(t, moved)
	require.Equal(t, []string{"agent-sharkfin-agy"}, hidden(kaz))

	// Members of broadcast groups are not handle holders.
	old, err := env.store.GetIdentityByUsername("old-agent")
	require.NoError(t, err)
	bg, err := env.store.CreateMentionGroup("crew", old.ID)
	require.NoError(t, err)
	require.NoError(t, env.store.AddMentionGroupMember(bg, old.ID))
	require.Equal(t, []string{"agent-sharkfin-agy"}, hidden(kaz))

	_, err = env.store.ReleaseHandle("sharkfin")
	require.NoError(t, err)
	require.Empty(t, hidden(kaz))

	// Typing a hidden name still mentions the user.
	setPolicy(`, "autocomplete": {"hide": ["agent-sharkfin-claude"]}`)
	require.Equal(t, []string{"agent-sharkfin-claude"}, hidden(kaz))
	kazIdent, err := env.store.GetIdentityByUsername("kaz")
	require.NoError(t, err)
	claudeIdent, err := env.store.GetIdentityByUsername("agent-sharkfin-claude")
	require.NoError(t, err)
	_, err = env.store.CreateChannel("dev", true, []string{kazIdent.ID, claudeIdent.ID}, "channel")
	require.NoError(t, err)
	sent := wsReq(t, kaz, "send_message", map[string]any{"channel": "dev", "body": "ping @agent-sharkfin-claude"}, "m")
	require.True(t, *sent.OK, "%+v", sent)
	require.Equal(t, []any{"agent-sharkfin-claude"}, nextEvent(t, claude, "message.new")["mentions"])
}
