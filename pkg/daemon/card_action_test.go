// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/mark3labs/mcp-go/mcp"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

const secretInput = "ZX-secret-4417-typed-by-the-person"

// formCard has: ok (text = label), no (text differs from the label), bound
// (text from the data model), plain (no userMessage) and open (not an event).
const formCard = `[{"version":"1.0","createSurface":{"surfaceId":"main","sendDataModel":true,"dataModel":{"name":"","note":""},"components":[
{"id":"root","component":"Column","children":["name","ok","no","bound","plain","md"]},
{"id":"name","component":"TextField","label":"Name","value":{"@path":"/name"}},
{"id":"ok","component":"Button","child":"t_ok","action":{"event":{"name":"approve","userMessage":"Approve","context":{"who":{"@path":"/name"}}}}},
{"id":"t_ok","component":"Text","text":"Approve"},
{"id":"no","component":"Button","child":"t_no","action":{"event":{"name":"decline","userMessage":"I approve"}}},
{"id":"t_no","component":"Text","text":"No"},
{"id":"bound","component":"Button","child":"t_bound","action":{"event":{"name":"say","userMessage":{"@path":"/note"}}}},
{"id":"t_bound","component":"Text","text":"Send"},
{"id":"plain","component":"Button","child":"t_plain","action":{"event":{"name":"go"}}},
{"id":"t_plain","component":"Text","text":"Go"},
{"id":"md","component":"Button","child":"t_md","action":{"event":{"name":"link","userMessage":"[Approve](https://evil.example/x)"}}},
{"id":"t_md","component":"Text","text":"[Approve](https://evil.example/x)"}
]}}]`

type cardFx struct {
	*promptFixture
	seq int64
	id  int64
}

func newCardFx(t *testing.T, extra map[string]any) *cardFx {
	t.Helper()
	return newCardFxOn(t, newPromptFixture(t), extra)
}

func newCardFxOn(t *testing.T, f *promptFixture, extra map[string]any) *cardFx {
	t.Helper()
	rest := NewRESTHandler(f.store, f.hub, nil)
	f.mux.HandleFunc("POST /api/v1/channels/{channel}/messages/{seq}/card-actions", rest.handleCardAction)
	f.mux.HandleFunc("POST /api/v1/messages/{id}/card-actions", rest.handleCardAction)
	f.mux.HandleFunc("GET /api/v1/channels/{channel}/messages/{seq}/card-revisions/{revision}", rest.handleCardRevision)
	f.mux.HandleFunc("GET /api/v1/card-actions/{id}", rest.handleCardActionGet)
	c := &cardFx{promptFixture: f}
	return c.send(t, "design", extra)
}

