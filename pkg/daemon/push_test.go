// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/Work-Fort/Proto/wire"
	"github.com/charmbracelet/log"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

// fakePush is a push transport. answer decides each attempt; nil accepts all.
type fakePush struct {
	mu     sync.Mutex
	sent   []sentWake
	answer func(n int, r domain.PushRegistration) error
}

type sentWake struct {
	reg  domain.PushRegistration
	wake domain.PushWake
	at   time.Time
}

func (f *fakePush) Wake(_ context.Context, r domain.PushRegistration, w domain.PushWake) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, sentWake{r, w, time.Now()})
	if f.answer == nil {
		return nil
	}
	return f.answer(len(f.sent), r)
}

func (f *fakePush) wakes() []sentWake {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]sentWake(nil), f.sent...)
}

func (f *fakePush) CheckEndpoint(_ context.Context, endpoint string) error {
	if !strings.HasPrefix(endpoint, "https://up.example.com/") {
		return fmt.Errorf("%w: test", domain.ErrPushEndpointNotAllowed)
	}
	return nil
}

// pushEnv is a whole server, asked with real sessions.
type pushEnv struct {
	*notifModeFixture
	t       *testing.T
	handler http.Handler
	tokens  map[string]string
	policy  *policy.Reloader
	push    *fakePush
}

func eachPushStore(t *testing.T, run func(t *testing.T, e *pushEnv)) {
	t.Run("sqlite", func(t *testing.T) { run(t, newPushEnv(t, filepath.Join(t.TempDir(), "sharkfin.db"))) })
	t.Run("postgres", func(t *testing.T) {
		dsn := os.Getenv("SHARKFIN_DB")
		if !strings.HasPrefix(dsn, "postgres") {
			t.Skip("SHARKFIN_DB is not a Postgres DSN")
		}
		run(t, newPushEnv(t, postgresSchema(t, dsn)))
	})
}

func newPushEnv(t *testing.T, dsn string) *pushEnv {
	t.Helper()
	store, err := infra.Open(dsn)
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	e := &pushEnv{t: t, push: &fakePush{}, tokens: map[string]string{}}
	srv, err := NewServerWithConfig(t.Context(), ServerConfig{
		Addr: "127.0.0.1:0", Store: store, PongTimeout: 20 * time.Second, Version: "test", UIDir: t.TempDir(),
		OIDC: &auth.OIDCConfig{Issuer: "https://issuer.example.com", ClientID: "test", CacheFile: filepath.Join(t.TempDir(), "oidc-cache.json")},
		Push: &PushConfig{RelayOrigin: "https://push.example.com", Relay: e.push, UnifiedPush: e.push, Endpoints: e.push},
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })
	e.handler, e.policy = srv.httpServer.Handler, srv.PolicyReloader()
	e.notifModeFixture = newNotifModeFixture(t, store, NewHub(nil))
	e.login("alice", e.alice)
	e.login("bob", e.bob)
	return e
}

func (e *pushEnv) login(name string, who *domain.Identity) {
	tok, _, err := auth.NewSessionManager(e.store, time.Hour).Create(who.ID, "oidc", nil)
	require.NoError(e.t, err)
	e.tokens[name] = tok
}

func (e *pushEnv) do(session, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if tok := e.tokens[session]; tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	rec := httptest.NewRecorder()
	e.handler.ServeHTTP(rec, req)
	return rec
}

func (e *pushEnv) get(session, path string, into proto.Message) {
	e.t.Helper()
	rec := e.do(session, http.MethodGet, path, "")
	require.Equal(e.t, http.StatusOK, rec.Code, rec.Body)
	require.Equal(e.t, "no-store", rec.Header().Get("Cache-Control"))
	assertSnakeCaseKeys(e.t, rec.Body.Bytes())
	require.NoError(e.t, wire.Unmarshal(rec.Body.Bytes(), into))
}

func (e *pushEnv) registered(session string) []string {
	e.t.Helper()
	var list sharkfinv1.ListPushRegistrationsResponse
	e.get(session, "/api/v1/me/push-registrations", &list)
	ids := []string{}
	for _, r := range list.Registrations {
		ids = append(ids, r.RegistrationId)
	}
	return ids
}

func relayBody(id string, generation int, token string, expires time.Time) string {
	return fmt.Sprintf(`{"relay":{"registration_id":%q,"generation":%d,"wake_token":%q,"expires_at":%q,"device_label":"Pixel 9","relay_url":"https://evil.example.com"}}`,
		id, generation, token, expires.UTC().Format(time.RFC3339))
}

