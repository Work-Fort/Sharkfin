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
	"strconv"
	"strings"
	"testing"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/gorilla/websocket"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

func TestReactions_REST_WorkflowAndAccess(t *testing.T) {
	store, hub, _ := notifTestSetup(t)
	alice, err := store.UpsertIdentity("uuid-alice", "alice", "Alice", "user", "user")
	require.NoError(t, err)
	bob, err := store.UpsertIdentity("uuid-bob", "bob", "Bob", "user", "user")
	require.NoError(t, err)
	outsider, err := store.UpsertIdentity("uuid-outsider", "outsider", "Outsider", "user", "user")
	require.NoError(t, err)

	pubID, err := store.CreateChannel("pub-react", true, []string{alice.ID, bob.ID}, "channel")
	require.NoError(t, err)
	privID, err := store.CreateChannel("priv-react", false, []string{alice.ID}, "channel")
	require.NoError(t, err)
	archID, err := store.CreateChannel("arch-react", true, []string{alice.ID}, "channel")
	require.NoError(t, err)
	roID, err := store.CreateChannel("ro-react", true, []string{alice.ID}, "channel")
	require.NoError(t, err)

	pubMsgID, _, err := store.SendMessage(pubID, alice.ID, "ship it", nil, nil, nil)
	require.NoError(t, err)
	privMsgID, _, err := store.SendMessage(privID, alice.ID, "secret", nil, nil, nil)
	require.NoError(t, err)
	archMsgID, _, err := store.SendMessage(archID, alice.ID, "old", nil, nil, nil)
	require.NoError(t, err)
	roMsgID, _, err := store.SendMessage(roID, alice.ID, "read-only", nil, nil, nil)
	require.NoError(t, err)

	_, err = store.SetChannelArchived(archID, true, alice.Username)
	require.NoError(t, err)

	polPath := filepath.Join(t.TempDir(), "policy.hujson")
	require.NoError(t, os.WriteFile(polPath, []byte(`{
		"groups": {"users": ["alice", "bob", "outsider"]},
		"channels": [
			{"channel": "pub-react", "read": ["group:users"], "write": ["group:users"]},
			{"channel": "arch-react", "read": ["group:users"], "write": ["group:users"]},
			{"channel": "ro-react", "read": ["group:users"], "write": ["nobody"]}
		]
	}`), 0600))
	rel, err := policy.NewReloader(t.Context(), polPath, 0)
	require.NoError(t, err)
	defer rel.Close()

	rest := NewRESTHandler(store, hub, nil)
	rest.SetPolicy(rel)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/channels/{channel}/messages", rest.handleListMessages)
	mux.HandleFunc("GET /api/v1/messages/{id}/reactions", rest.handleListReactions)
	mux.HandleFunc("POST /api/v1/messages/{id}/reactions", rest.handlePostReaction)
	mux.HandleFunc("PUT /api/v1/messages/{id}/reactions/{emoji}", rest.handleAddReaction)
	mux.HandleFunc("DELETE /api/v1/messages/{id}/reactions/{emoji}", rest.handleRemoveReaction)

	aliceAuth := auth.Identity{ID: alice.AuthID, Username: "alice", DisplayName: "Alice", Type: "user"}
	bobAuth := auth.Identity{ID: bob.AuthID, Username: "bob", DisplayName: "Bob", Type: "user"}
	outAuth := auth.Identity{ID: outsider.AuthID, Username: "outsider", DisplayName: "Outsider", Type: "user"}

	doReq := func(caller auth.Identity, method, target, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, bytes.NewReader([]byte(body)))
		req = req.WithContext(auth.ContextWithIdentity(req.Context(), caller))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	// Alias +1 normalizes to thumbs up.
	msgPath := "/api/v1/messages/" + strconv.FormatInt(pubMsgID, 10) + "/reactions"
	rec := doReq(aliceAuth, http.MethodPost, msgPath, `{"emoji":"+1"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var res sharkfinv1.AddReactionResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &res))
	require.Equal(t, "👍", res.Emoji)
	require.True(t, res.Added)
	require.True(t, res.Changed)
	require.Len(t, res.Reactions, 1)
	require.EqualValues(t, 1, res.Reactions[0].Count)

	// Bob adds 👍 via PUT and 🚀 via :rocket: shortcode.
	rec = doReq(bobAuth, http.MethodPut, msgPath+"/%F0%9F%91%8D", "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	rec = doReq(bobAuth, http.MethodPost, msgPath, `{"emoji":":rocket:"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &res))
	require.Equal(t, "🚀", res.Emoji)
	require.Len(t, res.Reactions, 2)
	require.EqualValues(t, 2, res.Reactions[0].Count)
	require.Equal(t, []string{"alice", "bob"}, res.Reactions[0].Users)

	// List endpoint + channel messages endpoint include reactions.
	listRec := doReq(aliceAuth, http.MethodGet, msgPath, "")
	require.Equal(t, http.StatusOK, listRec.Code)
	var listRes sharkfinv1.ListReactionsResponse
	require.NoError(t, json.Unmarshal(listRec.Body.Bytes(), &listRes))
	require.Len(t, listRes.Reactions, 2)

	msgsRec := doReq(aliceAuth, http.MethodGet, "/api/v1/channels/pub-react/messages", "")
	require.Equal(t, http.StatusOK, msgsRec.Code)
	var listedMsgs []struct {
		ID        int64                  `json:"id"`
		Reactions []domain.ReactionGroup `json:"reactions"`
	}
	require.NoError(t, json.Unmarshal(msgsRec.Body.Bytes(), &listedMsgs))
	require.Len(t, listedMsgs, 1)
	require.Len(t, listedMsgs[0].Reactions, 2)

	// Toggle removes when already present, re-adds when absent.
	rec = doReq(aliceAuth, http.MethodPost, msgPath, `{"emoji":"👍","toggle":true}`)
	require.Equal(t, http.StatusOK, rec.Code)
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &res))
	require.False(t, res.Added)
	require.True(t, res.Changed)

	rec = doReq(aliceAuth, http.MethodPost, msgPath, `{"emoji":"👍","toggle":true}`)
	require.Equal(t, http.StatusOK, rec.Code)
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &res))
	require.True(t, res.Added)

	// DELETE removes specific emoji.
	rec = doReq(aliceAuth, http.MethodDelete, msgPath+"/%F0%9F%91%8D", "")
	require.Equal(t, http.StatusOK, rec.Code)

	// Error cases: 400 invalid emoji, 404 missing message, 403 private non-member, 403 policy, 409 archived.
	require.Equal(t, http.StatusBadRequest, doReq(aliceAuth, http.MethodPost, msgPath, `{"emoji":"   "}`).Code)
	require.Equal(t, http.StatusBadRequest, doReq(aliceAuth, http.MethodPost, msgPath, `{"emoji":"bad emoji"}`).Code)
	require.Equal(t, http.StatusNotFound, doReq(aliceAuth, http.MethodPost, "/api/v1/messages/999999/reactions", `{"emoji":"👍"}`).Code)

	privPath := "/api/v1/messages/" + strconv.FormatInt(privMsgID, 10) + "/reactions"
	require.Equal(t, http.StatusForbidden, doReq(outAuth, http.MethodPost, privPath, `{"emoji":"👍"}`).Code)
	require.Equal(t, http.StatusForbidden, doReq(outAuth, http.MethodGet, privPath, "").Code)

	roPath := "/api/v1/messages/" + strconv.FormatInt(roMsgID, 10) + "/reactions"
	require.Equal(t, http.StatusForbidden, doReq(aliceAuth, http.MethodPost, roPath, `{"emoji":"👍"}`).Code)

	archPath := "/api/v1/messages/" + strconv.FormatInt(archMsgID, 10) + "/reactions"
	require.Equal(t, http.StatusConflict, doReq(aliceAuth, http.MethodPost, archPath, `{"emoji":"👍"}`).Code)
}