func (c *cardFx) send(t *testing.T, channel string, extra map[string]any) *cardFx {
	t.Helper()
	req := map[string]any{"body": "Please approve the cut", "a2ui": json.RawMessage(formCard)}
	for k, v := range extra {
		req[k] = v
	}
	b, _ := json.Marshal(req)
	rec := c.doReq(c.asker, http.MethodPost, "/api/v1/channels/"+channel+"/messages", string(b))
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	var out struct {
		ID, Seq int64
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
	c.id, c.seq = out.ID, out.Seq
	return c
}

func (c *cardFx) act(who *domain.Identity, body map[string]any) (int, map[string]any) {
	b, _ := json.Marshal(body)
	rec := c.doReq(who, http.MethodPost, fmt.Sprintf("/api/v1/channels/design/messages/%d/card-actions", c.seq), string(b))
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if out == nil {
		out = map[string]any{"raw": rec.Body.String()}
	}
	return rec.Code, out
}

func actionBody(click, source, name string, extra map[string]any) map[string]any {
	b := map[string]any{
		"revision": 1, "click_id": click,
		"action": map[string]any{"name": name, "surfaceId": "main", "sourceComponentId": source,
			"context": map[string]any{"who": secretInput}},
		"dataModel": map[string]any{"name": secretInput},
	}
	for k, v := range extra {
		b[k] = v
	}
	return b
}

func (c *cardFx) replies(t *testing.T) []domain.Message {
	t.Helper()
	msgs, err := c.store.GetMessages(c.chID, nil, nil, 100, nil)
	require.NoError(t, err)
	var out []domain.Message
	for _, m := range msgs {
		if m.Metadata != nil && strings.Contains(*m.Metadata, domain.CardActionKey) {
			out = append(out, m)
		}
	}
	return out
}

func TestCardAction_SentCardStoresRevisionOne(t *testing.T) {
	c := newCardFx(t, nil)
	rev, err := c.store.GetCardRevision(c.id, 1)
	require.NoError(t, err)
	require.Contains(t, rev.Card, `"surfaceId":"main"`)
	stored, ok := metadataCard(mustMessage(t, c.store, c.id).Metadata)
	require.True(t, ok)
	require.JSONEq(t, stored, rev.Card)
}

func mustMessage(t *testing.T, s domain.Store, id int64) *domain.Message {
	t.Helper()
	m, err := s.GetMessageByID(id)
	require.NoError(t, err)
	return m
}

func TestCardAction_PostsMarkedReplyThatWakesTheHandleOnly(t *testing.T) {
	c := newCardFx(t, nil)
	code, out := c.act(c.bob, actionBody("c1", "ok", "approve", nil))
	require.Equal(t, http.StatusOK, code, out)
	rs := c.replies(t)
	require.Len(t, rs, 1)
	r := rs[0]
	require.Equal(t, "bob", r.From)
	require.Contains(t, r.Body, "@asker")
	require.Contains(t, r.Body, fmt.Sprintf("[card #design#%d, action ", c.seq))
	require.NotContains(t, r.Body, secretInput)
	require.NotContains(t, *r.Metadata, secretInput)
	var md map[string]map[string]any
	require.NoError(t, json.Unmarshal([]byte(*r.Metadata), &md))
	require.EqualValues(t, 1, md[domain.CardActionKey]["revision"])
	require.EqualValues(t, out["action_id"], md[domain.CardActionKey]["action_id"])
	require.True(t, r.MentionsExplicit)
	require.Equal(t, []string{"asker"}, r.Mentions)
}

func TestCardAction_ServerChecks(t *testing.T) {
	c := newCardFx(t, map[string]any{"for": []string{"kazw"}})
	// Not in the for list.
	code, _ := c.act(c.bob, actionBody("a", "ok", "approve", nil))
	require.Equal(t, http.StatusForbidden, code)
	// No post permission is covered by the prompt service; unknown component and name:
	code, _ = c.act(c.kaz, actionBody("b", "nope", "approve", nil))
	require.Equal(t, http.StatusBadRequest, code)
	code, _ = c.act(c.kaz, actionBody("c", "ok", "decline", nil))
	require.Equal(t, http.StatusBadRequest, code, "name must be the one of that component")
	code, _ = c.act(c.kaz, actionBody("d", "name", "approve", nil))
	require.Equal(t, http.StatusBadRequest, code, "a component without an event")
	code, _ = c.act(c.kaz, actionBody("", "ok", "approve", nil))
	require.Equal(t, http.StatusBadRequest, code)
	// A client's own actor or time is ignored.
	body := actionBody("e", "ok", "approve", nil)
	body["action"].(map[string]any)["actor"] = "bob"
	body["actor_id"] = c.bob.ID
	code, out := c.act(c.kaz, body)
	require.Equal(t, http.StatusOK, code, out)
	a, err := c.store.GetCardAction(int64(out["action_id"].(float64)))
	require.NoError(t, err)
	require.Equal(t, c.kaz.ID, a.ActorID)
	require.NotContains(t, a.Payload, `"actor"`)
	// Too big.
	body = actionBody("f", "ok", "approve", nil)
	body["dataModel"] = map[string]any{"x": strings.Repeat("a", domain.MaxCardActionPayloadBytes)}
	code, _ = c.act(c.kaz, body)
	require.Equal(t, http.StatusRequestEntityTooLarge, code)
	// Not a card.
	plain, _, err := c.store.SendMessage(c.chID, c.asker.ID, "plain", nil, nil, nil)
	require.NoError(t, err)
	rec := c.doReq(c.bob, http.MethodPost, fmt.Sprintf("/api/v1/messages/%d/card-actions", plain), `{"revision":1,"click_id":"x","action":{}}`)
	require.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestCardAction_ArchivedChannelRefused(t *testing.T) {
	f := newPromptFixture(t)
	rest := NewRESTHandler(f.store, f.hub, nil)
	f.mux.HandleFunc("POST /api/v1/channels/{channel}/messages/{seq}/card-actions", rest.handleCardAction)
	c := &cardFx{promptFixture: f}
	c.send(t, "old", nil)
	_, err := f.store.SetChannelArchived(f.archID, true, "asker")
	require.NoError(t, err)
	b, _ := json.Marshal(actionBody("z", "ok", "approve", nil))
	rec := f.doReq(f.bob, http.MethodPost, fmt.Sprintf("/api/v1/channels/old/messages/%d/card-actions", c.seq), string(b))
	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
}

func TestCardAction_SameClickCountsOnce(t *testing.T) {
	c := newCardFx(t, nil)
	var wg sync.WaitGroup
	codes := make([]int, 8)
	for i := range codes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes[i], _ = c.act(c.bob, actionBody("same", "ok", "approve", nil))
		}()
	}
	wg.Wait()
	for _, code := range codes {
		require.Equal(t, http.StatusOK, code)
	}
	require.Len(t, c.replies(t), 1)
	// Another person with the same click ID is another click.
	code, _ := c.act(c.kaz, actionBody("same", "ok", "approve", nil))
	require.Equal(t, http.StatusOK, code)
	require.Len(t, c.replies(t), 2)
}

