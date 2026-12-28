// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra/sqlite/sqlitetest"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

const (
	liveTestPolicy = `{
	"groups": {"super_admin": ["root"], "human": ["alice", "bob"], "agents": ["carol"]},
	"public_channels": {"read": ["group:human", "group:agents"], "write": ["group:human", "group:agents"]},
	"wake": {"subscribers": ["group:human"], "callers": ["group:human"]}
}`
	// noSweep proves that something other than the sweep ended a connection.
	noSweep   = time.Hour
	fastSweep = 20 * time.Millisecond
	liveWait  = 10 * time.Second
	// lateBody reaches all four of alice's surfaces: it mentions her, and
	// carol, who is offline.
	lateBody = "too-late @alice @carol"
)

var liveSurfaces = []string{"ws", "notifications", "presence", "wake"}

// liveDaemon is one serving instance. Several can share a store.
type liveDaemon struct {
	t        *testing.T
	store    domain.Store
	hub      *Hub
	rest     *RESTHandler
	srv      *httptest.Server
	sessions *auth.SessionManager
	ids      map[string]*domain.Identity
}

func newLiveStore(t *testing.T) domain.Store {
	t.Helper()
	store, err := sqlitetest.Open(t)
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	members := []string{}
	for name, typ := range map[string]string{"root": "user", "alice": "user", "bob": "user", "carol": "agent"} {
		ident, err := store.UpsertIdentity("sub-"+name, name, name, typ, "user")
		require.NoError(t, err)
		members = append(members, ident.ID)
	}
	require.NoError(t, store.SetUserRole("root", domain.RoleSuperAdmin))
	ch, err := store.CreateChannel("lounge", true, members, "channel")
	require.NoError(t, err)
	alice, err := store.GetIdentityByUsername("alice")
	require.NoError(t, err)
	require.NoError(t, store.SetChannelNotifyLevel(ch, alice.ID, domain.NotifyAll))
	return store
}

func newLiveDaemon(t *testing.T, store domain.Store, sweep time.Duration) *liveDaemon {
	t.Helper()
	pol, err := policy.Parse([]byte(liveTestPolicy))
	require.NoError(t, err)
	rel := policy.NewDynamicReloader(pol, []byte(liveTestPolicy))
	bus := domain.NewEventBus()
	hub := NewHub(bus)
	hub.SetPolicy(rel)
	hub.SetDirectory(store)
	hub.SetLiveSweep(sweep)
	presence := NewPresenceHandler(20 * time.Second)
	presence.SetStore(store)
	presence.SetHub(hub)
	notifier := NewPresenceNotifier(bus, presence, store)
	ws := NewWSHandler(store, hub, presence, 20*time.Second, "test")
	ws.SetPolicy(rel)
	d := &liveDaemon{t: t, store: store, hub: hub, sessions: auth.NewSessionManager(store, time.Hour), ids: map[string]*domain.Identity{}}
	rest := NewRESTHandler(store, hub, bus)
	rest.SetPolicy(rel)
	rest.SetPresence(presence)
	rest.SetSessions(d.sessions)
	rest.wake.keepalive = 20 * time.Millisecond
	d.rest = rest

	mux := http.NewServeMux()
	mux.Handle("GET /ws", ws)
	mux.HandleFunc("GET /notifications/subscribe", ws.handleNotificationSubscribe)
	mux.Handle("GET /presence", presence)
	mux.HandleFunc("GET /api/v1/wake/events", rest.handleWakeEvents)
	mux.HandleFunc("DELETE /api/v1/auth/session", rest.handleDeleteSession)
	mux.HandleFunc("DELETE /api/v1/api-keys/{id}", rest.handleRevokeAPIKey)
	mux.HandleFunc("POST /api/v1/admin/identities/{username}/deactivate", rest.handleAdminDeactivateIdentity)
	mux.HandleFunc("POST /api/v1/admin/external-identities/deactivate", rest.handleAdminDeactivateExternalIdentity)
	mux.HandleFunc("DELETE /api/v1/admin/identities/{username}/sessions", rest.handleAdminRevokeUserSessions)
	mux.HandleFunc("POST /api/v1/channels/{channel}/messages", rest.handleSendMessage)
	withToken := auth.NewMiddleware(auth.MiddlewareOptions{Sessions: d.sessions})(mux)
	d.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// "cert:<name>" stands for a client certificate.
		if name, ok := strings.CutPrefix(r.Header.Get("Authorization"), "cert:"); ok {
			id := auth.Identity{ID: "sub-" + name, Username: name, Type: "user", AuthMethod: auth.AuthMethodMTLS}
			mux.ServeHTTP(w, r.WithContext(auth.ContextWithIdentity(r.Context(), id)))
			return
		}
		withToken.ServeHTTP(w, r)
	}))
	for _, name := range []string{"root", "alice", "bob", "carol"} {
		ident, err := store.GetIdentityByUsername(name)
		require.NoError(t, err)
		d.ids[name] = ident
	}
	t.Cleanup(func() {
		hub.Close()
		rest.wake.Close()
		d.srv.CloseClientConnections()
		d.srv.Close()
		notifier.Close()
	})
	return d
}