func TestReactions_WS_BroadcastAndNotificationsSilent(t *testing.T) {
	store, hub, wh := notifTestSetup(t)
	env := &wsTestEnv{
		store:   store,
		hub:     hub,
		servers: make(map[string]*httptest.Server),
		wh:      wh,
	}

	aliceConn := connectUser(t, env, "alice")
	bobConn := connectUser(t, env, "bob")
	outsiderConn := connectUser(t, env, "outsider")

	alice, err := store.GetIdentityByUsername("alice")
	require.NoError(t, err)
	bob, err := store.GetIdentityByUsername("bob")
	require.NoError(t, err)

	privID, err := store.CreateChannel("priv-ws-react", false, []string{alice.ID, bob.ID}, "channel")
	require.NoError(t, err)
	msgID, _, err := store.SendMessage(privID, alice.ID, "react here", nil, nil, nil)
	require.NoError(t, err)

	// Open /notifications/subscribe for bob and verify reaction mutations do NOT produce notifications.
	notifSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := auth.ContextWithIdentity(r.Context(), auth.Identity{ID: bob.AuthID, Username: "bob", DisplayName: "Bob", Type: "user"})
		wh.handleNotificationSubscribe(w, r.WithContext(ctx))
	}))
	defer notifSrv.Close()
	notifConn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(notifSrv.URL, "http"), nil)
	require.NoError(t, err)
	defer notifConn.Close()

	readNonPresence := func(conn *websocket.Conn) wsEnvelope {
		for {
			ev := readWSEnvelope(t, conn)
			if ev.Type == "presence" {
				continue
			}
			return ev
		}
	}

	// Alice adds a reaction via WS RPC.
	resp := wsReq(t, aliceConn, "reaction_add", map[string]any{
		"message_id": msgID,
		"emoji":      "thumbsup",
	}, "r1")
	require.NotNil(t, resp.OK)
	require.True(t, *resp.OK)

	// Bob (channel member) receives reaction.added push.
	bobPush := readNonPresence(bobConn)
	require.Equal(t, domain.EventReactionAdded, bobPush.Type)

	// Outsider (not a member of priv-ws-react) must NOT receive any reaction broadcast.
	outsiderDeadline := time.Now().Add(80 * time.Millisecond)
	for {
		outsiderConn.SetReadDeadline(outsiderDeadline)
		_, raw, outsiderErr := outsiderConn.ReadMessage()
		if outsiderErr != nil {
			break
		}
		var env wsEnvelope
		if json.Unmarshal(raw, &env) == nil {
			require.NotEqual(t, domain.EventReactionAdded, env.Type)
			require.NotEqual(t, domain.EventReactionRemoved, env.Type)
		}
	}

	// Bob's notification stream must remain completely silent.
	notifConn.SetReadDeadline(time.Now().Add(80 * time.Millisecond))
	_, _, notifErr := notifConn.ReadMessage()
	require.Error(t, notifErr)

	// Toggle off via WS and verify reaction.removed broadcast reaches bob.
	toggleResp := wsReq(t, aliceConn, "reaction_toggle", map[string]any{
		"message_id": msgID,
		"emoji":      "👍",
	}, "r2")
	require.NotNil(t, toggleResp.OK)
	require.True(t, *toggleResp.OK)

	bobRemovePush := readNonPresence(bobConn)
	require.Equal(t, domain.EventReactionRemoved, bobRemovePush.Type)

	// Re-add so history carries reactions.
	addResp := wsReq(t, bobConn, "reaction_add", map[string]any{
		"message_id": msgID,
		"emoji":      "🔥",
	}, "r3")
	require.NotNil(t, addResp.OK)
	require.True(t, *addResp.OK)

	histResp := wsReq(t, aliceConn, "history", map[string]any{
		"channel": "priv-ws-react",
		"limit":   10,
	}, "h1")
	require.NotNil(t, histResp.OK)
	require.True(t, *histResp.OK)
	rawHist, _ := json.Marshal(histResp.D)
	require.Contains(t, string(rawHist), "🔥")

	listResp := wsReq(t, bobConn, "reaction_list", map[string]any{
		"message_id": msgID,
	}, "l1")
	require.NotNil(t, listResp.OK)
	require.True(t, *listResp.OK)
	rawList, _ := json.Marshal(listResp.D)
	require.Contains(t, string(rawList), "🔥")

	rmResp := wsReq(t, bobConn, "reaction_remove", map[string]any{
		"message_id": msgID,
		"emoji":      "🔥",
	}, "r4")
	require.NotNil(t, rmResp.OK)
	require.True(t, *rmResp.OK)
}

