// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// --- REST: /api/v1/me/notification-preferences ---

type notifPrefsEnv struct {
	t     *testing.T
	store domain.Store
	hub   *Hub
	wh    *WSHandler
	mux   *http.ServeMux
}

func newNotifPrefsEnv(t *testing.T) *notifPrefsEnv {
	t.Helper()
	store, hub, wh := notifTestSetup(t)
	rest := NewRESTHandler(store, hub, nil)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/me/notification-preferences", rest.handleGetMyNotificationPreferences)
	mux.HandleFunc("PUT /api/v1/me/notification-preferences", rest.handlePutMyNotificationPreferences)
	return &notifPrefsEnv{t: t, store: store, hub: hub, wh: wh, mux: mux}
}

func (e *notifPrefsEnv) do(who *auth.Identity, method, body string) *httptest.ResponseRecorder {
	e.t.Helper()
	req := httptest.NewRequest(method, "/api/v1/me/notification-preferences", bytes.NewBufferString(body))
	if who != nil {
		req = req.WithContext(auth.ContextWithIdentity(req.Context(), *who))
	}
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, req)
	return rec
}

func decodePrefs(t *testing.T, rec *httptest.ResponseRecorder) domain.NotificationPreferences {
	t.Helper()
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var p sharkfinv1.NotificationModes
	requireProtoAnswer(t, rec.Body.Bytes(), &p)
	return domain.NotificationPreferences{DesktopMode: p.GetDesktopMode(), MobileMode: p.GetMobileMode(), DefaultChannelNotifyLevel: p.GetDefaultChannelNotifyLevel()}
}

func TestNotificationPreferencesREST(t *testing.T) {
	e := newNotifPrefsEnv(t)
	// The first identity becomes admin; alice is a plain user after it.
	admin := &auth.Identity{ID: "uuid-root", Username: "root", Type: "user"}
	alice := &auth.Identity{ID: "uuid-alice", Username: "alice", Type: "user"}
	decodePrefs(t, e.do(admin, http.MethodGet, ""))

	// Unauthenticated.
	require.Equal(t, http.StatusUnauthorized, e.do(nil, http.MethodGet, "").Code)
	require.Equal(t, http.StatusUnauthorized, e.do(nil, http.MethodPut, `{"desktop_mode":"all"}`).Code)

	// Non-admin GET returns defaults.
	got := decodePrefs(t, e.do(alice, http.MethodGet, ""))
	require.Equal(t, domain.DefaultNotificationPreferences(), got)
	aliceIdent, err := e.store.GetIdentityByUsername("alice")
	require.NoError(t, err)
	require.Equal(t, domain.RoleUser, aliceIdent.Role)

	// Full update.
	got = decodePrefs(t, e.do(alice, http.MethodPut, `{"desktop_mode":"mentions","mobile_mode":"none"}`))
	require.Equal(t, domain.NotificationPreferences{DesktopMode: "mentions", MobileMode: "none", DefaultChannelNotifyLevel: "mentions"}, got)
	require.Equal(t, got, decodePrefs(t, e.do(alice, http.MethodGet, "")))

	// Partial updates keep the other field.
	got = decodePrefs(t, e.do(alice, http.MethodPut, `{"mobile_mode":"all"}`))
	require.Equal(t, domain.NotificationPreferences{DesktopMode: "mentions", MobileMode: "all", DefaultChannelNotifyLevel: "mentions"}, got)
	got = decodePrefs(t, e.do(alice, http.MethodPut, `{"desktop_mode":"starred_mentions","mobile_mode":""}`))
	require.Equal(t, domain.NotificationPreferences{DesktopMode: "starred_mentions", MobileMode: "all", DefaultChannelNotifyLevel: "mentions"}, got)

	// Partial update from defaults.
	got = decodePrefs(t, e.do(admin, http.MethodPut, `{"mobile_mode":"mentions"}`))
	require.Equal(t, domain.NotificationPreferences{DesktopMode: "all", MobileMode: "mentions", DefaultChannelNotifyLevel: "mentions"}, got)

	// Invalid values and bodies.
	require.Equal(t, http.StatusBadRequest, e.do(alice, http.MethodPut, `{"desktop_mode":"loud"}`).Code)
	require.Equal(t, http.StatusBadRequest, e.do(alice, http.MethodPut, `{"mobile_mode":"ALL"}`).Code)
	require.Equal(t, http.StatusBadRequest, e.do(alice, http.MethodPut, `not json`).Code)
	require.Equal(t, domain.NotificationPreferences{DesktopMode: "starred_mentions", MobileMode: "all", DefaultChannelNotifyLevel: "mentions"},
		decodePrefs(t, e.do(alice, http.MethodGet, "")))

	// The level for new channels is updated the same way.
	want := domain.NotificationPreferences{DesktopMode: "starred_mentions", MobileMode: "all", DefaultChannelNotifyLevel: "mentions"}
	for _, level := range []string{"all", "none", "mentions", "all"} {
		want.DefaultChannelNotifyLevel = level
		require.Equal(t, want, decodePrefs(t, e.do(alice, http.MethodPut, `{"default_channel_notify_level":"`+level+`"}`)))
		require.Equal(t, want, decodePrefs(t, e.do(alice, http.MethodGet, "")))
	}
	want.MobileMode = "none"
	require.Equal(t, want, decodePrefs(t, e.do(alice, http.MethodPut, `{"mobile_mode":"none"}`)))
	require.Equal(t, want, decodePrefs(t, e.do(alice, http.MethodPut, `{"default_channel_notify_level":""}`)))
	for _, bad := range []string{"loud", "ALL", "starred_mentions"} {
		require.Equal(t, http.StatusBadRequest, e.do(alice, http.MethodPut, `{"default_channel_notify_level":"`+bad+`"}`).Code, bad)
	}
	require.Equal(t, want, decodePrefs(t, e.do(alice, http.MethodGet, "")))
}

