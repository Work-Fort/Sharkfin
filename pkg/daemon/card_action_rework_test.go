// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/log"
	"github.com/gorilla/websocket"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra"
)

// --- --for names a user that exists ---

func TestCardFor_UnknownUserRefusedOnRESTWebSocketAndMCP(t *testing.T) {
	c := newCardFx(t, nil)
	// REST.
	b, _ := json.Marshal(map[string]any{"body": "x", "a2ui": json.RawMessage(formCard), "for": []string{"kazw", "nobody-here"}})
	rec := c.doReq(c.asker, http.MethodPost, "/api/v1/channels/design/messages", string(b))
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), "nobody-here")
	// A known user, with and without the @, is accepted.
	b, _ = json.Marshal(map[string]any{"body": "x", "a2ui": json.RawMessage(formCard), "for": []string{"@kazw"}})
	require.Equal(t, http.StatusCreated, c.doReq(c.asker, http.MethodPost, "/api/v1/channels/design/messages", string(b)).Code)

	// WebSocket.
	wh := NewWSHandler(c.store, c.hub, NewPresenceHandler(20*time.Second), 20*time.Second, "test")
	raw, _ := json.Marshal(map[string]any{"channel": "design", "body": "x", "a2ui": json.RawMessage(formCard), "for": []string{"nobody-here"}})
	out := make(chan []byte, 4)
	wh.handleWSSendMessage(out, "r1", raw, c.authOf(c.asker), "asker", "agent", c.asker.ID)
	require.Contains(t, string(<-out), "nobody-here")

	// MCP.
	mcpSrv := NewSharkfinMCP(c.store, c.hub, NewPresenceHandler(20*time.Second), "test")
	ctx := context.WithValue(t.Context(), usernameKey, "asker")
	ctx = context.WithValue(ctx, callerKey, c.authOf(c.asker))
	req := mcp.CallToolRequest{}
	req.Params.Arguments = map[string]any{"channel": "design", "message": "x", "a2ui": formCard, "for": []any{"nobody-here"}}
	res, err := mcpSrv.handleSendMessage(ctx, req)
	require.NoError(t, err)
	require.True(t, res.IsError)
	require.Contains(t, res.Content[0].(mcp.TextContent).Text, "nobody-here")
}

// --- who can read the input is saved with the card ---

func TestCardReaders_StampedWhenSent(t *testing.T) {
	f := newPromptFixture(t)
	c := &cardFx{promptFixture: f}
	c.send(t, "design", map[string]any{"reply_to": []string{"bob", "asker"}})
	var md map[string]json.RawMessage
	require.NoError(t, json.Unmarshal([]byte(*mustMessage(t, f.store, c.id).Metadata), &md))
	require.JSONEq(t, `["bob"]`, string(md[domain.CardReadersKey]), "the sender is always a reader and is not listed")
	// A client cannot set it.
	b, _ := json.Marshal(map[string]any{"body": "x", "a2ui": json.RawMessage(formCard), "metadata": map[string]any{domain.CardReadersKey: []string{"outsider"}}})
	rec := f.doReq(f.asker, http.MethodPost, "/api/v1/channels/design/messages", string(b))
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
}

// --- the repeat check inside the store's transaction ---

func TestRecordCardAction_SameClickTwiceDirectlyStoresOneActionAndOneReply(t *testing.T) {
	c := newCardFx(t, nil)
	builds := 0
	in := domain.CardActionInput{
		MessageID: c.id, Revision: 1, ActorID: c.bob.ID, ClickID: "direct", Name: "approve", SourceComponentID: "ok", Payload: `{"a":1}`,
		Build: func(actionID int64) (domain.NewMessage, error) {
			builds++
			return domain.NewMessage{ChannelID: c.chID, IdentityID: c.bob.ID, Body: fmt.Sprintf("reply for action %d", actionID)}, nil
		},
	}
	first, err := c.store.RecordCardAction(in)
	require.NoError(t, err)
	require.False(t, first.Repeat)
	second, err := c.store.RecordCardAction(in)
	require.NoError(t, err)
	require.True(t, second.Repeat)
	require.Equal(t, first.Action.ID, second.Action.ID)
	require.Equal(t, first.Sent.ID, second.Action.ReplyMessageID)
	require.Equal(t, 1, builds, "the reply is built once")
	msgs, err := c.store.GetMessages(c.chID, nil, nil, 100, nil)
	require.NoError(t, err)
	n := 0
	for _, m := range msgs {
		if strings.HasPrefix(m.Body, "reply for action") {
			n++
		}
	}
	require.Equal(t, 1, n, "one reply")
}

