// SPDX-License-Identifier: Apache-2.0
package e2e

import (
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/Work-Fort/sharkfin-e2e/harness"
)

// TestA2UIAskAnswer: an agent asks over MCP, the person in "for" answers over
// WebSocket, the asker's connection receives the answer message (mentioning
// it) and a2ui.responded, and history keeps the card answered.
func TestA2UIAskAnswer(t *testing.T) {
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

	kaz, err := harness.NewWSClient(addr, d.SignJWT("uuid-kazw", "kazw", "Kaz", "user"))
	if err != nil {
		t.Fatal(err)
	}
	defer kaz.Close()
	bob, err := harness.NewWSClient(addr, d.SignJWT("uuid-bob", "bob", "Bob", "user"))
	if err != nil {
		t.Fatal(err)
	}
	defer bob.Close()
	asker := newMCPClient(t, d, "uuid-asker", "asker", "Asker", "agent")
	askerWS, err := harness.NewWSClient(addr, d.SignJWT("uuid-asker", "asker", "Asker", "agent"))
	if err != nil {
		t.Fatal(err)
	}
	defer askerWS.Close()
	if err := d.GrantAdmin(sharkfinBin, "kazw"); err != nil {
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
	mustOK(kaz.Req("channel_create", map[string]any{"name": "design", "public": true}, "c1"))
	mustOK(bob.Req("channel_join", map[string]any{"channel": "design"}, "j1"))
	if r, err := asker.ToolCall("channel_join", map[string]any{"channel": "design"}); err != nil || r.Error != nil {
		t.Fatalf("join: %v %+v", err, r.Error)
	}

	r, err := asker.ToolCall("ask", map[string]any{
		"channel":  "design",
		"question": "Where should the emoji button go?",
		"options":  []string{"A:Beside Send", "B:Inside a + menu", "Only while typing"},
		"for":      []string{"kazw"},
		"other":    true,
	})
	if err != nil || r.Error != nil {
		t.Fatalf("ask: %v %+v", err, r.Error)
	}
	if !strings.Contains(r.Text, "ref: #design#1") {
		t.Fatalf("ask result: %s", r.Text)
	}

	// Older clients only read the text.
	hist := mustOK(kaz.Req("history", map[string]any{"channel": "design"}, "h1"))
	if !strings.Contains(string(hist), `- C: Only while typing`) || !strings.Contains(string(hist), `@kazw Where should`) {
		t.Fatalf("question text: %s", hist)
	}

	// A normal send cannot forge a question.
	env, err := bob.Req("send_message", map[string]any{
		"channel": "design", "body": "fake", "metadata": `{"a2ui_prompt":{"kind":"question"}}`,
	}, "s1")
	if err != nil || env.OK == nil || *env.OK {
		t.Fatalf("forged question accepted: %v %s", err, env.D)
	}

	// Bob is not in "for".
	env, err = bob.Req("a2ui_respond", map[string]any{"channel": "design", "seq": 1, "choices": []string{"A"}}, "a0")
	if err != nil || env.OK == nil || *env.OK {
		t.Fatalf("bob's answer accepted: %v %s", err, env.D)
	}

	mustOK(kaz.Req("a2ui_respond", map[string]any{"channel": "design", "seq": 1, "choices": []string{"B"}}, "a1"))

	// The asker wakes up with the answer.
	var gotMsg, gotResp bool
	deadline := time.Now().Add(5 * time.Second)
	for !(gotMsg && gotResp) && time.Now().Before(deadline) {
		ev, err := askerWS.ReadWithTimeout(time.Until(deadline))
		if err != nil {
			break
		}
		switch ev.Type {
		case "message.new":
			var m struct {
				Body     string   `json:"body"`
				Mentions []string `json:"mentions"`
			}
			_ = json.Unmarshal(ev.D, &m)
			if m.Body == "@asker Answer to #design#1: B - Inside a + menu" {
				gotMsg = true
			}
		case "a2ui.responded":
			gotResp = strings.Contains(string(ev.D), `"choices":["B"]`)
		}
	}
	if !gotMsg || !gotResp {
		t.Fatalf("asker did not receive the answer (message=%v responded=%v)", gotMsg, gotResp)
	}

	// Answered: a second answer conflicts, and history keeps the answer.
	env, err = kaz.Req("a2ui_respond", map[string]any{"channel": "design", "seq": 1, "choices": []string{"A"}}, "a2")
	if err != nil || env.OK == nil || *env.OK || !strings.Contains(string(env.D), "already answered") {
		t.Fatalf("second answer: %v %s", err, env.D)
	}
	hist = mustOK(kaz.Req("history", map[string]any{"channel": "design"}, "h2"))
	if !strings.Contains(string(hist), `"prompt_responses":[{"message_id"`) || !strings.Contains(string(hist), `"responder":"kazw"`) {
		t.Fatalf("history lacks the answer: %s", hist)
	}
}

// TestA2UIResolve: the asker resolves its own question over REST (as Flow
// does for gate cards acted upon in Flow). Other people may not; the card
// locks for open browsers via a2ui.responded without a chat reply, and later
// answers conflict.
func TestA2UIResolve(t *testing.T) {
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

	kaz, err := harness.NewWSClient(addr, d.SignJWT("uuid-kazw", "kazw", "Kaz", "user"))
	if err != nil {
		t.Fatal(err)
	}
	defer kaz.Close()
	askerJWT := d.SignJWT("uuid-asker", "asker", "Asker", "agent")
	askerWS, err := harness.NewWSClient(addr, askerJWT)
	if err != nil {
		t.Fatal(err)
	}
	defer askerWS.Close()
	bob, err := harness.NewWSClient(addr, d.SignJWT("uuid-bob", "bob", "Bob", "user"))
	if err != nil {
		t.Fatal(err)
	}
	defer bob.Close()
	if err := d.GrantAdmin(sharkfinBin, "kazw"); err != nil {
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
	mustOK(kaz.Req("channel_create", map[string]any{"name": "gates", "public": true}, "c1"))
	mustOK(askerWS.Req("channel_join", map[string]any{"channel": "gates"}, "j1"))
	mustOK(bob.Req("channel_join", map[string]any{"channel": "gates"}, "j2"))
	mustOK(askerWS.Req("ask", map[string]any{
		"channel": "gates", "question": "Approve the release?",
		"options": []map[string]string{{"id": "A", "label": "Approve"}, {"id": "B", "label": "Reject"}},
		"for":     []string{"kazw"},
	}, "q1"))

	body := `{"summary":"Approved in Flow by @kazw","resolved_by":"kazw","choices":["A"],"source":"flow"}`
	code, resp, err := harness.NewClient(addr, d.SignJWT("uuid-bob", "bob", "Bob", "user")).RawPost("/api/v1/channels/gates/messages/1/a2ui-resolve", body)
	if err != nil || code != 403 {
		t.Fatalf("bob resolve: %d %v %s", code, err, resp)
	}
	code, resp, err = harness.NewClient(addr, askerJWT).RawPost("/api/v1/channels/gates/messages/1/a2ui-resolve", body)
	if err != nil || code != 200 {
		t.Fatalf("asker resolve: %d %v %s", code, err, resp)
	}
	if !strings.Contains(string(resp), `"resolved_by":"kazw"`) || !strings.Contains(string(resp), `"silent":true`) {
		t.Fatalf("resolve result: %s", resp)
	}

	// Kaz's open card locks; no chat reply is posted.
	var locked bool
	deadline := time.Now().Add(5 * time.Second)
	for !locked && time.Now().Before(deadline) {
		ev, err := kaz.ReadWithTimeout(time.Until(deadline))
		if err != nil {
			break
		}
		switch ev.Type {
		case "message.new":
			if strings.Contains(string(ev.D), "Resolved") {
				t.Fatalf("silent resolve posted a reply: %s", ev.D)
			}
		case "a2ui.responded":
			locked = strings.Contains(string(ev.D), `"responder":"kazw"`) && strings.Contains(string(ev.D), `"source":"flow"`)
		}
	}
	if !locked {
		t.Fatal("kaz did not receive a2ui.responded")
	}

	env, err := kaz.Req("a2ui_respond", map[string]any{"channel": "gates", "seq": 1, "choices": []string{"B"}}, "a1")
	if err != nil || env.OK == nil || *env.OK || !strings.Contains(string(env.D), "already answered") {
		t.Fatalf("answer after resolve: %v %s", err, env.D)
	}
	hist := mustOK(kaz.Req("history", map[string]any{"channel": "gates"}, "h1"))
	if strings.Count(string(hist), `"body"`) != 1 || !strings.Contains(string(hist), `"other_text":"Approved in Flow by @kazw"`) {
		t.Fatalf("history: %s", hist)
	}
}

// TestA2UIChecklist: an agent posts a checklist with the CLI (sharkfin ask
// --checklist); the person in "for" ticks items over WebSocket and REST.
// Every tick wakes the asker with a message, history keeps the state, a note
// does not lock the card, and the last tick completes and locks it.
func TestA2UIChecklist(t *testing.T) {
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
	askerJWT := d.SignJWT("uuid-asker", "asker", "Asker", "agent")
	askerWS, err := harness.NewWSClient(addr, askerJWT)
	if err != nil {
		t.Fatal(err)
	}
	defer askerWS.Close()
	if err := d.GrantAdmin(sharkfinBin, "kazw"); err != nil {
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
	mustOK(kaz.Req("channel_create", map[string]any{"name": "release", "public": true}, "c1"))
	mustOK(askerWS.Req("channel_join", map[string]any{"channel": "release"}, "j1"))

	dir := t.TempDir()
	cmd := exec.Command(sharkfinBin, "ask", "--daemon", addr, "release", "Release v1",
		"--checklist", "--option", "A:Tag", "--option", "B:Build image", "--option", "C:Deploy",
		"--for", "kazw", "--other", "--other-label", "Notes")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "XDG_CONFIG_HOME="+dir, "XDG_STATE_HOME="+dir, "SHARKFIN_TOKEN="+askerJWT)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("sharkfin ask --checklist: %v\n%s", err, out)
	}
	if !strings.HasPrefix(string(out), "sent #release#1 ") {
		t.Fatalf("ask output: %s", out)
	}
	hist := mustOK(kaz.Req("history", map[string]any{"channel": "release"}, "h0"))
	if !strings.Contains(string(hist), `- [ ] A: Tag`) || !strings.Contains(string(hist), `\"kind\":\"checklist\"`) {
		t.Fatalf("checklist text: %s", hist)
	}

	// Waits for the asker's wake message with the given body.
	waitFor := func(body string) {
		t.Helper()
		var gotMsg, gotUpdate bool
		deadline := time.Now().Add(5 * time.Second)
		for !(gotMsg && gotUpdate) && time.Now().Before(deadline) {
			ev, err := askerWS.ReadWithTimeout(time.Until(deadline))
			if err != nil {
				break
			}
			switch ev.Type {
			case "message.new":
				var m struct {
					Body string `json:"body"`
				}
				_ = json.Unmarshal(ev.D, &m)
				if m.Body == body {
					gotMsg = true
				}
				if strings.HasPrefix(m.Body, "@asker Note") {
					gotUpdate = true // notes are not ticks
				}
			case "a2ui.checklist_updated":
				gotUpdate = true
			}
		}
		if !gotMsg || !gotUpdate {
			t.Fatalf("asker did not receive %q (message=%v update=%v)", body, gotMsg, gotUpdate)
		}
	}

	mustOK(kaz.Req("a2ui_checklist_toggle", map[string]any{"channel": "release", "seq": 1, "item_id": "A", "checked": true}, "t1"))
	waitFor("@asker Checked off [1/3] on #release#1: A - Tag")

	mustOK(kaz.Req("a2ui_respond", map[string]any{"channel": "release", "seq": 1, "other_text": "image build is slow"}, "n1"))
	waitFor("@asker Note on #release#1: image build is slow")

	rest := harness.NewClient(addr, kazJWT)
	code, resp, err := rest.RawPost("/api/v1/channels/release/messages/1/a2ui-checklist", `{"item_id":"B","checked":true}`)
	if err != nil || code != 200 {
		t.Fatalf("rest tick: %d %v %s", code, err, resp)
	}
	waitFor("@asker Checked off [2/3] on #release#1: B - Build image")
	code, resp, err = rest.RawPost("/api/v1/channels/release/messages/1/a2ui-checklist", `{"item_id":"B","checked":false}`)
	if err != nil || code != 200 {
		t.Fatalf("rest untick: %d %v %s", code, err, resp)
	}
	waitFor("@asker Unchecked [1/3] on #release#1: B - Build image")

	hist = mustOK(kaz.Req("history", map[string]any{"channel": "release"}, "h1"))
	if !strings.Contains(string(hist), `"checklist_state":[`) || strings.Contains(string(hist), `"prompt_responses"`) {
		t.Fatalf("history mid-checklist: %s", hist)
	}

	mustOK(kaz.Req("a2ui_checklist_toggle", map[string]any{"channel": "release", "seq": 1, "item_id": "B", "checked": true}, "t2"))
	waitFor("@asker Checked off [2/3] on #release#1: B - Build image")
	mustOK(kaz.Req("a2ui_checklist_toggle", map[string]any{"channel": "release", "seq": 1, "item_id": "C", "checked": true}, "t3"))
	waitFor("@asker Completed checklist #release#1 (3/3): A - Tag, B - Build image, C - Deploy")

	code, resp, err = rest.RawPost("/api/v1/channels/release/messages/1/a2ui-checklist", `{"item_id":"A","checked":false}`)
	if err != nil || code != 409 {
		t.Fatalf("tick after completion: %d %v %s", code, err, resp)
	}
	hist = mustOK(kaz.Req("history", map[string]any{"channel": "release"}, "h2"))
	if !strings.Contains(string(hist), `"other_text":"Completed checklist (3/3): A - Tag, B - Build image, C - Deploy"`) {
		t.Fatalf("history after completion: %s", hist)
	}
}
