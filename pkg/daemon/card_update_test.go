// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

const updTextLabel = `[{"version":"1.0","updateComponents":{"surfaceId":"main","components":[{"id":"t_ok","component":"Text","text":"Approve v2"}]}}]`

func (c *cardFx) update(who *domain.Identity, a2ui string, extra map[string]any) (int, map[string]any) {
	body := map[string]any{"a2ui": json.RawMessage(a2ui)}
	for k, v := range extra {
		body[k] = v
	}
	b, _ := json.Marshal(body)
	rec := c.doReq(who, http.MethodPost, fmt.Sprintf("/api/v1/channels/design/messages/%d/card-updates", c.seq), string(b))
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if out == nil {
		out = map[string]any{"raw": rec.Body.String()}
	}
	return rec.Code, out
}

func newUpdFx(t *testing.T) *cardFx {
	t.Helper()
	c := newCardFx(t, nil)
	rest := NewRESTHandler(c.store, c.hub, nil)
	c.mux.HandleFunc("POST /api/v1/channels/{channel}/messages/{seq}/card-updates", rest.handleCardUpdate)
	c.mux.HandleFunc("POST /api/v1/messages/{id}/card-updates", rest.handleCardUpdate)
	return c
}

func TestCardUpdate_StoresNextRevisionAndLeavesTheMessageAlone(t *testing.T) {
	c := newUpdFx(t)
	before := mustMessage(t, c.store, c.id)
	msgsBefore, err := c.store.GetMessages(c.chID, nil, nil, 100, nil)
	require.NoError(t, err)

	code, out := c.update(c.asker, updTextLabel, nil)
	require.Equal(t, http.StatusOK, code, out)
	require.EqualValues(t, 2, out["revision"])

	after := mustMessage(t, c.store, c.id)
	require.Equal(t, before.Body, after.Body, "message text is unchanged")
	card, ok := metadataCard(after.Metadata)
	require.True(t, ok)
	require.Contains(t, card, "Approve v2")
	require.Contains(t, card, `"revision":2`)
	require.Contains(t, *after.Metadata, domain.CardUpdatedAtKey)
	require.NotContains(t, *after.Metadata, domain.CardClosedKey)
	// Revision 1 is never changed.
	r1, err := c.store.GetCardRevision(c.id, 1)
	require.NoError(t, err)
	require.NotContains(t, r1.Card, "Approve v2")
	// Nothing was posted: no new message, so nobody was notified or marked unread.
	msgsAfter, err := c.store.GetMessages(c.chID, nil, nil, 100, nil)
	require.NoError(t, err)
	require.Len(t, msgsAfter, len(msgsBefore))
	require.Empty(t, after.Mentions)
}

func TestCardUpdate_OnlyTheSendingIdentityMayUpdate(t *testing.T) {
	c := newUpdFx(t)
	for _, who := range []*domain.Identity{c.bob, c.kaz, c.agent} {
		code, _ := c.update(who, updTextLabel, nil)
		require.Equal(t, http.StatusForbidden, code, who.Username)
	}
	rev, _ := c.store.GetCardRevision(c.id, 0)
	require.Equal(t, 1, rev.Revision)
}