// --- an update and a click at the same moment, many times ---

// cardRaceStore lets a test act at two points of a click: when the handler's
// own checks have passed, and while the click's transaction is open.
type cardRaceStore struct {
	domain.Store
	beforeRecord func()
	inRecord     func()
}

func (s *cardRaceStore) RecordCardAction(in domain.CardActionInput) (domain.CardActionResult, error) {
	if s.beforeRecord != nil {
		s.beforeRecord()
	}
	build := in.Build
	in.Build = func(actionID int64) (domain.NewMessage, error) {
		if s.inRecord != nil {
			s.inRecord()
		}
		return build(actionID)
	}
	return s.Store.RecordCardAction(in)
}

func TestCardAction_UpdateAndClickRace_ManyRounds(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) { testUpdateAndClickRace(t, openStatsSQLite(t)) })
	t.Run("postgres", func(t *testing.T) {
		dsn := os.Getenv("SHARKFIN_DB")
		if !strings.HasPrefix(dsn, "postgres") {
			t.Skip("SHARKFIN_DB is not a Postgres DSN")
		}
		store, err := infra.Open(postgresSchema(t, dsn))
		require.NoError(t, err)
		testUpdateAndClickRace(t, store)
	})
}

func testUpdateAndClickRace(t *testing.T, inner domain.Store) {
	t.Cleanup(func() { inner.Close() })
	old := cardActionLimiter
	cardActionLimiter = newActionLimiter(1000, time.Minute)
	t.Cleanup(func() { cardActionLimiter = old })
	store := &cardRaceStore{Store: inner}
	c := newCardFxOn(t, newPromptFixtureOn(t, store, NewHub(domain.NewEventBus())), nil)

	// play sends a card, clicks it and updates it once. arrange sets the
	// store's hooks, which must run update exactly once; updated is closed
	// when the update is done. It returns the status of the click.
	play := func(t *testing.T, click string, arrange func(update func(), updated <-chan struct{})) int {
		t.Helper()
		store.beforeRecord, store.inRecord = nil, nil
		c.send(t, "design", nil)
		rev, err := store.GetCardRevision(c.id, 1)
		require.NoError(t, err)
		updated := make(chan struct{})
		var updErr error
		arrange(func() {
			defer close(updated)
			_, updErr = store.AppendCardRevision(c.id, 1, strings.Replace(rev.Card, "Approve", "Approve v2", 1), false)
		}, updated)
		code, out := c.act(c.bob, actionBody(click, "ok", "approve", nil))
		select {
		case <-updated:
		case <-time.After(30 * time.Second):
			t.Fatalf("%s: the update did not finish (click: %d %v)", click, code, out)
		}
		require.NoError(t, updErr, click)

		latest, err := store.GetCardRevision(c.id, 0)
		require.NoError(t, err)
		require.Equal(t, 2, latest.Revision, click)
		a, err := store.GetCardActionByClick(c.id, c.bob.ID, click)
		switch code {
		case http.StatusOK:
			require.NoError(t, err, click)
			require.Equal(t, 1, a.Revision, "%s: stored on the revision the person saw", click)
			require.NotZero(t, a.ReplyMessageID, click)
		case http.StatusConflict:
			require.ErrorIs(t, err, domain.ErrCardActionNotFound, "%s: a refused click stores nothing", click)
		default:
			t.Fatalf("%s: unexpected status %d: %v", click, code, out)
		}
		return code
	}

	const rounds = 10
	t.Run("click first", func(t *testing.T) {
		for round := range rounds {
			overtook := false
			code := play(t, fmt.Sprintf("click-first-%d", round), func(update func(), updated <-chan struct{}) {
				// The update arrives while the click's transaction is open: it has to wait.
				store.inRecord = func() {
					go update()
					select {
					case <-updated:
						overtook = true
					case <-time.After(10 * time.Millisecond):
					}
				}
			})
			require.False(t, overtook, "round %d: the update finished inside the click's transaction", round)
			require.Equal(t, http.StatusOK, code, "round %d", round)
		}
	})
	t.Run("update first", func(t *testing.T) {
		for round := range rounds {
			// The update lands after the handler saw revision 1 as the latest:
			// only the check in the click's transaction can refuse it.
			code := play(t, fmt.Sprintf("update-first-%d", round), func(update func(), _ <-chan struct{}) {
				store.beforeRecord = update
			})
			require.Equal(t, http.StatusConflict, code, "round %d", round)
		}
	})
	t.Run("same moment", func(t *testing.T) {
		// Either may win; play checks that the result is consistent.
		clickWon := 0
		for round := range rounds {
			if play(t, fmt.Sprintf("race-%d", round), func(update func(), _ <-chan struct{}) {
				store.beforeRecord = func() { go update() }
			}) == http.StatusOK {
				clickWon++
			}
		}
		t.Logf("rounds: %d, click first: %d", rounds, clickWon)
	})
}

