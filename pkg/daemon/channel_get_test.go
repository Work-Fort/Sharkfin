// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"encoding/json"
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

type getChannelResp struct {
	ID          int64    `json:"id"`
	UUID        string   `json:"uuid"`
	Name        string   `json:"name"`
	ParentUUID  string   `json:"parent_uuid"`
	ParentName  string   `json:"parent_name"`
	Public      bool     `json:"public"`
	Member      bool     `json:"member"`
	NotifyLevel string   `json:"notify_level"`
	Archived    *bool    `json:"archived"`
	ArchivedAt  string   `json:"archived_at"`
	ArchivedBy  string   `json:"archived_by"`
	Starred     bool     `json:"starred"`
	Aliases     []string `json:"aliases"`
}

func newGetChannelMux(rest *RESTHandler) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/channels/{channel}", rest.handleGetChannel)
	mux.HandleFunc("PATCH /api/v1/channels/{channel}", rest.handleUpdateChannel)
	mux.HandleFunc("POST /api/v1/channels/{channel}/archive", rest.handleArchiveChannel)
	return mux
}

func doGetChannelReq(mux *http.ServeMux, method, target, body string, ident auth.Identity) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, bytes.NewReader([]byte(body)))
	req = req.WithContext(auth.ContextWithIdentity(req.Context(), ident))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func TestRESTGetChannelNoPolicy(t *testing.T) {
	store, err := sqlitetest.Open(t)
	require.NoError(t, err)
	defer store.Close()

	alice, err := store.UpsertIdentity("auth-alice", "alice", "Alice", "user", "admin")
	require.NoError(t, err)
	require.NoError(t, store.SetUserRole("alice", "admin"))
	bob, err := store.UpsertIdentity("auth-bob", "bob", "Bob", "user", "user")
	require.NoError(t, err)
	require.NoError(t, store.SetUserRole("bob", "user"))
	_, err = store.UpsertIdentity("auth-carol", "carol", "Carol", "user", "user")
	require.NoError(t, err)
	require.NoError(t, store.SetUserRole("carol", "user"))

	pubID, err := store.CreateChannel("agent-infra", true, []string{alice.ID, bob.ID}, "channel")
	require.NoError(t, err)
	_, err = store.CreateChannel("secret", false, []string{bob.ID}, "channel")
	require.NoError(t, err)
	require.NoError(t, store.SetChannelStarred(pubID, bob.ID, true))
	dmName, _, err := store.OpenDM(alice.ID, bob.ID, "bob")
	require.NoError(t, err)

	rest := NewRESTHandler(store, NewHub(nil), nil)
	mux := newGetChannelMux(rest)

	aliceAuth := auth.Identity{ID: "auth-alice", Username: "alice", DisplayName: "Alice", Type: "user"}
	bobAuth := auth.Identity{ID: "auth-bob", Username: "bob", DisplayName: "Bob", Type: "user"}
	carolAuth := auth.Identity{ID: "auth-carol", Username: "carol", DisplayName: "Carol", Type: "user"}

	get := func(target string, ident auth.Identity) (*httptest.ResponseRecorder, getChannelResp) {
		rec := doGetChannelReq(mux, http.MethodGet, target, "", ident)
		var out getChannelResp
		if rec.Code == http.StatusOK {
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out), rec.Body.String())
		}
		return rec, out
	}

	// Canonical name, member caller: membership, notify level and star are hydrated.
	rec, ch := get("/api/v1/channels/agent-infra", bobAuth)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, pubID, ch.ID)
	require.Equal(t, "agent-infra", ch.Name)
	require.NotEmpty(t, ch.UUID)
	require.True(t, ch.Public)
	require.True(t, ch.Member)
	require.Equal(t, "mentions", ch.NotifyLevel)
	require.True(t, ch.Starred)
	require.NotNil(t, ch.Archived, "archived must always be emitted")
	require.False(t, *ch.Archived)
	require.NotContains(t, rec.Body.String(), "body", "metadata only")
	chUUID := ch.UUID

	// Rename: old name becomes an alias; lookup by alias, #name, UUID and
	// padded #name all return the canonical channel.
	require.Equal(t, http.StatusOK, doGetChannelReq(mux, http.MethodPatch, "/api/v1/channels/agent-infra", `{"name":"infra"}`, aliceAuth).Code)
	for _, target := range []string{
		"/api/v1/channels/infra",
		"/api/v1/channels/%23infra",
		"/api/v1/channels/%20%23infra%20",
		"/api/v1/channels/" + chUUID,
		"/api/v1/channels/agent-infra",
		"/api/v1/channels/%23Agent-Infra",
	} {
		rec, ch = get(target, carolAuth)
		require.Equal(t, http.StatusOK, rec.Code, "%s: %s", target, rec.Body.String())
		require.Equal(t, "infra", ch.Name, target)
		require.Equal(t, chUUID, ch.UUID, target)
		require.Equal(t, []string{"agent-infra"}, ch.Aliases, target)
		require.False(t, ch.Member, target)
		require.Empty(t, ch.NotifyLevel, target)
	}

	// Private channel: member allowed; non-member without rename_channel denied;
	// non-member with rename_channel (admin) allowed.
	rec, ch = get("/api/v1/channels/secret", bobAuth)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.False(t, ch.Public)
	require.True(t, ch.Member)
	rec, _ = get("/api/v1/channels/secret", carolAuth)
	require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
	rec, ch = get("/api/v1/channels/secret", aliceAuth)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.False(t, ch.Member)

	// Missing, DM and blank refs.
	rec, _ = get("/api/v1/channels/missing", bobAuth)
	require.Equal(t, http.StatusNotFound, rec.Code)
	rec, _ = get("/api/v1/channels/"+dmName, bobAuth)
	require.Equal(t, http.StatusNotFound, rec.Code)
	rec, _ = get("/api/v1/channels/%20", bobAuth)
	require.Equal(t, http.StatusBadRequest, rec.Code)
	rec, _ = get("/api/v1/channels/%23", bobAuth)
	require.Equal(t, http.StatusBadRequest, rec.Code)

	// Archived channels are returned with archived: true.
	require.Equal(t, http.StatusOK, doGetChannelReq(mux, http.MethodPost, "/api/v1/channels/infra/archive", "", aliceAuth).Code)
	rec, ch = get("/api/v1/channels/infra", bobAuth)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.NotNil(t, ch.Archived)
	require.True(t, *ch.Archived)
	require.NotEmpty(t, ch.ArchivedAt)
	require.Equal(t, "alice", ch.ArchivedBy)
}

