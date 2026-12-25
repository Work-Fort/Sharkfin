// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/seqrewrite"
)

type seqRESTEnv struct {
	t     *testing.T
	store domain.Store
	mux   *http.ServeMux
}

func (e *seqRESTEnv) do(user *domain.Identity, method, path string, body any) *httptest.ResponseRecorder {
	e.t.Helper()
	var rdr *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rdr = bytes.NewReader(b)
	} else {
		rdr = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, rdr)
	req = req.WithContext(auth.ContextWithIdentity(req.Context(), auth.Identity{
		ID: user.AuthID, Username: user.Username, DisplayName: user.Username, Type: user.Type,
	}))
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, req)
	return rec
}

func newSeqRESTEnv(t *testing.T) (*seqRESTEnv, *domain.Identity, *domain.Identity, *domain.Identity) {
	store, hub, _ := notifTestSetup(t)
	admin, err := store.UpsertIdentity("uuid-admin", "admin", "Admin", "user", "admin")
	require.NoError(t, err)
	alice, err := store.UpsertIdentity("uuid-alice", "alice", "Alice", "user", "user")
	require.NoError(t, err)
	outsider, err := store.UpsertIdentity("uuid-outsider", "outsider", "Outsider", "user", "user")
	require.NoError(t, err)

	rest := NewRESTHandler(store, hub, nil)
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/channels/{channel}/messages", rest.handleSendMessage)
	mux.HandleFunc("GET /api/v1/channels/{channel}/messages", rest.handleListMessages)
	mux.HandleFunc("GET /api/v1/channels/{channel}/messages/{seq}", rest.handleGetMessageBySeq)
	mux.HandleFunc("GET /api/v1/channels/{channel}/messages/{seq}/reactions", rest.handleListReactions)
	mux.HandleFunc("POST /api/v1/channels/{channel}/messages/{seq}/reactions", rest.handlePostReaction)
	mux.HandleFunc("DELETE /api/v1/channels/{channel}/messages/{seq}/reactions/{emoji}", rest.handleRemoveReaction)
	mux.HandleFunc("GET /api/v1/messages/{id}/reactions", rest.handleListReactions)
	mux.HandleFunc("GET /api/v1/admin/seq-map", rest.handleAdminSeqMap)
	mux.HandleFunc("POST /api/v1/admin/rewrite-refs", rest.handleAdminRewriteRefs)
	return &seqRESTEnv{t: t, store: store, mux: mux}, admin, alice, outsider
}

