// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra/sqlite/sqlitetest"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

func defaultChannelStore(t *testing.T) domain.Store {
	t.Helper()
	store, err := sqlitetest.Open(t)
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
	require.Equal(t, "alerts:none,missing:mentions,ops:mentions", settings[domain.SettingAutoJoinChannels])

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

// failingSettings is a store whose settings table cannot be read one by one.
type failingSettings struct{ domain.Store }

func (failingSettings) GetSetting(string) (string, error) {
	return "", errors.New("database is locked")
}

func TestMigrateDefaultChannelsStopsOnReadError(t *testing.T) {
	store := defaultChannelStore(t)
	require.NoError(t, migrateDefaultChannels(store, nil))
	_, err := SetServerSetting(store, domain.SettingAutoJoinChannels, "")
	require.NoError(t, err)

	require.ErrorContains(t, migrateDefaultChannels(failingSettings{store}, []string{"general"}), "database is locked")
	general, err := store.GetChannelByName("general")
	require.NoError(t, err)
	require.Empty(t, general.DefaultLevel, "a read error must not bring back a flag an admin removed")
}

func TestMigrateDefaultChannelsCreatesListedChannelsOnce(t *testing.T) {
	store := defaultChannelStore(t)
	require.NoError(t, migrateDefaultChannels(store, []string{"general", "news", "not a name", "7f3c1f0e-3d3e-4c43-9a51-1f8a1c2b3d4e"}))
	settings, err := ServerSettings(store)
	require.NoError(t, err)
	require.Equal(t, "general:all,news:mentions", settings[domain.SettingAutoJoinChannels])
	news, err := store.GetChannelByName("news")
	require.NoError(t, err)
	require.True(t, news.Public)

	require.NoError(t, migrateDefaultChannels(store, []string{"later"}))
	_, err = store.GetChannelByName("later")
	require.ErrorIs(t, err, domain.ErrChannelNotFound)
}

func TestMigrateDefaultChannelsIsAtomic(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.db")
	store, err := sqlitetest.OpenAt(path)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	_, err = store.CreateChannel("ops", true, nil, "channel")
	require.NoError(t, err)
	db, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	defer db.Close()
	_, err = db.Exec(`CREATE TRIGGER no_marker BEFORE INSERT ON settings
		WHEN NEW.key = 'default_channels_migrated' BEGIN SELECT RAISE(ABORT, 'crash'); END`)
	require.NoError(t, err)

	require.ErrorContains(t, migrateDefaultChannels(store, []string{"ops"}), "crash")
	ops, err := store.GetChannelByName("ops")
	require.NoError(t, err)
	require.Empty(t, ops.DefaultLevel, "no flag is set unless the migration is recorded")

	_, err = db.Exec("DROP TRIGGER no_marker")
	require.NoError(t, err)
	require.NoError(t, migrateDefaultChannels(store, []string{"ops"}))
	ops, err = store.GetChannelByName("ops")
	require.NoError(t, err)
	require.Equal(t, domain.NotifyMentions, ops.DefaultLevel)
}

// Writing auto_join_channels sets the same flags as channel_set_default, so it
// needs the same rights.
func TestSetAutoJoinNeedsDefaultChannelRights(t *testing.T) {
	env := newWSTestEnv(t)
	for _, name := range []string{"ops", "extra", "locked"} {
		_, err := env.store.CreateChannel(name, true, nil, "channel")
		require.NoError(t, err)
	}
	require.NoError(t, env.store.ReplaceDefaultChannels(map[int64]string{}))
	// Rae may change settings but not default channels.
	require.NoError(t, env.store.GrantPermission("user", "manage_roles"))
	watcher := connectUser(t, env, "watcher")
	rae, adele := connectUser(t, env, "rae"), connectUser(t, env, "adele")
	grantAdmin(t, env, "adele")

	path := filepath.Join(t.TempDir(), "policy.hujson")
	require.NoError(t, os.WriteFile(path, []byte(`{"groups": {"admin": ["adele"]}, "channels": [
		{"channel": "*", "read": ["*"]},
		{"channel": "ops", "read": ["*"], "manage": ["adele", "rae"]},
		{"channel": "extra", "read": ["*"], "manage": ["adele", "rae"]},
	]}`), 0o600))
	pol, err := policy.NewReloader(t.Context(), path, 0)
	require.NoError(t, err)
	defer pol.Close()
	rest := NewRESTHandler(env.store, env.hub, nil)
	rest.SetPolicy(pol)
	env.wh.SetPolicy(pol)

	put := func(who, value string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]string{"key": domain.SettingAutoJoinChannels, "value": value})
		req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/settings", bytes.NewReader(body))
		ident, err := env.store.GetIdentityByUsername(who)
		require.NoError(t, err)
		req = req.WithContext(auth.ContextWithIdentity(req.Context(), auth.Identity{ID: ident.AuthID, Username: who, Type: "user"}))
		rec := httptest.NewRecorder()
		rest.handleAdminSetSetting(rec, req)
		return rec
	}
	defaults := func() string {
		settings, err := ServerSettings(env.store)
		require.NoError(t, err)
		return settings[domain.SettingAutoJoinChannels]
	}
	set := map[string]any{"key": domain.SettingAutoJoinChannels, "value": "ops"}

	rec := put("rae", "ops")
	require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), permSetDefaultChannel)
	denied := wsReq(t, rae, "set_setting", set, "s1")
	require.True(t, denied.OK != nil && !*denied.OK, "%+v", denied)
	mcpSrv := &SharkfinMCP{store: env.store, hub: env.hub, policy: pol}
	var call mcp.CallToolRequest
	call.Params.Arguments = set
	res, err := mcpSrv.handleSettingsSet(context.WithValue(t.Context(), usernameKey, "rae"), call)
	require.NoError(t, err)
	require.True(t, res.IsError)
	require.Empty(t, defaults())

	rec = put("adele", "ops,locked")
	require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), "manage locked")
	require.Empty(t, defaults(), "one refused channel refuses the whole list")

	// A channel whose flag stays the same needs no right and sends no event.
	locked, err := env.store.GetChannelByName("locked")
	require.NoError(t, err)
	require.NoError(t, env.store.SetChannelDefault(locked.ID, domain.NotifyAll))
	require.Equal(t, http.StatusOK, put("adele", "locked,ops").Code)
	require.Equal(t, http.StatusForbidden, put("adele", "ops").Code, "removing a flag needs manage too")
	allowed := wsReq(t, adele, "set_setting", map[string]any{"key": domain.SettingAutoJoinChannels, "value": "locked,extra"}, "s2")
	require.True(t, allowed.OK != nil && *allowed.OK, "%+v", allowed)
	require.Equal(t, "extra:all,locked:all", defaults())

	var got []string
	for len(got) < 3 {
		msg := readWSEnvelope(t, watcher)
		if msg.Type != domain.EventChannelUpdated {
			continue
		}
		d := msg.D.(map[string]any)
		state := "off"
		if d["default"] == true {
			state = "on"
		}
		got = append(got, d["name"].(string)+" "+state)
	}
	require.Equal(t, []string{"ops on", "extra on", "ops off"}, got)
}
