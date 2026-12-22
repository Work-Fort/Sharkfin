// SPDX-License-Identifier: Apache-2.0
package e2e

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/Work-Fort/sharkfin-e2e/harness"
)

// TestChannelVisibility covers changing a channel between public and private
// over MCP, REST, WebSocket and the CLI: non-members gain and lose its history,
// connected clients get channel.updated, and non-admins are refused.
func TestChannelVisibility(t *testing.T) {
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

	aliceToken := d.SignJWT("uuid-alice", "alice", "Alice", "user")
	bobToken := d.SignJWT("uuid-bob", "bob", "Bob", "user")
	alice := harness.NewClient(addr, aliceToken)
	bob := harness.NewClient(addr, bobToken)
	for _, c := range []*harness.Client{alice, bob} {
		if err := c.Initialize(); err != nil {
			t.Fatal(err)
		}
		if _, err := c.ToolCall("user_list", map[string]any{}); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.GrantAdmin(sharkfinBin, "alice"); err != nil {
		t.Fatal(err)
	}
	bobWS, err := harness.NewWSClient(addr, bobToken)
	if err != nil {
		t.Fatal(err)
	}
	defer bobWS.Close()

	mustCall := func(name string, args map[string]any) string {
		t.Helper()
		r, err := alice.ToolCall(name, args)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if r.Error != nil {
			t.Fatalf("%s error: %s", name, r.Error.Message)
		}
		return r.Text
	}
	patch := func(token, body string) int {
		t.Helper()
		req, err := http.NewRequest(http.MethodPatch, "http://"+addr+"/api/v1/channels/vis-e2e", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		_, _ = io.Copy(io.Discard, resp.Body)
		return resp.StatusCode
	}
	bobReads := func() bool {
		t.Helper()
		r, err := bob.ToolCall("history", map[string]any{"channel": "vis-e2e"})
		if err != nil {
			t.Fatal(err)
		}
		return r.Error == nil && strings.Contains(r.Text, "early message")
	}
	expectUpdated := func(public bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			env, err := bobWS.ReadWithTimeout(time.Until(deadline))
			if err != nil {
				t.Fatalf("waiting for channel.updated: %v", err)
			}
			if env.Type != "channel.updated" {
				continue
			}
			var ev struct {
				Name   string `json:"name"`
				Public *bool  `json:"public"`
			}
			raw, _ := json.Marshal(env.D)
			if err := json.Unmarshal(raw, &ev); err != nil {
				t.Fatal(err)
			}
			if ev.Name != "vis-e2e" || ev.Public == nil || *ev.Public != public {
				t.Fatalf("channel.updated = %s, want vis-e2e public=%v", raw, public)
			}
			return
		}
		t.Fatal("no channel.updated event")
	}

	mustCall("channel_create", map[string]any{"name": "vis-e2e", "public": false})
	mustCall("send_message", map[string]any{"channel": "vis-e2e", "message": "early message"})
	if bobReads() {
		t.Fatal("non-member read a private channel")
	}

	// MCP: private -> public opens the whole history to non-members.
	if out := mustCall("channel_set_visibility", map[string]any{"channel": "vis-e2e", "public": true}); !strings.Contains(out, `"public":true`) {
		t.Fatalf("channel_set_visibility = %s", out)
	}
	expectUpdated(true)
	if !bobReads() {
		t.Fatal("non-member cannot read the channel after it was made public")
	}

	// Bob's role lacks change_channel_visibility on every surface.
	if code := patch(bobToken, `{"public":false}`); code != http.StatusForbidden {
		t.Fatalf("bob PATCH = %d, want 403", code)
	}
	if r, err := bob.ToolCall("channel_set_visibility", map[string]any{"channel": "vis-e2e", "public": false}); err != nil {
		t.Fatal(err)
	} else if r.Error == nil && !strings.Contains(r.Text, "permission denied") {
		t.Fatalf("bob channel_set_visibility = %s, want permission denied", r.Text)
	}

	// REST: public -> private; the non-member is told and loses access.
	if code := patch(aliceToken, `{"public":false}`); code != http.StatusOK {
		t.Fatalf("alice PATCH = %d, want 200", code)
	}
	expectUpdated(false)
	if bobReads() {
		t.Fatal("non-member still reads the channel after it was made private")
	}

	// CLI: private -> public.
	cmd := exec.Command(sharkfinBin, "channel", "visibility", "vis-e2e", "public", "--daemon", addr, "--log-level", "disabled")
	cmd.Env = append(os.Environ(),
		"XDG_CONFIG_HOME="+d.XDGDir()+"/config",
		"XDG_STATE_HOME="+d.XDGDir()+"/state",
		"SHARKFIN_CLIENT_CERT=", "SHARKFIN_CLIENT_KEY=", "SHARKFIN_CA_CERT=",
		"SHARKFIN_TOKEN="+aliceToken,
	)
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "#vis-e2e is now public") {
		t.Fatalf("channel visibility: %v %s", err, out)
	}
	expectUpdated(true)

	// WebSocket: public -> private by a caller without the permission fails.
	resp, err := bobWS.Req("channel_set_visibility", map[string]any{"channel": "vis-e2e", "public": false}, "v1")
	if err != nil {
		t.Fatal(err)
	}
	if resp.OK == nil || *resp.OK {
		t.Fatalf("bob WS channel_set_visibility = %+v, want refusal", resp)
	}
}
