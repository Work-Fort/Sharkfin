// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/log"
	"github.com/gorilla/websocket"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/a2uicard"
	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

const (
	fnCatalog = "https://agents.example.com/catalogs/orders.json"
	fnResult  = "ZX-private-result-9921"
)

// lookupCard calls lookupCustomer (a binding) and refresh (a button).
const lookupCard = `[{"version":"1.0","createSurface":{"surfaceId":"main","dataModel":{"q":""},"components":[
{"id":"root","component":"Column","children":["q","out","b"]},
{"id":"q","component":"TextField","label":"Customer","value":{"@path":"/q"}},
{"id":"out","component":"Text","text":{"@call":"lookupCustomer","catalogId":"` + fnCatalog + `","args":{"query":{"@path":"/q"},"limit":5}}},
{"id":"b","component":"Button","child":"t","action":{"functionCall":{"@call":"refresh","catalogId":"` + fnCatalog + `"}}},
{"id":"t","component":"Text","text":"Refresh"}]}}]`

type fnFx struct {
	*cardFx
	t       *testing.T
	wh      *WSHandler
	mu      sync.Mutex
	servers map[string]*httptest.Server
}

func newFnFx(t *testing.T, extra map[string]any) *fnFx {
	t.Helper()
	return newFnFxOn(t, newPromptFixture(t), extra)
}

func newFnFxOn(t *testing.T, f *promptFixture, extra map[string]any) *fnFx {
	t.Helper()
	card := map[string]any{"a2ui": json.RawMessage(lookupCard)}
	for k, v := range extra {
		card[k] = v
	}
	c := newCardFxOn(t, f, card)
	rest := NewRESTHandler(f.store, f.hub, nil)
	f.mux.HandleFunc("POST /api/v1/channels/{channel}/messages/{seq}/card-updates", rest.handleCardUpdate)
	f.mux.HandleFunc("POST /api/v1/channels/{channel}/messages/{seq}/card-function-calls", rest.handleCardFunctionCall)
	f.mux.HandleFunc("POST /api/v1/messages/{id}/card-function-calls", rest.handleCardFunctionCall)
	f.mux.HandleFunc("POST /api/v1/card-function-calls/{call_id}/respond", rest.handleCardFunctionRespond)
	old := cardFunctionLimiter
	cardFunctionLimiter = newActionLimiter(1000, time.Minute)
	t.Cleanup(func() { cardFunctionLimiter = old })
	return &fnFx{cardFx: c, t: t, wh: NewWSHandler(f.store, f.hub, NewPresenceHandler(20*time.Second), 20*time.Second, "test"), servers: map[string]*httptest.Server{}}
}

// dial opens a socket connection as who.
func (c *fnFx) dial(who *domain.Identity) *websocket.Conn {
	c.t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.wh.ServeHTTP(w, r.WithContext(auth.ContextWithIdentity(r.Context(), c.authOf(who))))
	}))
	c.t.Cleanup(srv.Close)
	conn, _, err := websocket.DefaultDialer.Dial(wsURL(srv), nil)
	require.NoError(c.t, err)
	c.t.Cleanup(func() { conn.Close() })
	return conn
}

// handler opens a connection of who that takes card function calls.
func (c *fnFx) handler(who *domain.Identity) *websocket.Conn {
	c.t.Helper()
	conn := c.dial(who)
	env := wsReq(c.t, conn, "card_function_handler", map[string]any{"registered": true}, "reg")
	require.True(c.t, *env.OK, "%v", env.D)
	require.Equal(c.t, map[string]any{"registered": true}, env.D)
	return conn
}

func fnMessage(id, name, catalog, args string) string {
	if args != "" {
		args = `,"args":` + args
	}
	return fmt.Sprintf(`{"version":"1.0","callAgentFunction":{"surfaceId":"main","functionCallId":%q,"callFunction":{"@call":%q,"catalogId":%q%s}}}`, id, name, catalog, args)
}

func lookup(id string) string {
	return fnMessage(id, "lookupCustomer", fnCatalog, `{"query":"`+secretInput+`","limit":5}`)
}

func fnBody(requestID, call string) string {
	return fmt.Sprintf(`{"revision":1,"request_id":%q,"call":%s}`, requestID, call)
}

type fnAnswer struct {
	code int
	body map[string]any
	raw  string
}

func (a fnAnswer) response() map[string]any {
	r, _ := a.body["response"].(map[string]any)
	f, _ := r["agentFunctionResponse"].(map[string]any)
	return f
}

func (a fnAnswer) errorCode() any {
	e, _ := a.response()["error"].(map[string]any)
	return e["code"]
}