// --- the leak test: every output, for a form with a context and data model ---

type logBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuf) Write(p []byte) (int, error) { l.mu.Lock(); defer l.mu.Unlock(); return l.b.Write(p) }
func (l *logBuf) String() string              { l.mu.Lock(); defer l.mu.Unlock(); return l.b.String() }

func TestCardAction_LeakTest_EveryOutput(t *testing.T) {
	logs := &logBuf{}
	logger := log.Default()
	prev := logger.GetLevel()
	logger.SetOutput(logs)
	logger.SetLevel(log.DebugLevel)
	t.Cleanup(func() { logger.SetOutput(io.Discard); logger.SetLevel(prev) })
	old := cardActionLimiter
	cardActionLimiter = newActionLimiter(1000, time.Minute)
	t.Cleanup(func() { cardActionLimiter = old })

	c := newCardFx(t, nil)
	hooks := newHookRecorder(t)
	_, err := c.store.RegisterWebhook(c.svcAcct.ID, hooks.srv.URL, "")
	require.NoError(t, err)
	sub := NewWebhookSubscriber(c.hub.bus, c.store)
	t.Cleanup(sub.Close)

	// Notification stream, as the agent that gets the replies and as a third member.
	wh := NewWSHandler(c.store, c.hub, NewPresenceHandler(20*time.Second), 20*time.Second, "test")
	dial := func(who *domain.Identity) *websocket.Conn {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			wh.handleNotificationSubscribe(w, r.WithContext(auth.ContextWithIdentity(r.Context(), c.authOf(who))))
		}))
		t.Cleanup(srv.Close)
		conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"?since=0", nil)
		require.NoError(t, err)
		t.Cleanup(func() { conn.Close() })
		return conn
	}
	conns := map[string]*websocket.Conn{"asker": dial(c.asker), "bob": dial(c.bob), "agent": dial(c.agent)}

	secret := secretInput
	// Success.
	code, out := c.act(c.bob, actionBody("lk1", "ok", "approve", nil))
	require.Equal(t, http.StatusOK, code)
	// Refused: 422 (text must be confirmed), 413 (too big), 409 (old revision).
	code422, body422 := c.actRaw(c.bob, actionBody("lk2", "no", "decline", nil))
	require.Equal(t, http.StatusUnprocessableEntity, code422)
	big := actionBody("lk3", "ok", "approve", nil)
	big["dataModel"] = map[string]any{"name": secret, "x": strings.Repeat("a", domain.MaxCardActionPayloadBytes)}
	code413, body413 := c.actRaw(c.bob, big)
	require.Equal(t, http.StatusRequestEntityTooLarge, code413)
	// A malformed one.
	code400, body400 := c.actRaw(c.bob, actionBody("lk5", "nope", "approve", nil))
	require.Equal(t, http.StatusBadRequest, code400)
	rev, _ := c.store.GetCardRevision(c.id, 1)
	_, err = c.store.AppendCardRevision(c.id, 1, rev.Card, false)
	require.NoError(t, err)
	code409, body409 := c.actRaw(c.bob, actionBody("lk4", "ok", "approve", nil))
	require.Equal(t, http.StatusConflict, code409)
	for name, body := range map[string]string{"422": body422, "413": body413, "409": body409, "400": body400, "200": fmt.Sprint(out)} {
		require.NotContains(t, body, secret, "response of the %s", name)
	}

	// History (REST) for a third member, an admin and the sender; MCP history.
	require.NoError(t, c.store.SetUserRole("kazw", "admin"))
	for _, who := range []*domain.Identity{c.kaz, c.asker, c.bob, c.agent} {
		rec := c.doReq(who, http.MethodGet, "/api/v1/channels/design/messages?limit=100", "")
		require.NotContains(t, rec.Body.String(), secret, "REST history for %s", who.Username)
		rec = c.doReq(who, http.MethodGet, fmt.Sprintf("/api/v1/channels/design/messages/%d", c.seq), "")
		require.NotContains(t, rec.Body.String(), secret, "one message for %s", who.Username)
	}
	mcpSrv := NewSharkfinMCP(c.store, c.hub, NewPresenceHandler(20*time.Second), "test")
	ctx := context.WithValue(t.Context(), usernameKey, "kazw")
	ctx = context.WithValue(ctx, callerKey, c.authOf(c.kaz))
	req := mcp.CallToolRequest{}
	req.Params.Arguments = map[string]any{"channel": "design", "limit": 100}
	res, err := mcpSrv.handleHistory(ctx, req)
	require.NoError(t, err)
	require.NotContains(t, res.Content[0].(mcp.TextContent).Text, secret)

	// What any search or export would read: every stored message, body and metadata.
	msgs, err := c.store.GetMessages(c.chID, nil, nil, 1000, nil)
	require.NoError(t, err)
	for _, m := range msgs {
		raw, _ := json.Marshal(m)
		require.NotContains(t, string(raw), secret, "stored message %d", m.ID)
	}

	// Webhook: everything the receiver was sent.
	require.Eventually(t, func() bool { return len(hooks.events("message.new")) >= 1 }, 2*time.Second, 20*time.Millisecond)
	hooks.mu.Lock()
	for _, b := range hooks.bodies {
		require.NotContains(t, string(b), secret, "webhook body")
	}
	hooks.mu.Unlock()

	// Notification stream: replay plus live frames, until quiet.
	for who, conn := range conns {
		for {
			conn.SetReadDeadline(time.Now().Add(400 * time.Millisecond))
			_, frame, err := conn.ReadMessage()
			if err != nil {
				break
			}
			require.NotContains(t, string(frame), secret, "notification frame for %s", who)
		}
	}
	// The log, with debug on.
	time.Sleep(50 * time.Millisecond)
	require.NotContains(t, logs.String(), secret, "log")
}

