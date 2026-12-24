// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/infra/sqlite/sqlitetest"
)

func TestRESTChannelAliases(t *testing.T) {
	store, err := sqlitetest.Open(t)
	require.NoError(t, err)
	defer store.Close()

	alice, err := store.UpsertIdentity("auth-alice", "alice", "Alice", "user", "admin")
	require.NoError(t, err)
	require.NoError(t, store.SetUserRole("alice", "admin"))
	bob, err := store.UpsertIdentity("auth-bob", "bob", "Bob", "user", "user")
	require.NoError(t, err)
	require.NoError(t, store.SetUserRole("bob", "user"))

	chID, err := store.CreateChannel("agent-infra", true, []string{alice.ID, bob.ID}, "channel")
	require.NoError(t, err)
	_, err = store.CreateChannel("ops", true, []string{alice.ID}, "channel")
	require.NoError(t, err)

	hub := NewHub(nil)
	rest := NewRESTHandler(store, hub, nil)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/channels", rest.handleListChannels)
	mux.HandleFunc("POST /api/v1/channels", rest.handleCreateChannel)
	mux.HandleFunc("PATCH /api/v1/channels/{channel}", rest.handleUpdateChannel)
	mux.HandleFunc("POST /api/v1/channels/{channel}/messages", rest.handleSendMessage)
	mux.HandleFunc("GET /api/v1/channels/{channel}/messages", rest.handleListMessages)
	mux.HandleFunc("GET /api/v1/channels/{channel}/messages/{seq}", rest.handleGetMessageBySeq)
	mux.HandleFunc("GET /api/v1/channel-aliases", rest.handleListChannelAliases)
	mux.HandleFunc("POST /api/v1/channels/{channel}/aliases", rest.handleAddChannelAlias)
	mux.HandleFunc("DELETE /api/v1/channel-aliases/{alias}", rest.handleRemoveChannelAlias)

	doReq := func(method, target, body string, ident auth.Identity) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, bytes.NewReader([]byte(body)))
		req = req.WithContext(auth.ContextWithIdentity(req.Context(), ident))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
	aliceAuth := auth.Identity{ID: "auth-alice", Username: "alice", DisplayName: "Alice", Type: "user"}
	bobAuth := auth.Identity{ID: "auth-bob", Username: "bob", DisplayName: "Bob", Type: "user"}

	_, _, err = store.SendMessage(chID, bob.ID, "before rename", nil, nil, nil)
	require.NoError(t, err)

	rec := doReq(http.MethodPatch, "/api/v1/channels/agent-infra", `{"name":"infra"}`, aliceAuth)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	// Channel list carries the old name as an alias.
	rec = doReq(http.MethodGet, "/api/v1/channels", "", bobAuth)
	require.Equal(t, http.StatusOK, rec.Code)
	var list []struct {
		Name    string   `json:"name"`
		Aliases []string `json:"aliases"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &list))
	var infraAliases []string
	for _, c := range list {
		if c.Name == "infra" {
			infraAliases = c.Aliases
		}
		require.NotEqual(t, "agent-infra", c.Name, "aliases must not be listed as channels")
	}
	require.Equal(t, []string{"agent-infra"}, infraAliases)

	// Old name resolves for send, history and seq deep links.
	rec = doReq(http.MethodPost, "/api/v1/channels/agent-infra/messages", `{"body":"via alias"}`, bobAuth)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	rec = doReq(http.MethodGet, "/api/v1/channels/agent-infra/messages", "", bobAuth)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), "before rename")
	require.Contains(t, rec.Body.String(), "via alias")
	rec = doReq(http.MethodGet, "/api/v1/channels/Agent-Infra/messages/1", "", bobAuth)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), "before rename")

	// Creating a channel with a name held as an alias is a conflict.
	rec = doReq(http.MethodPost, "/api/v1/channels", `{"name":"agent-infra","public":true}`, aliceAuth)
	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())

	// Admin alias management.
	rec = doReq(http.MethodPost, "/api/v1/channels/infra/aliases", `{"alias":"old-infra"}`, bobAuth)
	require.Equal(t, http.StatusForbidden, rec.Code)
	rec = doReq(http.MethodPost, "/api/v1/channels/infra/aliases", `{"alias":"#Old-Infra"}`, aliceAuth)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	rec = doReq(http.MethodPost, "/api/v1/channels/infra/aliases", `{"alias":"ops"}`, aliceAuth)
	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
	rec = doReq(http.MethodPost, "/api/v1/channels/ops/aliases", `{"alias":"old-infra"}`, aliceAuth)
	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
	rec = doReq(http.MethodPost, "/api/v1/channels/infra/aliases", `{"alias":"bad name"}`, aliceAuth)
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	rec = doReq(http.MethodPost, "/api/v1/channels/missing/aliases", `{"alias":"x"}`, aliceAuth)
	require.Equal(t, http.StatusNotFound, rec.Code, rec.Body.String())
	dmName, _, err := store.OpenDM(alice.ID, bob.ID, "bob")
	require.NoError(t, err)
	rec = doReq(http.MethodPost, "/api/v1/channels/"+dmName+"/aliases", `{"alias":"dm-x"}`, aliceAuth)
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())

	rec = doReq(http.MethodGet, "/api/v1/channel-aliases", "", bobAuth)
	require.Equal(t, http.StatusForbidden, rec.Code)
	rec = doReq(http.MethodGet, "/api/v1/channel-aliases?channel=old-infra", "", aliceAuth)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var aliases []struct {
		Alias       string `json:"alias"`
		ChannelName string `json:"channel_name"`
		ChannelUUID string `json:"channel_uuid"`
		CreatedAt   string `json:"created_at"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &aliases))
	require.Len(t, aliases, 2)
	require.Equal(t, "agent-infra", aliases[0].Alias)
	require.Equal(t, "old-infra", aliases[1].Alias)
	require.Equal(t, "infra", aliases[0].ChannelName)
	rec = doReq(http.MethodGet, "/api/v1/channel-aliases?channel=ops", "", aliceAuth)
	require.Equal(t, http.StatusOK, rec.Code)
	require.JSONEq(t, `[]`, rec.Body.String())

	rec = doReq(http.MethodDelete, "/api/v1/channel-aliases/old-infra", "", bobAuth)
	require.Equal(t, http.StatusForbidden, rec.Code)
	rec = doReq(http.MethodDelete, "/api/v1/channel-aliases/old-infra", "", aliceAuth)
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	rec = doReq(http.MethodDelete, "/api/v1/channel-aliases/old-infra", "", aliceAuth)
	require.Equal(t, http.StatusNotFound, rec.Code, rec.Body.String())
}