// session signs name in and returns the Authorization header.
func (d *liveDaemon) session(name string) string {
	d.t.Helper()
	tok, _, err := d.sessions.Create(d.ids[name].ID, "oidc", nil)
	require.NoError(d.t, err)
	return "Bearer " + tok
}

func (d *liveDaemon) sessionUntil(name string, expires time.Time) string {
	d.t.Helper()
	tok := auth.SessionTokenPrefix + fmt.Sprintf("%s-%d", name, expires.UnixNano())
	require.NoError(d.t, d.store.CreateSession(domain.Session{TokenHash: auth.HashToken(tok), IdentityID: d.ids[name].ID, ExpiresAt: expires}))
	return "Bearer " + tok
}

func (d *liveDaemon) key(name string, expires time.Time) (cred, id string) {
	d.t.Helper()
	raw, key, err := auth.NewAPIKey(d.ids[name].ID, "test", []string{"agent-build"}, expires)
	require.NoError(d.t, err)
	require.NoError(d.t, d.store.CreateAPIKey(key))
	return "Bearer " + raw, key.ID
}

func hashOf(cred string) string { return auth.HashToken(strings.TrimPrefix(cred, "Bearer ")) }

func (d *liveDaemon) do(cred, method, path, body string, want int) {
	d.t.Helper()
	req, err := http.NewRequest(method, d.srv.URL+path, strings.NewReader(body))
	require.NoError(d.t, err)
	req.Header.Set("Authorization", cred)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(d.t, err)
	defer resp.Body.Close()
	msg, _ := io.ReadAll(resp.Body)
	require.Equal(d.t, want, resp.StatusCode, string(msg))
}

func (d *liveDaemon) say(body string) {
	d.t.Helper()
	d.do("cert:bob", http.MethodPost, "/api/v1/channels/lounge/messages", fmt.Sprintf(`{"body":%q}`, body), http.StatusCreated)
}

// liveClient is the client's end of one connection.
type liveClient struct {
	t       *testing.T
	surface string
	ws      *websocket.Conn // nil for wake
	frames  chan string     // closed when the connection ends
	close   func()
}

func (d *liveDaemon) connect(surface, cred string) (*liveClient, int, error) {
	paths := map[string]string{"ws": "/ws", "notifications": "/notifications/subscribe?level=all", "presence": "/presence", "wake": "/api/v1/wake/events"}
	hdr := http.Header{"Authorization": {cred}}
	c := &liveClient{t: d.t, surface: surface, frames: make(chan string, 4096)}
	if surface == "wake" {
		ctx, cancel := context.WithCancel(context.Background())
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, d.srv.URL+paths[surface], nil)
		req.Header = hdr
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			cancel()
			return nil, 0, err
		}
		if resp.StatusCode != http.StatusOK {
			cancel()
			resp.Body.Close()
			return nil, resp.StatusCode, errors.New(resp.Status)
		}
		c.close = cancel
		go func() {
			defer close(c.frames)
			defer resp.Body.Close()
			for sc := bufio.NewScanner(resp.Body); sc.Scan(); {
				c.frames <- sc.Text()
			}
		}()
		return c, resp.StatusCode, nil
	}
	conn, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(d.srv.URL, "http")+paths[surface], hdr)
	if err != nil {
		if resp != nil {
			return nil, resp.StatusCode, err
		}
		return nil, 0, err
	}
	c.ws, c.close = conn, func() { conn.Close() }
	go func() {
		defer close(c.frames)
		for {
			_, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			c.frames <- string(data)
		}
	}()
	return c, resp.StatusCode, nil
}

