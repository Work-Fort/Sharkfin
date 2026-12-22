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
	"reflect"
	"strings"
	"testing"

	"github.com/Work-Fort/sharkfin-e2e/harness"
)

// TestAnswerAccount: runs on SQLite and, with SHARKFIN_DB, on Postgres. Two
// workers share one identity but use different provider accounts. Each card
// answer, checklist tick and button press keeps the account it was sent with
// on every way to read it, and an invalid record leaves the card unanswered.
func TestAnswerAccount(t *testing.T) {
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
	tokens := map[string]string{
		"asker": d.SignJWT("uuid-asker", "asker", "Asker", "agent"),
		// The identity the auth stub gives the bridge's API key.
		"bridge": d.SignJWT("00000000-0000-0000-0000-000000000001", "bridge", "Bridge", "service"),
	}
	conns := map[string]*harness.WSClient{}
	for name, token := range tokens {
		c, err := harness.NewWSClient(addr, token)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		conns[name] = c
		if err := d.GrantAdmin(sharkfinBin, name); err != nil {
			t.Fatal(err)
		}
	}
	mcp := harness.NewClient(addr, tokens["bridge"])
	if err := mcp.Initialize(); err != nil {
		t.Fatal(err)
	}
	refs := 0
	ws := func(who, typ string, args map[string]any) json.RawMessage {
		t.Helper()
		refs++
		env, err := conns[who].Req(typ, args, fmt.Sprintf("r%d", refs))
		if err != nil {
			t.Fatal(err)
		}
		if env.OK == nil || !*env.OK {
			t.Fatalf("%s failed: %s", typ, env.D)
		}
		return env.D
	}
	rest := func(who, method, path string, body any, want int) []byte {
		t.Helper()
		raw, _ := json.Marshal(body)
		req, _ := http.NewRequest(method, "http://"+addr+path, bytes.NewReader(raw))
		req.Header.Set("Authorization", "Bearer "+tokens[who])
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		out, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != want {
			t.Fatalf("%s %s: %d (want %d) %s", method, path, resp.StatusCode, want, out)
		}
		return out
	}
	tool := func(name string, args map[string]any) []byte {
		t.Helper()
		res, err := mcp.ToolCall(name, args)
		if err != nil || res.Error != nil {
			t.Fatalf("%s: %v %+v", name, err, res.Error)
		}
		return []byte(res.Text)
	}
	// bridge calls a tool through `sharkfin mcp-bridge` with the record in
	// the environment.
	bridge := func(record, name string, args map[string]any) []byte {
		t.Helper()
		var in bytes.Buffer
		enc := json.NewEncoder(&in)
		_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{
			"protocolVersion": "2025-03-26", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "e2e", "version": "1"}}})
		_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"})
		_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": 2, "method": "tools/call", "params": map[string]any{"name": name, "arguments": args}})
		cmd := exec.Command(sharkfinBin, "mcp-bridge", "--daemon", addr, "--api-key", "test-api-key", "--log-level", "disabled")
		cmd.Env = append(os.Environ(), "SHARKFIN_SENDER_METADATA="+record,
			"SHARKFIN_SENDER_METADATA_FILE=", "XDG_CONFIG_HOME="+t.TempDir(),
			"SHARKFIN_CLIENT_CERT=", "SHARKFIN_CLIENT_KEY=", "SHARKFIN_CA_CERT=")
		cmd.Stdin = &in
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("mcp-bridge: %v %s", err, stderr.String())
		}
		for _, line := range strings.Split(string(out), "\n") {
			var resp struct {
				ID     int `json:"id"`
				Result struct {
					IsError bool                    `json:"isError"`
					Content []struct{ Text string } `json:"content"`
				} `json:"result"`
			}
			if json.Unmarshal([]byte(line), &resp) == nil && resp.ID == 2 && !resp.Result.IsError && len(resp.Result.Content) > 0 {
				return []byte(resp.Result.Content[0].Text)
			}
		}
		t.Fatalf("mcp-bridge %s: %s %s", name, out, stderr.String())
		return nil
	}

	ws("asker", "channel_create", map[string]any{"name": "work", "public": true})
	ws("bridge", "channel_join", map[string]any{"channel": "work"})
	rest("bridge", http.MethodPut, "/api/v1/me/metadata",
		map[string]any{"model": "live", "account": "claude-live", "profile_revision": "9"}, http.StatusOK)

	idOf := func(raw []byte) int64 {
		t.Helper()
		var out struct {
			ID int64 `json:"id"`
		}
		if err := json.Unmarshal(raw, &out); err != nil || out.ID == 0 {
			t.Fatalf("no id: %v %s", err, raw)
		}
		return out.ID
	}
	replyOf := func(raw []byte) int64 {
		t.Helper()
		var out struct {
			ReplyID  int64 `json:"reply_id"`
			Response struct {
				ReplyID int64 `json:"reply_message_id"`
			} `json:"response"`
		}
		if err := json.Unmarshal(raw, &out); err != nil || out.ReplyID+out.Response.ReplyID == 0 {
			t.Fatalf("no reply id: %v %s", err, raw)
		}
		return max(out.ReplyID, out.Response.ReplyID)
	}
	options := []map[string]any{{"label": "x"}, {"label": "y"}}
	question := func() int64 {
		return idOf(rest("asker", http.MethodPost, "/api/v1/channels/work/ask",
			map[string]any{"question": "q", "options": options, "for": []string{"bridge"}}, http.StatusCreated))
	}
	checklist := func() int64 {
		return idOf(rest("asker", http.MethodPost, "/api/v1/channels/work/ask",
			map[string]any{"question": "steps", "options": options, "for": []string{"bridge"}, "checklist": true}, http.StatusCreated))
	}
	card := func() int64 {
		return idOf(rest("asker", http.MethodPost, "/api/v1/channels/work/messages",
			map[string]any{"body": "card", "a2ui": json.RawMessage(e2eCard)}, http.StatusCreated))
	}
	kinds := []struct {
		create                   func() int64
		restPath, wsType, mcpTyp string
		args                     map[string]any
	}{
		{question, "a2ui-respond", "a2ui_respond", "a2ui_respond", map[string]any{"choices": []string{"A"}}},
		{checklist, "a2ui-checklist", "a2ui_checklist_toggle", "a2ui_checklist_toggle", map[string]any{"item_id": "A", "checked": true}},
		{card, "card-actions", "a2ui_card_action", "", map[string]any{"revision": 1, "click_id": "c",
			"action": map[string]any{"name": "approve", "surfaceId": "main", "sourceComponentId": "ok"}}},
	}

	want := map[int64]map[string]string{}
	for _, k := range kinds {
		args := func(id int64, sender any) map[string]any {
			out := map[string]any{}
			for key, v := range k.args {
				out[key] = v
			}
			if id != 0 {
				out["message_id"] = id
			}
			if sender != nil {
				out["sender_metadata"] = sender
			}
			return out
		}
		path := func(id int64) string { return fmt.Sprintf("/api/v1/messages/%d/%s", id, k.restPath) }
		for i, account := range []string{"claude-work", "claude-home"} {
			sender := map[string]string{"account": account, "profile_revision": fmt.Sprint(13 + i)}
			raw, _ := json.Marshal(sender)

			// An invalid record is a 400 and leaves the card open: the valid
			// answer after it is accepted.
			id := k.create()
			rest("bridge", http.MethodPost, path(id), args(0, map[string]any{"profile_revision": 13}), http.StatusBadRequest)
			want[replyOf(rest("bridge", http.MethodPost, path(id), args(0, sender), http.StatusOK))] = sender
			want[replyOf(ws("bridge", k.wsType, args(k.create(), sender)))] = sender
			if k.mcpTyp != "" {
				want[replyOf(tool(k.mcpTyp, args(k.create(), string(raw))))] = sender
				want[replyOf(bridge(string(raw), k.mcpTyp, args(k.create(), nil)))] = sender
			}
		}
		want[replyOf(rest("bridge", http.MethodPost, path(k.create()), args(0, nil), http.StatusOK))] = map[string]string{"model": "live"}
	}

	var hist struct {
		Messages json.RawMessage `json:"messages"`
	}
	if err := json.Unmarshal(ws("bridge", "history", map[string]any{"channel": "work", "limit": 100}), &hist); err != nil {
		t.Fatal(err)
	}
	for via, raw := range map[string][]byte{
		"ws":   hist.Messages,
		"rest": rest("bridge", http.MethodGet, "/api/v1/channels/work/messages?limit=100", nil, http.StatusOK),
		"mcp":  tool("history", map[string]any{"channel": "work", "limit": 100}),
	} {
		var list []struct {
			ID       int64  `json:"id"`
			From     string `json:"from"`
			Metadata string `json:"metadata"`
		}
		if err := json.Unmarshal(raw, &list); err != nil {
			t.Fatalf("%s: %v: %s", via, err, raw)
		}
		got := map[int64]map[string]string{}
		for _, m := range list {
			if m.From != "bridge" {
				continue
			}
			var meta struct {
				Sender map[string]string `json:"sender_metadata"`
			}
			if err := json.Unmarshal([]byte(m.Metadata), &meta); err != nil {
				t.Fatalf("%s: %d: %v", via, m.ID, err)
			}
			got[m.ID] = meta.Sender
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s history:\n got %v\nwant %v", via, got, want)
		}
	}
}