func (e *pushEnv) register(session, id, token string) {
	e.t.Helper()
	rec := e.do(session, http.MethodPost, "/api/v1/me/push-registrations", relayBody(id, 1, token, time.Now().Add(time.Hour)))
	require.Equal(e.t, http.StatusCreated, rec.Code, rec.Body)
}

func TestPushRegistrationEndpoints(t *testing.T) {
	var logs bytes.Buffer
	log.SetOutput(&logs)
	log.SetLevel(log.DebugLevel)
	defer func() { log.SetOutput(os.Stderr); log.SetLevel(log.InfoLevel) }()
	const path = "/api/v1/me/push-registrations"
	later := time.Now().Add(time.Hour)

	eachPushStore(t, func(t *testing.T, e *pushEnv) {
		rec := e.do("alice", http.MethodPost, path, relayBody("reg_1", 1, "secret-token-1", later))
		require.Equal(t, http.StatusCreated, rec.Code, rec.Body)
		require.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
		var m sharkfinv1.PushRegistrationMetadata
		require.NoError(t, wire.Unmarshal(rec.Body.Bytes(), &m))
		require.Equal(t, "reg_1", m.RegistrationId)
		require.EqualValues(t, 1, m.Generation)
		require.Equal(t, sharkfinv1.PushTransport_PUSH_TRANSPORT_RELAY, m.Transport)
		require.Equal(t, "Pixel 9", m.GetDeviceLabel())
		require.WithinDuration(t, later, m.ExpiresAt.AsTime(), time.Second)
		require.WithinDuration(t, time.Now(), m.CreatedAt.AsTime(), 5*time.Second)
		answers := rec.Body.String()

		up := `{"unifiedpush":{"endpoint_url":"https://up.example.com/secret-endpoint"}}`
		rec = e.do("alice", http.MethodPost, path, up)
		require.Equal(t, http.StatusCreated, rec.Code, rec.Body)
		var m2 sharkfinv1.PushRegistrationMetadata
		require.NoError(t, wire.Unmarshal(rec.Body.Bytes(), &m2))
		require.Zero(t, m2.Generation)
		require.Nil(t, m2.ExpiresAt)
		require.Equal(t, sharkfinv1.PushTransport_PUSH_TRANSPORT_UNIFIEDPUSH, m2.Transport)
		answers += rec.Body.String()
		require.Contains(t, e.do("alice", http.MethodPost, path, up).Body.String(), m2.RegistrationId, "the same endpoint is the same registration")
		require.ElementsMatch(t, []string{"reg_1", m2.RegistrationId}, e.registered("alice"))
		answers += e.do("alice", http.MethodGet, path, "").Body.String()

		// Nobody sees or removes those of others.
		require.Empty(t, e.registered("bob"))
		require.Equal(t, http.StatusNoContent, e.do("bob", http.MethodDelete, path+"/reg_1", "").Code)
		require.Len(t, e.registered("alice"), 2)

		for name, body := range map[string]string{
			"nothing":           `{}`,
			"not json":          `secret-token-1`,
			"wrong type":        `{"relay":{"registration_id":"r","generation":"secret-token-1"}}`,
			"both":              `{"relay":{"registration_id":"r"},"unifiedpush":{"endpoint_url":"https://up.example.com/secret-endpoint"}}`,
			"no id":             relayBody("", 1, "t", later),
			"bad id":            relayBody("a/b", 1, "t", later),
			"no generation":     relayBody("r", 0, "t", later),
			"no token":          relayBody("r", 1, "", later),
			"long token":        relayBody("r", 1, strings.Repeat("a", 4097), later),
			"header injection":  relayBody("r", 1, "secret-token-1\r\nX-A: b", later),
			"expired":           relayBody("r", 1, "t", time.Now().Add(-time.Minute)),
			"no expiry":         `{"relay":{"registration_id":"r","generation":1,"wake_token":"t"}}`,
			"endpoint":          `{"unifiedpush":{"endpoint_url":"https://127.0.0.1/secret-endpoint"}}`,
			"control character": `{"unifiedpush":{"endpoint_url":"https://up.example.com/x","device_label":"a\u0007b"}}`,
		} {
			rec := e.do("alice", http.MethodPost, path, body)
			require.Equal(t, http.StatusBadRequest, rec.Code, name)
			answers += rec.Body.String()
		}
		require.Len(t, e.registered("alice"), 2)

		require.Equal(t, http.StatusCreated, e.do("alice", http.MethodPost, path, relayBody("reg_1", 3, "secret-token-1", later)).Code)
		require.Equal(t, http.StatusConflict, e.do("alice", http.MethodPost, path, relayBody("reg_1", 2, "secret-token-1", later)).Code)

		for range 2 { // repeating it is no error
			require.Equal(t, http.StatusNoContent, e.do("alice", http.MethodDelete, path+"/reg_1", "").Code)
		}
		require.Equal(t, []string{m2.RegistrationId}, e.registered("alice"))

		require.NotContains(t, answers, "secret-")
		require.NotContains(t, logs.String(), "secret-")
	})
}

