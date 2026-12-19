// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra/sqlite"
	"github.com/Work-Fort/sharkfin/pkg/teams"
)

const healthTestPolicy = `{
	"groups": {"human": ["kazw"], "agents": ["bob"]},
	"public_channels": {"read": ["group:human", "group:agents"], "write": ["group:human", "group:agents"]}
}`

// pingFailStore is a store whose database ping fails on demand.
type pingFailStore struct {
	domain.Store
	fail atomic.Bool
}

func (s *pingFailStore) Ping(ctx context.Context) error {
	if s.fail.Load() {
		return errors.New("database is gone")
	}
	return s.Store.Ping(ctx)
}

type healthEnv struct {
	srv    *Server
	store  *pingFailStore
	base   string
	tokens map[string]string
	ids    map[string]*domain.Identity
	chID   int64
}

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	addr := ln.Addr().String()
	require.NoError(t, ln.Close())
	return addr
}

func newHealthEnv(t *testing.T, mutate func(*ServerConfig)) *healthEnv {
	t.Helper()
	raw, err := sqlite.Open(filepath.Join(t.TempDir(), "s.db"))
	require.NoError(t, err)
	store := &pingFailStore{Store: raw}
	_, err = store.SavePolicyRevision(healthTestPolicy, "test", "health")
	require.NoError(t, err)

	env := &healthEnv{store: store, tokens: map[string]string{}, ids: map[string]*domain.Identity{}}
	sessions := auth.NewSessionManager(store, time.Hour)
	for _, u := range []struct{ name, typ string }{{"kazw", "user"}, {"bob", "agent"}} {
		ident, err := store.UpsertIdentity("sub-"+u.name, u.name, u.name, u.typ, "user")
		require.NoError(t, err)
		env.ids[u.name] = ident
		tok, _, err := sessions.Create(ident.ID, "test", nil)
		require.NoError(t, err)
		env.tokens[u.name] = tok
	}
	env.chID, err = store.CreateChannel("lobby", true, []string{env.ids["kazw"].ID, env.ids["bob"].ID}, "channel")
	require.NoError(t, err)

	addr := freeAddr(t)
	cfg := ServerConfig{
		Addr:        addr,
		Store:       store,
		PongTimeout: 20 * time.Second,
		Bus:         domain.NewEventBus(),
		Version:     "v9.9.9-test",
		OIDC:        &auth.OIDCConfig{Issuer: "https://issuer.example.com", ClientID: "test", CacheFile: filepath.Join(t.TempDir(), "oidc-cache.json")},
	}
	if mutate != nil {
		mutate(&cfg)
	}
	srv, err := NewServerWithConfig(t.Context(), cfg)
	require.NoError(t, err)
	go func() { _ = srv.Start() }()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	})
	env.srv = srv
	env.base = "http://" + addr
	require.Eventually(t, func() bool {
		resp, err := http.Get(env.base + "/ui/health")
		if err != nil {
			return false
		}
		resp.Body.Close()
		return true
	}, 5*time.Second, 20*time.Millisecond)
	return env
}

type healthBody struct {
	Status  string `json:"status"`
	Version string `json:"version"`
	Checks  map[string]struct {
		Status    string   `json:"status"`
		LatencyMS *float64 `json:"latency_ms"`
		Detail    string   `json:"detail"`
		Error     string   `json:"error"`
	} `json:"checks"`
}

func getHealth(t *testing.T, base string) (int, healthBody) {
	t.Helper()
	resp, err := http.Get(base + "/v1/health")
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, "application/json", resp.Header.Get("Content-Type"))
	var body healthBody
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
	return resp.StatusCode, body
}

