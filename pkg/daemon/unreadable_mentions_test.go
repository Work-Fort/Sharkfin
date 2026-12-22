// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

// unreadableEnv sends as alice on every path. #dev is public, #alerts is
// public but limited by policy, and #secret is private.
type unreadableEnv struct {
	*metadataEnv
	ids map[string]*domain.Identity
}

func newUnreadableEnv(t *testing.T, extraPolicy string) *unreadableEnv {
	t.Helper()
	e := &unreadableEnv{metadataEnv: newMetadataEnv(t), ids: map[string]*domain.Identity{}}
	for _, name := range []string{"bob", "carol", "holder", "member", "gone", "sso"} {
		ident, err := e.store.UpsertIdentity("uuid-"+name, name, name, "user", "user")
		require.NoError(t, err)
		e.ids[name] = ident
	}
	require.True(t, *e.ws("channel_create", map[string]any{"name": "alerts", "public": true}).OK)
	require.True(t, *e.ws("channel_create", map[string]any{"name": "secret", "public": false}).OK)
	for _, ch := range []string{"alerts", "secret"} {
		c, err := e.store.GetChannelByName(ch)
		require.NoError(t, err)
		require.NoError(t, e.store.AddChannelMember(c.ID, e.ids["member"].ID))
	}
	_, _, err := e.store.ClaimHandle("sharkfin", e.ids["holder"].ID)
	require.NoError(t, err)
	_, _, err = e.store.ClaimHandle("free", e.ids["bob"].ID)
	require.NoError(t, err)
	_, err = e.store.ReleaseHandle("free")
	require.NoError(t, err)
	for slug, members := range map[string][]string{"mixed": {"bob", "member"}, "outsiders": {"bob", "carol"}} {
		id, err := e.store.CreateMentionGroup(slug, e.ids["bob"].ID)
		require.NoError(t, err)
		for _, m := range members {
			require.NoError(t, e.store.AddMentionGroupMember(id, e.ids[m].ID))
		}
	}

	pol, err := policy.Parse([]byte(`{
		"groups": {"everyone": ["alice", "bob", "carol", "holder", "member", "gone"]},
		"channels": [
			{"channel": "alerts", "read": ["alice", "member", "group:ops"], "write": ["alice"]},
			{"channel": "dev", "read": ["group:everyone"], "write": ["group:everyone"]},
			{"channel": "secret", "read": ["group:everyone"], "write": ["group:everyone"]}
		]` + extraPolicy + `}`))
	require.NoError(t, err)
	rel := policy.NewDynamicReloader(pol, nil)
	rest := NewRESTHandler(e.store, e.hub, nil)
	rest.SetPolicy(rel)
	e.mux = http.NewServeMux()
	e.mux.HandleFunc("POST /api/v1/channels/{channel}/messages", rest.handleSendMessage)
	e.wh.SetPolicy(rel)
	e.mcp.SetPolicy(rel)
	e.hub.SetPolicy(rel)
	return e
}

// send posts body on each path and returns the unreadable mentions per path.
func (e *unreadableEnv) send(channel, body string) map[string][]string {
	e.t.Helper()
	type reply struct {
		Names []string `json:"unreadable_mentions"`
	}
	out := map[string][]string{}

	payload, _ := json.Marshal(map[string]string{"body": body})
	rec := e.http(http.MethodPost, "/api/v1/channels/"+channel+"/messages", string(payload))
	require.Equal(e.t, http.StatusCreated, rec.Code, rec.Body.String())
	var r reply
	require.NoError(e.t, json.Unmarshal(rec.Body.Bytes(), &r))
	out["REST"] = r.Names

	env := e.ws("send_message", map[string]any{"channel": channel, "body": body})
	require.True(e.t, *env.OK)
	raw, err := json.Marshal(env.D)
	require.NoError(e.t, err)
	r = reply{}
	require.NoError(e.t, json.Unmarshal(raw, &r))
	out["WS"] = r.Names

	text, isErr := e.mcpCall(e.mcp.handleSendMessage, map[string]any{"channel": channel, "message": body})
	require.False(e.t, isErr, text)
	out["MCP"] = nil
	if _, list, ok := strings.Cut(text, "\nunreadable_mentions: "); ok {
		list, _, _ = strings.Cut(list, " (")
		out["MCP"] = strings.Split(list, ", ")
	}
	return out
}

func TestUnreadableMentions(t *testing.T) {
	e := newUnreadableEnv(t, "")
	_, err := e.store.SetIdentityDeactivated("gone", true)
	require.NoError(t, err)

	for _, tc := range []struct {
		name, channel, body string
		want                []string
	}{
		{"person in a policy-blocked channel", "alerts", "@bob look", []string{"bob"}},
		{"handle in a policy-blocked channel", "alerts", "@sharkfin look", []string{"sharkfin"}},
		{"only those who can't read, once, in order", "alerts", "@sharkfin @member @bob @sharkfin", []string{"sharkfin", "bob"}},
		{"private channel", "secret", "@bob @sharkfin @member", []string{"bob", "sharkfin"}},
		{"everyone can read", "dev", "@bob @sharkfin @member @outsiders", nil},
		{"group with a reader", "alerts", "@mixed", nil},
		{"group without a reader", "alerts", "@outsiders", []string{"outsiders"}},
		{"nobody to warn about", "alerts", "@all @alice @nobody @free @gone `@bob`", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for path, got := range e.send(tc.channel, tc.body) {
				require.Equal(t, tc.want, got, path)
			}
		})
	}
}

// Group claims from a login token are only known while the user is connected.
func TestUnreadableMentions_TokenGroups(t *testing.T) {
	e := newUnreadableEnv(t, "")
	sso := e.ids["sso"]
	client := &WSClient{
		username: "sso", identityID: sso.ID, send: make(chan []byte, 64), hub: e.hub,
		authIdentity: auth.Identity{ID: sso.AuthID, Username: "sso", Groups: []string{"ops"}},
	}
	e.hub.Register(client)
	for path, got := range e.send("alerts", "@sso look") {
		require.Empty(t, got, path)
	}
	e.hub.Unregister(client)

	// Offline, a member gets the benefit of the doubt.
	ch, err := e.store.GetChannelByName("alerts")
	require.NoError(t, err)
	require.NoError(t, e.store.AddChannelMember(ch.ID, sso.ID))
	for path, got := range e.send("alerts", "@sso look") {
		require.Empty(t, got, path)
	}
}

// A sender with a limited directory must not learn that a name exists.
func TestUnreadableMentions_HidesPeopleOutsideTheDirectory(t *testing.T) {
	e := newUnreadableEnv(t, `, "directory": {"read": ["bob"]}`)
	for path, got := range e.send("alerts", "@bob @sharkfin @outsiders") {
		require.Empty(t, got, path)
	}
}

func TestUnreadableMentions_ExplicitListAndRepeat(t *testing.T) {
	e := newUnreadableEnv(t, "")
	for _, status := range []int{http.StatusCreated, http.StatusOK} {
		rec := e.http(http.MethodPost, "/api/v1/channels/alerts/messages",
			`{"body":"hi @carol","mentions":["@bob","member"],"idempotency_key":"k1"}`)
		require.Equal(t, status, rec.Code, rec.Body.String())
		var got struct {
			Names []string `json:"unreadable_mentions"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
		require.Equal(t, []string{"bob"}, got.Names)
	}
}
