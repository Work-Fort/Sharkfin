// SPDX-License-Identifier: Apache-2.0
package e2e

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Work-Fort/sharkfin-e2e/harness"
)

// A person's reaction wakes `sharkfin watch --once` only on messages sent with
// --watch-reactions, also when it was added while no watch was running.
func TestE2E_ReactionWakesWatch(t *testing.T) {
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

	kaz := d.SignJWT("uuid-kaz", "kaz", "Kaz", "user")
	bot := d.SignJWT("uuid-bot", "bot", "Bot", "agent")
	rest := func(token, method, path, body string) string {
		t.Helper()
		req, _ := http.NewRequest(method, "http://"+addr+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode >= 300 {
			t.Fatalf("%s %s: %d %s", method, path, resp.StatusCode, b)
		}
		return string(b)
	}
	dir := t.TempDir()
	cli := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(sharkfinBin, append(args, "--daemon", addr, "--log-level", "disabled")...)
		cmd.Env = append(os.Environ(), "XDG_CONFIG_HOME="+dir, "XDG_STATE_HOME="+dir, "SHARKFIN_TOKEN="+bot)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("sharkfin %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	react := func(seq int, emoji string) {
		t.Helper()
		rest(kaz, http.MethodPost, fmt.Sprintf("/api/v1/channels/dev/messages/%d/reactions", seq), `{"emoji":"`+emoji+`"}`)
	}
	state := filepath.Join(dir, "cursor")
	watch := func(format string) string {
		t.Helper()
		return cli("watch", "--once", "--burst", "300ms", "--state-file", state, "--format", format)
	}

	rest(kaz, http.MethodPost, "/api/v1/channels", `{"name":"dev","public":true}`)
	rest(bot, http.MethodPost, "/api/v1/channels/dev/join", "")
	cli("watch", "set", "dev", "mentions")
	cli("send", "dev", "plain")
	cli("send", "dev", "Ready to ship?", "--watch-reactions")

	// The first run ends on a message and leaves a cursor for reactions.
	rest(kaz, http.MethodPost, "/api/v1/channels/dev/messages", `{"body":"hi @bot"}`)
	if out := cli("watch", "--once", "--burst", "300ms", "--state-file", state, "--since", "0"); !strings.Contains(out, "hi @bot") {
		t.Fatalf("message watch: %q", out)
	}

	react(1, "👍")
	react(2, "👍")
	if out, want := watch("line"), "[#dev#2] kaz (user) reacted 👍 to your message: \"Ready to ship?\"\n"; out != want {
		t.Fatalf("got %q, want %q", out, want)
	}

	if out := cli("watch", "reactions", "all"); out != "default  all\n" {
		t.Fatalf("watch reactions: %q", out)
	}
	react(1, "🎉")
	var got map[string]any
	if err := json.Unmarshal([]byte(watch("json")), &got); err != nil {
		t.Fatal(err)
	}
	if got["type"] != "reaction" || got["emoji"] != "🎉" || got["target_seq"] != float64(1) || got["id"] != nil {
		t.Fatalf("json line: %v", got)
	}
}