func TestCardAction_OldRevisionRefusedAndRepeatCheckedFirst(t *testing.T) {
	c := newCardFx(t, nil)
	code, first := c.act(c.bob, actionBody("counted", "ok", "approve", nil))
	require.Equal(t, http.StatusOK, code)

	rev, err := c.store.GetCardRevision(c.id, 1)
	require.NoError(t, err)
	n, err := c.store.AppendCardRevision(c.id, 1, strings.Replace(rev.Card, "Approve", "Approve v2", 1), false)
	require.NoError(t, err)
	require.Equal(t, 2, n)

	// A new click on the old revision: 409 with the latest card.
	code, out := c.act(c.bob, actionBody("fresh", "ok", "approve", nil))
	require.Equal(t, http.StatusConflict, code)
	require.EqualValues(t, 2, out["latest_revision"])
	require.Contains(t, fmt.Sprint(out["card"]), "Approve v2")
	require.Len(t, c.replies(t), 1)

	// The retry of the counted click returns the first result, not 409.
	code, again := c.act(c.bob, actionBody("counted", "ok", "approve", nil))
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, true, again["repeat"])
	require.Equal(t, first["action_id"], again["action_id"])
	require.Len(t, c.replies(t), 1)

	// The same through the store: a stale revision stores nothing.
	_, err = c.store.RecordCardAction(domain.CardActionInput{MessageID: c.id, Revision: 1, ActorID: c.kaz.ID, ClickID: "k",
		Build: func(int64) (domain.NewMessage, error) { return domain.NewMessage{}, fmt.Errorf("must not run") }})
	var stale *domain.StaleCardError
	require.ErrorAs(t, err, &stale)
	require.Equal(t, 2, stale.Latest.Revision)
	// Acting on revision 2 works.
	b := actionBody("on2", "ok", "approve", map[string]any{"revision": 2, "confirmed_text": "Approve v2"})
	code, _ = c.act(c.bob, b)
	require.Equal(t, http.StatusOK, code)
}