func TestPushSenderInfo(t *testing.T) {
	eachPushStore(t, func(t *testing.T, e *pushEnv) {
		var info sharkfinv1.GetPushSenderInfoResponse
		e.get("alice", "/api/v1/push/sender-info", &info)
		key, err := e.store.PushSenderKey()
		require.NoError(t, err)
		x, err := key.PublicX()
		require.NoError(t, err)
		require.Equal(t, key.ID, info.SenderKeyId)
		require.Equal(t, "OKP Ed25519 "+x, strings.Join([]string{info.SenderPublicKeyJwk.Kty, info.SenderPublicKeyJwk.Crv, info.SenderPublicKeyJwk.X}, " "))
		require.Equal(t, "https://push.example.com", info.GetRelayOrigin())

		// The private key is nowhere, not even for an admin.
		require.NoError(t, e.store.SetUserRole("bob", domain.RoleSuperAdmin))
		require.NotContains(t, e.do("alice", http.MethodGet, "/api/v1/push/sender-info", "").Body.String(), key.Seed.Reveal())
		rec := e.do("bob", http.MethodGet, "/api/v1/admin/settings", "")
		require.Equal(t, http.StatusOK, rec.Code)
		require.NotContains(t, rec.Body.String(), key.Seed.Reveal())
		require.NotContains(t, rec.Body.String(), "push_sender")
		require.NotContains(t, fmt.Sprintf("%v %+v %#v", key, key, key), key.Seed.Reveal())
		j, err := json.Marshal(key)
		require.NoError(t, err)
		require.NotContains(t, string(j), key.Seed.Reveal())
	})
}

func TestPushTurnedOff(t *testing.T) {
	store, hub, _ := notifTestSetup(t)
	f := newNotifModeFixture(t, store, hub)
	rest := NewRESTHandler(store, hub, nil)
	do := func(h http.HandlerFunc, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		req = req.WithContext(auth.ContextWithIdentity(req.Context(), auth.Identity{ID: f.alice.AuthID, Username: "alice", Type: "user"}))
		rec := httptest.NewRecorder()
		h(rec, req)
		return rec
	}
	rec := do(rest.handleGetPushSenderInfo, "")
	require.Equal(t, http.StatusOK, rec.Code)
	require.NotContains(t, rec.Body.String(), "relay_origin")
	require.Equal(t, http.StatusConflict, do(rest.handleRegisterPush, relayBody("r", 1, "t", time.Now().Add(time.Hour))).Code)
	require.Equal(t, http.StatusConflict, do(rest.handleRegisterPush, `{"unifiedpush":{"endpoint_url":"https://up.example.com/x"}}`).Code)
}

func TestPushEndsWithTheSession(t *testing.T) {
	eachPushStore(t, func(t *testing.T, e *pushEnv) {
		e.login("tablet", e.alice)
		e.register("alice", "phone", "token-1")
		e.register("tablet", "tablet", "token-2")
		e.register("bob", "phone", "token-3")

		require.Equal(t, http.StatusNoContent, e.do("alice", http.MethodDelete, "/api/v1/auth/session", "").Code)
		rec := e.do("alice", http.MethodGet, "/api/v1/me/notifications?surface=mobile&since=1", "")
		require.Equal(t, http.StatusUnauthorized, rec.Code)
		require.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
		require.Equal(t, []string{"tablet"}, e.registered("tablet"), "the other device stays")

		// Signing out in the browser counts too.
		req := httptest.NewRequest(http.MethodPost, "/auth/logout?local=1", nil)
		req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: e.tokens["tablet"]})
		e.handler.ServeHTTP(httptest.NewRecorder(), req)
		left, err := e.store.ListPushRegistrations(e.alice.ID, time.Now())
		require.NoError(t, err)
		require.Empty(t, left)

		require.NoError(t, e.store.SetUserRole("alice", domain.RoleSuperAdmin))
		e.login("alice", e.alice)
		require.Equal(t, http.StatusOK, e.do("alice", http.MethodPost, "/api/v1/admin/identities/bob/deactivate", "").Code)
		left, err = e.store.ListPushRegistrations(e.bob.ID, time.Now())
		require.NoError(t, err)
		require.Empty(t, left)
	})
}

