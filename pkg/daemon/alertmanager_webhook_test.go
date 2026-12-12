// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra/sqlite"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

func TestAlertmanagerWebhookAuthAndFormatting(t *testing.T) {
	store, err := sqlite.Open(":memory:")
	require.NoError(t, err)
	defer store.Close()

	bus := domain.NewEventBus()
	sub := bus.Subscribe(domain.EventMessageNew)
	defer sub.Close()

	hub := NewHub(bus)
	h := newAlertmanagerWebhookHandler(store, hub, "super-secret-token", "alerts")

	payload := []byte(`{
		"version": "4",
		"groupKey": "{}:{alertname=\"HighMemory\"}",
		"status": "firing",
		"receiver": "sharkfin-alerts",
		"groupLabels": {"alertname": "HighMemory"},
		"commonLabels": {"alertname": "HighMemory", "severity": "critical"},
		"commonAnnotations": {"summary": "Memory usage above 90%"},
		"externalURL": "https://alerts.example.com",
		"alerts": [
			{
				"status": "firing",
				"labels": {"alertname": "HighMemory", "instance": "node-1:9100", "severity": "critical"},
				"annotations": {"summary": "Memory usage at 94% on node-1"},
				"startsAt": "2026-12-11T08:00:00Z"
			},
			{
				"status": "firing",
				"labels": {"alertname": "HighMemory", "instance": "node-2:9100", "severity": "critical"},
				"annotations": {},
				"startsAt": "2026-12-11T08:01:00Z"
			}
		]
	}`)

	// Missing or invalid secret must be rejected with 401.
	req := httptest.NewRequest(http.MethodPost, "/api/v1/webhooks/alertmanager", bytes.NewReader(payload))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusUnauthorized, rec.Code)

	req = httptest.NewRequest(http.MethodPost, "/api/v1/webhooks/alertmanager", bytes.NewReader(payload))
	req.Header.Set("Authorization", "Bearer wrong-secret")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusUnauthorized, rec.Code)

	// Invalid JSON must be rejected with 400.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/webhooks/alertmanager", strings.NewReader("{bad"))
	req.Header.Set("Authorization", "Bearer super-secret-token")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusBadRequest, rec.Code)

	// Valid Bearer token creates #alerts, stores one grouped message, and broadcasts event.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/webhooks/alertmanager", bytes.NewReader(payload))
	req.Header.Set("Authorization", "Bearer super-secret-token")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var resp struct {
		ID      int64  `json:"id"`
		Channel string `json:"channel"`
		Alerts  int    `json:"alerts"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	require.Equal(t, "alerts", resp.Channel)
	require.Equal(t, 2, resp.Alerts)
	require.NotZero(t, resp.ID)

	ch, err := store.GetChannelByName("alerts")
	require.NoError(t, err)
	require.True(t, ch.Public)

	msgs, err := store.GetMessages(ch.ID, nil, nil, 10, nil)
	require.NoError(t, err)
	require.Len(t, msgs, 1)
	require.Equal(t, "alertmanager", msgs[0].From)
	require.Contains(t, msgs[0].Body, "[FIRING:2] HighMemory (critical)")
	require.Contains(t, msgs[0].Body, "Memory usage at 94% on node-1 (instance=node-1:9100)")
	require.Contains(t, msgs[0].Body, "Memory usage above 90% (instance=node-2:9100)")
	require.Contains(t, msgs[0].Body, "Alertmanager: https://alerts.example.com")

	select {
	case evt := <-sub.Events():
		me, ok := evt.Payload.(domain.MessageEvent)
		require.True(t, ok)
		require.Equal(t, "alerts", me.ChannelName)
		require.Equal(t, "alertmanager", me.From)
	case <-time.After(time.Second):
		t.Fatal("expected EventMessageNew from alertmanager webhook")
	}

	// X-Webhook-Secret header also works for resolved notifications.
	resolvedPayload := []byte(`{
		"status": "resolved",
		"groupLabels": {"alertname": "HighMemory"},
		"alerts": [{"status": "resolved", "labels": {"alertname": "HighMemory", "instance": "node-1:9100"}}]
	}`)
	req = httptest.NewRequest(http.MethodPost, "/api/v1/webhooks/alertmanager", bytes.NewReader(resolvedPayload))
	req.Header.Set("X-Webhook-Secret", "super-secret-token")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	msgs, err = store.GetMessages(ch.ID, nil, nil, 10, nil)
	require.NoError(t, err)
	require.Len(t, msgs, 2)
	require.Contains(t, msgs[1].Body, "[RESOLVED] HighMemory")
}

func TestSeedInitialChannels(t *testing.T) {
	store, err := sqlite.Open(":memory:")
	require.NoError(t, err)
	defer store.Close()

	dir := t.TempDir()
	polPath := filepath.Join(dir, "policy.hujson")
	require.NoError(t, os.WriteFile(polPath, []byte(`{
		"groups": {"admin": ["alice"]},
		"channels": [
			{"channel": "*", "read": ["group:admin"]},
			{"channel": "agent-*", "read": ["group:admin"]},
			{"channel": "550e8400-e29b-41d4-a716-446655440000", "read": ["group:admin"]},
			{"channel": "ops-feed", "read": ["group:admin"]}
		]
	}`), 0600))

	rel, err := policy.NewReloader(t.Context(), polPath, 0)
	require.NoError(t, err)
	defer rel.Close()

	seedInitialChannels(store, rel, []string{"agent-sharkfin-antigravity", " ", "ops-feed"}, "alerts")

	for _, name := range []string{"general", "agent-sharkfin-antigravity", "ops-feed", "alerts"} {
		ch, err := store.GetChannelByName(name)
		require.NoError(t, err, "expected channel %s to be seeded", name)
		require.True(t, ch.Public)
	}

	// Glob patterns and channel UUIDs must NOT become literal channel names.
	_, err = store.GetChannelByName("*")
	require.Error(t, err)
	_, err = store.GetChannelByName("agent-*")
	require.Error(t, err)
	_, err = store.GetChannelByName("550e8400-e29b-41d4-a716-446655440000")
	require.Error(t, err)
}
