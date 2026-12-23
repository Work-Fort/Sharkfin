// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
)

type sendOptionsEnv struct {
	t      *testing.T
	store  domain.Store
	wh     *WSHandler
	rest   *RESTHandler
	mux    *http.ServeMux
	events domain.Subscription
	users  map[string]*domain.Identity
	eng    int64
}

func newSendOptionsEnv(t *testing.T) *sendOptionsEnv {
	t.Helper()
	store, hub, wh := notifTestSetup(t)
	hub.startedAt = time.Now().Add(-time.Hour) // past the listening grace
	bus := domain.NewEventBus()
	hub.bus = bus
	e := &sendOptionsEnv{t: t, store: store, wh: wh, users: map[string]*domain.Identity{}}
	e.events = bus.Subscribe(domain.EventMessageNew)
	t.Cleanup(e.events.Close)
	var members []string
	for _, name := range []string{"flow", "kaz", "lead", "outsider"} {
		u, err := store.UpsertIdentity("uuid-"+name, name, name, "user", "user")
		require.NoError(t, err)
		e.users[name] = u
		if name != "outsider" {
			members = append(members, u.ID)
		}
	}
	var err error
	e.eng, err = store.CreateChannel("eng", true, members, "channel")
	require.NoError(t, err)
	_, err = store.CreateChannel("ops", true, members, "channel")
	require.NoError(t, err)
	_, err = store.CreateChannel("secret", false, members, "channel")
	require.NoError(t, err)
	_, _, err = store.ClaimHandle("pylon", e.users["lead"].ID)
	require.NoError(t, err)
	e.rest = NewRESTHandler(store, hub, nil)
	e.mux = http.NewServeMux()
	e.mux.HandleFunc("POST /api/v1/channels/{channel}/messages", e.rest.handleSendMessage)
	return e
}

func (e *sendOptionsEnv) post(user, channel, body string) *httptest.ResponseRecorder {
	u := e.users[user]
	req := httptest.NewRequest(http.MethodPost, "/api/v1/channels/"+channel+"/messages", bytes.NewBufferString(body))
	req = req.WithContext(auth.ContextWithIdentity(req.Context(), auth.Identity{ID: u.AuthID, Username: u.Username, Type: u.Type}))
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, req)
	return rec
}

func (e *sendOptionsEnv) send(status int, channel, body string) map[string]any {
	e.t.Helper()
	rec := e.post("flow", channel, body)
	require.Equal(e.t, status, rec.Code, rec.Body.String())
	var out map[string]any
	require.NoError(e.t, json.Unmarshal(rec.Body.Bytes(), &out))
	return out
}

// next returns the next published message event.
func (e *sendOptionsEnv) next() domain.MessageEvent {
	e.t.Helper()
	select {
	case ev := <-e.events.Events():
		return ev.Payload.(domain.MessageEvent)
	case <-time.After(2 * time.Second):
		e.t.Fatal("no message event")
		return domain.MessageEvent{}
	}
}

func (e *sendOptionsEnv) requireNoEvent() {
	e.t.Helper()
	select {
	case ev := <-e.events.Events():
		e.t.Fatalf("unexpected message event: %+v", ev.Payload)
	case <-time.After(50 * time.Millisecond):
	}
}

func (e *sendOptionsEnv) mentionCount(user string) int {
	e.t.Helper()
	counts, err := e.store.GetUnreadCounts(e.users[user].ID)
	require.NoError(e.t, err)
	for _, c := range counts {
		if c.Channel == "eng" {
			return c.MentionCount
		}
	}
	return 0
}

// notified reports whether user, watching at the mentions level, is notified.
func (e *sendOptionsEnv) notified(ev domain.MessageEvent, user string) bool {
	e.t.Helper()
	id := e.users[user].ID
	if user != "outsider" {
		require.NoError(e.t, e.store.SetChannelNotifyLevel(e.eng, id, domain.NotifyMentions))
	}
	return e.wh.classifyNotification(ev, user, id) != nil
}

