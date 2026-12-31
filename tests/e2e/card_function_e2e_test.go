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

const e2eFunctionCatalog = "https://agents.example.com/catalogs/orders.json"

const e2eFunctionCard = `[{"version":"1.0","createSurface":{"surfaceId":"main","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","components":[
{"id":"root","component":"Column","children":["name"]},
{"id":"name","component":"Text","text":{"@call":"lookupCustomer","catalogId":"` + e2eFunctionCatalog + `","args":{"query":"Ada"}}}
]}}]`

// TestCardFunctionCLIRespond: a viewer calls a function of an open card over
// the WebSocket. With no handler connected the answer is AGENT_OFFLINE; with
// one, the agent's connection gets the call and `sharkfin card respond`
// answers it. Someone who did not send the card cannot answer.
func TestCardFunctionCLIRespond(t *testing.T) {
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
	connect := func(jwt string) *harness.WSClient {
		t.Helper()
		c, err := harness.NewWSClient(addr, jwt)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(c.Close)
		return c
	}
	asker, bob := connect(askerJWT), connect(bobJWT)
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
	mustOK(asker.Req("send_message", map[string]any{"channel": "design", "body": "Customer", "a2ui": json.RawMessage(e2eFunctionCard)}, "s1"))

	respond := func(jwt, callID string) string {
		t.Helper()
		dir := t.TempDir()
		cmd := exec.Command(sharkfinBin, "card", "respond", callID, "--response", "-", "--daemon", addr)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "XDG_CONFIG_HOME="+dir, "XDG_STATE_HOME="+dir, "SHARKFIN_TOKEN="+jwt)
		cmd.Stdin = strings.NewReader(`{"version":"1.0","agentFunctionResponse":{"functionCallId":"fc-1","value":"Ada Lovelace"}}`)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("card respond: %v\n%s", err, out)
		}
		return string(out)
	}
	call := func(requestID string) map[string]any {
		return map[string]any{"channel": "design", "seq": "1", "revision": 1, "request_id": requestID, "call": map[string]any{
			"version": "1.0", "callAgentFunction": map[string]any{
				"surfaceId": "main", "functionCallId": "fc-1",
				"callFunction": map[string]any{"@call": "lookupCustomer", "catalogId": e2eFunctionCatalog, "args": map[string]any{"query": "Ada"}},
			}}}
	}

	if got := string(mustOK(bob.Req("card_function_call", call("r1"), "f1"))); !strings.Contains(got, "AGENT_OFFLINE") {
		t.Fatalf("with no handler: %s", got)
	}

	mustOK(asker.Req("card_function_handler", map[string]any{"registered": true}, "h1"))
	if err := bob.Send("card_function_call", call("r2"), "f2"); err != nil {
		t.Fatal(err)
	}
	var event struct {
		CallID string `json:"call_id"`
		Actor  string `json:"actor_username"`
	}
	for event.CallID == "" {
		env, err := asker.Read()
		if err != nil {
			t.Fatal(err)
		}
		if env.Type == "card.function_call" {
			if err := json.Unmarshal(env.D, &event); err != nil {
				t.Fatal(err)
			}
		}
	}
	if event.Actor != "bob" {
		t.Fatalf("actor = %q", event.Actor)
	}

	if out := respond(bobJWT, event.CallID); !strings.Contains(out, `"accepted": false`) {
		t.Fatalf("only the sender may answer: %s", out)
	}
	if out := respond(askerJWT, event.CallID); !strings.Contains(out, `"accepted": true`) {
		t.Fatalf("card respond: %s", out)
	}
	for {
		env, err := bob.Read()
		if err != nil {
			t.Fatal(err)
		}
		if env.Ref == "f2" {
			if got := string(mustOK(env, nil)); !strings.Contains(got, "Ada Lovelace") {
				t.Fatalf("answer = %s", got)
			}
			break
		}
	}
	if out := respond(askerJWT, event.CallID); !strings.Contains(out, `"accepted": false`) {
		t.Fatalf("a finished call takes no second answer: %s", out)
	}
}