func (c *fnFx) bySeq() string {
	return fmt.Sprintf("/api/v1/channels/design/messages/%d/card-function-calls", c.seq)
}
func (c *fnFx) byID() string { return fmt.Sprintf("/api/v1/messages/%d/card-function-calls", c.id) }

func (c *fnFx) post(who *domain.Identity, path, body string) fnAnswer {
	rec := c.doReq(who, http.MethodPost, path, body)
	a := fnAnswer{code: rec.Code, raw: rec.Body.String()}
	_ = json.Unmarshal(rec.Body.Bytes(), &a.body)
	return a
}

// start posts a call that waits, and returns where its answer comes.
func (c *fnFx) start(who *domain.Identity, path, body string) <-chan fnAnswer {
	out := make(chan fnAnswer, 1)
	go func() { out <- c.post(who, path, body) }()
	return out
}

func (c *fnFx) respond(who *domain.Identity, callID, functionCallID, result string) fnAnswer {
	return c.post(who, "/api/v1/card-function-calls/"+callID+"/respond",
		fmt.Sprintf(`{"response":{"version":"1.0","agentFunctionResponse":{"functionCallId":%q,%s}}}`, functionCallID, result))
}

func (c *fnFx) wait(ch <-chan fnAnswer) fnAnswer {
	c.t.Helper()
	select {
	case a := <-ch:
		return a
	case <-time.After(5 * time.Second):
		require.FailNow(c.t, "no answer")
		return fnAnswer{}
	}
}

// nextCall reads the next card.function_call event.
func (c *fnFx) nextCall(conn *websocket.Conn) map[string]any {
	c.t.Helper()
	for {
		if env := readWSEnvelope(c.t, conn); env.Type == cardFunctionEvent {
			return env.D.(map[string]any)
		}
	}
}

// quiet fails if conn gets a frame that match selects. It ends the connection.
func (c *fnFx) quiet(conn *websocket.Conn, match func(raw string) bool) {
	c.t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
	for {
		_, raw, err := conn.ReadMessage()
		if err != nil {
			return
		}
		require.False(c.t, match(string(raw)), "unexpected frame: %s", raw)
	}
}

func isFnEvent(raw string) bool { return strings.Contains(raw, cardFunctionEvent) }

func (c *fnFx) idle() {
	c.t.Helper()
	f := &c.hub.cardFunctions
	f.mu.Lock()
	defer f.mu.Unlock()
	require.Empty(c.t, f.calls)
	require.Empty(c.t, f.waiting)
}