// --- /notifications/subscribe filtering ---

type notifModeFixture struct {
	store              domain.Store
	hub                *Hub
	alice, bob         *domain.Identity
	starred, unstarred int64
	mutedStarred       int64
	dmName             string
	dmID               int64
}

func newNotifModeFixture(t *testing.T, store domain.Store, hub *Hub) *notifModeFixture {
	t.Helper()
	alice, err := store.UpsertIdentity("uuid-alice", "alice", "Alice", "user", "user")
	require.NoError(t, err)
	bob, err := store.UpsertIdentity("uuid-bob", "bob", "Bob", "user", "user")
	require.NoError(t, err)
	f := &notifModeFixture{store: store, hub: hub, alice: alice, bob: bob}
	f.starred, err = store.CreateChannel("fav", true, []string{alice.ID, bob.ID}, "channel")
	require.NoError(t, err)
	watchAll(t, store, f.starred, alice.ID, bob.ID)
	require.NoError(t, store.SetChannelStarred(f.starred, alice.ID, true))
	f.unstarred, err = store.CreateChannel("noise", true, []string{alice.ID, bob.ID}, "channel")
	require.NoError(t, err)
	watchAll(t, store, f.unstarred, alice.ID, bob.ID)
	f.mutedStarred, err = store.CreateChannel("muted-fav", true, []string{alice.ID, bob.ID}, "channel")
	require.NoError(t, err)
	require.NoError(t, store.SetChannelStarred(f.mutedStarred, alice.ID, true))
	require.NoError(t, store.SetChannelNotifyLevel(f.mutedStarred, alice.ID, domain.NotifyNone))
	f.dmName, _, err = store.OpenDM(bob.ID, alice.ID, "alice")
	require.NoError(t, err)
	dm, err := store.GetChannelByName(f.dmName)
	require.NoError(t, err)
	f.dmID = dm.ID
	return f
}

var alertMetaJSON = `{"source":"alertmanager"}`

// send stores a message from bob and broadcasts it live.
func (f *notifModeFixture) send(t *testing.T, chID int64, body string, mentionAlice bool, meta *string) int64 {
	t.Helper()
	var mentionIDs []string
	var mentions []string
	if mentionAlice {
		mentionIDs = []string{f.alice.ID}
		mentions = []string{"alice"}
	}
	id, seq, err := f.store.SendMessage(chID, f.bob.ID, body, nil, mentionIDs, meta)
	require.NoError(t, err)
	ch, err := f.store.GetChannelByID(chID)
	require.NoError(t, err)
	f.hub.BroadcastMessage(chID, ch.UUID, ch.Name, ch.Type, domain.Message{
		ID: id, Seq: seq, ChannelID: chID, IdentityID: f.bob.ID, From: "bob", FromType: "user",
		Body: body, CreatedAt: time.Now(), Metadata: meta,
	}, mentions, nil, f.store, mentionIDs)
	return id
}