func TestSeq_REST_SendListGetAndReactions(t *testing.T) {
	env, _, alice, outsider := newSeqRESTEnv(t)
	other, err := env.store.CreateChannel("noise", true, []string{alice.ID}, "channel")
	require.NoError(t, err)
	_, err = env.store.CreateChannel("dev", true, []string{alice.ID}, "channel")
	require.NoError(t, err)
	_, err = env.store.CreateChannel("hidden", false, []string{alice.ID}, "channel")
	require.NoError(t, err)

	var ids []int64
	for i := 1; i <= 5; i++ {
		_, _, err := env.store.SendMessage(other, alice.ID, "noise", nil, nil, nil)
		require.NoError(t, err)
		rec := env.do(alice, http.MethodPost, "/api/v1/channels/dev/messages", map[string]any{"body": "m"})
		require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
		var resp struct {
			ID      int64  `json:"id"`
			Seq     int64  `json:"seq"`
			Channel string `json:"channel"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
		require.Equal(t, int64(i), resp.Seq)
		require.Equal(t, "dev", resp.Channel)
		require.NotEqual(t, resp.ID, resp.Seq, "global ids diverge from seqs")
		ids = append(ids, resp.ID)
	}

	list := func(q string) []*sharkfinv1.ChannelMessage {
		rec := env.do(alice, http.MethodGet, "/api/v1/channels/dev/messages"+q, nil)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var out []*sharkfinv1.ChannelMessage
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
		return out
	}
	seqs := func(ms []*sharkfinv1.ChannelMessage) []int64 {
		var out []int64
		for _, m := range ms {
			out = append(out, m.Seq)
		}
		return out
	}
	require.Equal(t, []int64{1, 2, 3, 4, 5}, seqs(list("")))
	require.Equal(t, []int64{2, 3}, seqs(list("?before_seq=4&limit=2")))
	require.Equal(t, []int64{4, 5}, seqs(list("?after_seq=3")))
	// Legacy global-id cursors still work.
	require.Equal(t, []int64{4, 5}, seqs(list("?after="+itoa(ids[2]))))

	rec := env.do(alice, http.MethodGet, "/api/v1/channels/dev/messages?before_seq=4&after=1", nil)
	require.Equal(t, http.StatusBadRequest, rec.Code)
	rec = env.do(alice, http.MethodGet, "/api/v1/channels/dev/messages?before_seq=x", nil)
	require.Equal(t, http.StatusBadRequest, rec.Code)

	rec = env.do(alice, http.MethodGet, "/api/v1/channels/dev/messages/3", nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var one sharkfinv1.ChannelMessage
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &one))
	require.Equal(t, int64(3), one.Seq)
	require.Equal(t, ids[2], one.Id)
	require.Equal(t, "dev", one.Channel)
	require.Equal(t, http.StatusNotFound, env.do(alice, http.MethodGet, "/api/v1/channels/dev/messages/99", nil).Code)
	require.Equal(t, http.StatusBadRequest, env.do(alice, http.MethodGet, "/api/v1/channels/dev/messages/0", nil).Code)
	require.Equal(t, http.StatusNotFound, env.do(alice, http.MethodGet, "/api/v1/channels/nope/messages/1", nil).Code)

	_, _, err = env.store.SendMessage(mustChannelID(t, env.store, "hidden"), alice.ID, "secret", nil, nil, nil)
	require.NoError(t, err)
	rec = env.do(outsider, http.MethodGet, "/api/v1/channels/hidden/messages/1", nil)
	require.Equal(t, http.StatusForbidden, rec.Code)
	require.NotContains(t, rec.Body.String(), "secret")

	// Channel-scoped reactions.
	rec = env.do(alice, http.MethodPost, "/api/v1/channels/dev/messages/2/reactions", map[string]any{"emoji": "+1"})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var rr sharkfinv1.AddReactionResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &rr))
	require.Equal(t, ids[1], rr.MessageId)
	require.Equal(t, int64(2), rr.Seq)
	require.Equal(t, "dev", rr.Channel)
	require.True(t, rr.Changed)

	rec = env.do(alice, http.MethodGet, "/api/v1/channels/dev/messages/2/reactions", nil)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), `"seq":2`)
	require.Contains(t, rec.Body.String(), "👍")
	// Same reactions via the global-id route.
	rec = env.do(alice, http.MethodGet, "/api/v1/messages/"+itoa(ids[1])+"/reactions", nil)
	require.Contains(t, rec.Body.String(), "👍")

	rec = env.do(alice, http.MethodDelete, "/api/v1/channels/dev/messages/2/reactions/%F0%9F%91%8D", nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), `"added":false`)

	require.Equal(t, http.StatusNotFound, env.do(alice, http.MethodGet, "/api/v1/channels/dev/messages/77/reactions", nil).Code)
	require.Equal(t, http.StatusForbidden, env.do(outsider, http.MethodPost, "/api/v1/channels/hidden/messages/1/reactions", map[string]any{"emoji": "+1"}).Code)
}

func TestSeq_REST_AdminSeqMapAndRewriteRefs(t *testing.T) {
	env, admin, alice, _ := newSeqRESTEnv(t)
	dev, err := env.store.CreateChannel("dev", true, []string{alice.ID}, "channel")
	require.NoError(t, err)
	ops, err := env.store.CreateChannel("ops", true, []string{alice.ID}, "channel")
	require.NoError(t, err)
	noise, err := env.store.CreateChannel("noise", true, []string{alice.ID}, "channel")
	require.NoError(t, err)
	for i := 0; i < 3; i++ { // make global ids diverge from seqs
		_, _, err = env.store.SendMessage(noise, alice.ID, "noise", nil, nil, nil)
		require.NoError(t, err)
	}

	devFirst, _, err := env.store.SendMessage(dev, alice.ID, "first", nil, nil, nil)
	require.NoError(t, err)
	opsFirst, _, err := env.store.SendMessage(ops, alice.ID, "ops one", nil, nil, nil)
	require.NoError(t, err)
	ref, _, err := env.store.SendMessage(ops, alice.ID,
		"see #dev#"+itoa(devFirst)+" and #ops/"+itoa(opsFirst)+" and https://x/?channel=dev&message_id="+itoa(devFirst)+" #dev#999", nil, nil, nil)
	require.NoError(t, err)
	// Posted after the cutoff: must not be touched.
	late, _, err := env.store.SendMessage(ops, alice.ID, "late #dev#"+itoa(devFirst), nil, nil, nil)
	require.NoError(t, err)

	require.Equal(t, http.StatusForbidden, env.do(alice, http.MethodGet, "/api/v1/admin/seq-map", nil).Code)
	require.Equal(t, http.StatusForbidden, env.do(alice, http.MethodPost, "/api/v1/admin/rewrite-refs", map[string]any{"cutoff_max_id": ref}).Code)

	rec := env.do(admin, http.MethodGet, "/api/v1/admin/seq-map?max_id="+itoa(ref), nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var m seqrewrite.Map
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &m))
	require.Equal(t, ref, m.CutoffMaxID)
	seq, ok := m.Lookup("dev", itoa(devFirst))
	require.True(t, ok)
	require.Equal(t, int64(1), seq)
	_, ok = m.Lookup("ops", itoa(late))
	require.False(t, ok)

	rec = env.do(admin, http.MethodGet, "/api/v1/admin/seq-map", nil)
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &m))
	require.Equal(t, late, m.CutoffMaxID)

	// A delegated admin may read the map but not rewrite messages.
	require.Equal(t, http.StatusForbidden, env.do(admin, http.MethodPost, "/api/v1/admin/rewrite-refs", map[string]any{"cutoff_max_id": ref}).Code)
	require.NoError(t, env.store.SetUserRole("admin", domain.RoleSuperAdmin))

	// Dry run (default) reports but does not write.
	rec = env.do(admin, http.MethodPost, "/api/v1/admin/rewrite-refs", map[string]any{"cutoff_max_id": ref})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var res sharkfinv1.RewriteMessageRefsResponse
	requireProtoAnswer(t, rec.Body.Bytes(), &res)
	require.True(t, res.DryRun)
	require.False(t, res.Applied)
	require.EqualValues(t, 1, res.ChangedMessages)
	require.EqualValues(t, 3, res.Replacements)
	require.Len(t, res.Samples, 1)
	want := "see #dev#1 and #ops/1 and https://x/?channel=dev&seq=1 #dev#999"
	require.Equal(t, want, res.Samples[0].After)
	msg, err := env.store.GetMessageByID(ref)
	require.NoError(t, err)
	require.NotEqual(t, want, msg.Body)

	require.Equal(t, http.StatusBadRequest, env.do(admin, http.MethodPost, "/api/v1/admin/rewrite-refs", map[string]any{}).Code)
	require.Equal(t, http.StatusBadRequest, env.do(admin, http.MethodPost, "/api/v1/admin/rewrite-refs", map[string]any{"cutoff_max_id": late + 100}).Code)

	// Apply.
	rec = env.do(admin, http.MethodPost, "/api/v1/admin/rewrite-refs", map[string]any{"cutoff_max_id": ref, "dry_run": false})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &res))
	require.True(t, res.Applied)
	msg, err = env.store.GetMessageByID(ref)
	require.NoError(t, err)
	require.Equal(t, want, msg.Body)
	msg, err = env.store.GetMessageByID(late)
	require.NoError(t, err)
	require.Equal(t, "late #dev#"+itoa(devFirst), msg.Body)
	v, err := env.store.GetSetting(seqRefsRewrittenSetting)
	require.NoError(t, err)
	require.Equal(t, itoa(ref), v)

	// Idempotency guard.
	rec = env.do(admin, http.MethodPost, "/api/v1/admin/rewrite-refs", map[string]any{"cutoff_max_id": ref, "dry_run": false})
	require.Equal(t, http.StatusConflict, rec.Code)
	rec = env.do(admin, http.MethodPost, "/api/v1/admin/rewrite-refs", map[string]any{"cutoff_max_id": ref, "dry_run": false, "force": true})
	require.Equal(t, http.StatusOK, rec.Code)
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &res))
	require.Zero(t, res.ChangedMessages, "already-rewritten refs are not in the map as ids")
}

func TestSeq_WS_SendHistoryAndReactions(t *testing.T) {
	store, hub, wh := notifTestSetup(t)
	env := &wsTestEnv{store: store, hub: hub, servers: make(map[string]*httptest.Server), wh: wh}
	aliceConn := connectUser(t, env, "alice")
	bobConn := connectUser(t, env, "bob")
	alice, err := store.GetIdentityByUsername("alice")
	require.NoError(t, err)
	bob, err := store.GetIdentityByUsername("bob")
	require.NoError(t, err)
	noise, err := store.CreateChannel("ws-noise", true, []string{alice.ID}, "channel")
	require.NoError(t, err)
	_, err = store.CreateChannel("ws-seq", true, []string{alice.ID, bob.ID}, "channel")
	require.NoError(t, err)

	for i := 1; i <= 4; i++ {
		_, _, err := store.SendMessage(noise, alice.ID, "noise", nil, nil, nil)
		require.NoError(t, err)
		resp := wsReq(t, aliceConn, "send_message", map[string]any{"channel": "ws-seq", "body": "hi"}, "s"+itoa(int64(i)))
		require.True(t, *resp.OK)
		d := resp.D.(map[string]any)
		require.Equal(t, float64(i), d["seq"])
		require.Equal(t, "ws-seq", d["channel"])
	}

	// Bob sees seq on message.new.
	for {
		ev := readWSEnvelope(t, bobConn)
		if ev.Type != "message.new" {
			continue
		}
		require.Equal(t, float64(1), ev.D.(map[string]any)["seq"])
		break
	}

	resp := wsReq(t, aliceConn, "history", map[string]any{"channel": "ws-seq", "before_seq": 4, "limit": 2}, "h1")
	require.True(t, *resp.OK)
	msgs := resp.D.(map[string]any)["messages"].([]any)
	require.Len(t, msgs, 2)
	require.Equal(t, float64(2), msgs[0].(map[string]any)["seq"])
	require.Equal(t, float64(3), msgs[1].(map[string]any)["seq"])

	resp = wsReq(t, aliceConn, "history", map[string]any{"channel": "ws-seq", "before_seq": 4, "before": 4}, "h2")
	require.False(t, *resp.OK)

	resp = wsReq(t, aliceConn, "reaction_add", map[string]any{"channel": "ws-seq", "seq": 3, "emoji": "+1"}, "r1")
	require.True(t, *resp.OK, "%v", resp.D)
	d := resp.D.(map[string]any)
	require.Equal(t, float64(3), d["seq"])
	for {
		ev := readWSEnvelope(t, bobConn)
		if ev.Type != domain.EventReactionAdded {
			continue
		}
		pd := ev.D.(map[string]any)
		require.Equal(t, float64(3), pd["seq"])
		require.Equal(t, "ws-seq", pd["channel"])
		break
	}
	resp = wsReq(t, aliceConn, "reaction_list", map[string]any{"channel": "ws-seq", "seq": 3}, "r2")
	require.True(t, *resp.OK)
	resp = wsReq(t, aliceConn, "reaction_add", map[string]any{"channel": "ws-seq", "seq": 99, "emoji": "+1"}, "r3")
	require.False(t, *resp.OK)
	resp = wsReq(t, aliceConn, "reaction_add", map[string]any{"message_id": 1, "channel": "ws-seq", "seq": 1, "emoji": "+1"}, "r4")
	require.False(t, *resp.OK)
}

func TestSeq_MCP_SendHistoryAndReactions(t *testing.T) {
	store, hub, _ := notifTestSetup(t)
	alice, err := store.UpsertIdentity("uuid-alice", "alice", "Alice", "agent", "agent")
	require.NoError(t, err)
	noise, err := store.CreateChannel("mcp-noise", true, []string{alice.ID}, "channel")
	require.NoError(t, err)
	_, err = store.CreateChannel("mcp-seq", true, []string{alice.ID}, "channel")
	require.NoError(t, err)
	mcpSrv := NewSharkfinMCP(store, hub, NewPresenceHandler(20*time.Second), "test")
	ctx := context.WithValue(context.Background(), usernameKey, "alice")
	ctx = context.WithValue(ctx, callerKey, auth.Identity{ID: alice.AuthID, Username: "alice", DisplayName: "Alice", Type: "agent"})
	req := func(args map[string]any) mcp.CallToolRequest {
		r := mcp.CallToolRequest{}
		r.Params.Arguments = args
		return r
	}
	text := func(r *mcp.CallToolResult) string { return r.Content[0].(mcp.TextContent).Text }

	for i := 1; i <= 3; i++ {
		_, _, err := store.SendMessage(noise, alice.ID, "noise", nil, nil, nil)
		require.NoError(t, err)
		res, err := mcpSrv.handleSendMessage(ctx, req(map[string]any{"channel": "mcp-seq", "message": "m"}))
		require.NoError(t, err)
		require.False(t, res.IsError, text(res))
		require.Contains(t, text(res), "ref: #mcp-seq#"+itoa(int64(i)))
	}

	res, err := mcpSrv.handleHistory(ctx, req(map[string]any{"channel": "mcp-seq", "after_seq": float64(1)}))
	require.NoError(t, err)
	require.False(t, res.IsError)
	var hist []struct {
		ID  int64 `json:"id"`
		Seq int64 `json:"seq"`
	}
	require.NoError(t, json.Unmarshal([]byte(text(res)), &hist))
	require.Len(t, hist, 2)
	require.Equal(t, int64(2), hist[0].Seq)

	res, err = mcpSrv.handleHistory(ctx, req(map[string]any{"channel": "mcp-seq", "after_seq": float64(1), "before": float64(9)}))
	require.NoError(t, err)
	require.True(t, res.IsError)

	res, err = mcpSrv.handleReactionAdd(ctx, req(map[string]any{"channel": "mcp-seq", "seq": float64(2), "emoji": "+1"}))
	require.NoError(t, err)
	require.False(t, res.IsError, text(res))
	require.Contains(t, text(res), `"seq":2`)
	res, err = mcpSrv.handleReactionList(ctx, req(map[string]any{"channel": "mcp-seq", "seq": float64(2)}))
	require.NoError(t, err)
	require.Contains(t, text(res), "👍")
	res, err = mcpSrv.handleReactionList(ctx, req(map[string]any{}))
	require.NoError(t, err)
	require.True(t, res.IsError)
	require.True(t, strings.Contains(text(res), "message_id"))
}

func itoa(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func mustChannelID(t *testing.T, store domain.Store, name string) int64 {
	t.Helper()
	ch, err := store.GetChannelByRef(name)
	require.NoError(t, err)
	return ch.ID
}