func TestReactions_MCP(t *testing.T) {
	store, hub, _ := notifTestSetup(t)
	alice, err := store.UpsertIdentity("uuid-alice", "alice", "Alice", "agent", "agent")
	require.NoError(t, err)
	chID, err := store.CreateChannel("mcp-react", true, []string{alice.ID}, "channel")
	require.NoError(t, err)
	msgID, _, err := store.SendMessage(chID, alice.ID, "mcp hello", nil, nil, nil)
	require.NoError(t, err)

	mcpSrv := NewSharkfinMCP(store, hub, NewPresenceHandler(20*time.Second), "test")
	ctx := context.WithValue(context.Background(), usernameKey, "alice")
	ctx = context.WithValue(ctx, callerKey, auth.Identity{ID: alice.AuthID, Username: "alice", DisplayName: "Alice", Type: "agent"})

	req := func(args map[string]any) mcp.CallToolRequest {
		r := mcp.CallToolRequest{}
		r.Params.Arguments = args
		return r
	}

	addRes, err := mcpSrv.handleReactionAdd(ctx, req(map[string]any{"message_id": float64(msgID), "emoji": "+1"}))
	require.NoError(t, err)
	require.False(t, addRes.IsError)
	addText := addRes.Content[0].(mcp.TextContent).Text
	require.Contains(t, addText, "👍")

	listRes, err := mcpSrv.handleReactionList(ctx, req(map[string]any{"message_id": float64(msgID)}))
	require.NoError(t, err)
	require.False(t, listRes.IsError)
	require.Contains(t, listRes.Content[0].(mcp.TextContent).Text, `"count":1`)

	histRes, err := mcpSrv.handleHistory(ctx, req(map[string]any{"channel": "mcp-react"}))
	require.NoError(t, err)
	require.False(t, histRes.IsError)
	require.Contains(t, histRes.Content[0].(mcp.TextContent).Text, "👍")

	rmRes, err := mcpSrv.handleReactionRemove(ctx, req(map[string]any{"message_id": float64(msgID), "emoji": "👍"}))
	require.NoError(t, err)
	require.False(t, rmRes.IsError)
	require.Contains(t, rmRes.Content[0].(mcp.TextContent).Text, `"added":false`)
}
