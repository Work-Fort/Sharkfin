// SPDX-License-Identifier: Apache-2.0
package e2e

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Work-Fort/sharkfin-e2e/harness"
)

const e2eSecret = "ZX-e2e-secret-typed-by-the-person"

const e2eCard = `[{"version":"1.0","createSurface":{"surfaceId":"main","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","sendDataModel":true,"dataModel":{"note":""},"components":[
{"id":"root","component":"Column","children":["note","ok"]},
{"id":"note","component":"TextField","label":"Note","value":{"@path":"/note"}},
{"id":"ok","component":"Button","child":"t_ok","action":{"event":{"name":"approve","userMessage":"Approve","context":{"why":{"@path":"/note"}}}}},
{"id":"t_ok","component":"Text","text":"Approve"}
]}}]`

// TestCardAction: runs on SQLite and, with SHARKFIN_DB, on Postgres. An agent
// sends a card with a button; one person presses it several times at once
// with the same click ID (one reply, one action); the sender and the actor
// read the private payload, a third member gets 404; revision 1 can be read.
func TestCardAction(t *testing.T) {
	maybeParallel(t)
	addr, err := harness.FreePort()
	if err != nil {
		t.Fatal(err)
	}
	d, err := harness.StartDaemon(sharkfinBin, addr)
	if err != nil {
		t.Fatal(err)
	}
	defer d.StopFatal(t)

	tokens := map[string]string{
		"asker": d.SignJWT("uuid-asker", "asker", "Asker", "agent"),
		"bob":   d.SignJWT("uuid-bob", "bob", "Bob", "user"),
		"carol": d.SignJWT("uuid-carol", "carol", "Carol", "user"),
	}
	ws := map[string]*harness.WSClient{}
	for name, tok := range tokens {
		c, err := harness.NewWSClient(addr, tok)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		ws[name] = c
	}
	if err := d.GrantAdmin(sharkfinBin, "asker"); err != nil {
		t.Fatal(err)
	}
	mustOK := func(env harness.WSEnvelope, err error) json.RawMessage {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		if env.OK == nil || !*env.OK {
			t.Fatalf("%s failed: %s", env.Type, string(env.D))
		}
		return env.D
	}
	mustOK(ws["asker"].Req("channel_create", map[string]any{"name": "design", "public": true}, "c1"))
	mustOK(ws["bob"].Req("channel_join", map[string]any{"channel": "design"}, "j1"))
	mustOK(ws["carol"].Req("channel_join", map[string]any{"channel": "design"}, "j2"))

	sent := mustOK(ws["asker"].Req("send_message", map[string]any{
		"channel": "design", "body": "Please approve the cut", "a2ui": json.RawMessage(e2eCard),
	}, "s1"))
	var sm struct {
		ID  int64 `json:"id"`
		Seq int64 `json:"seq"`
	}
	if err := json.Unmarshal(sent, &sm); err != nil || sm.Seq == 0 {
		t.Fatalf("send result: %s %v", sent, err)
	}

	do := func(who, method, path string, body any) (int, string) {
		t.Helper()
		var rd io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rd = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, "http://"+addr+path, rd)
		req.Header.Set("Authorization", "Bearer "+tokens[who])
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		out, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(out)
	}
	action := map[string]any{
		"revision": 1, "click_id": "e2e-click",
		"action": map[string]any{"name": "approve", "surfaceId": "main", "sourceComponentId": "ok",
			"context": map[string]any{"why": e2eSecret}},
		"dataModel": map[string]any{"note": e2eSecret},
	}
	path := fmt.Sprintf("/api/v1/channels/design/messages/%d/card-actions", sm.Seq)

	// The same click, several times at once: one result.
	const n = 6
	var wg sync.WaitGroup
	codes := make([]int, n)
	bodies := make([]string, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes[i], bodies[i] = do("bob", http.MethodPost, path, action)
		}()
	}
	wg.Wait()
	ids := map[float64]bool{}
	repeats := 0
	for i := range codes {
		if codes[i] != http.StatusOK {
			t.Fatalf("click %d: %d %s", i, codes[i], bodies[i])
		}
		if strings.Contains(bodies[i], e2eSecret) {
			t.Fatalf("the answer holds the input: %s", bodies[i])
		}
		var r struct {
			ActionID float64 `json:"action_id"`
			Repeat   bool    `json:"repeat"`
		}
		_ = json.Unmarshal([]byte(bodies[i]), &r)
		ids[r.ActionID] = true
		if r.Repeat {
			repeats++
		}
	}
	if len(ids) != 1 || repeats != n-1 {
		t.Fatalf("one action expected: ids=%v repeats=%d", ids, repeats)
	}
	var actionID float64
	for id := range ids {
		actionID = id
	}

	// One reply in the channel, marked as coming from the card, without the input.
	hist := string(mustOK(ws["carol"].Req("history", map[string]any{"channel": "design"}, "h1")))
	if got := strings.Count(hist, "a2ui_card_action"); got != 1 {
		t.Fatalf("replies from the card: %d\n%s", got, hist)
	}
	if strings.Contains(hist, e2eSecret) {
		t.Fatalf("the input is in history: %s", hist)
	}

	// The sender and the actor read the payload; a third member gets 404.
	getPath := fmt.Sprintf("/api/v1/card-actions/%d", int64(actionID))
	for _, who := range []string{"asker", "bob"} {
		code, body := do(who, http.MethodGet, getPath, nil)
		if code != http.StatusOK || !strings.Contains(body, e2eSecret) {
			t.Fatalf("%s reads the payload: %d %s", who, code, body)
		}
	}
	code, body := do("carol", http.MethodGet, getPath, nil)
	if code != http.StatusNotFound || strings.Contains(body, e2eSecret) {
		t.Fatalf("a third member: %d %s", code, body)
	}

	// Any reader of the channel can open revision 1.
	code, body = do("carol", http.MethodGet, fmt.Sprintf("/api/v1/channels/design/messages/%d/card-revisions/1", sm.Seq), nil)
	if code != http.StatusOK || !strings.Contains(body, `"revision":1`) || !strings.Contains(body, "createSurface") {
		t.Fatalf("revision 1: %d %s", code, body)
	}
}