// --- GET /api/v1/me/notifications ---

func (e *pushEnv) page(query string) *sharkfinv1.GetNotificationsResponse {
	e.t.Helper()
	var out sharkfinv1.GetNotificationsResponse
	e.get("alice", "/api/v1/me/notifications"+query, &out)
	return &out
}

func (e *pushEnv) since(id int64, more string) *sharkfinv1.GetNotificationsResponse {
	e.t.Helper()
	return e.page("?surface=mobile&since=" + strconv.FormatInt(id, 10) + more)
}

func notificationIDs(t *testing.T, r *sharkfinv1.GetNotificationsResponse) []int64 {
	t.Helper()
	out := []int64{}
	for _, n := range r.Notifications {
		id, err := strconv.ParseInt(n.Id, 10, 64)
		require.NoError(t, err)
		out = append(out, id)
	}
	return out
}

func TestFetchNotifications(t *testing.T) {
	eachPushStore(t, func(t *testing.T, e *pushEnv) {
		empty := e.since(0, "")
		require.Empty(t, empty.Notifications)
		require.Zero(t, empty.NextCursor)
		require.False(t, empty.HasMore || empty.ResyncRequired)

		starred, _, _, dm, mention, alert := e.sendAll(t)
		want := []int64{starred, dm, mention, alert}
		all := e.since(0, "")
		require.Equal(t, want, notificationIDs(t, all), "the mobile default")
		require.Equal(t, alert, all.NextCursor)
		require.False(t, all.HasMore)
		require.Equal(t, "DM from bob", all.Notifications[1].Title)
		require.Equal(t, domain.UrgencyActive, all.Notifications[1].Urgency)
		require.NotEmpty(t, all.Notifications[1].Route)

		// Page by page nothing is lost or repeated.
		var got []int64
		cursor := int64(0)
		for range 10 {
			p := e.since(cursor, "&limit=1")
			require.LessOrEqual(t, len(p.Notifications), 1)
			got = append(got, notificationIDs(t, p)...)
			require.GreaterOrEqual(t, p.NextCursor, cursor)
			cursor = p.NextCursor
			if !p.HasMore {
				break
			}
		}
		require.Equal(t, want, got)
		require.Equal(t, alert, cursor)

		// Without a cursor it only says where to start.
		first := e.page("?surface=mobile")
		require.Empty(t, first.Notifications)
		require.Equal(t, alert, first.NextCursor)

		// What was read elsewhere is a dismissal.
		require.NoError(t, e.store.MarkRead(e.alice.ID, e.dmID, &dm))
		p := e.since(0, "")
		require.Equal(t, []int64{starred, mention, alert}, notificationIDs(t, p))
		require.Len(t, p.Dismissals, 1)
		require.Equal(t, strconv.FormatInt(dm, 10), p.Dismissals[0].UpToId)
		require.Equal(t, "dismiss", p.Dismissals[0].Type)
		require.Equal(t, alert, p.NextCursor, "a dismissal doesn't move the cursor")

		for _, bad := range []string{"?since=x", "?since=", "?since=-1", "?since=1&limit=0", "?since=1&limit=x", "?surface=desktop"} {
			require.Equal(t, http.StatusBadRequest, e.do("alice", http.MethodGet, "/api/v1/me/notifications"+bad, "").Code, bad)
		}
		rec := e.do("nobody", http.MethodGet, "/api/v1/me/notifications?since=0", "")
		require.Equal(t, http.StatusUnauthorized, rec.Code)
		require.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
	})
}

// Pages on which the filter drops everything still move the cursor, and never
// past a message that notifies.
func TestFetchNotificationsAllFiltered(t *testing.T) {
	eachPushStore(t, func(t *testing.T, e *pushEnv) {
		const noise = notificationsScanBatch*notificationsScanBatches + 50
		var ids []int64
		for range noise {
			id, _, err := e.store.SendMessage(e.unstarred, e.bob.ID, "noise", nil, nil, nil)
			require.NoError(t, err)
			ids = append(ids, id)
		}
		dm := e.send(t, e.dmID, "at last", false, nil)
		var muted int64
		for range 3 { // dropped by the store already
			muted = e.send(t, e.mutedStarred, "muted", false, nil)
		}

		p := e.since(0, "&limit=5")
		require.Empty(t, p.Notifications)
		require.Equal(t, ids[notificationsScanBatch*notificationsScanBatches-1], p.NextCursor)
		require.True(t, p.HasMore)
		p = e.since(p.NextCursor, "&limit=5")
		require.Equal(t, []int64{dm}, notificationIDs(t, p))
		require.Equal(t, muted, p.NextCursor)
		require.False(t, p.HasMore)
		p = e.since(p.NextCursor, "&limit=5")
		require.Empty(t, p.Notifications)
		require.Equal(t, muted, p.NextCursor)

		require.NoError(t, e.store.SetNotificationPreferences(e.alice.ID, domain.NotificationPreferences{
			DesktopMode: domain.NotifyModeAll, MobileMode: domain.NotifyModeNone, DefaultChannelNotifyLevel: domain.NotifyAll,
		}))
		p = e.since(ids[noise-1], "")
		require.Empty(t, p.Notifications)
		require.Equal(t, muted, p.NextCursor)
	})
}