func (c *fnFx) setTimeout(d time.Duration) {
	c.hub.cardFunctions.mu.Lock()
	c.hub.cardFunctions.timeout = d
	c.hub.cardFunctions.mu.Unlock()
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func TestCardFunctionPrivateRoundTrip(t *testing.T) {
	logs := &lockedBuffer{}
	level := log.GetLevel()
	log.SetOutput(logs)
	log.SetLevel(log.DebugLevel)
	t.Cleanup(func() { log.SetOutput(bytes.NewBuffer(nil)); log.SetLevel(level) })

	c := newFnFx(t, nil)
	agent, viewer, other := c.handler(c.asker), c.dial(c.kaz), c.dial(c.bob)
	before, err := c.store.GetMessages(c.chID, nil, nil, 100, nil)
	require.NoError(t, err)

	// Over REST, with a value.
	waiting := c.start(c.kaz, c.bySeq(), fnBody("r1", lookup("fc-1")))
	ev := c.nextCall(agent)
	require.Equal(t, "kazw", ev["actor_username"])
	require.Equal(t, "design", ev["channel"])
	require.EqualValues(t, c.id, ev["message_id"])
	require.EqualValues(t, c.seq, ev["seq"])
	require.EqualValues(t, 1, ev["revision"])
	deadline, err := time.Parse(time.RFC3339Nano, ev["deadline_at"].(string))
	require.NoError(t, err)
	require.Less(t, time.Until(deadline), 30*time.Second, "inside the renderer's limit")
	call, _ := json.Marshal(ev["call"])
	require.JSONEq(t, lookup("fc-1"), string(call))
	require.NotEqual(t, "fc-1", ev["call_id"])
	res := c.respond(c.asker, ev["call_id"].(string), "fc-1", `"value":{"name":"`+fnResult+`","zip":null}`)
	require.Equal(t, http.StatusOK, res.code, res.raw)
	require.Equal(t, map[string]any{"accepted": true}, res.body)
	got := c.wait(waiting)
	require.Equal(t, http.StatusOK, got.code, got.raw)
	require.Equal(t, ev["call_id"], got.body["call_id"])
	require.Equal(t, map[string]any{"functionCallId": "fc-1", "value": map[string]any{"name": fnResult, "zip": nil}}, got.response())
	answer, _ := json.Marshal(got.body["response"])
	require.NoError(t, a2uicard.ValidateAgentMessage(answer))

	// Over the socket, where a function that returns nothing answers null. The
	// connection answers other requests meanwhile.
	raw, _ := json.Marshal(wsRequest{Type: "card_function_call", Ref: "call", D: json.RawMessage(fmt.Sprintf(`{"message_id":%d,"revision":1,"request_id":"r2","call":%s}`, c.id, fnMessage("", "refresh", fnCatalog, "")))})
	require.NoError(t, viewer.WriteMessage(websocket.TextMessage, raw))
	ev = c.nextCall(agent)
	require.Equal(t, "pong", wsReq(t, viewer, "ping", nil, "p").Type)
	env := wsReq(t, agent, "card_function_respond", json.RawMessage(fmt.Sprintf(`{"call_id":%q,"response":{"version":"1.0","agentFunctionResponse":{"functionCallId":"","value":null}}}`, ev["call_id"])), "resp")
	require.Equal(t, map[string]any{"accepted": true}, env.D)
	env = readWSEnvelope(t, viewer)
	require.Equal(t, "call", env.Ref)
	require.True(t, *env.OK)
	void := env.D.(map[string]any)["response"].(map[string]any)["agentFunctionResponse"].(map[string]any)
	value, present := void["value"]
	require.True(t, present, "null is a value")
	require.Nil(t, value)
	require.Equal(t, "", void["functionCallId"])

	// The MCP tool answers too, with the agent's own error.
	waiting = c.start(c.kaz, c.byID(), fnBody("r3", lookup("fc-3")))
	ev = c.nextCall(agent)
	s := NewSharkfinMCP(c.store, c.hub, NewPresenceHandler(20*time.Second), "test")
	tool, err := s.handleRespondCardFunction(context.WithValue(context.WithValue(t.Context(), usernameKey, "asker"), callerKey, c.authOf(c.asker)), mcp.CallToolRequest{Params: mcp.CallToolParams{Arguments: map[string]any{
		"call_id": ev["call_id"], "response": `{"version":"1.0","agentFunctionResponse":{"functionCallId":"fc-3","error":{"code":"CUSTOMER_LOCKED","message":""}}}`,
	}}})
	require.NoError(t, err)
	require.False(t, tool.IsError)
	require.JSONEq(t, `{"accepted":true}`, tool.Content[0].(mcp.TextContent).Text)
	require.Equal(t, "CUSTOMER_LOCKED", c.wait(waiting).errorCode())

	// Private: no post, revision, action or broadcast, and nothing in the logs.
	after, err := c.store.GetMessages(c.chID, nil, nil, 100, nil)
	require.NoError(t, err)
	require.Len(t, after, len(before))
	latest, err := c.store.GetCardRevision(c.id, 0)
	require.NoError(t, err)
	require.Equal(t, 1, latest.Revision)
	require.Empty(t, c.replies(t))
	leak := func(raw string) bool {
		return isFnEvent(raw) || strings.Contains(raw, secretInput) || strings.Contains(raw, fnResult) || strings.Contains(raw, "message.new") || strings.Contains(raw, "card.updated")
	}
	c.quiet(other, leak)
	c.quiet(viewer, leak)
	c.quiet(agent, isFnEvent)
	c.idle()
	require.Contains(t, logs.String(), "ws: connect", "the log is captured")
	require.NotContains(t, logs.String(), secretInput)
	require.NotContains(t, logs.String(), fnResult)
}

func TestCardFunctionWrongSenderOrUndeclared(t *testing.T) {
	c := newFnFx(t, map[string]any{"for": []string{"kazw"}})
	agent, impostor := c.handler(c.asker), c.handler(c.agent)

	// Malformed calls are refused, over REST and on the socket, before they are
	// decoded into a type that would drop what it doesn't know.
	viewer := c.dial(c.kaz)
	good := lookup("fc-1")
	bad := map[string]string{
		"system function":       fnBody("b", fnMessage("a", "@index", fnCatalog, "")),
		"empty function":        fnBody("b", fnMessage("a", "", fnCatalog, "")),
		"empty catalogId":       fnBody("b", fnMessage("a", "lookupCustomer", "", "")),
		"no catalogId":          fnBody("b", strings.Replace(good, `"catalogId":"`+fnCatalog+`",`, "", 1)),
		"args is text":          fnBody("b", fnMessage("a", "lookupCustomer", fnCatalog, `"x"`)),
		"args is null":          fnBody("b", fnMessage("a", "lookupCustomer", fnCatalog, `null`)),
		"no surfaceId":          fnBody("b", strings.Replace(good, `"surfaceId":"main",`, "", 1)),
		"no functionCallId":     fnBody("b", strings.Replace(good, `"functionCallId":"fc-1",`, "", 1)),
		"null functionCallId":   fnBody("b", strings.Replace(good, `"fc-1"`, "null", 1)),
		"other version":         fnBody("b", strings.Replace(good, `"1.0"`, `"0.9"`, 1)),
		"whole form in request": strings.Replace(fnBody("b", good), `{"revision"`, `{"dataModel":{"q":"x"},"revision"`, 1),
		"whole form in message": fnBody("b", strings.Replace(good, `{"version"`, `{"dataModel":{"q":"x"},"version"`, 1)),
		"whole form in call":    fnBody("b", strings.Replace(good, `{"surfaceId"`, `{"dataModel":{"q":"x"},"surfaceId"`, 1)),
		"extra key in function": fnBody("b", strings.Replace(good, `{"@call"`, `{"context":{"q":"x"},"@call"`, 1)),
		"key in other case":     fnBody("b", strings.Replace(good, `"surfaceId"`, `"SurfaceId"`, 1)),
		"no request_id":         fnBody("", good),
		"no revision":           strings.Replace(fnBody("b", good), `"revision":1,`, "", 1),
		"no call":               `{"revision":1,"request_id":"b"}`,
	}
	for name, body := range bad {
		a := c.post(c.kaz, c.bySeq(), body)
		require.Equal(t, http.StatusBadRequest, a.code, "%s: %s", name, a.raw)
		env := wsReq(t, viewer, "card_function_call", json.RawMessage(strings.Replace(body, "{", fmt.Sprintf(`{"message_id":%d,`, c.id), 1)), "bad "+name)
		require.Equal(t, "error", env.Type, name)
		require.False(t, *env.OK, name)
	}

	// Well-formed calls the stored card doesn't make are answered as failed.
	for name, call := range map[string]string{
		"undeclared function": fnMessage("a", "deleteCustomer", fnCatalog, ""),
		"wrong catalog":       fnMessage("a", "lookupCustomer", "https://agents.example.com/other.json", `{"query":"x","limit":5}`),
		"basic function":      fnMessage("a", "openUrl", a2uicard.BasicCatalogID, `{"url":"https://example.com"}`),
		"missing literal":     fnMessage("a", "lookupCustomer", fnCatalog, `{"query":"x"}`),
		"changed literal":     fnMessage("a", "lookupCustomer", fnCatalog, `{"query":"x","limit":5000}`),
		"extra argument":      fnMessage("a", "lookupCustomer", fnCatalog, `{"query":"x","limit":5,"all":true}`),
		"args for none":       fnMessage("a", "refresh", fnCatalog, `{"x":1}`),
		"other surface":       strings.Replace(good, `"main"`, `"side"`, 1),
	} {
		a := c.post(c.kaz, c.bySeq(), fnBody("u "+name, call))
		require.Equal(t, http.StatusOK, a.code, "%s: %s", name, a.raw)
		require.Equal(t, a2uicard.CodeInvalidFunctionCall, a.errorCode(), name)
	}

	// Who may not act on the card may not call.
	require.Equal(t, http.StatusForbidden, c.post(c.bob, c.bySeq(), fnBody("w1", good)).code, "not in the for list")
	require.Equal(t, http.StatusForbidden, c.post(c.outsider, c.bySeq(), fnBody("w2", good)).code, "not a member")

	// Only the sender may respond; others learn nothing about the call.
	waiting := c.start(c.kaz, c.bySeq(), fnBody("ok", good))
	id := c.nextCall(agent)["call_id"].(string)
	unknown := c.respond(c.agent, "no-such-call", "fc-1", `"value":1`)
	for _, who := range []*domain.Identity{c.agent, c.kaz, c.bob, c.outsider} {
		for _, echo := range []string{"fc-1", "wrong"} {
			a := c.respond(who, id, echo, `"value":"forged"`)
			require.Equal(t, unknown, a, who.Username)
			require.Equal(t, map[string]any{"accepted": false}, a.body)
		}
	}
	// A malformed response is refused, and the call keeps waiting.
	for name, r := range map[string]string{
		"both": `"value":null,"error":{"code":"E","message":"m"}`, "neither": `"x":1`, "extra key": `"value":1,"dataModel":{}`,
		"error without code": `"error":{"message":"m"}`, "error is text": `"error":"m"`,
	} {
		require.Equal(t, http.StatusBadRequest, c.respond(c.asker, id, "fc-1", r).code, name)
	}
	require.Equal(t, http.StatusBadRequest, c.respond(c.asker, id, "FC-1", `"value":1`).code, "other functionCallId")
	require.Equal(t, http.StatusBadRequest, c.post(c.asker, "/api/v1/card-function-calls/"+id+"/respond",
		`{"note":"x","response":{"version":"1.0","agentFunctionResponse":{"functionCallId":"fc-1","value":1}}}`).code, "extra field")
	require.Equal(t, map[string]any{"accepted": true}, c.respond(c.asker, id, "fc-1", `"value":0`).body)
	require.EqualValues(t, 0, c.wait(waiting).response()["value"])
	c.quiet(impostor, isFnEvent)
	c.quiet(agent, isFnEvent)
	c.idle()
}

func TestCardFunctionConcurrentViewerIDs(t *testing.T) {
	c := newFnFx(t, nil)
	agent := c.handler(c.asker)
	second := c.handler(c.asker) // the newest one takes the calls

	// Two people and two tabs of one of them, all with the same functionCallId and
	// the same request ID.
	tabs := []*websocket.Conn{c.dial(c.kaz), c.dial(c.kaz)}
	owner := map[string]string{} // call_id -> who
	body := fmt.Sprintf(`{"message_id":%d,"revision":1,"request_id":"same","call":%s}`, c.id, lookup("fc-1"))
	for i, tab := range tabs {
		raw, _ := json.Marshal(wsRequest{Type: "card_function_call", Ref: "call", D: json.RawMessage(body)})
		require.NoError(t, tab.WriteMessage(websocket.TextMessage, raw))
		owner[c.nextCall(second)["call_id"].(string)] = fmt.Sprintf("tab %d", i)
	}
	rest := map[string]<-chan fnAnswer{}
	for _, who := range []*domain.Identity{c.kaz, c.bob} {
		rest[who.Username] = c.start(who, c.bySeq(), fnBody("same", lookup("fc-1")))
		ev := c.nextCall(second)
		require.Equal(t, who.Username, ev["actor_username"])
		owner[ev["call_id"].(string)] = who.Username
	}
	require.Len(t, owner, 4, "every call has its own ID")
	for id, who := range owner {
		require.Equal(t, map[string]any{"accepted": true}, c.respond(c.asker, id, "fc-1", `"value":"for `+who+`"`).body)
	}
	for i, tab := range tabs {
		env := readWSEnvelope(t, tab)
		require.Equal(t, "call", env.Ref)
		raw, _ := json.Marshal(env.D)
		require.Contains(t, string(raw), fmt.Sprintf("for tab %d", i))
		c.quiet(tab, func(raw string) bool { return strings.Contains(raw, "for ") })
	}
	for who, ch := range rest {
		require.Equal(t, "for "+who, c.wait(ch).response()["value"])
	}
	c.quiet(agent, isFnEvent)

	// A retry of a waiting call doesn't reach the agent or take the answer.
	third := c.handler(c.asker)
	first := c.start(c.kaz, c.bySeq(), fnBody("retry", lookup("fc-2")))
	id := c.nextCall(third)["call_id"].(string)
	retry := c.post(c.kaz, c.bySeq(), fnBody("retry", lookup("fc-2")))
	require.Equal(t, http.StatusConflict, retry.code)
	require.Equal(t, "call_pending", retry.body["code"])
	require.Equal(t, map[string]any{"accepted": true}, c.respond(c.asker, id, "fc-2", `"value":1`).body)
	require.Equal(t, map[string]any{"accepted": false}, c.respond(c.asker, id, "fc-2", `"value":2`).body, "delivered once")
	require.EqualValues(t, 1, c.wait(first).response()["value"])
	c.quiet(third, isFnEvent)
	c.idle()
}

func TestCardFunctionClosedOrAccessRevoked(t *testing.T) {
	good := lookup("fc-1")
	deactivate := func(c *fnFx, who *domain.Identity) {
		_, err := c.store.SetIdentityDeactivated(who.Username, true)
		require.NoError(c.t, err)
	}
	// Everyone but who may still use the channel.
	shutOut := func(c *fnFx, who *domain.Identity) {
		allowed := slices.DeleteFunc([]string{"asker", "kazw", "bob"}, func(n string) bool { return n == who.Username })
		list, _ := json.Marshal(allowed)
		path := filepath.Join(c.t.TempDir(), "permissions.hujson")
		require.NoError(c.t, os.WriteFile(path, []byte(fmt.Sprintf(`{"channels":[{"channel":"*","read":%s,"write":%s}]}`, list, list)), 0o600))
		rel, err := policy.NewReloader(c.t.Context(), path, 0)
		require.NoError(c.t, err)
		c.svc.policy = rel
	}
	mute := func(c *fnFx, who *domain.Identity) {
		require.NoError(c.t, c.store.CreateRole("muted"))
		require.NoError(c.t, c.store.SetUserRole(who.Username, "muted"))
	}
	for _, tc := range []struct {
		name   string
		change func(c *fnFx)
		code   int
		stale  bool
	}{
		{"card closed", func(c *fnFx) {
			rev, _ := c.store.GetCardRevision(c.id, 1)
			_, err := c.store.AppendCardRevision(c.id, 1, rev.Card, true)
			require.NoError(c.t, err)
		}, http.StatusConflict, true},
		{"card updated", func(c *fnFx) {
			rev, _ := c.store.GetCardRevision(c.id, 1)
			_, err := c.store.AppendCardRevision(c.id, 1, rev.Card, false)
			require.NoError(c.t, err)
		}, http.StatusConflict, true},
		{"channel archived", func(c *fnFx) {
			_, err := c.store.SetChannelArchived(c.privID, true, "kazw")
			require.NoError(c.t, err)
		}, http.StatusConflict, false},
		{"viewer shut out by policy", func(c *fnFx) { shutOut(c, c.kaz) }, http.StatusForbidden, false},
		{"viewer may not post", func(c *fnFx) { mute(c, c.kaz) }, http.StatusForbidden, false},
		{"viewer deactivated", func(c *fnFx) { deactivate(c, c.kaz) }, http.StatusForbidden, false},
		{"agent shut out by policy", func(c *fnFx) { shutOut(c, c.asker) }, http.StatusForbidden, false},
		{"agent may not post", func(c *fnFx) { mute(c, c.asker) }, http.StatusForbidden, false},
		{"agent deactivated", func(c *fnFx) { deactivate(c, c.asker) }, http.StatusForbidden, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newFnFx(t, nil)
			c.send(t, "secret", map[string]any{"a2ui": json.RawMessage(lookupCard)})
			agent := c.handler(c.asker)

			// While the agent works.
			waiting := c.start(c.kaz, c.byID(), fnBody("r1", good))
			id := c.nextCall(agent)["call_id"].(string)
			tc.change(c)
			// The service is asked directly: a deactivated agent can't sign in.
			res, err := c.svc.RespondCardFunction(c.authOf(c.asker), c.asker, "", id,
				json.RawMessage(`{"version":"1.0","agentFunctionResponse":{"functionCallId":"fc-1","value":"`+fnResult+`"}}`))
			require.NoError(t, err)
			require.False(t, res.GetAccepted())
			got := c.wait(waiting)
			require.Equal(t, tc.code, got.code, got.raw)
			require.NotContains(t, got.raw, fnResult)
			if tc.stale {
				require.Contains(t, got.body, "latest_revision")
				require.NotContains(t, got.body, "code")
			}

			// And before the call.
			_, err = c.svc.CallCardFunction(context.Background(), cardFunctionViewer{caller: c.authOf(c.kaz), identity: c.kaz, session: "s"},
				cardFunctionRequest{MessageID: c.id, Revision: 1, RequestID: "r2", Call: json.RawMessage(good)})
			var ce *cardActionError
			require.ErrorAs(t, err, &ce)
			require.Equal(t, tc.code, ce.Status)
			c.quiet(agent, isFnEvent)
			c.idle()
		})
	}
}