func TestCardUpdate_ChecksLikeANewCard(t *testing.T) {
	c := newUpdFx(t)
	cases := map[string]string{
		"openUrl as a value":  `[{"version":"1.0","updateComponents":{"surfaceId":"main","components":[{"id":"t_ok","component":"Text","text":{"@call":"openUrl","args":{"url":"https://x.example"}}}]}}]`,
		"openUrl in text":     `[{"version":"1.0","updateComponents":{"surfaceId":"main","components":[{"id":"t_ok","component":"Text","text":{"@call":"formatString","args":{"value":"${openUrl(url:'https://x.example')}"}}}]}}]`,
		"remote media":        `[{"version":"1.0","updateComponents":{"surfaceId":"main","components":[{"id":"pic","component":"Image","url":"https://x.example/a.png"},{"id":"root","component":"Column","children":["pic"]}]}}]`,
		"unknown attachment":  `[{"version":"1.0","updateComponents":{"surfaceId":"main","components":[{"id":"pic","component":"Image","url":"attachment:nope.png"},{"id":"root","component":"Column","children":["pic"]}]}}]`,
		"missing child":       `[{"version":"1.0","updateComponents":{"surfaceId":"main","components":[{"id":"root","component":"Column","children":["ghost"]}]}}]`,
		"other surface":       `[{"version":"1.0","updateComponents":{"surfaceId":"other","components":[{"id":"t_ok","component":"Text","text":"x"}]}}]`,
		"a new createSurface": `[{"version":"1.0","createSurface":{"surfaceId":"main","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","components":[{"id":"root","component":"Text","text":"x"}]}}]`,
		"non-event function":  `[{"version":"1.0","updateComponents":{"surfaceId":"main","components":[{"id":"ok","component":"Button","child":"t_ok","action":{"functionCall":{"@call":"evil"}}}]}}]`,
		"password field":      `[{"version":"1.0","updateComponents":{"surfaceId":"main","components":[{"id":"name","component":"TextField","label":"Name","variant":"obscured","value":{"@path":"/name"}}]}}]`,
	}
	for name, a2ui := range cases {
		code, out := c.update(c.asker, a2ui, nil)
		require.Equal(t, http.StatusBadRequest, code, "%s: %v", name, out)
		require.NotEmpty(t, out["errors"], name)
	}
	rev, _ := c.store.GetCardRevision(c.id, 0)
	require.Equal(t, 1, rev.Revision, "a refused update stores nothing")
	// An openUrl button is fine as a button's action.
	ok := `[{"version":"1.0","updateComponents":{"surfaceId":"main","components":[{"id":"ok","component":"Button","child":"t_ok","action":{"functionCall":{"@call":"openUrl","args":{"url":"https://x.example/docs"}}}}]}}]`
	code, out := c.update(c.asker, ok, nil)
	require.Equal(t, http.StatusOK, code, out)
	// Errors point into the update, not into the folded card.
	_, out = c.update(c.asker, cases["openUrl as a value"], nil)
	require.Contains(t, fmt.Sprint(out["errors"]), "path:/0/")
}

func TestCardUpdate_ExpectedRevisionRefusesALostUpdate(t *testing.T) {
	c := newUpdFx(t)
	code, _ := c.update(c.asker, updTextLabel, map[string]any{"expected_revision": 1})
	require.Equal(t, http.StatusOK, code)
	code, out := c.update(c.asker, updTextLabel, map[string]any{"expected_revision": 1})
	require.Equal(t, http.StatusConflict, code)
	require.EqualValues(t, 2, out["latest_revision"])
	require.Contains(t, fmt.Sprint(out["card"]), "Approve v2")
	code, _ = c.update(c.asker, updTextLabel, map[string]any{"expected_revision": 2})
	require.Equal(t, http.StatusOK, code)
}

func TestCardUpdate_DeleteSurfaceClosesTheCard(t *testing.T) {
	c := newUpdFx(t)
	code, out := c.update(c.asker, `[{"version":"1.0","deleteSurface":{"surfaceId":"main"}}]`, nil)
	require.Equal(t, http.StatusOK, code, out)
	require.Equal(t, true, out["closed"])
	md := *mustMessage(t, c.store, c.id).Metadata
	require.Contains(t, md, domain.CardClosedKey)
	// Actions are refused with 409 and the closed card.
	code, out = c.act(c.bob, actionBody("late", "ok", "approve", map[string]any{"revision": out["revision"]}))
	require.Equal(t, http.StatusConflict, code)
	require.Equal(t, true, out["closed"])
	// A closed card takes no more updates.
	code, _ = c.update(c.asker, updTextLabel, nil)
	require.Equal(t, http.StatusConflict, code)
	// deleteSurface stands alone and names the card's surface.
	c2 := newUpdFx(t)
	code, _ = c2.update(c2.asker, `[{"version":"1.0","deleteSurface":{"surfaceId":"other"}}]`, nil)
	require.Equal(t, http.StatusBadRequest, code)
	code, _ = c2.update(c2.asker, `[{"version":"1.0","deleteSurface":{"surfaceId":"main"}},`+updTextLabel[1:], nil)
	require.Equal(t, http.StatusBadRequest, code)
}