func TestV1HealthOK(t *testing.T) {
	env := newHealthEnv(t, nil)
	code, body := getHealth(t, env.base)
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, "ok", body.Status)
	require.Equal(t, "v9.9.9-test", body.Version)
	require.Equal(t, "ok", body.Checks["database"].Status)
	require.NotNil(t, body.Checks["database"].LatencyMS)
	require.Equal(t, "ok", body.Checks["websocket"].Status)
	require.Equal(t, "ok", body.Checks["notifications"].Status)
	_, hasHive := body.Checks["hive"]
	require.False(t, hasHive, "hive check is only reported when Hive is configured")
}

func TestV1HealthDatabaseDown(t *testing.T) {
	env := newHealthEnv(t, nil)
	env.store.fail.Store(true)
	code, body := getHealth(t, env.base)
	require.Equal(t, http.StatusServiceUnavailable, code)
	require.Equal(t, "unhealthy", body.Status)
	require.Equal(t, "unhealthy", body.Checks["database"].Status)
	require.Contains(t, body.Checks["database"].Error, "database is gone")
}

type fakeHive struct{ h teams.Health }

func (f fakeHive) Health() teams.Health { return f.h }

func TestV1HealthHiveDegraded(t *testing.T) {
	env := newHealthEnv(t, nil)
	env.srv.health.setHive(fakeHive{teams.Health{LastPollErr: errors.New("hive unreachable"), Usable: teams.ErrExpired}})
	code, body := getHealth(t, env.base)
	require.Equal(t, 218, code)
	require.Equal(t, "degraded", body.Status)
	require.Equal(t, "degraded", body.Checks["hive"].Status)
	require.Contains(t, body.Checks["hive"].Error, "hive unreachable")
	require.Equal(t, "ok", body.Checks["database"].Status)

	env.srv.health.setHive(fakeHive{teams.Health{LastPollAt: time.Now()}})
	code, body = getHealth(t, env.base)
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, "ok", body.Checks["hive"].Status)
}

func TestV1HealthNotificationsDegraded(t *testing.T) {
	env := newHealthEnv(t, nil)
	env.srv.metrics.RecordNotificationError("identity_webhook")
	code, body := getHealth(t, env.base)
	require.Equal(t, 218, code)
	require.Equal(t, "degraded", body.Status)
	require.Equal(t, "degraded", body.Checks["notifications"].Status)
}

func TestV1HealthDegradedNeverMasksUnhealthy(t *testing.T) {
	env := newHealthEnv(t, nil)
	env.srv.metrics.RecordNotificationError("identity_webhook")
	env.store.fail.Store(true)
	code, body := getHealth(t, env.base)
	require.Equal(t, http.StatusServiceUnavailable, code)
	require.Equal(t, "unhealthy", body.Status)
}

func TestUIHealthUnchanged(t *testing.T) {
	env := newHealthEnv(t, nil)
	resp, err := http.Get(env.base + "/ui/health")
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	// The ServiceManifest contract for Pylon/Scope, not the readiness report.
	require.Contains(t, string(raw), `"name":"sharkfin"`)
	require.NotContains(t, string(raw), `"checks"`)
}

func TestMetricsDisabledByDefault(t *testing.T) {
	env := newHealthEnv(t, nil)
	require.Empty(t, env.srv.MetricsAddr())
	resp, err := http.Get(env.base + "/metrics")
	require.NoError(t, err)
	resp.Body.Close()
	require.Equal(t, http.StatusNotFound, resp.StatusCode, "/metrics must never be on the main listener")
}

func scrape(t *testing.T, addr string) string {
	t.Helper()
	resp, err := http.Get("http://" + addr + "/metrics")
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return string(raw)
}

