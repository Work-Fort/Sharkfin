// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/infra/sqlite/sqlitetest"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

// REST history must apply the same member-or-public rule as WS and MCP
// history, including when no policy file is configured.
func TestRESTListMessagesMembership(t *testing.T) {
	store, err := sqlitetest.Open(t)
	require.NoError(t, err)
	defer store.Close()

	alice, err := store.UpsertIdentity("uuid-alice", "alice", "Alice", "user", "user")
	require.NoError(t, err)
	bob, err := store.UpsertIdentity("uuid-bob", "bob", "Bob", "user", "user")
	require.NoError(t, err)
	_, err = store.UpsertIdentity("uuid-eve", "eve", "Eve", "agent", "agent")
	require.NoError(t, err)

	for _, c := range []struct {
		name, typ string
		public    bool
	}{
		{"open", "channel", true},
		{"secret", "channel", false},
		{"dm-alice-bob", "dm", false},
	} {
		id, err := store.CreateChannel(c.name, c.public, []string{alice.ID, bob.ID}, c.typ)
		require.NoError(t, err)
		_, _, err = store.SendMessage(id, alice.ID, "hello "+c.name, nil, nil, nil)
		require.NoError(t, err)
	}

	polPath := filepath.Join(t.TempDir(), "permissions.hujson")
	require.NoError(t, os.WriteFile(polPath, []byte(`{"channels": [{"channel": "*", "read": ["eve"]}]}`), 0600))
	polRel, err := policy.NewReloader(t.Context(), polPath, 0)
	require.NoError(t, err)
	defer polRel.Close()

	rest := NewRESTHandler(store, NewHub(nil), nil)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/channels/{channel}/messages", rest.handleListMessages)

	get := func(user, channel string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/channels/"+channel+"/messages", nil)
		req = req.WithContext(auth.ContextWithIdentity(req.Context(), auth.Identity{
			ID: "uuid-" + user, Username: user, DisplayName: user, Type: "user",
		}))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	require.Equal(t, http.StatusOK, get("eve", "open").Code)
	for _, ch := range []string{"secret", "dm-alice-bob"} {
		require.Equal(t, http.StatusOK, get("bob", ch).Code, ch)
		rec := get("eve", ch)
		require.Equal(t, http.StatusForbidden, rec.Code, ch)
		require.NotContains(t, rec.Body.String(), "hello", ch)
	}

	// No policy rule replaces being a member, not even one for every channel.
	rest.SetPolicy(polRel)
	require.Equal(t, http.StatusOK, get("eve", "open").Code)
	require.Equal(t, http.StatusForbidden, get("eve", "secret").Code)
	require.Equal(t, http.StatusForbidden, get("eve", "dm-alice-bob").Code)
}