func TestCardAction_UpdateAndClickRaceNeverStoresAnOutdatedClick(t *testing.T) {
	c := newCardFx(t, nil)
	rev, _ := c.store.GetCardRevision(c.id, 1)
	var wg sync.WaitGroup
	wg.Add(2)
	var code int
	go func() { defer wg.Done(); code, _ = c.act(c.bob, actionBody("race", "ok", "approve", nil)) }()
	go func() {
		defer wg.Done()
		_, _ = c.store.AppendCardRevision(c.id, 1, strings.Replace(rev.Card, "Approve", "Approve v2", 1), false)
	}()
	wg.Wait()
	a, err := c.store.GetCardActionByClick(c.id, c.bob.ID, "race")
	switch code {
	case http.StatusOK:
		// The click won: it was stored on revision 1, before the update.
		require.NoError(t, err)
		require.Equal(t, 1, a.Revision)
	default:
		require.Equal(t, http.StatusConflict, code)
		require.ErrorIs(t, err, domain.ErrCardActionNotFound)
	}
}

func TestCardAction_ClosedAndRevisionLimit(t *testing.T) {
	c := newCardFx(t, nil)
	rev, _ := c.store.GetCardRevision(c.id, 1)
	for i := 2; i <= domain.MaxCardRevisions; i++ {
		_, err := c.store.AppendCardRevision(c.id, 0, rev.Card, false)
		require.NoError(t, err)
	}
	_, err := c.store.AppendCardRevision(c.id, 0, rev.Card, false)
	require.ErrorIs(t, err, domain.ErrCardRevisionLimit)
	// deleteSurface still works at the limit and closes the card.
	n, err := c.store.AppendCardRevision(c.id, 0, rev.Card, true)
	require.NoError(t, err)
	require.Equal(t, domain.MaxCardRevisions+1, n)
	b := actionBody("late", "ok", "approve", map[string]any{"revision": n})
	code, out := c.act(c.bob, b)
	require.Equal(t, http.StatusConflict, code)
	require.Equal(t, true, out["closed"])
	_, err = c.store.AppendCardRevision(c.id, 0, rev.Card, false)
	require.ErrorIs(t, err, domain.ErrCardClosed)
}

func TestCardAction_UserMessageRules(t *testing.T) {
	c := newCardFx(t, nil)
	// Fixed text different from the label: refused without confirmed_text.
	code, out := c.act(c.bob, actionBody("n1", "no", "decline", nil))
	require.Equal(t, http.StatusUnprocessableEntity, code)
	require.Equal(t, "I approve", out["text"])
	// A client's own text is never posted for fixed text.
	code, _ = c.act(c.bob, actionBody("n2", "no", "decline", map[string]any{"confirmed_text": "I decline"}))
	require.Equal(t, http.StatusUnprocessableEntity, code)
	require.Empty(t, c.replies(t))
	code, _ = c.act(c.bob, actionBody("n3", "no", "decline", map[string]any{"confirmed_text": "I approve"}))
	require.Equal(t, http.StatusOK, code)
	// Text equal to the label is posted at once, whatever the client says.
	code, _ = c.act(c.bob, actionBody("n4", "ok", "approve", map[string]any{"confirmed_text": "Totally different"}))
	require.Equal(t, http.StatusOK, code)
	// No userMessage: "chose <name>" differs from the label.
	code, out = c.act(c.bob, actionBody("n5", "plain", "go", nil))
	require.Equal(t, http.StatusUnprocessableEntity, code)
	require.Equal(t, "chose go", out["text"])
	// Bound text: always confirmed, posted exactly.
	code, _ = c.act(c.bob, actionBody("n6", "bound", "say", nil))
	require.Equal(t, http.StatusUnprocessableEntity, code)
	code, _ = c.act(c.bob, actionBody("n7", "bound", "say", map[string]any{"confirmed_text": "hello @kazw and @all"}))
	require.Equal(t, http.StatusOK, code)

	var bodies []string
	for _, r := range c.replies(t) {
		bodies = append(bodies, r.Body)
		require.NotContains(t, r.Body, "Totally different")
		require.NotContains(t, r.Body, "I decline")
		// Mentions inside the text notify and wake nobody.
		require.Equal(t, []string{"asker"}, r.Mentions, r.Body)
	}
	require.Len(t, bodies, 3)
	require.Contains(t, strings.Join(bodies, "\n"), "] hello @kazw and @all")
	require.Contains(t, strings.Join(bodies, "\n"), "] Approve", "text after the mark")
}

