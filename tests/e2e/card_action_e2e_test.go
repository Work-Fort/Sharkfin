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