func TestFetchNotificationsResync(t *testing.T) {
	eachPushStore(t, func(t *testing.T, e *pushEnv) {
		starred, _, _, dm, mention, alert := e.sendAll(t)
		require.False(t, e.since(alert, "").ResyncRequired)
		p := e.since(alert+9000, "")
		require.True(t, p.ResyncRequired)
		require.Equal(t, []int64{starred, dm, mention, alert}, notificationIDs(t, p), "the recent ones, below since")
		require.Equal(t, alert, p.NextCursor)
		require.False(t, p.HasMore)
		p = e.since(alert+9000, "&limit=1")
		require.True(t, p.ResyncRequired && p.HasMore)
		require.Equal(t, starred, p.NextCursor)
		require.False(t, e.since(p.NextCursor, "").ResyncRequired)
	})
}

func TestFetchNotificationsDismissalsAreBounded(t *testing.T) {
	eachPushStore(t, func(t *testing.T, e *pushEnv) {
		var last int64
		for i := range maxNotificationDismissed + 1 {
			ch, err := e.store.CreateChannel(fmt.Sprintf("c%d", i), true, []string{e.alice.ID}, "channel")
			require.NoError(t, err)
			id, _, err := e.store.SendMessage(ch, e.bob.ID, "x", nil, nil, nil)
			require.NoError(t, err)
			require.NoError(t, e.store.MarkRead(e.alice.ID, ch, &id))
			last = id
		}
		p := e.since(0, "")
		require.Len(t, p.Dismissals, maxNotificationDismissed)
		require.True(t, p.DismissalsTruncated)
		require.False(t, p.ResyncRequired)
		require.Equal(t, strconv.FormatInt(last, 10), p.Dismissals[0].UpToId, "the latest are in it")
	})
}

func TestFetchNotificationsFollowsPolicy(t *testing.T) {
	eachPushStore(t, func(t *testing.T, e *pushEnv) {
		starred, _, _, dm, _, alert := e.sendAll(t)
		dmCh, err := e.store.GetChannelByID(e.dmID)
		require.NoError(t, err)
		raw := fmt.Sprintf(`{"channels":[
			{"channel":"noise","read":["bob"],"write":["bob"]},
			{"channel":"fav","read":["alice"]},{"channel":%q,"read":["alice"]}]}`, dmCh.Name)
		pol, err := policy.Parse([]byte(raw))
		require.NoError(t, err)
		e.policy.SetPolicy(pol, []byte(raw))
		p := e.since(0, "")
		require.Equal(t, []int64{starred, dm}, notificationIDs(t, p))
		require.Equal(t, alert, p.NextCursor)
	})
}