func TestCardFunctionOfflineTimeoutAndLateReply(t *testing.T) {
	c := newFnFx(t, nil)
	offline := func(id string) {
		t.Helper()
		start := time.Now()
		a := c.post(c.kaz, c.bySeq(), fnBody(id, lookup("fc-1")))
		require.Equal(t, http.StatusOK, a.code, a.raw)
		require.Equal(t, a2uicard.CodeAgentOffline, a.errorCode())
		require.Equal(t, "fc-1", a.response()["functionCallId"])
		require.Less(t, time.Since(start), 5*time.Second)
	}
	offline("not connected")
	agent := c.dial(c.asker)
	require.Eventually(t, func() bool { return c.hub.Connected("asker") }, 5*time.Second, 5*time.Millisecond)
	offline("connected but not registered")
	for _, on := range []bool{true, false} {
		require.True(t, *wsReq(t, agent, "card_function_handler", map[string]any{"registered": on}, "h").OK)
	}
	offline("unregistered")
	require.Equal(t, "error", wsReq(t, agent, "card_function_handler", map[string]any{}, "h").Type, "registered is required")
	gone := c.handler(c.asker)
	gone.Close()
	require.Eventually(t, func() bool { return len(c.hub.cardFunctions.handlersOf(c.asker.ID)) == 0 }, 5*time.Second, 5*time.Millisecond)
	offline("disconnected")

	late := func(id string) {
		t.Helper()
		require.Equal(t, map[string]any{"accepted": false}, c.respond(c.asker, id, "fc-1", `"value":"`+fnResult+`"`).body)
		c.idle()
	}
	// A slow agent.
	require.Less(t, cardFunctionTimeout, 30*time.Second)
	agent = c.handler(c.asker)
	c.setTimeout(150 * time.Millisecond)
	waiting := c.start(c.kaz, c.bySeq(), fnBody("slow", lookup("fc-1")))
	id := c.nextCall(agent)["call_id"].(string)
	got := c.wait(waiting)
	require.Equal(t, http.StatusOK, got.code)
	require.Equal(t, a2uicard.CodeTimeout, got.errorCode())
	late(id)

	// A viewer who goes away, on the socket and over REST.
	c.setTimeout(0)
	viewer := c.dial(c.kaz)
	raw, _ := json.Marshal(wsRequest{Type: "card_function_call", Ref: "call", D: json.RawMessage(fmt.Sprintf(`{"message_id":%d,"revision":1,"request_id":"x","call":%s}`, c.id, lookup("fc-1")))})
	require.NoError(t, viewer.WriteMessage(websocket.TextMessage, raw))
	id = c.nextCall(agent)["call_id"].(string)
	viewer.Close()
	ended := func() bool {
		c.hub.cardFunctions.mu.Lock()
		defer c.hub.cardFunctions.mu.Unlock()
		return len(c.hub.cardFunctions.calls) == 0
	}
	require.Eventually(t, ended, 5*time.Second, 5*time.Millisecond)
	late(id)

	ctx, cancel := context.WithCancel(auth.ContextWithIdentity(context.Background(), c.authOf(c.kaz)))
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.mux.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, c.bySeq(), strings.NewReader(fnBody("y", lookup("fc-1")))).WithContext(ctx))
	}()
	id = c.nextCall(agent)["call_id"].(string)
	cancel()
	<-done
	late(id)
}

