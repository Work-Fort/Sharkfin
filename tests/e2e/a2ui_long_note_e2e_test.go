// SPDX-License-Identifier: Apache-2.0
package e2e

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/Work-Fort/sharkfin-e2e/harness"
)

// TestA2UILongNote: free text answers and checklist notes take up to 65536
// bytes (over WebSocket and REST), and one byte more is refused with the
// question left open.
func TestA2UILongNote(t *testing.T) {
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

	kazJWT := d.SignJWT("uuid-kazw", "kazw", "Kaz", "user")
	kaz, err := harness.NewWSClient(addr, kazJWT)
	if err != nil {
		t.Fatal(err)
	}
	defer kaz.Close()
	asker := newMCPClient(t, d, "uuid-asker", "asker", "Asker", "agent")
	if err := d.GrantAdmin(sharkfinBin, "kazw"); err != nil {
		t.Fatal(err)
	}
	ok := func(env harness.WSEnvelope, err error) bool {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return env.OK != nil && *env.OK
	}
	if !ok(kaz.Req("channel_create", map[string]any{"name": "notes", "public": true}, "c1")) {
		t.Fatal("channel_create")
	}
	if r, err := asker.ToolCall("channel_join", map[string]any{"channel": "notes"}); err != nil || r.Error != nil {
		t.Fatalf("join: %v %+v", err, r.Error)
	}
	ask := func(checklist bool) int {
		t.Helper()
		args := map[string]any{"channel": "notes", "question": "Notes?", "options": []string{"A:One", "B:Two"}, "for": []string{"kazw"}, "other": true}
		if checklist {
			args["checklist"] = true
		}
		r, err := asker.ToolCall("ask", args)
		if err != nil || r.Error != nil {
			t.Fatalf("ask: %v %+v", err, r.Error)
		}
		var n int
		if _, err := fmt.Sscanf(r.Text[strings.Index(r.Text, "ref: #notes#"):], "ref: #notes#%d", &n); err != nil {
			t.Fatalf("ask result: %s", r.Text)
		}
		return n
	}
	text := func(n int) string { return strings.Repeat("é", n/2) + strings.Repeat("x", n%2) }
	rest := harness.NewClient(addr, kazJWT)
	restAnswer := func(seq int, body string) int {
		t.Helper()
		b, _ := json.Marshal(map[string]any{"other_text": body})
		code, resp, err := rest.RawPost(fmt.Sprintf("/api/v1/channels/notes/messages/%d/a2ui-respond", seq), string(b))
		if code != 200 {
			t.Logf("rest %d: %.200s", code, resp)
		}
		if err != nil {
			t.Fatal(err)
		}
		return code
	}
	wsAnswer := func(seq int, body string) bool {
		t.Helper()
		return ok(kaz.Req("a2ui_respond", map[string]any{"channel": "notes", "seq": seq, "other_text": body}, fmt.Sprintf("a%d", seq)))
	}

	// Answers: 2001 and 65536 bytes accepted; 65537 refused and still open.
	if q := ask(false); !wsAnswer(q, text(65536)) {
		t.Fatal("ws 65536 refused")
	}
	if q := ask(false); restAnswer(q, text(2001)) != 200 {
		t.Fatal("rest 2001 refused")
	}
	if q := ask(false); restAnswer(q, text(65536)) != 200 {
		t.Fatal("rest 65536 refused")
	}
	q := ask(false)
	if wsAnswer(q, text(65537)) {
		t.Fatal("ws 65537 accepted")
	}
	if code := restAnswer(q, text(65537)); code != 400 {
		t.Fatalf("rest 65537: %d", code)
	}
	if !wsAnswer(q, text(65536)) {
		t.Fatal("question was not left open after refusals")
	}

	// Checklist notes: same limit, and the checklist stays open.
	c := ask(true)
	if !wsAnswer(c, text(65536)) {
		t.Fatal("ws checklist note 65536 refused")
	}
	if code := restAnswer(c, text(65536)); code != 200 {
		t.Fatalf("rest checklist note 65536: %d", code)
	}
	if wsAnswer(c, text(65537)) {
		t.Fatal("ws checklist note 65537 accepted")
	}
	if code := restAnswer(c, text(65537)); code != 400 {
		t.Fatalf("rest checklist note 65537: %d", code)
	}
}
