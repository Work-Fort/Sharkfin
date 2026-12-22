// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra/sqlite"
)

func defaultChannelStore(t *testing.T) domain.Store {
	t.Helper()
	store, err := sqlite.Open(":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func connect(t *testing.T, store domain.Store, name string) *domain.Identity {
	t.Helper()
	ctx := auth.ContextWithIdentity(t.Context(), auth.Identity{ID: "sub-" + name, Username: name, Type: "user"})
	_, ident, err := provisionCaller(ctx, store, nil)
	require.NoError(t, err)
	return ident
}

func TestDefaultChannelsOnlyReachNewUsers(t *testing.T) {
	store := defaultChannelStore(t)
	id, err := store.CreateChannel("ops", true, nil, "channel")
	require.NoError(t, err)
	member := func(ident *domain.Identity) bool {
		ok, err := store.IsChannelMember(id, ident.ID)
		require.NoError(t, err)
		return ok
	}

	old := connect(t, store, "old")
	require.False(t, member(old))
	require.NoError(t, store.SetChannelDefault(id, domain.NotifyMentions))
	connect(t, store, "old")
	require.False(t, member(old), "someone already here does not join")

	fresh := connect(t, store, "fresh")
	_, level, err := store.GetChannelNotifyLevel(id, fresh.ID)
	require.NoError(t, err)
	require.Equal(t, domain.NotifyMentions, level)

	require.NoError(t, store.SetChannelPublic(id, false))
	require.False(t, member(connect(t, store, "late")), "a private channel is not joined")
}

func TestMigrateDefaultChannelsKeepsAutoJoin(t *testing.T) {
	store := defaultChannelStore(t)
	for _, name := range []string{"alerts", "ops"} {
		_, err := store.CreateChannel(name, true, nil, "channel")
		require.NoError(t, err)
	}
	_, err := store.CreateChannel("secret", false, nil, "channel")
	require.NoError(t, err)
	require.NoError(t, store.SetSetting(domain.SettingAutoJoinChannels, "alerts:none,gone:all"))

	require.NoError(t, migrateDefaultChannels(store, []string{"ops", "alerts", "secret", "missing"}))
	settings, err := ServerSettings(store)
	require.NoError(t, err)
	require.Equal(t, "alerts:none,ops:mentions", settings[domain.SettingAutoJoinChannels])

	_, err = SetServerSetting(store, domain.SettingAutoJoinChannels, "")
	require.NoError(t, err)
	require.NoError(t, migrateDefaultChannels(store, []string{"ops"}))
	settings, err = ServerSettings(store)
	require.NoError(t, err)
	require.Empty(t, settings[domain.SettingAutoJoinChannels], "the migration runs once")
}

func TestSetServerSettingAutoJoinRejectsUnusableChannels(t *testing.T) {
	store := defaultChannelStore(t)
	id, err := store.CreateChannel("secret", false, nil, "channel")
	require.NoError(t, err)
	_, err = SetServerSetting(store, domain.SettingAutoJoinChannels, "general,nowhere")
	require.ErrorContains(t, err, "nowhere")
	_, err = SetServerSetting(store, domain.SettingAutoJoinChannels, "secret")
	require.ErrorIs(t, err, domain.ErrDefaultChannelPrivate)
	// One that went private after it was flagged does not block saving the list.
	require.NoError(t, store.SetChannelDefault(id, domain.NotifyAll))
	_, err = SetServerSetting(store, domain.SettingAutoJoinChannels, "general,secret")
	require.NoError(t, err)
}

func TestChannelDefaultREST(t *testing.T) {
	store := defaultChannelStore(t)
	_, err := store.CreateChannel("ops", true, nil, "channel")
	require.NoError(t, err)
	_, err = store.CreateChannel("secret", false, nil, "channel")
	require.NoError(t, err)
	for name, role := range map[string]string{"adele": "admin", "kaz": "user"} {
		_, err := store.UpsertIdentity("sub-"+name, name, name, "user", role)
		require.NoError(t, err)
		require.NoError(t, store.SetUserRole(name, role))
	}
	rest := NewRESTHandler(store, NewHub(nil), nil)
	mux := http.NewServeMux()
	mux.HandleFunc("PATCH /api/v1/channels/{channel}", rest.handleUpdateChannel)
	mux.HandleFunc("GET /api/v1/channels", rest.handleListChannels)
	do := func(who, method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req = req.WithContext(auth.ContextWithIdentity(req.Context(), auth.Identity{ID: "sub-" + who, Username: who, Type: "user"}))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	rec := do("kaz", http.MethodPatch, "/api/v1/channels/ops", `{"default":true}`)
	require.Equal(t, http.StatusForbidden, rec.Code)
	require.Contains(t, rec.Body.String(), permSetDefaultChannel)

	rec = do("adele", http.MethodPatch, "/api/v1/channels/ops", `{"default":true}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), `"default":true`)
	require.Contains(t, do("kaz", http.MethodGet, "/api/v1/channels", "").Body.String(), `"default":true`)

	require.Equal(t, http.StatusBadRequest, do("adele", http.MethodPatch, "/api/v1/channels/secret", `{"default":true}`).Code)
	require.Equal(t, http.StatusBadRequest, do("adele", http.MethodPatch, "/api/v1/channels/ops", `{"default":true,"public":true}`).Code)
	require.Equal(t, http.StatusNotFound, do("adele", http.MethodPatch, "/api/v1/channels/nope", `{"default":true}`).Code)

	rec = do("adele", http.MethodPatch, "/api/v1/channels/ops", `{"default":false}`)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), `"default":false`)
}

func TestMediaMaxUploadSetting(t *testing.T) {
	f := newMediaFixture(t, nil, MediaConfig{MaxUpload: 4096})
	require.EqualValues(t, 4096, f.rest.media.MaxUpload(), "the flag counts while the setting is unset")
	_, err := SetServerSetting(f.store, domain.SettingMediaMaxUpload, "8")
	require.NoError(t, err)
	code, _ := f.upload(t, "alice", "open", "a.png", "image/png", testPNG(t, 8, 8))
	require.Equal(t, http.StatusRequestEntityTooLarge, code)
	require.Contains(t, f.do("alice", http.MethodGet, "/api/v1/media/config", nil, nil).Body.String(), `"max_upload_bytes":8`)
	_, err = SetServerSetting(f.store, domain.SettingMediaMaxUpload, "lots")
	require.Error(t, err)
	_, err = SetServerSetting(f.store, domain.SettingMediaMaxUpload, "")
	require.NoError(t, err)
	code, _ = f.upload(t, "alice", "open", "a.png", "image/png", testPNG(t, 8, 8))
	require.Equal(t, http.StatusCreated, code)
}
