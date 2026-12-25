// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra/sqlite/sqlitetest"
)

func TestValidateAndNormalizeSetting(t *testing.T) {
	tests := []struct {
		name    string
		key     string
		raw     string
		want    string
		wantErr bool
	}{
		{name: "session_ttl valid", key: domain.SettingSessionTTL, raw: " 48h ", want: "48h0m0s"},
		{name: "session_ttl clear", key: domain.SettingSessionTTL, raw: "   ", want: ""},
		{name: "session_ttl too short", key: domain.SettingSessionTTL, raw: "30s", wantErr: true},
		{name: "session_ttl invalid", key: domain.SettingSessionTTL, raw: "bogus", wantErr: true},
		{name: "presence_timeout valid", key: domain.SettingPresenceTimeout, raw: "30s", want: "30s"},
		{name: "presence_timeout clear", key: domain.SettingPresenceTimeout, raw: "", want: ""},
		{name: "presence_timeout too short", key: domain.SettingPresenceTimeout, raw: "2s", wantErr: true},
		{name: "presence_timeout invalid", key: domain.SettingPresenceTimeout, raw: "nope", wantErr: true},
		{name: "alertmanager_channel hash stripped", key: domain.SettingAlertmanagerChannel, raw: " #ops-alerts ", want: "ops-alerts"},
		{name: "alertmanager_channel clear", key: domain.SettingAlertmanagerChannel, raw: "", want: ""},
		{name: "alertmanager_channel reserved all", key: domain.SettingAlertmanagerChannel, raw: "all", wantErr: true},
		{name: "alertmanager_channel invalid chars", key: domain.SettingAlertmanagerChannel, raw: "bad channel!", wantErr: true},
		{name: "custom key trimmed", key: "custom_note", raw: " hello ", want: "hello"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := validateAndNormalizeSetting(tc.key, tc.raw)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}
}

func TestDynamicPongTimeoutAndAlertmanagerChannelOverrides(t *testing.T) {
	store, err := sqlitetest.Open(t)
	require.NoError(t, err)
	defer store.Close()

	bus := domain.NewEventBus()
	hub := NewHub(bus)
	ph := NewPresenceHandler(20 * time.Second)
	ph.SetStore(store)
	ws := NewWSHandler(store, hub, ph, 20*time.Second, "test")

	require.Equal(t, 20*time.Second, ph.effectivePongTimeout())
	require.Equal(t, 20*time.Second, ws.effectivePongTimeout())

	require.NoError(t, store.SetSetting(domain.SettingPresenceTimeout, "45s"))
	require.Equal(t, 45*time.Second, ph.effectivePongTimeout())
	require.Equal(t, 45*time.Second, ws.effectivePongTimeout())

	// Too small value falls back safely to startup default.
	require.NoError(t, store.SetSetting(domain.SettingPresenceTimeout, "1s"))
	require.Equal(t, 20*time.Second, ph.effectivePongTimeout())
	require.Equal(t, 20*time.Second, ws.effectivePongTimeout())

	// Clearing value reverts to startup default.
	require.NoError(t, store.SetSetting(domain.SettingPresenceTimeout, ""))
	require.Equal(t, 20*time.Second, ph.effectivePongTimeout())

	// Alertmanager routes to DB-overridden channel, then falls back on empty.
	amHandler := newAlertmanagerWebhookHandler(store, hub, "secret", "alerts")
	payload := []byte(`{"status":"firing","alerts":[{"status":"firing","labels":{"alertname":"DiskFull"}}]}`)

	require.NoError(t, store.SetSetting(domain.SettingAlertmanagerChannel, "ops-alerts"))
	req := httptest.NewRequest(http.MethodPost, "/api/v1/webhooks/alertmanager", bytes.NewReader(payload))
	req.Header.Set("Authorization", "Bearer secret")
	rec := httptest.NewRecorder()
	amHandler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var resp struct {
		Channel string `json:"channel"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	require.Equal(t, "ops-alerts", resp.Channel)

	require.NoError(t, store.SetSetting(domain.SettingAlertmanagerChannel, ""))
	req = httptest.NewRequest(http.MethodPost, "/api/v1/webhooks/alertmanager", bytes.NewReader(payload))
	req.Header.Set("Authorization", "Bearer secret")
	rec = httptest.NewRecorder()
	amHandler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	require.Equal(t, "alerts", resp.Channel)
}

func TestRESTAndWSSetSettingValidation(t *testing.T) {
	store, hub, _ := notifTestSetup(t)
	_, err := store.UpsertIdentity("sub-admin", "adminuser", "Admin", "user", domain.RoleAdmin)
	require.NoError(t, err)
	require.NoError(t, store.SetUserRole("adminuser", domain.RoleSuperAdmin))

	rest := NewRESTHandler(store, hub, nil)
	mux := http.NewServeMux()
	mux.HandleFunc("PUT /api/v1/admin/settings", rest.handleAdminSetSetting)

	adminCtx := auth.ContextWithIdentity(t.Context(), auth.Identity{
		ID:       "sub-admin",
		Username: "adminuser",
		Type:     "user",
	})

	// Valid alertmanager channel normalizes leading '#'.
	req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/settings", strings.NewReader(`{"key":"alertmanager_channel","value":"#infra-alerts"}`)).WithContext(adminCtx)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	got, err := store.GetSetting(domain.SettingAlertmanagerChannel)
	require.NoError(t, err)
	require.Equal(t, "infra-alerts", got)

	// Invalid session_ttl returns 400 BadRequest.
	req = httptest.NewRequest(http.MethodPut, "/api/v1/admin/settings", strings.NewReader(`{"key":"session_ttl","value":"10s"}`)).WithContext(adminCtx)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	require.Equal(t, http.StatusBadRequest, rec.Code)

	// WS set_setting validates identically.
	ph := NewPresenceHandler(20 * time.Second)
	ws := NewWSHandler(store, hub, ph, 20*time.Second, "test")
	sendCh := make(chan []byte, 4)

	ws.handleWSSetSetting(sendCh, "r1", json.RawMessage(`{"key":"presence_timeout","value":"2s"}`), "adminuser")
	var reply struct {
		OK bool `json:"ok"`
		D  struct {
			Message string `json:"message"`
		} `json:"d"`
	}
	require.NoError(t, json.Unmarshal(<-sendCh, &reply))
	require.False(t, reply.OK)
	require.Contains(t, reply.D.Message, "presence_timeout")

	ws.handleWSSetSetting(sendCh, "r2", json.RawMessage(`{"key":"presence_timeout","value":"35s"}`), "adminuser")
	require.NoError(t, json.Unmarshal(<-sendCh, &reply))
	require.True(t, reply.OK)
	gotPT, err := store.GetSetting(domain.SettingPresenceTimeout)
	require.NoError(t, err)
	require.Equal(t, "35s", gotPT)
}
