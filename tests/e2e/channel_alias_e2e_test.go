// SPDX-License-Identifier: Apache-2.0
package e2e

import (
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/Work-Fort/sharkfin-e2e/harness"
)

// TestChannelAliasesAfterRename covers rename auto-aliasing end to end: the
// old name keeps resolving over MCP (send, history), channel_list carries
// aliases without listing them as channels, the admin CLI seeds/lists/removes
// aliases, and a create on a held alias is refused.
func TestChannelAliasesAfterRename(t *testing.T) {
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

	alice := harness.NewClient(addr, d.SignJWT("uuid-alice", "alice", "Alice", "user"))
	if err := alice.Initialize(); err != nil {
		t.Fatal(err)
	}
	alice.ToolCall("user_list", map[string]any{})
	if err := d.GrantAdmin(sharkfinBin, "alice"); err != nil {
		t.Fatal(err)
	}

	call := func(name string, args map[string]any) string {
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

	call("channel_create", map[string]any{"name": "agent-alias-e2e", "public": true})
	call("send_message", map[string]any{"channel": "agent-alias-e2e", "message": "before rename"})
	call("channel_rename", map[string]any{"channel": "agent-alias-e2e", "name": "alias-e2e"})

	// Old name still sends and reads.
	call("send_message", map[string]any{"channel": "agent-alias-e2e", "message": "via alias"})
	hist := call("history", map[string]any{"channel": "Agent-Alias-E2E"})
	if !strings.Contains(hist, "before rename") || !strings.Contains(hist, "via alias") {
		t.Fatalf("history via alias missing messages: %s", hist)
	}

	var channels []struct {
		Name    string   `json:"name"`
		Aliases []string `json:"aliases"`
	}
	if err := json.Unmarshal([]byte(call("channel_list", map[string]any{})), &channels); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, ch := range channels {
		if ch.Name == "agent-alias-e2e" {
			t.Fatal("alias listed as a separate channel")
		}
		if ch.Name == "alias-e2e" {
			got = ch.Aliases
		}
	}
	if len(got) != 1 || got[0] != "agent-alias-e2e" {
		t.Fatalf("aliases = %v, want [agent-alias-e2e]", got)
	}

	// Creating a channel on the held alias is refused.
	r, err := alice.ToolCall("channel_create", map[string]any{"name": "agent-alias-e2e", "public": true})
	if err != nil {
		t.Fatal(err)
	}
	if r.Error == nil && !strings.Contains(strings.ToLower(r.Text), "exists") {
		t.Fatalf("channel_create on alias should fail, got %s", r.Text)
	}

	// Admin CLI: seed, list, remove.
	admin := func(args ...string) (string, error) {
		if dsn := os.Getenv("SHARKFIN_DB"); dsn != "" {
			args = append(args, "--db", dsn)
		}
		cmd := exec.Command(sharkfinBin, append([]string{"admin", "alias"}, args...)...)
		cmd.Env = append(os.Environ(),
			"XDG_CONFIG_HOME="+d.XDGDir()+"/config",
			"XDG_STATE_HOME="+d.XDGDir()+"/state",
		)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	if out, err := admin("add", "alias-e2e", "old-alias-e2e"); err != nil {
		t.Fatalf("alias add: %v %s", err, out)
	}
	out, err := admin("list", "alias-e2e")
	if err != nil || !strings.Contains(out, "#old-alias-e2e") || !strings.Contains(out, "#agent-alias-e2e") {
		t.Fatalf("alias list: %v %s", err, out)
	}
	call("send_message", map[string]any{"channel": "old-alias-e2e", "message": "seeded alias"})
	if out, err := admin("rm", "old-alias-e2e"); err != nil {
		t.Fatalf("alias rm: %v %s", err, out)
	}
	r, err = alice.ToolCall("send_message", map[string]any{"channel": "old-alias-e2e", "message": "gone"})
	if err != nil {
		t.Fatal(err)
	}
	if r.Error == nil && !strings.Contains(r.Text, "not found") {
		t.Fatalf("send to removed alias should fail, got %s", r.Text)
	}
}