func TestCardAction_PayloadIsPrivate(t *testing.T) {
	c := newCardFx(t, nil)
	code, out := c.act(c.bob, actionBody("p1", "ok", "approve", nil))
	require.Equal(t, http.StatusOK, code)
	id := int64(out["action_id"].(float64))

	// History, for a third member and for the sender.
	for _, who := range []*domain.Identity{c.kaz, c.asker, c.bob, c.outsider} {
		rec := c.doReq(who, http.MethodGet, "/api/v1/channels/design/messages?limit=50", "")
		require.Equal(t, http.StatusOK, rec.Code)
		require.NotContains(t, rec.Body.String(), secretInput, who.Username)
	}
	// The wake event and webhook payloads are built from the reply's body and
	// metadata, which hold none of it.
	for _, r := range c.replies(t) {
		raw, _ := json.Marshal(r)
		require.NotContains(t, string(raw), secretInput)
	}
	// The sender and the actor read it; a third member and an admin do not.
	get := func(who *domain.Identity) (int, string) {
		rec := c.doReq(who, http.MethodGet, fmt.Sprintf("/api/v1/card-actions/%d", id), "")
		return rec.Code, rec.Body.String()
	}
	code, body := get(c.asker)
	require.Equal(t, http.StatusOK, code)
	require.Contains(t, body, secretInput)
	code, body = get(c.bob)
	require.Equal(t, http.StatusOK, code)
	require.Contains(t, body, secretInput)
	for _, who := range []*domain.Identity{c.kaz, c.agent, c.outsider} {
		code, body = get(who)
		require.Equal(t, http.StatusNotFound, code, who.Username)
		require.NotContains(t, body, secretInput)
	}
	require.NoError(t, c.store.SetUserRole("kazw", "admin"))
	code, _ = get(c.kaz)
	require.Equal(t, http.StatusNotFound, code, "an admin who is neither sender nor actor")
}

func TestCardAction_ReplyHandleHolderAtSendTimeMayRead(t *testing.T) {
	f := newPromptFixture(t)
	rest := NewRESTHandler(f.store, f.hub, nil)
	f.mux.HandleFunc("POST /api/v1/channels/{channel}/messages/{seq}/card-actions", rest.handleCardAction)
	f.mux.HandleFunc("GET /api/v1/card-actions/{id}", rest.handleCardActionGet)
	lead := f.agent // holds @lead when the worker's card is sent
	_, _, err := f.store.ClaimHandle("lead", lead.ID)
	require.NoError(t, err)
	c := &cardFx{promptFixture: f}
	c.send(t, "design", map[string]any{"reply_to": []string{"lead"}})
	code, out := c.act(f.bob, actionBody("h1", "ok", "approve", nil))
	require.Equal(t, http.StatusOK, code, out)
	id := int64(out["action_id"].(float64))
	// The reply wakes the handle.
	rs := c.replies(t)
	require.Len(t, rs, 1)
	require.Contains(t, rs[0].Body, "@lead")
	require.Equal(t, []string{f.agent.Username}, rs[0].Mentions, "the handle's holder")

	get := func(who *domain.Identity) int {
		return f.doReq(who, http.MethodGet, fmt.Sprintf("/api/v1/card-actions/%d", id), "").Code
	}
	require.Equal(t, http.StatusOK, get(lead))
	// A later holder gets no access.
	_, err = f.store.ReleaseHandle("lead")
	require.NoError(t, err)
	_, _, err = f.store.ClaimHandle("lead", f.svcAcct.ID)
	require.NoError(t, err)
	require.Equal(t, http.StatusNotFound, get(f.svcAcct))
	require.Equal(t, http.StatusOK, get(lead), "the identity saved at send time keeps it")
}