// A WebSocket and REST calls share one cursor: whichever a device resumes from,
// it gets every message once.
func TestFetchNotificationsSharesTheWebSocketCursor(t *testing.T) {
	store, hub, wh := notifTestSetup(t)
	f := newNotifModeFixture(t, store, hub)
	rest := NewRESTHandler(store, hub, nil)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /notifications/subscribe", wh.handleNotificationSubscribe)
	mux.HandleFunc("GET /api/v1/me/notifications", rest.handleGetMyNotifications)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mux.ServeHTTP(w, r.WithContext(auth.ContextWithIdentity(r.Context(), auth.Identity{ID: "uuid-alice", Username: "alice", Type: "user"})))
	}))
	defer srv.Close()
	fetch := func(since int64) *sharkfinv1.GetNotificationsResponse {
		t.Helper()
		resp, err := http.Get(fmt.Sprintf("%s/api/v1/me/notifications?surface=mobile&since=%d&limit=3", srv.URL, since))
		require.NoError(t, err)
		defer resp.Body.Close()
		var b bytes.Buffer
		_, err = b.ReadFrom(resp.Body)
		require.NoError(t, err)
		var out sharkfinv1.GetNotificationsResponse
		require.NoError(t, wire.Unmarshal(b.Bytes(), &out))
		return &out
	}

	f.sendAll(t)
	live := dialNotif(t, srv, "?surface=mobile&since=0")
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 5 {
			f.sendAll(t)
		}
	}()
	// Reads pages while messages arrive.
	var rest1 []int64
	cursor := int64(0)
	deadline := time.Now().Add(10 * time.Second)
	for running := true; running || fetch(cursor).HasMore; {
		require.True(t, time.Now().Before(deadline))
		p := fetch(cursor)
		rest1 = append(rest1, notificationIDs(t, p)...)
		require.GreaterOrEqual(t, p.NextCursor, cursor)
		cursor = p.NextCursor
		select {
		case <-done:
			running = false
		default:
		}
	}
	rest1 = append(rest1, notificationIDs(t, fetch(cursor))...)
	var ws []int64
	for _, n := range readNotifs(t, live) {
		ws = append(ws, n.ID)
	}
	require.Len(t, ws, 6*4)
	require.Equal(t, ws, rest1)

	// Over from one to the other in the middle.
	middle := ws[7]
	resumed := dialNotif(t, srv, fmt.Sprintf("?surface=mobile&since=%d", middle))
	var after []int64
	for _, n := range readNotifs(t, resumed) {
		after = append(after, n.ID)
	}
	require.Equal(t, ws[8:], after)
	require.Equal(t, ws[8:11], notificationIDs(t, fetch(middle)))
}

// --- wakes ---

var fastPush = pushTiming{
	coalesce: 30 * time.Millisecond, interval: 30 * time.Millisecond, backoff: 10 * time.Millisecond,
	attempts: 4, timeout: time.Second, sweep: time.Hour,
}

// barrierRef is the channel of the events by which handled waits.
const barrierRef = "push-test-barrier"

// barrierStore tells when the notifier looks up barrierRef.
type barrierStore struct {
	domain.Store
	reached chan struct{}
}

func (s *barrierStore) GetChannelByRef(ref string) (*domain.Channel, error) {
	if ref == barrierRef {
		s.reached <- struct{}{}
		return nil, errors.New("not a channel")
	}
	return s.Store.GetChannelByRef(ref)
}

type wakeFixture struct {
	*notifModeFixture
	t        *testing.T
	bus      domain.EventBus
	barrier  chan struct{}
	push     *fakePush
	notifier *pushNotifier
	policy   *policy.Reloader
}

func newWakeFixture(t *testing.T, timing pushTiming) *wakeFixture {
	store, _, _ := notifTestSetup(t)
	bus := domain.NewEventBus()
	w := &wakeFixture{t: t, bus: bus, barrier: make(chan struct{}, 1), push: &fakePush{}, policy: policy.NewDynamicReloader(nil, nil)}
	w.notifModeFixture = newNotifModeFixture(t, store, NewHub(bus))
	w.notifier = newPushNotifier(bus, &barrierStore{store, w.barrier}, w.policy, &PushConfig{Relay: w.push, UnifiedPush: w.push, Endpoints: w.push}, nil, timing)
	t.Cleanup(w.notifier.Close)
	return w
}

func (w *wakeFixture) add(who *domain.Identity, id, token string) domain.PushRegistration {
	w.t.Helper()
	expires := time.Now().Add(time.Hour)
	r, err := w.store.SavePushRegistration(domain.PushRegistration{
		IdentityID: who.ID, ID: id, Generation: 1, Transport: domain.PushTransportRelay, Target: domain.Secret(token), ExpiresAt: &expires,
	}, time.Now())
	require.NoError(w.t, err)
	return *r
}

// handled waits until the notifier has looked at every message sent so far, so
// that their wakes are pending. It looks at them one by one and in order, so it
// is done with them when it gets to an event published after them.
func (w *wakeFixture) handled() {
	w.t.Helper()
	w.bus.Publish(domain.Event{Type: domain.EventMessageNew, Payload: domain.MessageEvent{ChannelUUID: barrierRef}})
	select {
	case <-w.barrier:
	case <-time.After(10 * time.Second):
		require.FailNow(w.t, "the notifier didn't look at the messages")
	}
}

// settle waits until no wake is pending, and returns those sent.
func (w *wakeFixture) settle() []sentWake {
	w.t.Helper()
	w.handled()
	require.Eventually(w.t, func() bool {
		w.notifier.mu.Lock()
		defer w.notifier.mu.Unlock()
		return len(w.notifier.jobs) == 0
	}, 10*time.Second, 5*time.Millisecond)
	return w.push.wakes()
}