func TestMetricsListener(t *testing.T) {
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer failing.Close()

	env := newHealthEnv(t, func(c *ServerConfig) {
		c.MetricsAddr = "127.0.0.1:0"
		c.WebhookURL = failing.URL
	})
	var maddr string
	require.Eventually(t, func() bool { maddr = env.srv.MetricsAddr(); return maddr != "" }, 5*time.Second, 20*time.Millisecond)

	// Only /metrics is served there.
	resp, err := http.Get("http://" + maddr + "/v1/health")
	require.NoError(t, err)
	resp.Body.Close()
	require.Equal(t, http.StatusNotFound, resp.StatusCode)

	out := scrape(t, maddr)
	require.Contains(t, out, `sharkfin_build_info{version="v9.9.9-test"} 1`)
	require.Contains(t, out, "sharkfin_database_up 1")
	require.Contains(t, out, "sharkfin_database_ping_duration_seconds_count")
	require.Contains(t, out, `sharkfin_health_status{status="ok"} 1`)
	require.Contains(t, out, `sharkfin_ws_connections{type="user"} 0`)
	require.Contains(t, out, "sharkfin_presence_connections 0")
	require.Contains(t, out, "go_goroutines")

	// WS connect.
	hdr := http.Header{"Authorization": {"Bearer " + env.tokens["kazw"]}}
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(env.base, "http")+"/ws", hdr)
	require.NoError(t, err)
	defer conn.Close()
	require.Eventually(t, func() bool {
		return strings.Contains(scrape(t, maddr), `sharkfin_ws_connections{type="user"} 1`)
	}, 5*time.Second, 20*time.Millisecond)

	// REST message send, mentioning kazw so the global webhook fires (and fails).
	req, _ := http.NewRequest(http.MethodPost, env.base+"/api/v1/channels/lobby/messages", strings.NewReader(`{"body":"hi @kazw"}`))
	req.Header.Set("Authorization", "Bearer "+env.tokens["bob"])
	req.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(req)
	require.NoError(t, err)
	resp.Body.Close()
	require.Less(t, resp.StatusCode, 300)
	require.Eventually(t, func() bool {
		out := scrape(t, maddr)
		return strings.Contains(out, `sharkfin_messages_total{transport="rest"} 1`) &&
			strings.Contains(out, `sharkfin_notification_errors_total{sink="global_webhook"} 1`)
	}, 5*time.Second, 20*time.Millisecond)

	// A client whose send buffer is full drops broadcasts.
	stuck := &WSClient{username: "bob", identityID: env.ids["bob"].ID, identityType: "agent", authIdentity: auth.Identity{ID: "sub-bob", Username: "bob", Type: "agent"}, send: make(chan []byte), hub: env.srv.hub}
	env.srv.hub.Register(stuck)
	ch, err := env.store.GetChannelByName("lobby")
	require.NoError(t, err)
	env.srv.hub.BroadcastMessage(ch.ID, ch.UUID, ch.Name, ch.Type, domain.Message{ID: 999, From: "kazw", Body: "x", CreatedAt: time.Now()}, nil, nil, env.store)
	out = scrape(t, maddr)
	require.Contains(t, out, `sharkfin_ws_connections{type="agent"} 1`)
	require.Regexp(t, `sharkfin_ws_send_drops_total [1-9]`, out)
	require.Contains(t, out, `sharkfin_health_status{status="degraded"} 1`)

	// DB down is visible on scrape without anyone calling /v1/health.
	env.store.fail.Store(true)
	out = scrape(t, maddr)
	require.Contains(t, out, "sharkfin_database_up 0")
	require.Contains(t, out, `sharkfin_health_status{status="unhealthy"} 1`)
}

func TestMetricsRegistryPerServer(t *testing.T) {
	// Two servers in one process must not collide on a global registry.
	a := newHealthEnv(t, func(c *ServerConfig) { c.MetricsAddr = "127.0.0.1:0" })
	b := newHealthEnv(t, func(c *ServerConfig) { c.MetricsAddr = "127.0.0.1:0" })
	require.NotSame(t, a.srv.metrics, b.srv.metrics)
	a.srv.metrics.RecordMessage("mcp")
	require.Eventually(t, func() bool { return b.srv.MetricsAddr() != "" }, 5*time.Second, 20*time.Millisecond)
	require.NotContains(t, scrape(t, b.srv.MetricsAddr()), `sharkfin_messages_total{transport="mcp"} 1`)
}