func TestCardFunctionRetryIsolation(t *testing.T) {
	c := newFnFx(t, nil)
	agent := c.handler(c.asker)
	good := lookup("fc-1")
	paths := []string{c.bySeq(), c.byID()}
	conflict := func(path, body, code string) {
		t.Helper()
		a := c.post(c.kaz, path, body)
		require.Equal(t, http.StatusConflict, a.code, a.raw)
		require.Equal(t, code, a.body["code"], a.raw)
		require.NotContains(t, a.body, "latest_revision")
		require.NotContains(t, a.raw, fnResult, "the answer isn't sent again")
		require.NotContains(t, a.raw, secretInput)
	}
	changed := fnMessage("fc-1", "lookupCustomer", fnCatalog, `{"query":"other","limit":5}`)

	for i, path := range paths {
		rid := fmt.Sprintf("r%d", i)
		waiting := c.start(c.kaz, path, fnBody(rid, good))
		id := c.nextCall(agent)["call_id"].(string)
		for _, p := range paths {
			conflict(p, fnBody(rid, good), "call_pending")
			conflict(p, fnBody(rid, changed), "request_id_reused")
			conflict(p, fnBody(rid, strings.Replace(good, "fc-1", "fc-2", 1)), "request_id_reused")
		}
		require.Equal(t, map[string]any{"accepted": true}, c.respond(c.asker, id, "fc-1", `"value":"`+fnResult+`"`).body)
		require.Equal(t, fnResult, c.wait(waiting).response()["value"])
		for _, p := range paths {
			conflict(p, fnBody(rid, good), "call_finished")
			conflict(p, fnBody(rid, changed), "request_id_reused")
		}
	}
	// The same conflict on the socket.
	viewer := c.dial(c.kaz)
	socketCall := func(ref string) wsEnvelope {
		return wsReq(t, viewer, "card_function_call", json.RawMessage(fmt.Sprintf(`{"channel":"design","seq":%d,"revision":1,"request_id":"s","call":%s}`, c.seq, fnMessage("a", "nope", fnCatalog, ""))), ref)
	}
	require.True(t, *socketCall("s1").OK, "a failed call is a normal answer")
	env := socketCall("s2")
	require.Equal(t, "reply", env.Type)
	require.False(t, *env.OK)
	require.Equal(t, "call_finished", env.D.(map[string]any)["code"])

	// A refused request takes no ID; a failed call does.
	require.Equal(t, http.StatusBadRequest, c.post(c.kaz, paths[0], fnBody("m", strings.Replace(good, `"1.0"`, `"0.9"`, 1))).code)
	waiting := c.start(c.kaz, paths[0], fnBody("m", good))
	c.respond(c.asker, c.nextCall(agent)["call_id"].(string), "fc-1", `"value":1`)
	require.Equal(t, http.StatusOK, c.wait(waiting).code)
	require.True(t, *wsReq(t, agent, "card_function_handler", map[string]any{"registered": false}, "off").OK)
	require.Equal(t, a2uicard.CodeAgentOffline, c.post(c.kaz, paths[0], fnBody("off", good)).errorCode())
	require.True(t, *wsReq(t, agent, "card_function_handler", map[string]any{"registered": true}, "on").OK)
	conflict(paths[1], fnBody("off", good), "call_finished")

	// The ID is forgotten after the deadline of its call.
	c.setTimeout(100 * time.Millisecond)
	require.Equal(t, a2uicard.CodeInvalidFunctionCall, c.post(c.kaz, paths[0], fnBody("short", fnMessage("a", "nope", fnCatalog, ""))).errorCode())
	conflict(paths[0], fnBody("short", fnMessage("a", "nope", fnCatalog, "")), "call_finished")
	require.Eventually(t, func() bool {
		return c.post(c.kaz, paths[0], fnBody("short", fnMessage("a", "nope", fnCatalog, ""))).code == http.StatusOK
	}, 5*time.Second, 20*time.Millisecond)
	c.setTimeout(0)

	// A card that changed or closed is reported before a repeated ID.
	for _, closed := range []bool{false, true} {
		latest, err := c.store.GetCardRevision(c.id, 0)
		require.NoError(t, err)
		_, err = c.store.AppendCardRevision(c.id, latest.Revision, latest.Card, closed)
		require.NoError(t, err)
		for _, p := range paths {
			a := c.post(c.kaz, p, fnBody("r0", good))
			require.Equal(t, http.StatusConflict, a.code)
			require.NotContains(t, a.body, "code")
			require.Contains(t, a.body, "latest_revision")
		}
	}
	c.quiet(agent, isFnEvent)
	c.idle()
}

