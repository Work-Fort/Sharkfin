// SPDX-License-Identifier: Apache-2.0
package client

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// TestAuthSchemeFollowsKey covers every path that sends the key: dial,
// reconnect, JSON REST calls and streamed uploads.
func TestAuthSchemeFollowsKey(t *testing.T) {
	for _, tc := range []struct{ name, key, scheme string }{
		{"agent key", "sfk_test", "Bearer"},
		{"session", "sf_sess_test", "Bearer"},
		{"external key", "wf-svc_test", "ApiKey-v1"},
		{"prefix not at start", "x-sfk_test", "ApiKey-v1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			type seen struct{ path, auth string }
			reqs := make(chan seen, 16)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				reqs <- seen{r.URL.Path, r.Header.Get("Authorization")}
				if r.URL.Path != "/ws" {
					w.WriteHeader(http.StatusCreated)
					_, _ = w.Write([]byte(`{}`))
					return
				}
				conn, err := upgrader.Upgrade(w, r, nil)
				if err != nil {
					return
				}
				defer conn.Close()
				for {
					// "drop" makes the server hang up, to force a reconnect.
					if _, msg, err := conn.ReadMessage(); err != nil || string(msg) == "drop" {
						return
					}
				}
			}))
			defer srv.Close()

			// Values are never printed, only which request was wrong.
			check := func(what, path string) {
				t.Helper()
				select {
				case got := <-reqs:
					if got.path != path {
						t.Fatalf("%s: request path = %q, want %q", what, got.path, path)
					}
					if got.auth != tc.scheme+" "+tc.key {
						scheme, _, _ := strings.Cut(got.auth, " ")
						t.Errorf("%s: wrong Authorization header (scheme %q, want %q)", what, scheme, tc.scheme)
					}
				case <-time.After(5 * time.Second):
					t.Fatalf("%s: no request", what)
				}
			}

			ctx := context.Background()
			c, err := Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/ws", WithAPIKey(tc.key),
				WithReconnect(func(int) time.Duration { return time.Millisecond }))
			if err != nil {
				t.Fatalf("Dial: %v", err)
			}
			check("dial", "/ws")

			const uploadPath = "/api/v1/channels/general/attachments"
			rest := NewRESTClient(srv.URL, WithAPIKey(tc.key))
			for name, tr := range map[string]restTransport{"Client": c.rest(), "RESTClient": rest.transport} {
				if _, err := tr.do(ctx, http.MethodPost, "/api/v1/auth/register", nil, nil); err != nil {
					t.Fatalf("%s REST: %v", name, err)
				}
				check(name+" REST", "/api/v1/auth/register")
				if _, err := tr.doStream(ctx, http.MethodPost, uploadPath, strings.NewReader("x"), 1, "text/plain", nil); err != nil {
					t.Fatalf("%s upload: %v", name, err)
				}
				check(name+" upload", uploadPath)
			}

			if err := c.conn.WriteMessage(websocket.TextMessage, []byte("drop")); err != nil {
				t.Fatal(err)
			}
			check("reconnect", "/ws")
			for ev := range c.Events() {
				if ev.Type == "reconnect" {
					break
				}
			}
			_ = c.Close()
		})
	}
}

func TestNoAuthorizationHeaderWithoutKey(t *testing.T) {
	h := http.Header{}
	setAuth(h, "")
	if len(h) != 0 {
		t.Errorf("headers = %v, want none", h)
	}
}
