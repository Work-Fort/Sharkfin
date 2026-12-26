// SPDX-License-Identifier: Apache-2.0
package e2e

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/Work-Fort/sharkfin-e2e/harness"
)

// TestChannelMove fixes a channel created at the top level by mistake: it moves
// under its parent with its messages, follows the parent's rename, and is
// archived and brought back, all without touching the database.
func TestChannelMove(t *testing.T) {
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
	if err := alice.Initialize(); err != nil {
		t.Fatal(err)
	}
	if _, err := alice.ToolCall("user_list", map[string]any{}); err != nil {
		t.Fatal(err)
	}
	if err := d.GrantAdmin(sharkfinBin, "alice"); err != nil {
		t.Fatal(err)
	}
	bobWS, err := harness.NewWSClient(addr, bobToken)
	if err != nil {
		t.Fatal(err)
	}
	defer bobWS.Close()

	call := func(name string, args map[string]any) string {
		t.Helper()
		r, err := alice.ToolCall(name, args)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if r.Error != nil {
			t.Fatalf("%s: %s", name, r.Error.Message)
		}
		return r.Text
	}
	cli := func(token string, args ...string) (string, error) {
		t.Helper()
		cmd := exec.Command(sharkfinBin, append(append([]string{"channel"}, args...), "--daemon", addr, "--log-level", "disabled")...)
		cmd.Env = append(os.Environ(),
			"XDG_CONFIG_HOME="+d.XDGDir()+"/config",
			"XDG_STATE_HOME="+d.XDGDir()+"/state",
			"SHARKFIN_CLIENT_CERT=", "SHARKFIN_CLIENT_KEY=", "SHARKFIN_CA_CERT=",
			"SHARKFIN_TOKEN="+token,
		)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	mustCLI := func(want string, args ...string) {
		t.Helper()
		if out, err := cli(aliceToken, args...); err != nil || !strings.Contains(out, want) {
			t.Fatalf("channel %v: %v %s, want %q", args, err, out, want)
		}
	}
	type channel struct {
		UUID        string `json:"uuid"`
		Name        string `json:"name"`
		DisplayName string `json:"display_name"`
		ParentName  string `json:"parent_name"`
	}
	list := func() map[string]channel {
		t.Helper()
		var chs []channel
		if err := json.Unmarshal([]byte(call("channel_list", nil)), &chs); err != nil {
			t.Fatal(err)
		}
		out := map[string]channel{}
		for _, ch := range chs {
			out[ch.Name] = ch
		}
		return out
	}
	expectEvent := func(kind string, fields map[string]string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			env, err := bobWS.ReadWithTimeout(time.Until(deadline))
			if err != nil {
				t.Fatalf("waiting for %s: %v", kind, err)
			}
			if env.Type != kind {
				continue
			}
			var ev map[string]any
			raw, _ := json.Marshal(env.D)
			if err := json.Unmarshal(raw, &ev); err != nil {
				t.Fatal(err)
			}
			for k, want := range fields {
				if fmt.Sprint(ev[k]) != want {
					t.Fatalf("%s = %s, want %s=%s", kind, raw, k, want)
				}
			}
			return
		}
		t.Fatalf("no %s event", kind)
	}

	call("channel_create", map[string]any{"name": "show", "public": true})
	expectEvent("channel.updated", map[string]string{"name": "show", "public": "true"})
	call("channel_create", map[string]any{"name": "show-writers", "public": true})
	expectEvent("channel.updated", map[string]string{"name": "show-writers", "public": "true"})
	for i := 1; i <= 5; i++ {
		call("send_message", map[string]any{"channel": "show-writers", "message": fmt.Sprintf("scene %d", i)})
	}
	uuid := list()["show-writers"].UUID

	if out, err := cli(bobToken, "move", "show-writers", "show"); err == nil || !strings.Contains(out, "move_channel") {
		t.Fatalf("bob moved a channel: %v %s", err, out)
	}
	mustCLI("#show-writers is now a sub-channel of #show", "move", "show-writers", "show")
	expectEvent("channel.updated", map[string]string{"name": "show-writers", "parent_name": "show"})
	if got, want := list()["show-writers"], (channel{uuid, "show-writers", "writers", "show"}); got != want {
		t.Fatalf("after the move = %+v, want %+v", got, want)
	}

	mustCLI("#show-writers is now #studio-writers", "rename", "show", "studio")
	expectEvent("channel.renamed", map[string]string{"old_name": "show", "new_name": "studio"})
	expectEvent("channel.renamed", map[string]string{"old_name": "show-writers", "new_name": "studio-writers"})
	if got, want := list()["studio-writers"], (channel{uuid, "studio-writers", "writers", "studio"}); got != want {
		t.Fatalf("after the rename = %+v, want %+v", got, want)
	}
	// The old name still finds the channel and its whole history.
	history := call("history", map[string]any{"channel": "show-writers"})
	for i := 1; i <= 5; i++ {
		if !strings.Contains(history, fmt.Sprintf("scene %d", i)) {
			t.Fatalf("message %d is missing: %s", i, history)
		}
	}

	mustCLI("#studio-writers is now archived", "archive", "studio-writers")
	expectEvent("channel.archived", map[string]string{"name": "studio-writers", "archived": "true"})
	mustCLI("#studio-writers is now active again", "unarchive", "studio-writers")
	expectEvent("channel.archived", map[string]string{"archived": "false"})

	mustCLI("#studio-writers is now a top-level channel", "move", "studio-writers", "none")
	if got := list()["studio-writers"]; got.ParentName != "" || got.UUID != uuid {
		t.Fatalf("back at the top level = %+v", got)
	}
}