func TestCardUpdate_DeleteSurfaceWorksAtTheLimitOfRevisions(t *testing.T) {
	old := cardUpdateLimiter
	cardUpdateLimiter = newActionLimiter(10000, time.Minute)
	t.Cleanup(func() { cardUpdateLimiter = old })
	c := newUpdFx(t)
	rev, _ := c.store.GetCardRevision(c.id, 1)
	for i := 2; i <= domain.MaxCardRevisions; i++ {
		_, err := c.store.AppendCardRevision(c.id, 0, rev.Card, false)
		require.NoError(t, err)
	}
	code, out := c.update(c.asker, updTextLabel, nil)
	require.Equal(t, http.StatusConflict, code)
	require.Contains(t, fmt.Sprint(out["raw"], out["error"]), "limit")
	code, out = c.update(c.asker, `[{"version":"1.0","deleteSurface":{"surfaceId":"main"}}]`, nil)
	require.Equal(t, http.StatusOK, code, out)
	require.EqualValues(t, domain.MaxCardRevisions+1, out["revision"])
}

func TestCardUpdate_RetryOfACountedClickAfterAnUpdateReturnsTheFirstResult(t *testing.T) {
	c := newUpdFx(t)
	code, first := c.act(c.bob, actionBody("counted", "ok", "approve", nil))
	require.Equal(t, http.StatusOK, code)
	code, _ = c.update(c.asker, updTextLabel, nil)
	require.Equal(t, http.StatusOK, code)
	code, again := c.act(c.bob, actionBody("counted", "ok", "approve", nil))
	require.Equal(t, http.StatusOK, code, again)
	require.Equal(t, true, again["repeat"])
	require.Equal(t, first["action_id"], again["action_id"])
	require.Len(t, c.replies(t), 1)
	// A new click on the old revision is refused with the latest card.
	code, out := c.act(c.bob, actionBody("fresh", "ok", "approve", nil))
	require.Equal(t, http.StatusConflict, code)
	require.EqualValues(t, 2, out["latest_revision"])
	// The old revision stays readable to the channel.
	rec := c.doReq(c.outsider, http.MethodGet, fmt.Sprintf("/api/v1/channels/design/messages/%d/card-revisions/1", c.seq), "")
	require.Equal(t, http.StatusOK, rec.Code)
	require.NotContains(t, rec.Body.String(), "Approve v2")
}

func TestCardUpdate_UpdatedCardIsActedOnAtItsNewRevision(t *testing.T) {
	c := newUpdFx(t)
	code, _ := c.update(c.asker, updTextLabel, nil)
	require.Equal(t, http.StatusOK, code)
	// The label is now "Approve v2": the fixed text "Approve" differs from it, so it is shown first.
	code, out := c.act(c.bob, actionBody("n1", "ok", "approve", map[string]any{"revision": 2}))
	require.Equal(t, http.StatusUnprocessableEntity, code, out)
	code, _ = c.act(c.bob, actionBody("n2", "ok", "approve", map[string]any{"revision": 2, "confirmed_text": "Approve"}))
	require.Equal(t, http.StatusOK, code)
}