// open connects cred to every surface and waits until each works.
func (d *liveDaemon) open(cred string, surfaces ...string) []*liveClient {
	d.t.Helper()
	if len(surfaces) == 0 {
		surfaces = liveSurfaces
	}
	var out []*liveClient
	for _, s := range surfaces {
		c, _, err := d.connect(s, cred)
		require.NoError(d.t, err, s)
		d.t.Cleanup(c.close)
		out = append(out, c)
	}
	d.requireOpen(out)
	return out
}

// requireOpen checks that each connection still answers. The user's only
// /presence connection is asked with a mention.
func (d *liveDaemon) requireOpen(conns []*liveClient) {
	d.t.Helper()
	for _, c := range conns {
		want := "pong"
		switch c.surface {
		case "wake":
			want = ": keepalive"
		case "presence":
			want = `"message.new"`
			d.say("hello @alice @bob") // bob's own would not reach him
		default:
			require.NoError(d.t, c.ws.WriteMessage(websocket.TextMessage, []byte(`{"type":"ping","ref":"p"}`)), c.surface)
		}
		c.await(want)
	}
}

func (c *liveClient) await(want string) {
	c.t.Helper()
	timeout := time.After(liveWait)
	for {
		select {
		case f, ok := <-c.frames:
			require.True(c.t, ok, "%s closed while waiting for %s", c.surface, want)
			if strings.Contains(f, want) {
				return
			}
		case <-timeout:
			require.Fail(c.t, "no answer", "%s: %s", c.surface, want)
		}
	}
}

// requireCut checks that each connection ends without delivering any of never.
func (d *liveDaemon) requireCut(conns []*liveClient, never ...string) {
	d.t.Helper()
	for _, c := range conns {
		timeout := time.After(liveWait)
		for open := true; open; {
			select {
			case f, ok := <-c.frames:
				open = ok
				for _, n := range never {
					require.NotContains(d.t, f, n, c.surface)
				}
			case <-timeout:
				require.Fail(d.t, "still open", c.surface)
			}
		}
	}
}

func (d *liveDaemon) requireRefused(cred string) {
	d.t.Helper()
	for _, s := range liveSurfaces {
		_, status, err := d.connect(s, cred)
		require.Error(d.t, err, s)
		require.Contains(d.t, []int{http.StatusUnauthorized, http.StatusForbidden}, status, s)
	}
}

func TestDeactivationCutsEveryConnection(t *testing.T) {
	store := newLiveStore(t)
	d := newLiveDaemon(t, store, noSweep)
	key, _ := d.key("alice", time.Time{})
	creds := []string{d.session("alice"), key, "cert:alice"}
	var alice []*liveClient
	for _, cred := range creds {
		alice = append(alice, d.open(cred)...)
	}
	bob := d.open("cert:bob", "ws", "notifications", "wake")
	soon := time.Now().Add(time.Hour)
	_, err := store.SavePushRegistration(domain.PushRegistration{
		IdentityID: d.ids["alice"].ID, ID: "phone", Generation: 1, Transport: domain.PushTransportRelay, Target: "token", ExpiresAt: &soon,
	}, time.Now())
	require.NoError(t, err)

	d.do("cert:root", http.MethodPost, "/api/v1/admin/identities/alice/deactivate", "", http.StatusOK)
	require.False(t, d.hub.Connected("alice"), "nothing is delivered from here on")
	for _, c := range alice {
		if c.surface == "ws" {
			_ = c.ws.WriteMessage(websocket.TextMessage, []byte(`{"type":"send_message","ref":"late","d":{"channel":"lounge","message":"from beyond"}}`))
			_ = c.ws.WriteMessage(websocket.TextMessage, []byte(`{"type":"history","ref":"late","d":{"channel":"lounge"}}`))
		}
	}
	d.say(lateBody)
	d.requireCut(alice, "too-late", `"late"`)
	d.requireOpen(bob)

	for _, cred := range creds {
		d.requireRefused(cred)
	}
	ch, err := store.GetChannelByName("lounge")
	require.NoError(t, err)
	msgs, err := store.GetMessages(ch.ID, nil, nil, 50, nil)
	require.NoError(t, err)
	for _, m := range msgs {
		require.NotEqual(t, "from beyond", m.Body)
	}
	for _, cred := range creds[:2] {
		sess, err := store.GetSession(hashOf(cred))
		require.NoError(t, err)
		require.NotNil(t, sess.RevokedAt)
	}
	regs, err := store.ListPushRegistrations(d.ids["alice"].ID, time.Now())
	require.NoError(t, err)
	require.Empty(t, regs)
}