// TestCardUpdate: runs on SQLite and, with SHARKFIN_DB, on Postgres. The
// sending agent updates its card (REST and WebSocket); a reader gets
// card.updated and no message; a retry of a counted click still returns the
// first result; a new click on the old revision gets 409 with the latest card;
// only the sender may update; refused updates store nothing; deleteSurface
// closes the card; old revisions stay readable.
func TestCardUpdate(t *testing.T) {
	maybeParallel(t)
	addr, err := harness.FreePort()
	if err != nil {
		t.Fatal(err)
	}
	d, err := harness.StartDaemon(sharkfinBin, addr)
	if err != nil {
		t.Fatal(err)
	}
	defer d.StopFatal(t)
	tokens := map[string]string{
		"asker": d.SignJWT("uuid-asker", "asker", "Asker", "agent"),
		"bob":   d.SignJWT("uuid-bob", "bob", "Bob", "user"),
		"carol": d.SignJWT("uuid-carol", "carol", "Carol", "user"),
	}
	ws := map[string]*harness.WSClient{}
	for name, tok := range tokens {
		c, err := harness.NewWSClient(addr, tok)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		ws[name] = c
	}
	if err := d.GrantAdmin(sharkfinBin, "asker"); err != nil {
		t.Fatal(err)
	}
	mustOK := func(env harness.WSEnvelope, err error) json.RawMessage {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		if env.OK == nil || !*env.OK {
			t.Fatalf("%s failed: %s", env.Type, string(env.D))
		}
		return env.D
	}
	mustOK(ws["asker"].Req("channel_create", map[string]any{"name": "design", "public": true}, "c1"))
	mustOK(ws["bob"].Req("channel_join", map[string]any{"channel": "design"}, "j1"))
	mustOK(ws["carol"].Req("channel_join", map[string]any{"channel": "design"}, "j2"))
	sent := mustOK(ws["asker"].Req("send_message", map[string]any{
		"channel": "design", "body": "Please approve the cut", "a2ui": json.RawMessage(e2eCard),
	}, "s1"))
	var sm struct {
		ID  int64 `json:"id"`
		Seq int64 `json:"seq"`
	}
	if err := json.Unmarshal(sent, &sm); err != nil || sm.Seq == 0 {
		t.Fatalf("send result: %s %v", sent, err)
	}
	do := func(who, method, path string, body any) (int, string) {
		t.Helper()
		var rd io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rd = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, "http://"+addr+path, rd)
		req.Header.Set("Authorization", "Bearer "+tokens[who])
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		out, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(out)
	}
	click := func(id string, revision int) (int, string) {
		return do("bob", http.MethodPost, fmt.Sprintf("/api/v1/channels/design/messages/%d/card-actions", sm.Seq), map[string]any{
			"revision": revision, "click_id": id,
			"action": map[string]any{"name": "approve", "surfaceId": "main", "sourceComponentId": "ok", "context": map[string]any{"why": e2eSecret}},
		})
	}
	updPath := fmt.Sprintf("/api/v1/channels/design/messages/%d/card-updates", sm.Seq)
	relabel := func(label string) []any {
		return []any{map[string]any{"version": "1.0", "updateComponents": map[string]any{"surfaceId": "main",
			"components": []any{map[string]any{"id": "t_ok", "component": "Text", "text": label}}}}}
	}

	code, first := click("first", 1)
	if code != http.StatusOK {
		t.Fatalf("first click: %d %s", code, first)
	}
	var fr struct {
		ActionID float64 `json:"action_id"`
	}
	_ = json.Unmarshal([]byte(first), &fr)

	// Update by REST.
	code, body := do("asker", http.MethodPost, updPath, map[string]any{"a2ui": relabel("Approve v2"), "expected_revision": 1})
	if code != http.StatusOK || !strings.Contains(body, `"revision":2`) {
		t.Fatalf("update: %d %s", code, body)
	}
	// A reader gets card.updated and nothing else (no message).
	var event string
	for {
		env, err := ws["carol"].ReadWithTimeout(2 * time.Second)
		if err != nil {
			t.Fatalf("no card.updated: %v", err)
		}
		if env.Type == "card.updated" {
			event = string(env.D)
			break
		}
	}
	if !strings.Contains(event, `"revision":2`) || !strings.Contains(event, "Approve v2") || !strings.Contains(event, `"updated_at"`) || strings.Contains(event, "Please approve the cut") {
		t.Fatalf("card.updated: %s", event)
	}
	t.Logf("card.updated: %s", event)

	// Refusals store nothing.
	if code, _ := do("bob", http.MethodPost, updPath, map[string]any{"a2ui": relabel("Hijack")}); code != http.StatusForbidden {
		t.Fatalf("a person updating: %d", code)
	}
	if code, body := do("asker", http.MethodPost, updPath, map[string]any{"a2ui": []any{map[string]any{"version": "1.0",
		"updateComponents": map[string]any{"surfaceId": "main", "components": []any{map[string]any{"id": "t_ok", "component": "Text",
			"text": map[string]any{"@call": "openUrl", "args": map[string]any{"url": "https://x.example"}}}}}}}}); code != http.StatusBadRequest || !strings.Contains(body, "openUrl") {
		t.Fatalf("openUrl as a value: %d %s", code, body)
	}
	if code, body := do("asker", http.MethodPost, updPath, map[string]any{"a2ui": relabel("x"), "expected_revision": 1}); code != http.StatusConflict || !strings.Contains(body, `"latest_revision":2`) {
		t.Fatalf("stale expected_revision: %d %s", code, body)
	}

	// The counted click is still answered with its first result; a new one on revision 1 is refused with the latest card.
	code, again := click("first", 1)
	if code != http.StatusOK || !strings.Contains(again, `"repeat":true`) {
		t.Fatalf("retry after the update: %d %s", code, again)
	}
	if code, body := click("fresh", 1); code != http.StatusConflict || !strings.Contains(body, "Approve v2") {
		t.Fatalf("click on the old revision: %d %s", code, body)
	}
	if code, body := click("on2", 2); code != http.StatusUnprocessableEntity {
		// "Approve" no longer equals the label "Approve v2": the person must see it first.
		t.Fatalf("click on revision 2 without confirmation: %d %s", code, body)
	}

	// Revision 1 stays readable, and carries the old label.
	code, body = do("carol", http.MethodGet, fmt.Sprintf("/api/v1/channels/design/messages/%d/card-revisions/1", sm.Seq), nil)
	if code != http.StatusOK || strings.Contains(body, "Approve v2") || !strings.Contains(body, `"latest_revision":2`) {
		t.Fatalf("revision 1: %d %s", code, body)
	}

	// Removing a component: send its parent without it. The field is gone
	// from the stored revision and a press on a removed button is stale.
	code, body = do("asker", http.MethodPost, updPath, map[string]any{"a2ui": []any{map[string]any{"version": "1.0", "updateComponents": map[string]any{"surfaceId": "main",
		"components": []any{map[string]any{"id": "root", "component": "Column", "children": []any{"ok"}}}}}}})
	if code != http.StatusOK || !strings.Contains(body, `"revision":3`) {
		t.Fatalf("removing a field: %d %s", code, body)
	}
	code, body = do("carol", http.MethodGet, fmt.Sprintf("/api/v1/channels/design/messages/%d/card-revisions/3", sm.Seq), nil)
	if code != http.StatusOK || strings.Contains(body, "TextField") || !strings.Contains(body, "Button") {
		t.Fatalf("revision 3 keeps the removed field: %d %s", code, body)
	}

	// The same over WebSocket, then deleteSurface closes the card.
	mustOK(ws["asker"].Req("a2ui_card_update", map[string]any{"channel": "design", "seq": sm.Seq, "a2ui": relabel("Approve v3")}, "u3"))
	closed := mustOK(ws["asker"].Req("a2ui_card_update", map[string]any{"channel": "design", "seq": sm.Seq,
		"a2ui": []any{map[string]any{"version": "1.0", "deleteSurface": map[string]any{"surfaceId": "main"}}}}, "u4"))
	if !strings.Contains(string(closed), `"closed":true`) || !strings.Contains(string(closed), `"revision":5`) {
		t.Fatalf("deleteSurface: %s", closed)
	}
	if code, body := click("late", 5); code != http.StatusConflict || !strings.Contains(body, `"closed":true`) {
		t.Fatalf("click on a closed card: %d %s", code, body)
	}
	hist := string(mustOK(ws["carol"].Req("history", map[string]any{"channel": "design"}, "h1")))
	for _, want := range []string{"a2ui_card_updated_at", "a2ui_card_closed"} {
		if !strings.Contains(hist, want) {
			t.Fatalf("history lacks %s: %s", want, hist)
		}
	}
	if strings.Contains(hist, e2eSecret) {
		t.Fatalf("the input is in history")
	}
	// Four updates posted no message: the card and the one reply are all there is.
	if got := strings.Count(hist, `"body"`); got != 2 {
		t.Fatalf("messages in the channel: %d\n%s", got, hist)
	}
	// The sender still reads the counted click's payload, with who wrote the text.
	code, body = do("asker", http.MethodGet, fmt.Sprintf("/api/v1/card-actions/%d", int64(fr.ActionID)), nil)
	if code != http.StatusOK || !strings.Contains(body, e2eSecret) || !strings.Contains(body, `"text":"fixed"`) || !strings.Contains(body, `"actor":"bob"`) {
		t.Fatalf("payload: %d %s", code, body)
	}
}
