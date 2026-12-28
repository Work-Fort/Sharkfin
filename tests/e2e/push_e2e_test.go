// SPDX-License-Identifier: Apache-2.0
package e2e

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Work-Fort/sharkfin-e2e/harness"
)

// A DM wakes the registered phone through the relay without telling the relay
// anything about it. The phone then fetches it. Nothing is sent once the
// registration is gone.
func TestE2E_PushWakeAndFetch(t *testing.T) {
	maybeParallel(t)
	type call struct {
		header http.Header
		path   string
		body   string
	}
	calls := make(chan call, 10)
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		calls <- call{r.Header, r.Method + " " + r.URL.Path, string(b)}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer relay.Close()

	addr, err := harness.FreePort()
	if err != nil {
		t.Fatal(err)
	}
	d, err := harness.StartDaemon(sharkfinBin, addr, harness.WithPushRelayURL(relay.URL))
	if err != nil {
		t.Fatal(err)
	}
	defer d.StopFatal(t)
	alice := d.SignJWT("uuid-alice", "alice", "Alice", "user")
	bob := newMCPClient(t, d, "uuid-bob", "bob", "Bob", "user")
	tool := func(name string, args map[string]any) {
		t.Helper()
		if r, err := bob.ToolCall(name, args); err != nil || r.Error != nil {
			t.Fatalf("%s: err=%v rpc=%+v", name, err, r.Error)
		}
	}
	rest := func(method, path, body string, into any) {
		t.Helper()
		req, _ := http.NewRequest(method, "http://"+addr+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+alice)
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
		if into != nil {
			if err := json.Unmarshal(b, into); err != nil {
				t.Fatalf("%s %s: %v in %s", method, path, err, b)
			}
		}
	}

	var info struct {
		RelayOrigin string             `json:"relay_origin"`
		Key         struct{ X string } `json:"sender_public_key_jwk"`
	}
	rest(http.MethodGet, "/api/v1/push/sender-info", "", &info)
	if info.RelayOrigin != relay.URL {
		t.Fatalf("relay origin %q, want %q", info.RelayOrigin, relay.URL)
	}
	rest(http.MethodPost, "/api/v1/me/push-registrations", fmt.Sprintf(
		`{"relay":{"registration_id":"reg-1","generation":1,"wake_token":"the-grant","expires_at":%q}}`,
		time.Now().Add(time.Hour).UTC().Format(time.RFC3339)), nil)

	type page struct {
		Notifications []struct{ Body string }
		NextCursor    string `json:"next_cursor"`
	}
	var start, missed page
	rest(http.MethodGet, "/api/v1/me/notifications?surface=mobile", "", &start)
	if start.NextCursor == "" { // ProtoJSON leaves out 0
		start.NextCursor = "0"
	}
	tool("dm_open", map[string]any{"username": "alice"})
	tool("send_message", map[string]any{"channel": "dm-alice-bob", "message": "meet me at noon"})

	select {
	case c := <-calls:
		if c.path != "POST /v1/wake" || c.header.Get("Authorization") != "DPoP the-grant" || c.header.Get("Idempotency-Key") == "" {
			t.Fatalf("wake %s with %v", c.path, c.header)
		}
		if strings.Contains(c.body, "noon") || strings.Contains(c.body, "bob") {
			t.Fatalf("the wake has content: %s", c.body)
		}
		parts := strings.Split(c.header.Get("DPoP"), ".")
		if len(parts) != 3 {
			t.Fatalf("proof %q", c.header.Get("DPoP"))
		}
		x, _ := base64.RawURLEncoding.DecodeString(info.Key.X)
		sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
		if len(x) != ed25519.PublicKeySize || !ed25519.Verify(x, []byte(parts[0]+"."+parts[1]), sig) {
			t.Fatal("the proof isn't signed with the key of sender-info")
		}
	case <-time.After(15 * time.Second):
		t.Fatal("no wake")
	}
	rest(http.MethodGet, "/api/v1/me/notifications?surface=mobile&since="+start.NextCursor, "", &missed)
	if len(missed.Notifications) != 1 || missed.Notifications[0].Body != "meet me at noon" {
		t.Fatalf("fetched %+v", missed)
	}

	rest(http.MethodDelete, "/api/v1/me/push-registrations/reg-1", "", nil)
	tool("send_message", map[string]any{"channel": "dm-alice-bob", "message": "second"})
	select {
	case c := <-calls:
		t.Fatalf("wake after removal: %+v", c)
	case <-time.After(5 * time.Second): // longer than the interval between wakes
	}
}