// The provider may rename a user, so /presence can't go by the username alone.
func TestPresenceRefusesDeactivatedIdentityUnderNewName(t *testing.T) {
	store := newLiveStore(t)
	_, err := store.SetIdentityDeactivated("alice", true)
	require.NoError(t, err)
	h := NewPresenceHandler(20 * time.Second)
	h.SetStore(store)
	h.SetHub(NewHub(nil))
	req := httptest.NewRequest(http.MethodGet, "/presence", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req.WithContext(auth.ContextWithIdentity(req.Context(), auth.Identity{ID: "sub-alice", Username: "alice2", AuthMethod: "oidc"})))
	require.Equal(t, http.StatusForbidden, rec.Code)
}

func TestAdminRevokeSessionsCutsOnlyThatUsersSessions(t *testing.T) {
	d := newLiveDaemon(t, newLiveStore(t), noSweep)
	key, _ := d.key("alice", time.Time{})
	first, second, bobs := d.session("alice"), d.session("alice"), d.session("bob")
	cut := append(d.open(first), d.open(second)...)
	cut = append(cut, d.open(key)...)
	keep := append(d.open("cert:alice"), d.open(bobs, "ws", "notifications", "wake")...)

	d.do("cert:root", http.MethodDelete, "/api/v1/admin/identities/alice/sessions", "", http.StatusNoContent)
	d.requireCut(cut)
	d.requireOpen(keep)
	for _, cred := range []string{first, second, key} {
		d.requireRefused(cred)
	}
}

func TestSignOutCutsOnlyThatSession(t *testing.T) {
	d := newLiveDaemon(t, newLiveStore(t), noSweep)
	first, second := d.session("alice"), d.session("alice")
	cut, keep := d.open(first), d.open(second)

	d.do(first, http.MethodDelete, "/api/v1/auth/session", "", http.StatusNoContent)
	d.say(lateBody)
	d.requireCut(cut, "too-late")
	d.requireOpen(keep)
	d.requireRefused(first)
}

func TestKeyRevocationCutsOnlyThatKey(t *testing.T) {
	d := newLiveDaemon(t, newLiveStore(t), noSweep)
	first, firstID := d.key("alice", time.Time{})
	second, _ := d.key("alice", time.Time{})
	cut, keep := d.open(first), d.open(second)

	d.do("cert:root", http.MethodDelete, "/api/v1/api-keys/"+firstID, "", http.StatusNoContent)
	d.say(lateBody)
	d.requireCut(cut, "too-late")
	d.requireOpen(keep)
	d.requireRefused(first)
}

func TestExpiryEndsConnections(t *testing.T) {
	const lifetime = 2 * time.Second
	for name, login := range map[string]func(d *liveDaemon) string{
		"session": func(d *liveDaemon) string { return d.sessionUntil("alice", time.Now().Add(lifetime)) },
		"key": func(d *liveDaemon) string {
			cred, _ := d.key("alice", time.Now().Add(lifetime))
			return cred
		},
	} {
		t.Run(name+"/idle", func(t *testing.T) {
			d := newLiveDaemon(t, newLiveStore(t), fastSweep)
			cred := login(d)
			d.requireCut(d.open(cred))
			d.requireRefused(cred)
		})
		t.Run(name+"/active", func(t *testing.T) {
			d := newLiveDaemon(t, newLiveStore(t), noSweep)
			cred := login(d)
			asking, listening := d.open(cred, "ws"), d.open(cred)
			sess, err := d.store.GetSession(hashOf(cred))
			require.NoError(t, err)
			time.Sleep(time.Until(sess.ExpiresAt) + 50*time.Millisecond)
			require.NoError(t, asking[0].ws.WriteMessage(websocket.TextMessage, []byte(`{"type":"ping","ref":"late"}`)))
			d.requireCut(asking, "late")
			d.say(lateBody)
			d.requireCut(listening, "too-late")
			d.requireRefused(cred)
		})
	}
}