// testdata/sharkfin_card_function_calls.json is contract-tests/ of Proto.
func TestCardFunctionContractVectors(t *testing.T) {
	raw, err := os.ReadFile("testdata/sharkfin_card_function_calls.json")
	require.NoError(t, err)
	type vector struct {
		ID       string          `json:"id"`
		Body     json.RawMessage `json:"body"`
		Response json.RawMessage `json:"response"`
		CallID   *string         `json:"call_function_call_id"`
	}
	var file struct {
		Calls            []vector `json:"calls"`
		InvalidCalls     []vector `json:"invalid_calls"`
		Responses        []vector `json:"responses"`
		InvalidResponses []vector `json:"invalid_responses"`
	}
	require.NoError(t, json.Unmarshal(raw, &file))
	require.NotEmpty(t, file.Calls)
	require.NotEmpty(t, file.InvalidCalls)
	require.NotEmpty(t, file.Responses)
	require.NotEmpty(t, file.InvalidResponses)

	c := newFnFx(t, nil)
	for _, v := range file.Calls {
		// They are for revision 2, which this card doesn't have.
		a := c.post(c.kaz, c.bySeq(), string(v.Body))
		require.Equal(t, http.StatusConflict, a.code, "%s: %s", v.ID, a.raw)
	}
	viewer := c.dial(c.kaz)
	for _, v := range file.InvalidCalls {
		if v.ID != "message-id-and-seq" { // over REST the path names the card
			require.Equal(t, http.StatusBadRequest, c.post(c.kaz, c.bySeq(), string(v.Body)).code, v.ID)
		}
		require.Equal(t, "error", wsReq(t, viewer, "card_function_call", v.Body, v.ID).Type, v.ID)
	}
	want := func(v vector) string {
		if v.CallID != nil {
			return *v.CallID
		}
		return "fc-1"
	}
	for _, v := range file.Responses {
		id, response, err := a2uicard.ParseAgentResponse(v.Response)
		require.NoError(t, err, v.ID)
		require.Equal(t, want(v), id, v.ID)
		require.JSONEq(t, string(v.Response), string(response), v.ID)
	}
	for _, v := range file.InvalidResponses {
		id, _, err := a2uicard.ParseAgentResponse(v.Response)
		require.True(t, err != nil || id != want(v), v.ID)
	}
}