func TestMCPAndWSChannelAliasResolution(t *testing.T) {
	store, err := sqlitetest.Open(t)
	require.NoError(t, err)
	defer store.Close()

	alice, err := store.UpsertIdentity("auth-alice", "alice", "Alice", "user", "admin")
	require.NoError(t, err)
	require.NoError(t, store.SetUserRole("alice", "admin"))
	chID, err := store.CreateChannel("agent-scope", true, []string{alice.ID}, "channel")
	require.NoError(t, err)
	_, _, err = store.SendMessage(chID, alice.ID, "historic", nil, nil, nil)
	require.NoError(t, err)
	require.NoError(t, store.RenameChannel(chID, "scope"))

	hub := NewHub(nil)
	presence := NewPresenceHandler(0)
	s := NewSharkfinMCP(store, hub, presence, "test")
	ctx := context.WithValue(t.Context(), usernameKey, "alice")
	ctx = context.WithValue(ctx, callerKey, auth.Identity{ID: "auth-alice", Username: "alice", Type: "user"})

	listRes, err := s.handleChannelList(ctx, mcp.CallToolRequest{})
	require.NoError(t, err)
	require.False(t, listRes.IsError)
	require.Contains(t, listRes.Content[0].(mcp.TextContent).Text, `"aliases":["agent-scope"]`)

	req := mcp.CallToolRequest{}
	req.Params.Name = "history"
	req.Params.Arguments = map[string]any{"channel": "agent-scope"}
	histRes, err := s.handleHistory(ctx, req)
	require.NoError(t, err)
	require.False(t, histRes.IsError, histRes.Content)
	require.Contains(t, histRes.Content[0].(mcp.TextContent).Text, "historic")

	// WS channel_list carries aliases and history over an alias replies with
	// the canonical channel name.
	ws := NewWSHandler(store, hub, presence, 0, "test")
	sendCh := make(chan []byte, 4)
	ws.handleWSChannelList(sendCh, "r1", nil, auth.Identity{ID: "auth-alice", Username: "alice", Type: "user"}, alice.ID)
	require.Contains(t, string(<-sendCh), `"aliases":["agent-scope"]`)

	ws.handleWSHistory(sendCh, "r2", json.RawMessage(`{"channel":"agent-scope"}`), auth.Identity{ID: "auth-alice", Username: "alice", Type: "user"}, alice.ID)
	reply := string(<-sendCh)
	require.Contains(t, reply, "historic")
	require.Contains(t, reply, `"channel":"scope"`)
}
