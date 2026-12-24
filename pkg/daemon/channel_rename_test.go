// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra/sqlite/sqlitetest"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

func TestRESTChannelRenameAndUUIDPolicy(t *testing.T) {
	store, err := sqlitetest.Open(t)
	require.NoError(t, err)
	defer store.Close()

	alice, err := store.UpsertIdentity("auth-alice", "alice", "Alice", "user", "admin")
	require.NoError(t, err)
	require.NoError(t, store.SetUserRole("alice", "admin"))

	bob, err := store.UpsertIdentity("auth-bob", "bob", "Bob", "user", "user")
	require.NoError(t, err)
	require.NoError(t, store.SetUserRole("bob", "user"))

	chID, err := store.CreateChannel("agent-sharkfin-antigravity", true, []string{alice.ID, bob.ID}, "channel")
	require.NoError(t, err)
	ch, err := store.GetChannelByID(chID)
	require.NoError(t, err)
	require.NotEmpty(t, ch.UUID)

	_, _, err = store.SendMessage(ch.ID, bob.ID, "before rename", nil, nil, nil)
	require.NoError(t, err)
	require.NoError(t, store.SetChannelNotifyLevel(ch.ID, bob.ID, domain.NotifyMentions))

	polDir := t.TempDir()
	polPath := filepath.Join(polDir, "policy.hujson")
	require.NoError(t, os.WriteFile(polPath, []byte(`{
		"groups": {"admin": ["alice"], "human": ["bob"]},
		"channels": [
			{"channel": "`+ch.UUID+`", "read": ["group:admin", "group:human"], "write": ["group:admin", "group:human"], "manage": ["group:admin"]}
		]
	}`), 0600))
	polRel, err := policy.NewReloader(t.Context(), polPath, 0)
	require.NoError(t, err)
	defer polRel.Close()

	hub := NewHub(nil)
	hub.SetPolicy(polRel)
	rest := NewRESTHandler(store, hub, nil)
	rest.SetPolicy(polRel)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/channels", rest.handleListChannels)
	mux.HandleFunc("PATCH /api/v1/channels/{channel}", rest.handleUpdateChannel)
	mux.HandleFunc("POST /api/v1/channels/{channel}/messages", rest.handleSendMessage)
	mux.HandleFunc("GET /api/v1/channels/{channel}/messages", rest.handleListMessages)

	doReq := func(method, target string, body string, ident auth.Identity) *httptest.ResponseRecorder {
		var rBody *bytes.Reader
		if body != "" {
			rBody = bytes.NewReader([]byte(body))
		} else {
			rBody = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, target, rBody)
		req = req.WithContext(auth.ContextWithIdentity(req.Context(), ident))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	aliceAuth := auth.Identity{ID: "auth-alice", Username: "alice", DisplayName: "Alice", Type: "user"}
	bobAuth := auth.Identity{ID: "auth-bob", Username: "bob", DisplayName: "Bob", Type: "user"}

	// Non-admin Bob rejected with 403.
	rec := doReq(http.MethodPatch, "/api/v1/channels/"+ch.Name, `{"name":"sharkfin"}`, bobAuth)
	require.Equal(t, http.StatusForbidden, rec.Code)

	// Invalid channel name rejected with 400.
	rec = doReq(http.MethodPatch, "/api/v1/channels/"+ch.Name, `{"name":"bad name"}`, aliceAuth)
	require.Equal(t, http.StatusBadRequest, rec.Code)

	// Missing channel rejected with 404.
	rec = doReq(http.MethodPatch, "/api/v1/channels/missing-chan", `{"name":"sharkfin"}`, aliceAuth)
	require.Equal(t, http.StatusNotFound, rec.Code)

	// Duplicate target name ("general") rejected with 409.
	rec = doReq(http.MethodPatch, "/api/v1/channels/"+ch.Name, `{"name":"general"}`, aliceAuth)
	require.Equal(t, http.StatusConflict, rec.Code)

	// DM rename rejected with 400.
	dmName, _, err := store.OpenDM(alice.ID, bob.ID, "bob")
	require.NoError(t, err)
	rec = doReq(http.MethodPatch, "/api/v1/channels/"+dmName, `{"name":"not-a-dm"}`, aliceAuth)
	require.Equal(t, http.StatusBadRequest, rec.Code)

	// Admin Alice renames channel via REST using its old name.
	rec = doReq(http.MethodPatch, "/api/v1/channels/"+ch.Name, `{"name":"sharkfin"}`, aliceAuth)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var res sharkfinv1.RenameChannelResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &res))
	require.Equal(t, ch.ID, res.Id)
	require.Equal(t, ch.UUID, res.Uuid)
	require.Equal(t, "agent-sharkfin-antigravity", res.OldName)
	require.Equal(t, "sharkfin", res.NewName)

	// Policy keyed by channel UUID still authorizes Bob without changing the policy file!
	rec = doReq(http.MethodPost, "/api/v1/channels/sharkfin/messages", `{"body":"after rename"}`, bobAuth)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())

	// Old + new messages preserved on the same channel ID, reachable by new name or UUID.
	rec = doReq(http.MethodGet, "/api/v1/channels/"+ch.UUID+"/messages", "", bobAuth)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), "before rename")
	require.Contains(t, rec.Body.String(), "after rename")

	// Watch notify level stays intact on the same channel ID.
	isMem, lvl, err := store.GetChannelNotifyLevel(ch.ID, bob.ID)
	require.NoError(t, err)
	require.True(t, isMem)
	require.Equal(t, domain.NotifyMentions, lvl)
}

func TestMCPChannelRenameAndListUUID(t *testing.T) {
	store, err := sqlitetest.Open(t)
	require.NoError(t, err)
	defer store.Close()

	_, err = store.UpsertIdentity("auth-alice", "alice", "Alice", "user", "admin")
	require.NoError(t, err)
	require.NoError(t, store.SetUserRole("alice", "admin"))

	chID, err := store.CreateChannel("agent-scope-antigravity", true, nil, "channel")
	require.NoError(t, err)
	ch, err := store.GetChannelByID(chID)
	require.NoError(t, err)

	hub := NewHub(nil)
	presence := NewPresenceHandler(0)
	s := NewSharkfinMCP(store, hub, presence, "test")

	ctx := context.WithValue(t.Context(), usernameKey, "alice")
	ctx = context.WithValue(ctx, callerKey, auth.Identity{
		ID:       "auth-alice",
		Username: "alice",
		Type:     "user",
	})

	req := mcp.CallToolRequest{}
	req.Params.Name = "channel_rename"
	req.Params.Arguments = map[string]any{
		"channel": ch.UUID,
		"name":    "scope",
	}
	toolRes, err := s.handleChannelRename(ctx, req)
	require.NoError(t, err)
	require.False(t, toolRes.IsError)

	listRes, err := s.handleChannelList(ctx, mcp.CallToolRequest{})
	require.NoError(t, err)
	require.False(t, listRes.IsError)
	text := listRes.Content[0].(mcp.TextContent).Text
	require.Contains(t, text, ch.UUID)
	require.Contains(t, text, `"scope"`)
}