func (w *wakeFixture) has(who *domain.Identity, id string) bool {
	w.t.Helper()
	list, err := w.store.ListPushRegistrations(who.ID, time.Now())
	require.NoError(w.t, err)
	for _, r := range list {
		if r.ID == id {
			return true
		}
	}
	return false
}

func TestPushFollowsTheMobilePolicy(t *testing.T) {
	w := newWakeFixture(t, fastPush)
	w.add(w.alice, "phone", "t1")
	w.add(w.bob, "bobs", "t2")

	w.send(t, w.unstarred, "noise", false, nil)
	w.send(t, w.mutedStarred, "muted @alice", true, nil)
	require.Empty(t, w.settle(), "also not the sender's own device")

	w.send(t, w.starred, "chatter", false, nil)
	got := w.settle()
	require.Len(t, got, 1)
	require.Equal(t, "phone", got[0].reg.ID)
	require.False(t, got[0].wake.High)
	require.NotEmpty(t, got[0].wake.IdempotencyKey)

	w.send(t, w.dmID, "hello", false, nil)
	got = w.settle()
	require.Len(t, got, 2)
	require.True(t, got[1].wake.High)
	require.NotEqual(t, got[0].wake.IdempotencyKey, got[1].wake.IdempotencyKey)

	require.NoError(t, w.store.SetChannelNotifyCritical(w.unstarred, w.alice.ID, true))
	w.send(t, w.unstarred, "critical channel", false, nil)
	require.Len(t, w.settle(), 3)

	require.NoError(t, w.store.SetNotificationPreferences(w.alice.ID, domain.NotificationPreferences{
		DesktopMode: domain.NotifyModeAll, MobileMode: domain.NotifyModeNone, DefaultChannelNotifyLevel: domain.NotifyAll,
	}))
	w.send(t, w.dmID, "paused", false, nil)
	require.Len(t, w.settle(), 3)
}

// The groups of the login that registered the device count for the policy.
func TestPushFollowsChannelPolicy(t *testing.T) {
	w := newWakeFixture(t, fastPush)
	raw := `{"channels":[{"channel":"fav","read":["group:readers"],"write":["group:readers"]}]}`
	pol, err := policy.Parse([]byte(raw))
	require.NoError(t, err)
	w.policy.SetPolicy(pol, []byte(raw))
	w.add(w.alice, "outside", "t1")
	expires := time.Now().Add(time.Hour)
	_, err = w.store.SavePushRegistration(domain.PushRegistration{
		IdentityID: w.alice.ID, ID: "inside", Generation: 1, Transport: domain.PushTransportRelay, Target: "t2", ExpiresAt: &expires, Groups: []string{"readers"},
	}, time.Now())
	require.NoError(t, err)
	want := checkPolicyChannelAccess(w.policy, auth.Identity{ID: "uuid-alice", Username: "alice", Groups: []string{"readers"}}, "", "fav", domain.ChannelAccess{Public: true}, "read")
	require.True(t, want, "the policy reads token groups")

	w.send(t, w.starred, "x", false, nil)
	got := w.settle()
	require.Len(t, got, 1)
	require.Equal(t, "inside", got[0].reg.ID)
}

func TestPushCoalesces(t *testing.T) {
	timing := fastPush
	timing.coalesce = 2 * time.Second // more than the messages take to send
	w := newWakeFixture(t, timing)
	w.add(w.alice, "phone", "t1")
	w.add(w.alice, "tablet", "t2")
	for range 20 {
		w.send(t, w.starred, "chatter", false, nil)
	}
	w.send(t, w.dmID, "urgent", false, nil)
	got := w.settle()
	require.Len(t, got, 2, "one for each device")
	require.True(t, got[0].wake.High && got[1].wake.High)
}

// A message that comes while a wake is being tried gets another one, since the
// device may already have fetched.
func TestPushWakesAgainForLaterMessages(t *testing.T) {
	w := newWakeFixture(t, fastPush)
	w.add(w.alice, "phone", "t1")
	entered, release := make(chan struct{}), make(chan struct{})
	w.push.answer = func(n int, _ domain.PushRegistration) error {
		if n == 1 {
			close(entered)
			<-release
		}
		return nil
	}
	w.send(t, w.dmID, "one", false, nil)
	<-entered
	w.send(t, w.dmID, "two", false, nil)
	w.handled()
	close(release)
	require.Len(t, w.settle(), 2)
}