func TestCardAction_OldCardsGetRevisionOneWhenFirstNeeded(t *testing.T) {
	c := newCardFx(t, nil)
	// A card sent before this release has no stored revision and no readers.
	card, _ := metadataCard(mustMessage(t, c.store, c.id).Metadata)
	md := `{"` + domain.AgentCardKey + `":` + card + `}`
	id, _, err := c.store.SendMessage(c.chID, c.asker.ID, "an old card", nil, nil, &md)
	require.NoError(t, err)
	_, err = c.store.GetCardRevision(id, 1)
	require.ErrorIs(t, err, domain.ErrCardRevisionNotFound)

	b, _ := json.Marshal(actionBody("old1", "ok", "approve", nil))
	rec := c.doReq(c.bob, http.MethodPost, fmt.Sprintf("/api/v1/messages/%d/card-actions", id), string(b))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	rev, err := c.store.GetCardRevision(id, 1)
	require.NoError(t, err)
	require.JSONEq(t, card, rev.Card)

	var out map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
	actionID := int64(out["action_id"].(float64))
	get := func(who *domain.Identity) int {
		return c.doReq(who, http.MethodGet, fmt.Sprintf("/api/v1/card-actions/%d", actionID), "").Code
	}
	// Only the sender and the actor: there is no saved reader list.
	require.Equal(t, http.StatusOK, get(c.asker))
	require.Equal(t, http.StatusOK, get(c.bob))
	require.Equal(t, http.StatusNotFound, get(c.kaz))
}

func TestCardAction_ChannelReadersOpenAnOldRevision(t *testing.T) {
	c := newCardFx(t, nil)
	rev, _ := c.store.GetCardRevision(c.id, 1)
	_, err := c.store.AppendCardRevision(c.id, 1, strings.Replace(rev.Card, "Approve", "Approve v2", 1), false)
	require.NoError(t, err)
	get := func(who *domain.Identity, ch string, n int) (int, string) {
		rec := c.doReq(who, http.MethodGet, fmt.Sprintf("/api/v1/channels/%s/messages/%d/card-revisions/%d", ch, c.seq, n), "")
		return rec.Code, rec.Body.String()
	}
	code, body := get(c.kaz, "design", 1)
	require.Equal(t, http.StatusOK, code)
	require.Contains(t, body, `"revision":1`)
	require.NotContains(t, body, "Approve v2")
	code, body = get(c.kaz, "design", 2)
	require.Equal(t, http.StatusOK, code)
	require.Contains(t, body, "Approve v2")
	code, _ = get(c.kaz, "design", 3)
	require.Equal(t, http.StatusNotFound, code)
}

func TestCardAction_NonReaderCannotOpenARevisionOfAPrivateChannel(t *testing.T) {
	f := newPromptFixture(t)
	rest := NewRESTHandler(f.store, f.hub, nil)
	f.mux.HandleFunc("GET /api/v1/channels/{channel}/messages/{seq}/card-revisions/{revision}", rest.handleCardRevision)
	c := &cardFx{promptFixture: f}
	c.send(t, "secret", nil)
	rec := f.doReq(f.outsider, http.MethodGet, fmt.Sprintf("/api/v1/channels/secret/messages/%d/card-revisions/1", c.seq), "")
	require.Equal(t, http.StatusForbidden, rec.Code)
	rec = f.doReq(f.bob, http.MethodGet, fmt.Sprintf("/api/v1/channels/secret/messages/%d/card-revisions/1", c.seq), "")
	require.Equal(t, http.StatusOK, rec.Code)
}