func TestRESTGetChannelPolicy(t *testing.T) {
	store, err := sqlitetest.Open(t)
	require.NoError(t, err)
	defer store.Close()

	owner, err := store.UpsertIdentity("auth-owner", "owner", "Owner", "user", "user")
	require.NoError(t, err)
	for _, u := range []string{"deployer", "reader", "stranger"} {
		_, err := store.UpsertIdentity("auth-"+u, u, u, "service", "user")
		require.NoError(t, err)
	}
	_, err = store.CreateChannel("secret", false, []string{owner.ID}, "channel")
	require.NoError(t, err)
	_, err = store.CreateChannel("locked", true, []string{owner.ID}, "channel")
	require.NoError(t, err)

	polPath := filepath.Join(t.TempDir(), "policy.hujson")
	require.NoError(t, os.WriteFile(polPath, []byte(`{
		"channels": [
			{"channel": "secret", "read": ["reader"], "manage": ["deployer"]},
			{"channel": "locked", "read": ["reader"], "manage": ["deployer"]}
		]
	}`), 0600))
	polRel, err := policy.NewReloader(t.Context(), polPath, 0)
	require.NoError(t, err)
	defer polRel.Close()

	rest := NewRESTHandler(store, NewHub(nil), nil)
	rest.SetPolicy(polRel)
	mux := newGetChannelMux(rest)

	ident := func(u string) auth.Identity {
		return auth.Identity{ID: "auth-" + u, Username: u, DisplayName: u, Type: "service"}
	}

	for _, ch := range []string{"secret", "locked"} {
		// manage only (no read, non-member) -> metadata.
		rec := doGetChannelReq(mux, http.MethodGet, "/api/v1/channels/"+ch, "", ident("deployer"))
		require.Equal(t, http.StatusOK, rec.Code, "%s: %s", ch, rec.Body.String())
		var out getChannelResp
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
		require.Equal(t, ch, out.Name)
		require.False(t, out.Member)

		// read only -> metadata of public channels: no rule replaces being a
		// member of a private one.
		want := http.StatusOK
		if ch == "secret" {
			want = http.StatusForbidden
		}
		rec = doGetChannelReq(mux, http.MethodGet, "/api/v1/channels/"+ch, "", ident("reader"))
		require.Equal(t, want, rec.Code, "%s: %s", ch, rec.Body.String())

		// neither -> forbidden.
		rec = doGetChannelReq(mux, http.MethodGet, "/api/v1/channels/"+ch, "", ident("stranger"))
		require.Equal(t, http.StatusForbidden, rec.Code, "%s: %s", ch, rec.Body.String())
	}

	// Missing channel stays 404 under policy.
	rec := doGetChannelReq(mux, http.MethodGet, "/api/v1/channels/missing", "", ident("deployer"))
	require.Equal(t, http.StatusNotFound, rec.Code)
}