func TestRESTSend_OmittedOptionsParseBody(t *testing.T) {
	e := newSendOptionsEnv(t)
	resp := e.send(http.StatusCreated, "eng", `{"body":"hi @kaz and @nobody","metadata":{"a":1}}`)
	require.NotContains(t, resp, "unresolved_mentions")
	require.Equal(t, map[string]any{"a": float64(1)}, resp["metadata"])
	ev := e.next()
	require.Equal(t, []string{"kaz"}, ev.Mentions)
	require.True(t, e.notified(ev, "kaz"))
	require.Equal(t, 1, e.mentionCount("kaz"))

	resp = e.send(http.StatusCreated, "eng", `{"body":"hi @all"}`)
	require.Contains(t, resp, "metadata")
	require.Nil(t, resp["metadata"])
	require.ElementsMatch(t, []string{"kaz", "lead"}, e.next().Mentions)
}

func TestRESTSend_ExplicitMentionsReplaceBody(t *testing.T) {
	e := newSendOptionsEnv(t)

	// Body text mentions everyone; the empty list notifies nobody.
	resp := e.send(http.StatusCreated, "eng", `{"body":"@all @kaz @pylon @outsider","mentions":[]}`)
	ev := e.next()
	require.Empty(t, ev.Mentions)
	require.Empty(t, ev.MentionIdentityIDs)
	require.Empty(t, computeRecipients(ev, e.eng, e.store))
	for _, u := range []string{"kaz", "lead", "outsider"} {
		require.False(t, e.notified(ev, u), u)
		require.Zero(t, e.mentionCount(u), u)
		// Offline replay (sharkfin watch --since) follows the stored list too.
		missed, err := e.store.GetMessagesSince(e.users[u].ID, 0, 10)
		require.NoError(t, err)
		require.Empty(t, missed, u)
	}
	stored, err := e.store.GetMessageByID(int64(resp["id"].(float64)))
	require.NoError(t, err)
	require.True(t, stored.MentionsExplicit)
	require.Empty(t, stored.Mentions)
	e.requireNoEvent() // no unattended warning for @pylon in the body

	// A listed handle reaches its holder, and only its holder.
	resp = e.send(http.StatusCreated, "eng", `{"body":"CI failed, cc @kaz","mentions":["@pylon","ghost","pylon","@ghost"]}`)
	require.Equal(t, []any{"ghost"}, resp["unresolved_mentions"])
	ev = e.next()
	require.Equal(t, []string{"pylon"}, ev.Mentions)
	require.Equal(t, []string{e.users["lead"].ID}, ev.MentionIdentityIDs)
	require.True(t, e.notified(ev, "lead"))
	require.False(t, e.notified(ev, "kaz"))
	require.Equal(t, 1, e.mentionCount("lead"))
	require.Zero(t, e.mentionCount("kaz"))
	e.requireNoEvent() // lead has no watcher, which gets no notice
}

func TestRESTSend_UnattendedWarningFollowsList(t *testing.T) {
	e := newSendOptionsEnv(t)
	_, err := e.store.ReleaseHandle("pylon")
	require.NoError(t, err)

	resp := e.send(http.StatusCreated, "eng", `{"body":"no mention here","mentions":["pylon"]}`)
	require.NotContains(t, resp, "unresolved_mentions", "an unheld handle is known")
	e.next()
	warning := e.next()
	require.Equal(t, handlesBotUsername, warning.From)
	require.Contains(t, warning.Body, "`@pylon` has no holder")

	e.send(http.StatusCreated, "eng", `{"body":"@pylon look","mentions":["kaz"]}`)
	e.next()
	e.requireNoEvent()
}

func TestRESTSend_IdempotencyKey(t *testing.T) {
	e := newSendOptionsEnv(t)
	_, err := e.store.ReleaseHandle("pylon") // so mentioning it gets a notice
	require.NoError(t, err)
	first := e.send(http.StatusCreated, "eng", `{"body":"one","metadata":{"n":1},"mentions":["pylon"],"idempotency_key":"k1"}`)
	require.Equal(t, "one", e.next().Body)
	require.Equal(t, handlesBotUsername, e.next().From)

	// The repeat returns the original and triggers neither broadcast nor warning.
	again := e.send(http.StatusOK, "eng", `{"body":"two","mentions":["kaz","pylon"],"idempotency_key":"k1"}`)
	require.Equal(t, first, again)
	e.requireNoEvent()
	require.Zero(t, e.mentionCount("kaz"))

	require.Equal(t, http.StatusConflict, e.post("flow", "ops", `{"body":"x","idempotency_key":"k1"}`).Code)
	require.Equal(t, http.StatusCreated, e.post("kaz", "ops", `{"body":"x","idempotency_key":"k1"}`).Code)

	// Access checks run before the key is looked up.
	require.Equal(t, http.StatusForbidden, e.post("outsider", "secret", `{"body":"x","idempotency_key":"k1"}`).Code)
	_, err = e.store.SetChannelArchived(e.eng, true, "kaz")
	require.NoError(t, err)
	rec := e.post("flow", "eng", `{"body":"one","idempotency_key":"k1"}`)
	require.Equal(t, http.StatusConflict, rec.Code)
	require.Contains(t, rec.Body.String(), domain.ErrChannelArchived.Error())
}