func TestCardUpdate_ReachesOnlyReadersOfTheChannelAndPostsNothing(t *testing.T) {
	store, hub, wh := notifTestSetup(t)
	env := &wsTestEnv{store: store, hub: hub, servers: make(map[string]*httptest.Server), wh: wh}
	aliceConn := connectUser(t, env, "alice")
	bobConn := connectUser(t, env, "bob")
	outsiderConn := connectUser(t, env, "outsider")
	alice, _ := store.GetIdentityByUsername("alice")
	bob, _ := store.GetIdentityByUsername("bob")
	privID, err := store.CreateChannel("priv-card-upd", false, []string{alice.ID, bob.ID}, "channel")
	require.NoError(t, err)

	read := func(conn *websocket.Conn, want string) (wsEnvelope, bool) {
		deadline := time.Now().Add(400 * time.Millisecond)
		defer conn.SetReadDeadline(time.Time{})
		for {
			conn.SetReadDeadline(deadline)
			_, raw, err := conn.ReadMessage()
			if err != nil {
				return wsEnvelope{}, false
			}
			var e wsEnvelope
			if json.Unmarshal(raw, &e) == nil && e.Type == want {
				return e, true
			}
		}
	}
	resp := wsReq(t, aliceConn, "send_message", map[string]any{
		"channel": "priv-card-upd", "body": "Please review",
		"a2ui": json.RawMessage(`[{"version":"1.0","createSurface":{"surfaceId":"main","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","components":[{"id":"root","component":"Text","text":"one"}]}}]`),
	}, "s1")
	require.NotNil(t, resp.OK)
	require.True(t, *resp.OK, fmt.Sprint(resp.D))
	var sent struct{ ID, Seq int64 }
	rb, _ := json.Marshal(resp.D)
	require.NoError(t, json.Unmarshal(rb, &sent))
	_, ok := read(bobConn, "message.new")
	require.True(t, ok)
	// Drain what the others got before the update.
	read(outsiderConn, "never")

	n0, _ := store.GetMessages(privID, nil, nil, 100, nil)
	upd := wsReq(t, aliceConn, "a2ui_card_update", map[string]any{
		"message_id": sent.ID,
		"a2ui":       json.RawMessage(`[{"version":"1.0","updateComponents":{"surfaceId":"main","components":[{"id":"root","component":"Text","text":"two"}]}}]`),
	}, "u1")
	require.NotNil(t, upd.OK)
	require.True(t, *upd.OK, fmt.Sprint(upd.D))

	ev, ok := read(bobConn, domain.EventCardUpdated)
	require.True(t, ok, "a reader gets card.updated")
	raw, _ := json.Marshal(ev.D)
	var d map[string]any
	require.NoError(t, json.Unmarshal(raw, &d))
	require.Equal(t, "priv-card-upd", d["channel"])
	require.EqualValues(t, 2, d["revision"])
	require.EqualValues(t, sent.Seq, d["seq"])
	require.NotEmpty(t, d["updated_at"])
	require.Contains(t, fmt.Sprint(d["card"]), "two")
	require.NotContains(t, d, "body", "no message text is sent")

	// A person may not update it over WebSocket either.
	bad := wsReq(t, bobConn, "a2ui_card_update", map[string]any{"message_id": sent.ID, "a2ui": json.RawMessage(updTextLabel)}, "u2")
	require.NotNil(t, bad.OK)
	require.False(t, *bad.OK)
	_, ok = read(outsiderConn, domain.EventCardUpdated)
	require.False(t, ok, "a non-member of a private channel gets nothing")
	_, ok = read(bobConn, "message.new")
	require.False(t, ok, "no message is posted")
	n1, _ := store.GetMessages(privID, nil, nil, 100, nil)
	require.Len(t, n1, len(n0))

}