func TestPushRetries(t *testing.T) {
	w := newWakeFixture(t, fastPush)
	w.add(w.alice, "phone", "t1")
	const after = 300 * time.Millisecond
	w.push.answer = func(n int, _ domain.PushRegistration) error {
		switch n {
		case 1:
			return errors.New("status 503")
		case 2:
			return &domain.PushRetryLaterError{Status: 429, After: after}
		}
		return nil
	}
	w.send(t, w.dmID, "x", false, nil)
	got := w.settle()
	require.Len(t, got, 3)
	require.Equal(t, got[0].wake, got[1].wake, "the same Idempotency-Key")
	require.Equal(t, got[0].wake, got[2].wake)
	require.GreaterOrEqual(t, got[2].at.Sub(got[1].at), after)
	require.True(t, w.has(w.alice, "phone"))
}

func TestPushFailuresKeepTheRegistration(t *testing.T) {
	for name, c := range map[string]struct {
		err      error
		attempts int
	}{
		"temporary": {errors.New("status 500"), fastPush.attempts},
		"rejected":  {fmt.Errorf("%w: status 404", domain.ErrPushRejected), 1},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWakeFixture(t, fastPush)
			w.add(w.alice, "phone", "t1")
			w.push.answer = func(int, domain.PushRegistration) error { return c.err }
			w.send(t, w.dmID, "x", false, nil)
			require.Len(t, w.settle(), c.attempts)
			require.True(t, w.has(w.alice, "phone"))
			w.send(t, w.dmID, "y", false, nil)
			require.Len(t, w.settle(), 2*c.attempts, "later messages are tried again")
		})
	}
}

func TestPushGoneRemovesOnlyThatGeneration(t *testing.T) {
	w := newWakeFixture(t, fastPush)
	w.add(w.alice, "phone", "t1")
	w.add(w.alice, "tablet", "t2")
	w.push.answer = func(_ int, r domain.PushRegistration) error {
		switch r.ID {
		case "phone":
			return domain.ErrPushGone
		case "tablet":
			// The device registers again while the relay answers for the old grant.
			if r.Generation == 1 {
				r.Generation, r.Target = 2, "t2-new"
				if _, err := w.store.SavePushRegistration(r, time.Now()); err != nil {
					return err
				}
				return domain.ErrPushGone
			}
		}
		return nil
	}
	w.send(t, w.dmID, "x", false, nil)
	require.Len(t, w.settle(), 2)
	require.False(t, w.has(w.alice, "phone"))
	require.True(t, w.has(w.alice, "tablet"))
	w.send(t, w.dmID, "y", false, nil)
	got := w.settle()
	require.Len(t, got, 3)
	require.Equal(t, "t2-new", got[2].reg.Target.Reveal())
}

func TestPushRefusedGrantIsSuspended(t *testing.T) {
	w := newWakeFixture(t, fastPush)
	w.add(w.alice, "old", "t1")
	w.push.answer = func(_ int, r domain.PushRegistration) error {
		if r.ID == "old" {
			return domain.ErrPushGrantRefused
		}
		return nil
	}
	w.send(t, w.dmID, "x", false, nil)
	require.Len(t, w.settle(), 1, "no retry")
	w.send(t, w.dmID, "y", false, nil)
	require.Len(t, w.settle(), 1, "nor a later wake")
	require.True(t, w.has(w.alice, "old"))
	w.add(w.alice, "new", "t2")
	w.send(t, w.dmID, "z", false, nil)
	got := w.settle()
	require.Len(t, got, 2)
	require.Equal(t, "new", got[1].reg.ID)
}

func TestPushStopsWhenSignedOut(t *testing.T) {
	w := newWakeFixture(t, fastPush)
	w.add(w.alice, "phone", "t1")
	w.push.answer = func(int, domain.PushRegistration) error {
		if err := w.store.RevokeSessionsForIdentity(w.alice.ID); err != nil {
			return err
		}
		return errors.New("status 503")
	}
	w.send(t, w.dmID, "x", false, nil)
	require.Len(t, w.settle(), 1, "no retry after it")
}

func TestPushNotifierCloses(t *testing.T) {
	timing := fastPush
	timing.backoff = time.Hour
	w := newWakeFixture(t, timing)
	w.add(w.alice, "phone", "t1")
	w.push.answer = func(int, domain.PushRegistration) error { return errors.New("status 503") }
	w.send(t, w.dmID, "x", false, nil)
	require.Eventually(t, func() bool { return len(w.push.wakes()) == 1 }, 5*time.Second, 5*time.Millisecond)
	closed := make(chan struct{})
	go func() { w.notifier.Close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("Close waits for a backoff")
	}
}