func TestRESTSend_InvalidOptions(t *testing.T) {
	e := newSendOptionsEnv(t)
	for _, opt := range []string{
		`"idempotency_key":""`,
		`"idempotency_key":"` + strings.Repeat("k", 256) + `"`,
		`"idempotency_key":"a\u0000b"`,
		`"mentions":["all"]`,
		`"mentions":["@ALL"]`,
		`"mentions":["@"]`,
		`"mentions":null`,
		`"mentions":"kaz"`,
	} {
		rec := e.post("flow", "eng", `{"body":"x",`+opt+`}`)
		require.Equal(t, http.StatusBadRequest, rec.Code, opt)
	}
	e.requireNoEvent()
	e.send(http.StatusCreated, "eng", `{"body":"x","idempotency_key":"`+strings.Repeat("k", 255)+`"}`)
}

// The web UI needs the flag on every path it reads messages from, or it would
// fall back to matching names in the body.
func TestExplicitMentionsFlagOnWSWire(t *testing.T) {
	store, hub, wh := notifTestSetup(t)
	env := &wsTestEnv{store: store, hub: hub, servers: make(map[string]*httptest.Server), wh: wh}
	aliceConn := connectUser(t, env, "alice")
	bobConn := connectUser(t, env, "bob")
	alice, err := store.GetIdentityByUsername("alice")
	require.NoError(t, err)
	bob, err := store.GetIdentityByUsername("bob")
	require.NoError(t, err)
	_, err = store.CreateChannel("eng", true, []string{alice.ID, bob.ID}, "channel")
	require.NoError(t, err)

	rest := NewRESTHandler(store, hub, nil)
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/channels/{channel}/messages", rest.handleSendMessage)
	for _, body := range []string{`{"body":"@bob","mentions":[]}`, `{"body":"@bob"}`} {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/channels/eng/messages", strings.NewReader(body))
		req = req.WithContext(auth.ContextWithIdentity(req.Context(), auth.Identity{ID: alice.AuthID, Username: "alice", Type: "user"}))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	}

	check := func(explicit, parsed map[string]any) {
		t.Helper()
		require.Equal(t, true, explicit["mentions_explicit"])
		require.NotContains(t, explicit, "mentions")
		require.NotContains(t, parsed, "mentions_explicit")
		require.Equal(t, []any{"bob"}, parsed["mentions"])
	}
	var live []map[string]any
	for len(live) < 2 {
		if ev := readWSEnvelope(t, bobConn); ev.Type == "message.new" {
			live = append(live, ev.D.(map[string]any))
		}
	}
	check(live[0], live[1])
	for _, r := range []struct {
		conn *websocket.Conn
		typ  string
	}{{aliceConn, "history"}, {bobConn, "unread_messages"}, {bobConn, "feed"}} {
		resp := wsReq(t, r.conn, r.typ, map[string]any{"channel": "eng"}, r.typ)
		require.True(t, *resp.OK, "%v", resp.D)
		msgs := resp.D.(map[string]any)["messages"].([]any)
		require.Len(t, msgs, 2)
		check(msgs[0].(map[string]any), msgs[1].(map[string]any))
	}
	// "Mentions only" keeps the parsed mention and drops the literal one.
	resp := wsReq(t, bobConn, "feed", map[string]any{"mentions_only": true}, "feed-mentions")
	require.True(t, *resp.OK, "%v", resp.D)
	msgs := resp.D.(map[string]any)["messages"].([]any)
	require.Len(t, msgs, 1)
	require.NotContains(t, msgs[0], "mentions_explicit")
}