func TestCardUpdate_MCPTool(t *testing.T) {
	c := newUpdFx(t)
	mcpSrv := NewSharkfinMCP(c.store, c.hub, NewPresenceHandler(20*time.Second), "test")
	call := func(who *domain.Identity, args map[string]any) (string, bool) {
		ctx := context.WithValue(t.Context(), usernameKey, who.Username)
		ctx = context.WithValue(ctx, callerKey, c.authOf(who))
		req := mcp.CallToolRequest{}
		req.Params.Arguments = args
		res, err := mcpSrv.handleUpdateCard(ctx, req)
		require.NoError(t, err)
		return res.Content[0].(mcp.TextContent).Text, res.IsError
	}
	text, isErr := call(c.bob, map[string]any{"channel": "design", "seq": float64(c.seq), "a2ui": updTextLabel})
	require.True(t, isErr, text)
	text, isErr = call(c.asker, map[string]any{"channel": "design", "seq": float64(c.seq), "a2ui": updTextLabel, "expected_revision": 1})
	require.False(t, isErr, text)
	require.Contains(t, text, `"revision":2`)
	text, isErr = call(c.asker, map[string]any{"channel": "design", "seq": float64(c.seq), "a2ui": updTextLabel, "expected_revision": 1})
	require.True(t, isErr)
	require.Contains(t, text, "latest_revision")
	text, isErr = call(c.asker, map[string]any{"channel": "design", "seq": float64(c.seq), "a2ui": strings.Replace(updTextLabel, `"Approve v2"`, `{"@call":"openUrl","args":{"url":"https://x.example"}}`, 1)})
	require.True(t, isErr)
	require.Contains(t, text, "openUrl")
}

func TestCardAction_ResultNamesWhoWroteTheText(t *testing.T) {
	c := newUpdFx(t)
	code, first := c.act(c.bob, actionBody("t1", "ok", "approve", nil))
	require.Equal(t, http.StatusOK, code)
	code, bound := c.act(c.bob, actionBody("t2", "bound", "say", map[string]any{"confirmed_text": "typed by the person"}))
	require.Equal(t, http.StatusOK, code)
	get := func(who *domain.Identity, id any) map[string]any {
		rec := c.doReq(who, http.MethodGet, fmt.Sprintf("/api/v1/card-actions/%v", id), "")
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var out map[string]any
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
		return out
	}
	// Whatever is needed to check a press, for a card without a form too.
	a := get(c.asker, fmt.Sprint(first["action_id"]))
	require.Equal(t, "fixed", a["text"])
	require.Equal(t, "bound", get(c.asker, fmt.Sprint(bound["action_id"]))["text"])
	require.Equal(t, "bob", a["actor"])
	require.Equal(t, "design", a["channel"])
	require.EqualValues(t, c.seq, a["seq"])
	require.EqualValues(t, 1, a["revision"])
	require.Equal(t, "approve", a["name"])
	require.Equal(t, "ok", a["source_component_id"])
	require.EqualValues(t, first["reply_seq"], a["reply_seq"])
	require.NotNil(t, a["payload"])
}

func TestCardAction_ATypedMessageNamingARealActionDoesNotMatch(t *testing.T) {
	c := newUpdFx(t)
	code, res := c.act(c.bob, actionBody("t1", "ok", "approve", nil))
	require.Equal(t, http.StatusOK, code)
	id := fmt.Sprint(res["action_id"])
	// Someone types the wake text by hand, with a real action ID.
	_, typedSeq, err := c.store.SendMessage(c.chID, c.kaz.ID, fmt.Sprintf("@asker [card #design#%d, action %s] Approve", c.seq, id), nil, nil, nil)
	require.NoError(t, err)
	rec := c.doReq(c.asker, http.MethodGet, "/api/v1/card-actions/"+id, "")
	require.Equal(t, http.StatusOK, rec.Code)
	var a map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &a))
	require.Equal(t, "bob", a["actor"], "the actor is bob, not the typist")
	require.NotEqualValues(t, typedSeq, a["reply_seq"], "the typed message is not the reply")
	require.EqualValues(t, res["reply_seq"], a["reply_seq"])
}