// Another instance or the command line changes the store without telling the hub.
func TestOutOfBandRevocation(t *testing.T) {
	type revoke func(d *liveDaemon, cred, keyID string) error
	for name, tc := range map[string]struct {
		key    bool
		revoke revoke
	}{
		"session": {false, func(d *liveDaemon, cred, _ string) error { return d.store.RevokeSession(hashOf(cred)) }},
		"key":     {true, func(d *liveDaemon, _, id string) error { return d.store.RevokeAPIKey(id) }},
		"identity": {false, func(d *liveDaemon, _, _ string) error {
			_, err := d.store.SetIdentityDeactivated("alice", true)
			return err
		}},
	} {
		login := func(d *liveDaemon) (string, string) {
			if tc.key {
				return d.key("alice", time.Time{})
			}
			return d.session("alice"), ""
		}
		t.Run(name+"/active", func(t *testing.T) {
			d := newLiveDaemon(t, newLiveStore(t), noSweep)
			cred, id := login(d)
			surfaces := liveSurfaces
			if name == "identity" {
				// A deactivated identity can't be mentioned, so there is
				// nothing to deliver on /presence.
				surfaces = []string{"ws", "notifications", "wake"}
			}
			asking, listening := d.open(cred, "ws"), d.open(cred, surfaces...)
			require.NoError(t, tc.revoke(d, cred, id))
			require.NoError(t, asking[0].ws.WriteMessage(websocket.TextMessage, []byte(`{"type":"history","ref":"late","d":{"channel":"lounge"}}`)))
			d.requireCut(asking, "late")
			d.say(lateBody)
			d.requireCut(listening, "too-late")
			d.requireRefused(cred)
		})
		t.Run(name+"/idle", func(t *testing.T) {
			d := newLiveDaemon(t, newLiveStore(t), fastSweep)
			cred, id := login(d)
			conns, bob := d.open(cred), d.open("cert:bob", "ws")
			require.NoError(t, tc.revoke(d, cred, id))
			d.requireCut(conns)
			d.requireOpen(bob)
			d.requireRefused(cred)
		})
	}
	t.Run("other instance", func(t *testing.T) {
		store := newLiveStore(t)
		here, there := newLiveDaemon(t, store, noSweep), newLiveDaemon(t, store, fastSweep)
		conns := there.open("cert:alice")
		here.do("cert:root", http.MethodPost, "/api/v1/admin/identities/alice/deactivate", "", http.StatusOK)
		there.requireCut(conns)
		there.requireRefused("cert:alice")
	})
}

// A login can end after the middleware accepted it but before the connection
// is registered.
func TestLoginEndedDuringUpgrade(t *testing.T) {
	d := newLiveDaemon(t, newLiveStore(t), noSweep)
	tok := strings.TrimPrefix(d.session("alice"), "Bearer ")
	id, _, err := d.sessions.Validate(tok)
	require.NoError(t, err)
	require.NoError(t, d.store.RevokeSession(auth.HashToken(tok)))

	ws := NewWSHandler(d.store, d.hub, nil, 20*time.Second, "test")
	presence := NewPresenceHandler(20 * time.Second)
	presence.SetStore(d.store)
	presence.SetHub(d.hub)
	rest := NewRESTHandler(d.store, d.hub, domain.NewEventBus())
	pol, err := policy.Parse([]byte(liveTestPolicy))
	require.NoError(t, err)
	rest.SetPolicy(policy.NewDynamicReloader(pol, nil))
	for name, h := range map[string]http.HandlerFunc{
		"ws": ws.ServeHTTP, "notifications": ws.handleNotificationSubscribe, "presence": presence.ServeHTTP, "wake": rest.handleWakeEvents,
	} {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		rec := httptest.NewRecorder()
		h(rec, req.WithContext(auth.ContextWithSessionToken(auth.ContextWithIdentity(req.Context(), id), tok)))
		require.Equal(t, http.StatusUnauthorized, rec.Code, name)
	}
	require.Empty(t, d.hub.live.snapshot())
}

