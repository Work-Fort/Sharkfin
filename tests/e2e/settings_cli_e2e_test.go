// SPDX-License-Identifier: Apache-2.0
package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/Work-Fort/sharkfin-e2e/harness"
)

// TestCLISettingsParityWebhooksAPIKeysMentionGroups covers the CLI commands for
// what the web UI has under Settings: webhooks, API keys and mention groups. Each
// is created, listed and deleted against a live daemon, and refused to a user who
// may not change it.
func TestCLISettingsParityWebhooksAPIKeysMentionGroups(t *testing.T) {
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

	// cli runs the command as the owner of token and returns its two outputs.
	cli := func(t *testing.T, token string, args ...string) (stdout, stderr string, err error) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		dir := t.TempDir()
		cmd := exec.CommandContext(ctx, sharkfinBin, append(args, "--daemon", addr)...)
		cmd.Dir = dir
		for _, kv := range os.Environ() {
			if !strings.HasPrefix(kv, "SHARKFIN_") {
				cmd.Env = append(cmd.Env, kv)
			}
		}
		cmd.Env = append(cmd.Env, "XDG_CONFIG_HOME="+dir, "XDG_STATE_HOME="+dir, "SHARKFIN_TOKEN="+token,
			// A race-enabled binary otherwise sleeps for 1s when it exits.
			"GORACE=atexit_sleep_ms=0")
		var out, errOut bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &errOut
		err = cmd.Run()
		return out.String(), errOut.String(), err
	}
	must := func(t *testing.T, token string, args ...string) string {
		t.Helper()
		out, errOut, err := cli(t, token, args...)
		if err != nil {
			t.Fatalf("%v: %v\n%s%s", args, err, out, errOut)
		}
		return out
	}
	refused := func(t *testing.T, token, want string, args ...string) {
		t.Helper()
		out, errOut, err := cli(t, token, args...)
		if err == nil || !strings.Contains(errOut, want) {
			t.Fatalf("%v: err %v, want an error with %q\n%s%s", args, err, want, out, errOut)
		}
	}
	list := func(t *testing.T, token string, args ...string) []map[string]any {
		t.Helper()
		out := must(t, token, append(args, "--json")...)
		var items []map[string]any
		if err := json.Unmarshal([]byte(out), &items); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
		return items
	}

	// Sign both in, so that alice can become an admin and bob a group member.
	must(t, aliceToken, "webhook", "list")
	must(t, bobToken, "webhook", "list")
	if err := d.GrantAdmin(sharkfinBin, "alice"); err != nil {
		t.Fatal(err)
	}

	t.Run("webhooks", func(t *testing.T) {
		const hook = "https://hooks.example.com/a?x=1&y=2"
		must(t, aliceToken, "webhook", "create", hook, "--format", "proto")
		hooks := list(t, aliceToken, "webhook", "list")
		if len(hooks) != 1 || hooks[0]["url"] != hook || hooks[0]["format"] != "proto" {
			t.Fatalf("webhooks = %v", hooks)
		}
		id := hooks[0]["id"].(string)

		// Webhooks are private to their owner.
		if got := list(t, bobToken, "webhook", "list"); len(got) != 0 {
			t.Fatalf("bob sees %v", got)
		}
		refused(t, bobToken, "404", "webhook", "update", id, "--format", "legacy")
		refused(t, bobToken, "no webhook", "webhook", "delete", id)

		must(t, aliceToken, "webhook", "update", id, "--format", "legacy")
		must(t, aliceToken, "webhook", "create", hook) // keeps the ID and format
		hooks = list(t, aliceToken, "webhook", "list")
		if len(hooks) != 1 || hooks[0]["id"] != id || hooks[0]["format"] != "legacy" {
			t.Fatalf("webhooks after update = %v", hooks)
		}
		must(t, aliceToken, "webhook", "delete", id)
		if got := list(t, aliceToken, "webhook", "list"); len(got) != 0 {
			t.Fatalf("webhooks after delete = %v", got)
		}
	})

	t.Run("api keys", func(t *testing.T) {
		for _, args := range [][]string{{"list"}, {"list", "--all"}, {"create", "mine"}, {"revoke", "x"}} {
			refused(t, bobToken, "permission denied: manage_roles", append([]string{"api-key"}, args...)...)
		}

		out, errOut, err := cli(t, aliceToken, "api-key", "create", "ci", "--principal", "ci-bot", "--expires", "never")
		if err != nil {
			t.Fatalf("api-key create: %v\n%s", err, errOut)
		}
		secret := strings.TrimSuffix(out, "\n")
		if !strings.HasPrefix(secret, "sfk_") || strings.ContainsAny(secret, " \n") {
			t.Fatal("standard output is not the secret alone")
		}
		if strings.Contains(errOut, secret) {
			t.Fatal("the secret is in standard error too")
		}
		must(t, secret, "webhook", "list") // the key signs in

		keys := list(t, aliceToken, "api-key", "list", "--principal", "ci-bot")
		if len(keys) != 1 || keys[0]["name"] != "ci" || keys[0]["expires_at"] != nil || keys[0]["key"] != nil {
			t.Fatalf("keys of ci-bot = %v", keys)
		}
		must(t, aliceToken, "api-key", "create", "own")
		own := list(t, aliceToken, "api-key", "list")
		if len(own) != 1 || own[0]["principal"] != "alice" || own[0]["expires_at"] == nil {
			t.Fatalf("alice's own keys = %v", own)
		}
		if all := list(t, aliceToken, "api-key", "list", "--all"); len(all) != 2 {
			t.Fatalf("all keys = %v", all)
		}

		must(t, aliceToken, "api-key", "revoke", keys[0]["id"].(string))
		refused(t, secret, "401", "webhook", "list")
		if keys = list(t, aliceToken, "api-key", "list", "--principal", "ci-bot"); len(keys) != 1 || keys[0]["revoked_at"] == nil {
			t.Fatalf("keys after revoke = %v", keys)
		}
	})

	t.Run("mention groups", func(t *testing.T) {
		must(t, aliceToken, "mention-group", "create", "design")
		must(t, aliceToken, "mention-group", "add-member", "design", "bob")
		groups := list(t, bobToken, "mention-group", "list")
		if len(groups) != 1 || groups[0]["slug"] != "design" || groups[0]["created_by"] != "alice" {
			t.Fatalf("groups = %v", groups)
		}
		if m, _ := groups[0]["members"].([]any); len(m) != 1 || m[0] != "bob" {
			t.Fatalf("members = %v", groups[0]["members"])
		}

		// Only the creator may change a group.
		refused(t, bobToken, "only the group creator", "mention-group", "add-member", "design", "alice")
		refused(t, bobToken, "only the group creator", "mention-group", "remove-member", "design", "bob")
		refused(t, bobToken, "only the group creator", "mention-group", "delete", "design")

		must(t, aliceToken, "mention-group", "remove-member", "design", "bob")
		if groups = list(t, aliceToken, "mention-group", "list"); len(groups) != 1 || groups[0]["members"] != nil {
			t.Fatalf("groups after remove-member = %v", groups)
		}

		// A role handle is a group too, but not one for these commands.
		must(t, aliceToken, "handle", "claim", "on-call")
		if groups = list(t, aliceToken, "mention-group", "list"); len(groups) != 1 {
			t.Fatalf("groups with a handle = %v", groups)
		}
		refused(t, aliceToken, "role handle", "mention-group", "delete", "on-call")

		must(t, aliceToken, "mention-group", "delete", "design")
		if groups = list(t, aliceToken, "mention-group", "list"); len(groups) != 0 {
			t.Fatalf("groups after delete = %v", groups)
		}
	})
}
