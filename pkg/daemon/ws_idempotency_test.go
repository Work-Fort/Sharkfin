// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra"
)

// wsIdempotencyEnv is a WebSocket server over one store; dial opens a connection as a user.
type wsIdempotencyEnv struct {
	store domain.Store
	dial  func(username string) *websocket.Conn
}

// wsIdempotencyBackends runs a test on SQLite and, when SHARKFIN_DB names one, on Postgres.
func wsIdempotencyBackends(t *testing.T, run func(t *testing.T, e *wsIdempotencyEnv)) {
	open := func(t *testing.T, dsn string) *wsIdempotencyEnv {
		store, err := infra.Open(dsn)
		require.NoError(t, err)
		t.Cleanup(func() { store.Close() })
		wh := NewWSHandler(store, NewHub(nil), NewPresenceHandler(20*time.Second), 20*time.Second, "test")
		var members []string
		for _, name := range []string{"alice", "bob"} {
			u, err := store.UpsertIdentity("uuid-"+name, name, name, "user", "user")
			require.NoError(t, err)
			require.NoError(t, store.SetUserRole(name, "user"))
			members = append(members, u.ID)
		}
		for _, name := range []string{"eng", "ops"} {
			_, err := store.CreateChannel(name, true, members, "channel")
			require.NoError(t, err)
		}
		return &wsIdempotencyEnv{store: store, dial: func(username string) *websocket.Conn {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				id := auth.Identity{ID: "uuid-" + username, Username: username, DisplayName: username, Type: "user"}
				wh.ServeHTTP(w, r.WithContext(auth.ContextWithIdentity(r.Context(), id)))
			}))
			t.Cleanup(srv.Close)
			conn, _, err := websocket.DefaultDialer.Dial(wsURL(srv), nil)
			require.NoError(t, err)
			t.Cleanup(func() { conn.Close() })
			return conn
		}}
	}
	t.Run("sqlite", func(t *testing.T) { run(t, open(t, t.TempDir()+"/sharkfin.db")) })
	t.Run("postgres", func(t *testing.T) {
		dsn := os.Getenv("SHARKFIN_DB")
		if !strings.HasPrefix(dsn, "postgres") {
			t.Skip("SHARKFIN_DB is not a Postgres DSN")
		}
		run(t, open(t, postgresSchema(t, dsn)))
	})
}

// A client that lost the reply to a send repeats it on its next connection.
func TestWSSend_IdempotencyKey(t *testing.T) {
	wsIdempotencyBackends(t, func(t *testing.T, e *wsIdempotencyEnv) {
		bob := e.dial("bob")
		wsReq(t, bob, "ping", nil, "ready")

		first := wsReq(t, e.dial("alice"), "send_message", map[string]any{"channel": "eng", "body": "one", "idempotency_key": "k1"}, "1")
		require.True(t, *first.OK, wsData(t, first.D))
		// The reply precedes the broadcast, and broadcasts from different
		// connections are unordered: hear "one" before sending on another one.
		require.Contains(t, wsData(t, readNewMessage(t, bob).D), `"one"`)

		alice := e.dial("alice")
		again := wsReq(t, alice, "send_message", map[string]any{"channel": "eng", "body": "one", "idempotency_key": "k1"}, "2")
		require.True(t, *again.OK, wsData(t, again.D))
		require.JSONEq(t, wsData(t, first.D), wsData(t, again.D))
		next := wsReq(t, alice, "send_message", map[string]any{"channel": "eng", "body": "two", "idempotency_key": "k2"}, "3")
		require.True(t, *next.OK)

		// Bob hears each message once: the retry, sent before "two" on the same
		// connection, was not broadcast.
		require.Contains(t, wsData(t, readNewMessage(t, bob).D), `"two"`)

		// Keys belong to one sender and one channel.
		other := wsReq(t, alice, "send_message", map[string]any{"channel": "ops", "body": "one", "idempotency_key": "k1"}, "4")
		require.False(t, *other.OK)
		require.Contains(t, wsData(t, other.D), domain.ErrIdempotencyKeyConflict.Error())
		require.True(t, *wsReq(t, bob, "send_message", map[string]any{"channel": "eng", "body": "mine", "idempotency_key": "k1"}, "5").OK)
	})
}

func TestWSSend_InvalidIdempotencyKey(t *testing.T) {
	wsIdempotencyBackends(t, func(t *testing.T, e *wsIdempotencyEnv) {
		alice := e.dial("alice")
		for _, key := range []string{"", strings.Repeat("k", 256), "a\x00b"} {
			resp := wsReq(t, alice, "send_message", map[string]any{"channel": "eng", "body": "x", "idempotency_key": key}, "bad")
			require.False(t, *resp.OK, "%q", key)
			require.Contains(t, wsData(t, resp.D), "idempotency_key must be")
		}
		require.True(t, *wsReq(t, alice, "send_message", map[string]any{"channel": "eng", "body": "x", "idempotency_key": strings.Repeat("k", 255)}, "ok").OK)
	})
}

// wsData returns an envelope's data as JSON.
func wsData(t *testing.T, d any) string {
	t.Helper()
	b, err := json.Marshal(d)
	require.NoError(t, err)
	return string(b)
}