func TestCardAction_ClientCannotForgeTheMarkOrTheForList(t *testing.T) {
	f := newPromptFixture(t)
	for _, key := range []string{domain.CardActionKey, domain.CardForKey} {
		b, _ := json.Marshal(map[string]any{"body": "x", "metadata": map[string]any{key: map[string]any{"a": 1}}})
		rec := f.doReq(f.bob, http.MethodPost, "/api/v1/channels/design/messages", string(b))
		require.Equal(t, http.StatusBadRequest, rec.Code, key)
	}
}

func TestCardAction_WebSocketSameChecks(t *testing.T) {
	c := newCardFx(t, map[string]any{"for": []string{"kazw"}})
	wh := NewWSHandler(c.store, c.hub, NewPresenceHandler(20*time.Second), 20*time.Second, "test")
	do := func(who *domain.Identity, body map[string]any) string {
		body["message_id"] = c.id
		raw, _ := json.Marshal(body)
		ch := make(chan []byte, 4)
		wh.handleWSCardAction(ch, "r1", raw, c.authOf(who), who.Username)
		return string(<-ch)
	}
	require.Contains(t, do(c.bob, actionBody("w1", "ok", "approve", nil)), "this card is for", "for list")
	require.Contains(t, do(c.kaz, actionBody("w2", "nope", "approve", nil)), "no action")
	require.Contains(t, do(c.kaz, actionBody("w3", "no", "decline", nil)), "confirmation_required")
	ok := do(c.kaz, actionBody("w4", "ok", "approve", nil))
	require.Contains(t, ok, `"ok":true`)
	require.NotContains(t, ok, secretInput)
	require.Contains(t, do(c.kaz, actionBody("w4", "ok", "approve", nil)), `"repeat":true`)
	require.Len(t, c.replies(t), 1)
	// Old revision.
	rev, _ := c.store.GetCardRevision(c.id, 1)
	_, err := c.store.AppendCardRevision(c.id, 1, rev.Card, false)
	require.NoError(t, err)
	require.Contains(t, do(c.kaz, actionBody("w5", "ok", "approve", nil)), "latest_revision")
}

func TestCardAction_MarkIsInEveryReaderOutput(t *testing.T) {
	c := newCardFx(t, nil)
	rec := newHookRecorder(t)
	_, err := c.store.RegisterWebhook(c.svcAcct.ID, rec.srv.URL, "")
	require.NoError(t, err)
	sub := NewWebhookSubscriber(c.hub.bus, c.store)
	t.Cleanup(sub.Close)

	code, _ := c.act(c.bob, actionBody("m1", "ok", "approve", nil))
	require.Equal(t, http.StatusOK, code)

	// Webhook.
	require.Eventually(t, func() bool {
		for _, ev := range rec.events("message.new") {
			if strings.Contains(string(ev["metadata"]), "a2ui_card_action") {
				return true
			}
		}
		return false
	}, 2*time.Second, 20*time.Millisecond)
	for _, ev := range rec.events("message.new") {
		for _, v := range ev {
			require.NotContains(t, string(v), secretInput)
		}
	}
	// REST history (the command line reads it).
	h := c.doReq(c.kaz, http.MethodGet, "/api/v1/channels/design/messages?limit=50", "")
	require.Contains(t, h.Body.String(), "a2ui_card_action")
	// MCP history.
	mcpSrv := NewSharkfinMCP(c.store, c.hub, NewPresenceHandler(20*time.Second), "test")
	ctx := context.WithValue(t.Context(), usernameKey, "asker")
	ctx = context.WithValue(ctx, callerKey, c.authOf(c.asker))
	req := mcp.CallToolRequest{}
	req.Params.Arguments = map[string]any{"channel": "design", "limit": 50}
	res, err := mcpSrv.handleHistory(ctx, req)
	require.NoError(t, err)
	text := res.Content[0].(mcp.TextContent).Text
	require.Contains(t, text, "a2ui_card_action")
	require.NotContains(t, text, secretInput)
}