// sendAll sends one message of every kind and returns their ids.
func (f *notifModeFixture) sendAll(t *testing.T) (starred, unstarred, muted, dm, mention, alert int64) {
	t.Helper()
	starred = f.send(t, f.starred, "starred chatter", false, nil)
	unstarred = f.send(t, f.unstarred, "unstarred chatter", false, nil)
	muted = f.send(t, f.mutedStarred, "muted @alice", true, nil)
	dm = f.send(t, f.dmID, "direct hello", false, nil)
	mention = f.send(t, f.unstarred, "hey @alice", true, nil)
	alert = f.send(t, f.unstarred, "DiskFull", false, &alertMetaJSON)
	return
}

func notifServer(t *testing.T, wh *WSHandler, rest *RESTHandler) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /notifications/subscribe", wh.handleNotificationSubscribe)
	if rest != nil {
		mux.HandleFunc("PUT /api/v1/me/notification-preferences", rest.handlePutMyNotificationPreferences)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := auth.ContextWithIdentity(r.Context(), auth.Identity{ID: "uuid-alice", Username: "alice", DisplayName: "Alice", Type: "user"})
		mux.ServeHTTP(w, r.WithContext(ctx))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// notifStream reads frames in the background: gorilla/websocket connections
// cannot be read again after a read deadline expires.
type notifStream struct {
	conn   *websocket.Conn
	frames chan []byte
}

func (s *notifStream) Close() { s.conn.Close() }

func dialNotif(t *testing.T, srv *httptest.Server, query string) *notifStream {
	t.Helper()
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/notifications/subscribe"+query, nil)
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close() })
	s := &notifStream{conn: conn, frames: make(chan []byte, 64)}
	go func() {
		defer close(s.frames)
		for {
			_, raw, err := conn.ReadMessage()
			if err != nil {
				return
			}
			s.frames <- raw
		}
	}()
	// Let the handler subscribe before messages are broadcast.
	time.Sleep(50 * time.Millisecond)
	return s
}

// readNotifs collects frames until none arrives for a short while.
func readNotifs(t *testing.T, s *notifStream) []notificationPayload {
	t.Helper()
	var out []notificationPayload
	for {
		select {
		case raw, ok := <-s.frames:
			if !ok {
				return out
			}
			out = append(out, decodeNotifFrame(t, raw))
		case <-time.After(300 * time.Millisecond):
			return out
		}
	}
}

func notifURgencies(ns []notificationPayload) map[int64]string {
	m := make(map[int64]string, len(ns))
	for _, n := range ns {
		m[n.ID] = n.Urgency
	}
	return m
}

func TestNotificationSubscribe_MobileDefaultsToStarredMentions(t *testing.T) {
	store, hub, wh := notifTestSetup(t)
	f := newNotifModeFixture(t, store, hub)
	srv := notifServer(t, wh, nil)

	for _, q := range []string{"?surface=mobile", "?surface=MOBILE"} {
		conn := dialNotif(t, srv, q)
		starred, _, _, dm, mention, alert := f.sendAll(t)
		got := notifURgencies(readNotifs(t, conn))
		require.Equal(t, map[int64]string{
			starred: "passive",
			dm:      "active",
			mention: "active",
			alert:   "active",
		}, got, q)
		conn.Close()
	}
}

func TestNotificationSubscribe_DesktopDefaultsToAll(t *testing.T) {
	store, hub, wh := notifTestSetup(t)
	f := newNotifModeFixture(t, store, hub)
	srv := notifServer(t, wh, nil)

	for _, q := range []string{"", "?surface=desktop", "?surface=watch"} {
		conn := dialNotif(t, srv, q)
		starred, unstarred, _, dm, mention, alert := f.sendAll(t)
		got := notifURgencies(readNotifs(t, conn))
		require.Equal(t, map[int64]string{
			starred:   "passive",
			unstarred: "passive",
			dm:        "active",
			mention:   "active",
			alert:     "active",
		}, got, "query %q", q)
		conn.Close()
	}
}

func TestNotificationSubscribe_MentionsAndNoneModes(t *testing.T) {
	store, hub, wh := notifTestSetup(t)
	f := newNotifModeFixture(t, store, hub)
	srv := notifServer(t, wh, nil)

	require.NoError(t, store.SetNotificationPreferences(f.alice.ID, domain.NotificationPreferences{DesktopMode: "mentions", MobileMode: "none", DefaultChannelNotifyLevel: "mentions"}))

	conn := dialNotif(t, srv, "?surface=desktop")
	_, _, _, dm, mention, alert := f.sendAll(t)
	require.Equal(t, map[int64]string{dm: "active", mention: "active", alert: "active"}, notifURgencies(readNotifs(t, conn)))
	conn.Close()

	// none suppresses DMs, mentions, alerts and channel messages.
	conn = dialNotif(t, srv, "?surface=mobile")
	f.sendAll(t)
	require.Empty(t, readNotifs(t, conn))
}

