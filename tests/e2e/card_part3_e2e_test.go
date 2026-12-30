// SPDX-License-Identifier: Apache-2.0
package e2e

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Work-Fort/sharkfin-e2e/harness"
)

const e2ePart3Card = `[{"version":"1.0","createSurface":{"surfaceId":"main","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","components":[
{"id":"root","component":"Column","children":["title","ok"]},
{"id":"title","component":"Text","text":"Release v1"},
{"id":"ok","component":"Button","child":"t_ok","action":{"event":{"name":"approve","userMessage":"Approve"}}},
{"id":"t_ok","component":"Text","text":"Approve"}
]}}]`

const e2eRendererCall = `[{"version":"1.0","callRendererFunction":{"functionCallId":"call-1","callFunction":{"@call":"openUrl","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","args":{"url":"https://example.com"}}}}]`

// TestCardPart3: runs on SQLite and, with SHARKFIN_DB, on Postgres (migration
// 038). The agent sends a card; a callRendererFunction sent with `card update`
// is answered by the server and stores nothing; a reader reports an error of
// the card; only the sender (not the reporter) reads it, with the CLI too;
// the capabilities come back in the spec's shape.
func TestCardPart3(t *testing.T) {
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
	askerJWT := d.SignJWT("uuid-asker", "asker", "Asker", "agent")
	bobJWT := d.SignJWT("uuid-bob", "bob", "Bob", "user")
	asker, err := harness.NewWSClient(addr, askerJWT)
	if err != nil {
		t.Fatal(err)
	}
	defer asker.Close()
	bob, err := harness.NewWSClient(addr, bobJWT)
	if err != nil {
		t.Fatal(err)
	}
	defer bob.Close()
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
	mustOK(asker.Req("channel_create", map[string]any{"name": "design", "public": true}, "c1"))
	mustOK(bob.Req("channel_join", map[string]any{"channel": "design"}, "j1"))
	mustOK(asker.Req("send_message", map[string]any{"channel": "design", "body": "Please approve", "a2ui": json.RawMessage(e2ePart3Card)}, "s1"))

	dir := t.TempDir()
	cli := func(jwt string, args ...string) (string, error) {
		cmd := exec.Command(sharkfinBin, append(args, "--daemon", addr)...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "XDG_CONFIG_HOME="+dir, "XDG_STATE_HOME="+dir, "SHARKFIN_TOKEN="+jwt)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}

	// The CLI sends a callRendererFunction: the server answers it.
	file := filepath.Join(dir, "call.json")
	if err := os.WriteFile(file, []byte(e2eRendererCall), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := cli(askerJWT, "card", "update", "design#1", "--a2ui", file)
	if err != nil {
		t.Fatalf("card update (call): %v\n%s", err, out)
	}
	if !strings.Contains(out, "INVALID_FUNCTION_CALL") || !strings.Contains(out, `"functionCallId": "call-1"`) || !strings.Contains(out, `"revision": 1`) {
		t.Fatalf("answer to the call: %s", out)
	}
	// The card is still revision 1: nothing was stored.
	rev, err := cli(askerJWT, "card", "revision", "design#1")
	if err != nil || !strings.Contains(rev, `"latest_revision": 1`) {
		t.Fatalf("revision: %v\n%s", err, rev)
	}
	// The message of a function call is not part of a card.
	if err := os.WriteFile(file, []byte(`[{"version":"1.0","callAgentFunction":{"surfaceId":"main","functionCallId":"a","callFunction":{"@call":"f"}}}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err = cli(askerJWT, "card", "update", "design#1", "--a2ui", file); err == nil || !strings.Contains(out, "card update") {
		t.Fatalf("callAgentFunction must be refused with advice: %v\n%s", err, out)
	}

	// A reader reports an error; the sender reads it, the reporter may not.
	mustOK(bob.Req("a2ui_card_error", map[string]any{"channel": "design", "seq": 1, "revision": 1, "code": "VALIDATION_FAILED", "component_id": "title"}, "e1"))
	if env, _ := bob.Req("a2ui_card_error", map[string]any{"channel": "design", "seq": 1, "revision": 1, "code": "VALIDATION_FAILED", "message": "typed text"}, "e2"); env.OK == nil || *env.OK {
		t.Fatalf("a report with text must be refused: %+v", env)
	}
	out, err = cli(askerJWT, "card", "errors", "design#1")
	if err != nil || !strings.Contains(out, `"code": "VALIDATION_FAILED"`) || !strings.Contains(out, "title") || strings.Contains(out, "typed text") {
		t.Fatalf("card errors: %v\n%s", err, out)
	}
	if out, err = cli(bobJWT, "card", "errors", "design#1"); err == nil || !strings.Contains(out, "not found") {
		t.Fatalf("the reporter must not read the reports: %v\n%s", err, out)
	}

	// Capabilities, in the spec's shape.
	out, err = cli(bobJWT, "card", "capabilities")
	if err != nil || !strings.Contains(out, `"supportedCatalogIds"`) || !strings.Contains(out, "catalogs/basic/catalog.json") || strings.Contains(out, "inlineCatalogs") {
		t.Fatalf("capabilities: %v\n%s", err, out)
	}
}
