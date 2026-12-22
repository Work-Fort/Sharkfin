// SPDX-License-Identifier: Apache-2.0
package e2e

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/Work-Fort/sharkfin-e2e/harness"
)

// TestSenderAccount: runs on SQLite and, with SHARKFIN_DB, on Postgres. Two
// workers share one identity but use different provider accounts. Each message
// keeps the account it was sent with, on every way to read it.
func TestSenderAccount(t *testing.T) {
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
	token := d.SignJWT("uuid-worker", "worker", "Worker", "agent")
	ws, err := harness.NewWSClient(addr, token)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	if err := d.GrantAdmin(sharkfinBin, "worker"); err != nil {
		t.Fatal(err)
	}
	mcp := harness.NewClient(addr, token)
	if err := mcp.Initialize(); err != nil {
		t.Fatal(err)
	}
	refs := 0
	wsOK := func(typ string, args map[string]any) json.RawMessage {
		t.Helper()
		refs++
		env, err := ws.Req(typ, args, fmt.Sprintf("r%d", refs))
		if err != nil {
			t.Fatal(err)
		}
		if env.OK == nil || !*env.OK {
			t.Fatalf("%s failed: %s", typ, env.D)
		}
		return env.D
	}
	rest := func(method, path string, body any, want int) []byte {
		t.Helper()
		raw, _ := json.Marshal(body)
		req, _ := http.NewRequest(method, "http://"+addr+path, bytes.NewReader(raw))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		out, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != want {
			t.Fatalf("%s %s: %d %s", method, path, resp.StatusCode, out)
		}
		return out
	}
	tool := func(name string, args map[string]any) string {
		t.Helper()
		res, err := mcp.ToolCall(name, args)
		if err != nil || res.Error != nil {
			t.Fatalf("%s: %v %+v", name, err, res.Error)
		}
		return res.Text
	}
	cli := func(metadataFile string, args ...string) []byte {
		t.Helper()
		cmd := exec.Command(sharkfinBin, append(args, "--daemon", addr)...)
		cmd.Env = append(os.Environ(), "SHARKFIN_TOKEN="+token, "SHARKFIN_SENDER_METADATA=",
			"SHARKFIN_SENDER_METADATA_FILE="+metadataFile, "XDG_CONFIG_HOME="+t.TempDir(),
			"SHARKFIN_CLIENT_CERT=", "SHARKFIN_CLIENT_KEY=", "SHARKFIN_CA_CERT=")
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("sharkfin %v: %v %s", args, err, stderr.String())
		}
		return out
	}

	const messages = "/api/v1/channels/work/messages"
	wsOK("channel_create", map[string]any{"name": "work", "public": true})
	rest(http.MethodPut, "/api/v1/me/metadata",
		map[string]any{"model": "live", "account": "claude-live", "profile_revision": "9", "hold_target": "agent:live"}, http.StatusOK)

	want := map[string]map[string]string{"none": {"model": "live"}}
	dir := t.TempDir()
	for round := range 2 {
		for _, account := range []string{"claude-work", "claude-home"} {
			sender := map[string]string{"account": account, "profile_revision": fmt.Sprint(13 + round),
				"hold_target": "worker:wkr_" + account}
			meta, _ := json.Marshal(map[string]any{"sender_metadata": sender})
			file := filepath.Join(dir, account+".json")
			raw, _ := json.Marshal(sender)
			if err := os.WriteFile(file, raw, 0o600); err != nil {
				t.Fatal(err)
			}
			name := func(via string) string {
				body := fmt.Sprintf("%s %s %d", via, account, round)
				want[body] = sender
				return body
			}
			rest(http.MethodPost, messages, map[string]any{"body": name("rest"), "metadata": json.RawMessage(meta)}, http.StatusCreated)
			wsOK("send_message", map[string]any{"channel": "work", "body": name("ws"), "metadata": string(meta)})
			tool("send_message", map[string]any{"channel": "work", "message": name("mcp"), "metadata": string(meta)})
			cli(file, "send", "work", name("cli"))
		}
	}
	rest(http.MethodPost, messages, map[string]any{"body": "none"}, http.StatusCreated)
	rest(http.MethodPost, messages, map[string]any{"body": "bad",
		"metadata": map[string]any{"sender_metadata": map[string]any{"profile_revision": 13}}}, http.StatusBadRequest)

	rest(http.MethodPost, messages, map[string]any{"body": "bad",
		"metadata": map[string]any{"sender_metadata": map[string]any{"hold_target": "worker:*"}}}, http.StatusBadRequest)

	// A retry after an account change returns the original.
	for i, account := range []string{"claude-work", "claude-home"} {
		raw := rest(http.MethodPost, messages, map[string]any{"body": "retry", "idempotency_key": "k1",
			"metadata": map[string]any{"sender_metadata": map[string]any{"account": account}},
		}, []int{http.StatusCreated, http.StatusOK}[i])
		if !bytes.Contains(raw, []byte("claude-work")) || bytes.Contains(raw, []byte("claude-home")) {
			t.Fatalf("retry %d: %s", i, raw)
		}
	}
	want["retry"] = map[string]string{"account": "claude-work"}

	var wsHist struct {
		Messages json.RawMessage `json:"messages"`
	}
	if err := json.Unmarshal(wsOK("history", map[string]any{"channel": "work", "limit": 100}), &wsHist); err != nil {
		t.Fatal(err)
	}
	for via, raw := range map[string][]byte{
		"ws":   wsHist.Messages,
		"rest": rest(http.MethodGet, messages+"?limit=100", nil, http.StatusOK),
		"mcp":  []byte(tool("history", map[string]any{"channel": "work", "limit": 100})),
		"cli":  cli("", "history", "work", "--limit", "100", "--format", "json"),
	} {
		var list []struct {
			Body     string `json:"body"`
			Metadata string `json:"metadata"`
		}
		if err := json.Unmarshal(raw, &list); err != nil {
			t.Fatalf("%s: %v: %s", via, err, raw)
		}
		got := map[string]map[string]string{}
		for _, m := range list {
			var meta struct {
				Sender map[string]string `json:"sender_metadata"`
			}
			if err := json.Unmarshal([]byte(m.Metadata), &meta); err != nil {
				t.Fatalf("%s: %q: %v", via, m.Body, err)
			}
			got[m.Body] = meta.Sender
		}
		if len(list) != len(want) || !reflect.DeepEqual(got, want) {
			t.Errorf("%s history:\n got %v\nwant %v", via, got, want)
		}
	}
}