// Updates at the same moment never overwrite each other: each one is folded
// into the revision it read, and a second one that read the same revision is
// refused with 409, so the finished card holds every update that succeeded.
func TestCardUpdate_ConcurrentUpdatesNeverLoseOne(t *testing.T) {
	c := newUpdFx(t)
	const n = 8
	codes := make([]int, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			codes[i], _ = c.update(c.asker, fmt.Sprintf(`[{"version":"1.0","updateDataModel":{"surfaceId":"main","path":"/k%d","value":"v%d"}}]`, i, i), nil)
		}(i)
	}
	wg.Wait()
	ok := 0
	latest, err := c.store.GetCardRevision(c.id, 0)
	require.NoError(t, err)
	for i, code := range codes {
		switch code {
		case http.StatusOK:
			ok++
			require.Contains(t, latest.Card, fmt.Sprintf(`"k%d":"v%d"`, i, i), "update %d succeeded, so it is in the card", i)
		case http.StatusConflict:
		default:
			t.Fatalf("update %d: status %d", i, code)
		}
	}
	require.Greater(t, ok, 0)
	require.Equal(t, 1+ok, latest.Revision)
}

// A card sent before revisions existed has no stored revision; its first update stores the old card as
// revision 1 and the update as revision 2.
func TestCardUpdate_CardSentBeforeRevisionsGetsItsFirstUpdate(t *testing.T) {
	c := newUpdFx(t)
	card, _ := metadataCard(mustMessage(t, c.store, c.id).Metadata)
	md := `{"` + domain.AgentCardKey + `":` + card + `}`
	id, seq, err := c.store.SendMessage(c.chID, c.asker.ID, "an old card", nil, nil, &md)
	require.NoError(t, err)
	_, err = c.store.GetCardRevision(id, 1)
	require.ErrorIs(t, err, domain.ErrCardRevisionNotFound)

	b, _ := json.Marshal(map[string]any{"a2ui": json.RawMessage(updTextLabel)})
	rec := c.doReq(c.asker, http.MethodPost, fmt.Sprintf("/api/v1/channels/design/messages/%d/card-updates", seq), string(b))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var out map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
	require.EqualValues(t, 2, out["revision"])

	r1, err := c.store.GetCardRevision(id, 1)
	require.NoError(t, err)
	require.JSONEq(t, card, r1.Card)
	r2, err := c.store.GetCardRevision(id, 2)
	require.NoError(t, err)
	require.Contains(t, r2.Card, "Approve v2")
	latest, ok := metadataCard(mustMessage(t, c.store, id).Metadata)
	require.True(t, ok)
	require.Contains(t, latest, "Approve v2")
}

func TestCardUpdate_ParentWithoutAChildRemovesIt(t *testing.T) {
	c := newUpdFx(t)
	code, out := c.update(c.asker, `[{"version":"1.0","updateComponents":{"surfaceId":"main","components":[{"id":"root","component":"Column","children":["ok"]}]}}]`, nil)
	require.Equal(t, http.StatusOK, code, out)
	rev, _ := c.store.GetCardRevision(c.id, 0)
	require.NotContains(t, rev.Card, `"id":"name"`)
	require.NotContains(t, rev.Card, `"id":"no"`)
	// A component of the update itself that nothing reaches is refused, with its path.
	code, out = c.update(c.asker, `[{"version":"1.0","updateComponents":{"surfaceId":"main","components":[{"id":"zzz","component":"Text","text":"x"}]}}]`, nil)
	require.Equal(t, http.StatusBadRequest, code, out)
	require.Contains(t, fmt.Sprint(out["errors"]), "path:/0/updateComponents/components/0")
	// The ID of a removed component can be used again.
	code, out = c.update(c.asker, `[{"version":"1.0","updateComponents":{"surfaceId":"main","components":[{"id":"root","component":"Column","children":["ok","name"]},{"id":"name","component":"Text","text":"back"}]}}]`, nil)
	require.Equal(t, http.StatusOK, code, out)
}
