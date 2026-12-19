// SPDX-License-Identifier: Apache-2.0
package e2e

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Work-Fort/sharkfin-e2e/harness"
)

// TestReplyToRouting: a question asked over MCP with reply_to routes its
// answer to the reply_to targets instead of the asker, and WS send_message
// stores and validates reply_to.
func TestReplyToRouting(t *testing.T) {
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

	if r, err := asker.ToolCall("ask", map[string]any{
		"channel": "design", "question": "Ship it?", "options": []string{"A:Yes", "B:No"},
		"for": []string{"kazw"}, "reply_to": []string{"bad target"},
	}); err != nil || r.Error == nil || !strings.Contains(r.Error.Message, "reply_to") {
		t.Fatalf("invalid reply_to accepted: %v %+v", err, r)
	}
	if r, err := asker.ToolCall("ask", map[string]any{
		"channel": "design", "question": "Ship it?", "options": []string{"A:Yes", "B:No"},
		"for": []string{"kazw"}, "reply_to": []string{"@bob"},
	}); err != nil || r.Error != nil || !strings.Contains(r.Text, "ref: #design#1") {
		t.Fatalf("ask: %v %+v %v", err, r.Error, r)
	}

	mustOK(kaz.Req("a2ui_respond", map[string]any{"channel": "design", "seq": 1, "choices": []string{"A"}}, "a1"))
	var got bool
	deadline := time.Now().Add(5 * time.Second)
	for !got && time.Now().Before(deadline) {
		ev, err := bob.ReadWithTimeout(time.Until(deadline))
		if err != nil {
			break
		}
		if ev.Type != "message.new" {
			continue
		}
		var m struct {
			Body     string   `json:"body"`
			Mentions []string `json:"mentions"`
		}
		_ = json.Unmarshal(ev.D, &m)
		if m.Body == "@bob Answer to #design#1: A - Yes" {
			if !slices.Contains(m.Mentions, "bob") || slices.Contains(m.Mentions, "asker") {
				t.Fatalf("answer mentions = %v", m.Mentions)
			}
			got = true
		}
	}
	if !got {
		t.Fatal("bob did not receive the routed answer")
	}

	// WS send_message stores reply_to and refuses bad targets.
	mustOK(bob.Req("send_message", map[string]any{"channel": "design", "body": "ping", "reply_to": []string{"@kazw", "asker"}}, "s1"))
	env, err := bob.Req("send_message", map[string]any{"channel": "design", "body": "x", "reply_to": []string{"a b"}}, "s2")
	if err != nil || env.OK == nil || *env.OK {
		t.Fatalf("invalid reply_to accepted: %v %s", err, env.D)
	}
	hist := mustOK(kaz.Req("history", map[string]any{"channel": "design"}, "h1"))
	if !strings.Contains(string(hist), `\"reply_to\":[\"kazw\",\"asker\"]`) {
		t.Fatalf("reply_to not stored: %s", hist)
	}
}