func TestNotificationSubscribe_LevelOverride(t *testing.T) {
	store, hub, wh := notifTestSetup(t)
	f := newNotifModeFixture(t, store, hub)
	srv := notifServer(t, wh, nil)

	// Valid override beats the stored/default mode.
	conn := dialNotif(t, srv, "?surface=mobile&level=all")
	starred, unstarred, _, dm, mention, alert := f.sendAll(t)
	require.Equal(t, map[int64]string{starred: "passive", unstarred: "passive", dm: "active", mention: "active", alert: "active"},
		notifURgencies(readNotifs(t, conn)))
	conn.Close()

	conn = dialNotif(t, srv, "?level=none")
	f.sendAll(t)
	require.Empty(t, readNotifs(t, conn))
	conn.Close()

	// Invalid override falls back to the surface preference.
	conn = dialNotif(t, srv, "?surface=mobile&level=bogus")
	starred, _, _, dm, mention, alert = f.sendAll(t)
	require.Equal(t, map[int64]string{starred: "passive", dm: "active", mention: "active", alert: "active"},
		notifURgencies(readNotifs(t, conn)))
}

func TestNotificationSubscribe_ReplayHonorsMode(t *testing.T) {
	store, hub, wh := notifTestSetup(t)
	f := newNotifModeFixture(t, store, hub)
	srv := notifServer(t, wh, nil)

	// Sent while offline (broadcast reaches no subscriber).
	starred, _, _, dm, mention, alert := f.sendAll(t)

	conn := dialNotif(t, srv, "?surface=mobile&since=0")
	require.Equal(t, map[int64]string{starred: "passive", dm: "active", mention: "active", alert: "active"},
		notifURgencies(readNotifs(t, conn)))
	conn.Close()

	conn = dialNotif(t, srv, "?since=0&level=mentions")
	require.Equal(t, map[int64]string{dm: "active", mention: "active", alert: "active"},
		notifURgencies(readNotifs(t, conn)))
	conn.Close()

	conn = dialNotif(t, srv, "?since=0&level=none")
	require.Empty(t, readNotifs(t, conn))
}

func TestNotificationSubscribe_PreferenceChangeAppliesLive(t *testing.T) {
	store, hub, wh := notifTestSetup(t)
	f := newNotifModeFixture(t, store, hub)
	rest := NewRESTHandler(store, hub, nil)
	srv := notifServer(t, wh, rest)

	conn := dialNotif(t, srv, "?surface=mobile")
	f.send(t, f.unstarred, "before", false, nil)
	require.Empty(t, readNotifs(t, conn))

	put := func(body string) {
		req, err := http.NewRequest(http.MethodPut, srv.URL+"/api/v1/me/notification-preferences", strings.NewReader(body))
		require.NoError(t, err)
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		resp.Body.Close()
		require.Equal(t, http.StatusOK, resp.StatusCode)
	}

	// Switching mobile to all delivers unstarred chatter on the open stream.
	put(`{"mobile_mode":"all"}`)
	after := f.send(t, f.unstarred, "after", false, nil)
	require.Equal(t, map[int64]string{after: "passive"}, notifURgencies(readNotifs(t, conn)))

	// Pausing mobile silences even DMs without reconnecting.
	put(`{"mobile_mode":"none"}`)
	f.send(t, f.dmID, "paused dm", false, nil)
	require.Empty(t, readNotifs(t, conn))
}

func TestClassifyNotification_ModeNonMemberMention(t *testing.T) {
	store, _, wh := notifTestSetup(t)
	alice, err := store.UpsertIdentity("uuid-alice", "alice", "Alice", "user", "user")
	require.NoError(t, err)
	bob, err := store.UpsertIdentity("uuid-bob", "bob", "Bob", "user", "user")
	require.NoError(t, err)
	_, err = store.CreateChannel("open", true, []string{bob.ID}, "channel")
	require.NoError(t, err)
	msg := domain.MessageEvent{ChannelName: "open", ChannelType: "channel", From: "bob", Body: "hey @alice", Mentions: []string{"alice"}, MessageID: 1}

	for _, mode := range []string{domain.NotifyModeAll, domain.NotifyModeStarredMentions, domain.NotifyModeMentions} {
		n, _ := wh.classifyNotificationForMode(msg, "alice", alice.ID, mode, false)
		require.NotNil(t, n, mode)
		require.Equal(t, "active", n.Urgency, mode)
	}
	n, _ := wh.classifyNotificationForMode(msg, "alice", alice.ID, domain.NotifyModeNone, false)
	require.Nil(t, n)
}