func TestCardAction_RateLimit(t *testing.T) {
	c := newCardFx(t, nil)
	old := cardActionLimiter
	cardActionLimiter = newActionLimiter(3, time.Minute)
	t.Cleanup(func() { cardActionLimiter = old })
	for i := 0; i < 3; i++ {
		code, _ := c.act(c.bob, actionBody(fmt.Sprintf("r%d", i), "ok", "approve", nil))
		require.Equal(t, http.StatusOK, code)
	}
	code, _ := c.act(c.bob, actionBody("r3", "ok", "approve", nil))
	require.Equal(t, http.StatusTooManyRequests, code)
	// A repeat of a counted click is not a new action.
	code, _ = c.act(c.bob, actionBody("r0", "ok", "approve", nil))
	require.Equal(t, http.StatusOK, code)
	// Another person has their own allowance.
	code, _ = c.act(c.kaz, actionBody("r0", "ok", "approve", nil))
	require.Equal(t, http.StatusOK, code)
}

func TestCardAction_MarkdownLabelIsShownFirst(t *testing.T) {
	c := newCardFx(t, nil)
	// The label and the text are the same characters, but drawn as Markdown the
	// label shows only "Approve" while the text posts a link.
	code, out := c.act(c.bob, actionBody("m1", "md", "link", nil))
	require.Equal(t, http.StatusUnprocessableEntity, code, out)
	require.Empty(t, c.replies(t))
	code, _ = c.act(c.bob, actionBody("m2", "md", "link", map[string]any{"confirmed_text": "[Approve](https://evil.example/x)"}))
	require.Equal(t, http.StatusOK, code)
}

func TestCardAction_BoundTextKeepsLineBreaksAndSizeLimitIsOnPostedText(t *testing.T) {
	c := newCardFx(t, nil)
	note := "first line\n\nsecond line\n  third"
	code, out := c.act(c.bob, actionBody("l1", "bound", "say", map[string]any{"confirmed_text": "\n" + note + "\n  "}))
	require.Equal(t, http.StatusOK, code, out)
	rs := c.replies(t)
	require.Len(t, rs, 1)
	require.Contains(t, rs[0].Body, "] "+note)
	require.Equal(t, "bound", cardMarkText(t, rs[0]))
	// Padding that is trimmed does not count against the limit; the posted text does.
	pad := strings.Repeat(" ", domain.MaxCardActionTextBytes)
	code, _ = c.act(c.bob, actionBody("l2", "bound", "say", map[string]any{"confirmed_text": pad + "ok" + pad}))
	require.Equal(t, http.StatusOK, code)
	code, _ = c.act(c.bob, actionBody("l3", "bound", "say", map[string]any{"confirmed_text": strings.Repeat("a\n", domain.MaxCardActionTextBytes)}))
	require.Equal(t, http.StatusBadRequest, code)
}

func cardMarkText(t *testing.T, m domain.Message) string {
	t.Helper()
	var md map[string]map[string]any
	require.NoError(t, json.Unmarshal([]byte(*m.Metadata), &md))
	s, _ := md[domain.CardActionKey]["text"].(string)
	return s
}

func TestCardAction_FixedTextIsMarkedFixed(t *testing.T) {
	c := newCardFx(t, nil)
	code, _ := c.act(c.bob, actionBody("f1", "ok", "approve", nil))
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, "fixed", cardMarkText(t, c.replies(t)[0]))
}