// A cut that comes between registering and upgrading takes effect as soon as
// there is something to close.
func TestCutBeforeCloserIsSet(t *testing.T) {
	d := newLiveDaemon(t, newLiveStore(t), noSweep)
	c := d.hub.trackLive(httptest.NewRequest(http.MethodGet, "/", nil), d.store, "ws", "alice", d.ids["alice"].ID)
	defer c.release()
	d.hub.cutIdentity(d.ids["alice"])
	closed := false
	c.onCut(func() { closed = true })
	require.True(t, closed)
	require.ErrorIs(t, c.send(func() error { t.Error("sent"); return nil }), errConnCut)
}

func TestConcurrentUpgradeBroadcastAndRevocation(t *testing.T) {
	for name, end := range map[string]func(d *liveDaemon){
		"deactivate": func(d *liveDaemon) {
			d.do("cert:root", http.MethodPost, "/api/v1/admin/identities/alice/deactivate", "", http.StatusOK)
		},
		"revoke": func(d *liveDaemon) {
			d.do("cert:root", http.MethodDelete, "/api/v1/admin/identities/alice/sessions", "", http.StatusNoContent)
		},
	} {
		t.Run(name, func(t *testing.T) {
			d := newLiveDaemon(t, newLiveStore(t), noSweep)
			cred := d.session("alice")
			stop := make(chan struct{})
			var (
				wg    sync.WaitGroup
				mu    sync.Mutex
				conns []*liveClient
			)
			loop := func(f func()) {
				wg.Go(func() {
					for {
						select {
						case <-stop:
							return
						default:
							f()
						}
					}
				})
			}
			for _, s := range liveSurfaces {
				loop(func() {
					if c, _, err := d.connect(s, cred); err == nil {
						mu.Lock()
						conns = append(conns, c)
						mu.Unlock()
					} else {
						time.Sleep(time.Millisecond)
					}
				})
			}
			ch, err := d.store.GetChannelByName("lounge")
			require.NoError(t, err)
			loop(func() {
				d.hub.BroadcastMessage(ch.ID, ch.UUID, ch.Name, ch.Type, domain.Message{ID: 1, Seq: 1, From: "bob", Body: "x", CreatedAt: time.Now()}, []string{"alice"}, nil, d.store)
			})
			require.Eventually(t, func() bool {
				mu.Lock()
				defer mu.Unlock()
				return len(conns) >= 20
			}, liveWait, time.Millisecond)
			end(d)
			time.Sleep(50 * time.Millisecond) // more attempts after it
			close(stop)
			wg.Wait()
			for _, c := range conns {
				defer c.close()
			}
			d.requireCut(conns)
			require.Eventually(t, func() bool { return len(d.hub.live.snapshot()) == 0 }, liveWait, time.Millisecond)
			require.False(t, d.hub.Connected("alice"))
		})
	}
}

// checkedStore fails credential checks while down, and can hold and count them.
type checkedStore struct {
	domain.Store
	mu      sync.Mutex
	down    bool
	queries int
	started chan struct{} // if set, receives a value when a query starts
	resume  chan struct{} // if set, each query waits for a value
}

func (s *checkedStore) CredentialStates(ctx context.Context, refs []domain.CredentialRef) ([]domain.CredentialState, error) {
	s.mu.Lock()
	s.queries++
	down := s.down
	s.mu.Unlock()
	if s.started != nil {
		s.started <- struct{}{}
		<-s.resume
	}
	if down {
		return nil, errors.New("store is down")
	}
	return s.Store.CredentialStates(ctx, refs)
}