func (c *cardFx) actRaw(who *domain.Identity, body map[string]any) (int, string) {
	b, _ := json.Marshal(body)
	rec := c.doReq(who, http.MethodPost, fmt.Sprintf("/api/v1/channels/design/messages/%d/card-actions", c.seq), string(b))
	return rec.Code, rec.Body.String()
}

// The wake stream, for a form with a context and a data model, also when the action is refused.
func TestCardAction_LeakTest_WakeStream(t *testing.T) {
	env := newWakeEnv(t, "")
	sub := env.subscribe("flow")
	card, _ := json.Marshal(map[string]any{"body": "Please approve", "a2ui": json.RawMessage(formCard), "reply_to": []string{"offline"}})
	post := func(user, path string, body []byte) (int, string) {
		req, _ := http.NewRequest(http.MethodPost, env.srv.URL+path, bytes.NewReader(body))
		req.Header.Set("X-Test-User", user)
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	code, out := post("worker", "/api/v1/channels/team/messages", card)
	require.Equal(t, http.StatusCreated, code, out)
	var sent struct{ Seq int64 }
	require.NoError(t, json.Unmarshal([]byte(out), &sent))
	act := func(click, source, name string, extra map[string]any) (int, string) {
		b, _ := json.Marshal(actionBody(click, source, name, extra))
		return post("kazw", fmt.Sprintf("/api/v1/channels/team/messages/%d/card-actions", sent.Seq), b)
	}
	code, out = act("w1", "ok", "approve", nil)
	require.Equal(t, http.StatusOK, code, out)
	code, out = act("w2", "no", "decline", nil)
	require.Equal(t, http.StatusUnprocessableEntity, code, out)
	require.NotContains(t, out, secretInput)

	evs := env.expectNext(sub, "offline")
	require.Len(t, evs, 1, "only the reply wakes the handle")
	for _, ev := range evs {
		raw, _ := json.Marshal(ev)
		require.NotContains(t, string(raw), secretInput)
	}
	close := time.After(300 * time.Millisecond)
	for done := false; !done; {
		select {
		case f := <-sub.frames:
			require.NotContains(t, f, secretInput, "wake frame")
		case <-close:
			done = true
		}
	}
}
