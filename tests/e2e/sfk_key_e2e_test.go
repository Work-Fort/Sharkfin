// SPDX-License-Identifier: Apache-2.0
package e2e

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Work-Fort/sharkfin-e2e/harness"
	client "github.com/Work-Fort/sharkfin/client/go"
)

// TestE2E_SharkfinKeyAsAPIKey uses one of Sharkfin's own sfk_ keys everywhere
// an API key can be given. A local-mode daemon has no external key validator,
// so the key only works when it is sent as Bearer.
func TestE2E_SharkfinKeyAsAPIKey(t *testing.T) {
	maybeParallel(t)
	dir := t.TempDir()
	db := harness.AltDB(t)

	jwks := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"keys":[]}`))
	}))
	t.Cleanup(jwks.Close)

	flowKey := "sfk_" + strings.Repeat("cd", 32)
	seedPath := filepath.Join(dir, "seed.json")
	if err := os.WriteFile(seedPath, localSeed(t, "http://127.0.0.1:1", jwks.URL, flowKey), 0o400); err != nil {
		t.Fatal(err)
	}
	d := startLocalDaemon(t, dir, db, "--seed-file", seedPath)
	d.waitHealthy(t)

	// requirePosted checks that flow's message reached #general.
	requirePosted := func(t *testing.T, body string) {
		t.Helper()
		code, raw := d.request(t, flowKey, http.MethodGet, "/api/v1/channels/general/messages", "")
		if code != http.StatusOK || !strings.Contains(string(raw), body) {
			t.Fatalf("message %q not in #general: %d %s", body, code, raw)
		}
	}

	t.Run("go client", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		c, err := client.Dial(ctx, "ws://"+d.addr+"/ws", client.WithAPIKey(flowKey))
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		defer c.Close()
		if err := c.Register(ctx); err != nil {
			t.Fatalf("register: %v", err)
		}
		if _, err := c.SendMessage(ctx, "general", "from the websocket client", nil); err != nil {
			t.Fatalf("send: %v", err)
		}
		requirePosted(t, "from the websocket client")
	})

	t.Run("go rest client", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		c := client.NewRESTClient(d.base, client.WithAPIKey(flowKey))
		defer c.Close()
		if err := c.Register(ctx); err != nil {
			t.Fatalf("register: %v", err)
		}
		if _, err := c.SendMessage(ctx, "general", "from the rest client", nil); err != nil {
			t.Fatalf("send: %v", err)
		}
		requirePosted(t, "from the rest client")
	})

	t.Run("mcp bridge", func(t *testing.T) {
		bridge, err := harness.StartBridgeEnv(sharkfinBin, d.addr, t.TempDir(), flowKey)
		if err != nil {
			t.Fatal(err)
		}
		defer bridge.Kill()
		if _, err := bridge.Send(map[string]any{
			"jsonrpc": "2.0", "id": 1, "method": "initialize",
			"params": map[string]any{
				"protocolVersion": "2025-03-26",
				"capabilities":    map[string]any{},
				"clientInfo":      map[string]string{"name": "sfk-e2e", "version": "0.1"},
			},
		}); err != nil {
			t.Fatalf("initialize: %v", err)
		}
		if _, err := bridge.Send(map[string]any{
			"jsonrpc": "2.0", "id": 2, "method": "tools/call",
			"params": map[string]any{
				"name":      "send_message",
				"arguments": map[string]any{"channel": "general", "message": "from the bridge"},
			},
		}); err != nil {
			t.Fatalf("send_message: %v", err)
		}
		requirePosted(t, "from the bridge")
	})

	t.Run("history command", func(t *testing.T) {
		const body = "for the history command"
		if code, raw := d.request(t, flowKey, http.MethodPost, "/api/v1/channels/general/messages", `{"body":"`+body+`"}`); code != http.StatusCreated {
			t.Fatalf("post: %d %s", code, raw)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, sharkfinBin, "history", "general", "--daemon", d.addr)
		cfg := t.TempDir()
		cmd.Dir = cfg
		cmd.Env = append(os.Environ(), "SHARKFIN_API_KEY="+flowKey, "XDG_CONFIG_HOME="+cfg, "XDG_STATE_HOME="+cfg)
		out, err := cmd.CombinedOutput()
		if err != nil || !strings.Contains(string(out), body) {
			t.Fatalf("history: %v\n%s", err, out)
		}
	})
}