func TestNothingIsSentWhileLoginsCannotBeChecked(t *testing.T) {
	store := &checkedStore{Store: newLiveStore(t)}
	d := newLiveDaemon(t, store, fastSweep)
	conns := d.open("cert:alice", "notifications")
	store.mu.Lock()
	store.down, store.queries = true, 0
	store.mu.Unlock()
	require.Eventually(t, func() bool {
		store.mu.Lock()
		defer store.mu.Unlock()
		return store.queries > 2
	}, liveWait, time.Millisecond)
	require.Len(t, d.hub.live.snapshot(), 1, "a failed sweep must not disconnect everyone")
	d.say(lateBody)
	d.requireCut(conns, "too-late")
}

func TestCredentialChecksShareQueries(t *testing.T) {
	store := &checkedStore{Store: newLiveStore(t), started: make(chan struct{}, 8), resume: make(chan struct{})}
	alice, err := store.GetIdentityByUsername("alice")
	require.NoError(t, err)
	var k credentialChecker
	var wg sync.WaitGroup
	check := func(id string, want bool) {
		wg.Go(func() {
			st, err := k.check(store, domain.CredentialRef{IdentityID: id})
			if err != nil || st.IdentityActive != want {
				t.Errorf("check %q: %+v, %v", id, st, err)
			}
		})
	}
	check(alice.ID, true)
	<-store.started
	for i := range 50 {
		check([]string{alice.ID, "missing"}[i%2], i%2 == 0)
	}
	require.Eventually(t, func() bool {
		k.mu.Lock()
		defer k.mu.Unlock()
		b := k.next[store]
		return b != nil && len(b.refs) == 50
	}, liveWait, time.Millisecond)
	store.resume <- struct{}{}
	<-store.started
	store.resume <- struct{}{}
	wg.Wait()
	require.Equal(t, 2, store.queries)
}

func TestHubCloseStopsSweep(t *testing.T) {
	store := &checkedStore{Store: newLiveStore(t)}
	d := newLiveDaemon(t, store, time.Millisecond)
	d.open("cert:alice", "ws")
	d.hub.Close()
	d.hub.Close()
	store.mu.Lock()
	before := store.queries
	store.mu.Unlock()
	time.Sleep(20 * time.Millisecond)
	store.mu.Lock()
	defer store.mu.Unlock()
	require.Equal(t, before, store.queries)
}

func TestWebhooksSkipDeactivatedIdentities(t *testing.T) {
	store := newLiveStore(t)
	carol, err := store.GetIdentityByUsername("carol")
	require.NoError(t, err)
	msg := domain.MessageEvent{From: "bob", ChannelType: "channel", Mentions: []string{"alice", "carol"}}
	require.ElementsMatch(t, []string{"alice", "carol"}, computeRecipients(msg, 1, store))

	hits := make(chan string, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { hits <- r.URL.Path }))
	defer srv.Close()
	ws := NewWebhookSubscriber(domain.NewEventBus(), store)
	defer ws.Close()
	fire := func(who *domain.Identity) {
		ws.fire(domain.IdentityWebhook{ID: "h", IdentityID: who.ID, URL: srv.URL + "/" + who.Username}, &webhookBodies{flat: map[string]string{}})
	}
	fire(carol)
	require.Equal(t, "/carol", <-hits)

	_, err = store.SetIdentityDeactivated("carol", true)
	require.NoError(t, err)
	require.Equal(t, []string{"alice"}, computeRecipients(msg, 1, store))
	bob, err := store.GetIdentityByUsername("bob")
	require.NoError(t, err)
	fire(carol)
	fire(bob)
	require.Equal(t, "/bob", <-hits)
	select {
	case p := <-hits:
		t.Fatalf("webhook of a deactivated identity: %s", p)
	case <-time.After(100 * time.Millisecond):
	}
}

// A device can be registered by a request that was under way when its owner
// was deactivated.
func TestPushSkipsDeactivatedIdentities(t *testing.T) {
	w := newWakeFixture(t, fastPush)
	_, err := w.store.SetIdentityDeactivated("alice", true)
	require.NoError(t, err)
	w.add(w.alice, "phone", "t1")
	w.send(t, w.dmID, "hello", false, nil)
	require.Empty(t, w.settle())

	_, err = w.store.SetIdentityDeactivated("alice", false)
	require.NoError(t, err)
	w.send(t, w.dmID, "hello again", false, nil)
	require.Len(t, w.settle(), 1)
}
