// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra/sqlite/sqlitetest"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

const wakeTestPolicy = `{
	"groups": {
		"super_admin": ["root"],
		"flow": ["flow"],
		"human": ["kazw", "bob"],
		"agents": ["offline", "offline2", "anvil-lead", "online", "worker", "outsider", "svc"],
		"misc": ["stranger"]
	},
	"public_channels": {"read": ["group:human", "group:agents", "group:flow"], "write": ["group:human", "group:agents", "group:flow"]},
	"channels": [
		{"channel": "dm-*", "read": ["group:human", "group:agents", "group:flow"], "write": ["group:human", "group:agents", "group:flow"]},
		{"channel": "secret", "read": ["group:human", "group:agents"], "write": ["group:human", "group:agents"]},
		{"channel": "restricted", "read": ["kazw", "offline2"], "write": ["kazw"]}
	],
	"agent_dms": [{"from": ["worker"], "to": ["offline"]}],
	"wake": {"subscribers": ["group:flow"], "callers": ["group:human"]%s}
}`

type wakeEnv struct {
	t     *testing.T
	store domain.Store
	hub   *Hub
	rest  *RESTHandler
	rel   *policy.Reloader
	srv   *httptest.Server
	ids   map[string]*domain.Identity
}

func newWakeEnv(t *testing.T, wakeExtra string) *wakeEnv {
	t.Helper()
	store, err := sqlitetest.Open(t)
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })

	bus := domain.NewEventBus()
	hub := NewHub(bus)
	raw := fmt.Sprintf(wakeTestPolicy, wakeExtra)
	pol, err := policy.Parse([]byte(raw))
	require.NoError(t, err)
	rel := policy.NewDynamicReloader(pol, []byte(raw))
	hub.SetPolicy(rel)

	rest := NewRESTHandler(store, hub, bus)
	rest.SetPolicy(rel)
	rest.SetPresence(NewPresenceHandler(20 * time.Second))
	rest.wake.keepalive = 50 * time.Millisecond
	hub.SetChannelWakes(rest.channelWakesFor)
	ws := NewWSHandler(store, hub, NewPresenceHandler(20*time.Second), 20*time.Second, "test")
	ws.SetPolicy(rel)

	env := &wakeEnv{t: t, store: store, hub: hub, rest: rest, rel: rel, ids: map[string]*domain.Identity{}}
	for _, u := range []struct{ name, typ string }{
		{"root", "user"}, {"flow", "service"}, {"kazw", "user"}, {"bob", "user"},
		{"offline", "agent"}, {"offline2", "agent"}, {"anvil-lead", "agent"}, {"online", "agent"},
		{"worker", "agent"}, {"outsider", "agent"}, {"svc", "service"}, {"stranger", "user"},
	} {
		ident, err := store.UpsertIdentity("sub-"+u.name, u.name, u.name, u.typ, "user")
		require.NoError(t, err)
		env.ids[u.name] = ident
	}
	members := []string{}
	for _, n := range []string{"kazw", "bob", "offline", "offline2", "anvil-lead", "online", "worker", "svc"} {
		members = append(members, env.ids[n].ID)
	}
	_, err = store.CreateChannel("lobby", true, members, "channel")
	require.NoError(t, err)
	_, err = store.CreateChannel("team", true, members, "channel")
	require.NoError(t, err)
	_, err = store.CreateChannel("secret", false, []string{env.ids["kazw"].ID, env.ids["offline"].ID}, "channel")
	require.NoError(t, err)
	_, err = store.CreateChannel("restricted", true, []string{env.ids["kazw"].ID}, "channel")
	require.NoError(t, err)
	_, err = store.CreateChannel("dm-kazw-offline", false, []string{env.ids["kazw"].ID, env.ids["offline"].ID}, "dm")
	require.NoError(t, err)
	_, err = store.CreateChannel("dm-worker-offline", false, []string{env.ids["worker"].ID, env.ids["offline"].ID}, "dm")
	require.NoError(t, err)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/wake/events", rest.handleWakeEvents)
	mux.HandleFunc("GET /notifications/subscribe", ws.handleNotificationSubscribe)
	mux.HandleFunc("POST /api/v1/channels/{channel}/messages", rest.handleSendMessage)
	mux.HandleFunc("POST /api/v1/channels/{channel}/messages/{seq}/card-actions", rest.handleCardAction)
	env.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if name := r.Header.Get("X-Test-User"); name != "" {
			ident := env.ids[name]
			id := auth.Identity{ID: ident.AuthID, Username: ident.Username, DisplayName: ident.DisplayName, Type: ident.Type}
			if g := r.Header.Get("X-Test-Groups"); g != "" {
				id.Groups = strings.Split(g, ",")
			}
			r = r.WithContext(auth.ContextWithIdentity(r.Context(), id))
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(func() {
		rest.wake.Close()
		env.srv.Close()
	})
	return env
}

func (e *wakeEnv) setPolicy(raw string) {
	e.t.Helper()
	pol, err := policy.Parse([]byte(raw))
	require.NoError(e.t, err)
	e.rel.SetPolicy(pol, []byte(raw))
}

func (e *wakeEnv) send(from, channel string, body any, groups ...string) {
	e.t.Helper()
	var payload any = map[string]string{"body": fmt.Sprint(body)}
	if m, ok := body.(map[string]any); ok {
		payload = m
	}
	b, _ := json.Marshal(payload)
	req, _ := http.NewRequest(http.MethodPost, e.srv.URL+"/api/v1/channels/"+channel+"/messages", bytes.NewReader(b))
	req.Header.Set("X-Test-User", from)
	if len(groups) > 0 {
		req.Header.Set("X-Test-Groups", strings.Join(groups, ","))
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(e.t, err)
	defer resp.Body.Close()
	require.Equal(e.t, http.StatusCreated, resp.StatusCode)
}

type wakeConn struct {
	t      *testing.T
	events chan wakeEventPayload
	done   chan struct{}
	cancel context.CancelFunc
	frames chan string
}

type wakeEventPayload struct {
	Event          string `json:"event"`
	Target         string `json:"target"`
	TargetID       string `json:"target_id"`
	TargetType     string `json:"target_type"`
	ResolvedHandle string `json:"resolved_handle"`
	From           string `json:"from"`
	FromType       string `json:"from_type"`
	Channel        string `json:"channel"`
	ChannelUUID    string `json:"channel_uuid"`
	ChannelType    string `json:"channel_type"`
	Seq            int64  `json:"seq"`
	MessageID      int64  `json:"message_id"`
	Body           string `json:"body"`
	SentAt         string `json:"sent_at"`
	TargetProof    string `json:"target_proof"`
	id             string
	name           string
}

func (e *wakeEnv) get(user string, groups ...string) (*http.Response, context.CancelFunc) {
	e.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, e.srv.URL+"/api/v1/wake/events", nil)
	if user != "" {
		req.Header.Set("X-Test-User", user)
	}
	if len(groups) > 0 {
		req.Header.Set("X-Test-Groups", strings.Join(groups, ","))
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(e.t, err)
	return resp, cancel
}

// subscribe connects as user and waits for the ": connected" comment.
func (e *wakeEnv) subscribe(user string, groups ...string) *wakeConn {
	e.t.Helper()
	resp, cancel := e.get(user, groups...)
	require.Equal(e.t, http.StatusOK, resp.StatusCode)
	require.Equal(e.t, "text/event-stream", resp.Header.Get("Content-Type"))
	require.Equal(e.t, "no-cache", resp.Header.Get("Cache-Control"))
	require.Equal(e.t, "no", resp.Header.Get("X-Accel-Buffering"))
	c := &wakeConn{t: e.t, events: make(chan wakeEventPayload, 64), done: make(chan struct{}), cancel: cancel, frames: make(chan string, 256)}
	connected := make(chan struct{})
	go func() {
		defer close(c.done)
		defer resp.Body.Close()
		sc := bufio.NewScanner(resp.Body)
		var ev wakeEventPayload
		var data string
		first := true
		for sc.Scan() {
			line := sc.Text()
			select {
			case c.frames <- line:
			default:
			}
			switch {
			case strings.HasPrefix(line, ":"):
				if first && line == ": connected" {
					first = false
					close(connected)
				}
			case strings.HasPrefix(line, "id: "):
				ev.id = strings.TrimPrefix(line, "id: ")
			case strings.HasPrefix(line, "event: "):
				ev.name = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				data += strings.TrimPrefix(line, "data: ")
			case line == "":
				if data != "" {
					_ = json.Unmarshal([]byte(data), &ev)
					c.events <- ev
				}
				ev, data = wakeEventPayload{}, ""
			}
		}
	}()
	select {
	case <-connected:
	case <-time.After(5 * time.Second):
		e.t.Fatal("no connected comment")
	}
	e.t.Cleanup(cancel)
	return c
}

func (c *wakeConn) next() wakeEventPayload {
	c.t.Helper()
	select {
	case ev := <-c.events:
		return ev
	case <-time.After(5 * time.Second):
		c.t.Fatal("timed out waiting for wake event")
	}
	return wakeEventPayload{}
}

// expectOnly asserts the next events are exactly targets (by body marker), in
// order, by sending a sentinel message afterwards that must come next.
func (e *wakeEnv) expectNext(c *wakeConn, wantTargets ...string) []wakeEventPayload {
	e.t.Helper()
	sentinel := fmt.Sprintf("sentinel-%d @offline2", time.Now().UnixNano())
	e.send("kazw", "team", sentinel)
	var got []wakeEventPayload
	for {
		ev := c.next()
		if ev.Body == sentinel {
			require.Equal(e.t, "offline2", ev.Target)
			break
		}
		got = append(got, ev)
	}
	var targets []string
	for _, ev := range got {
		targets = append(targets, ev.Target)
	}
	require.Equal(e.t, wantTargets, targets)
	return got
}

func TestWakeStreamAuthz(t *testing.T) {
	env := newWakeEnv(t, "")

	resp, cancel := env.get("")
	require.Equal(t, http.StatusUnauthorized, resp.StatusCode)
	resp.Body.Close()
	cancel()

	for _, tc := range []struct {
		user   string
		groups []string
	}{{"stranger", nil}, {"kazw", nil}, {"worker", []string{"agent-build"}}, {"stranger", []string{"flow", "super_admin"}}} {
		resp, cancel := env.get(tc.user, tc.groups...)
		require.Equal(t, http.StatusForbidden, resp.StatusCode, tc.user)
		resp.Body.Close()
		cancel()
	}

	env.subscribe("flow")
	env.subscribe("root")
}

func TestWakeStreamNoPolicyRequiresSuperAdmin(t *testing.T) {
	env := newWakeEnv(t, "")
	env.rel.SetPolicy(nil, nil)
	resp, cancel := env.get("flow")
	require.Equal(t, http.StatusForbidden, resp.StatusCode)
	resp.Body.Close()
	cancel()

	require.NoError(t, env.store.SetUserRole("root", domain.RoleSuperAdmin))
	env.subscribe("root")
}

func TestWakeStreamBusUnavailable(t *testing.T) {
	env := newWakeEnv(t, "")
	env.rest.bus = nil
	resp, cancel := env.get("flow")
	defer cancel()
	defer resp.Body.Close()
	require.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)
}

func TestWakeStreamDirectMentionPayload(t *testing.T) {
	env := newWakeEnv(t, "")
	c := env.subscribe("flow")

	env.send("kazw", "lobby", "hey @offline please look")
	ev := c.next()
	require.Equal(t, "offline_mention", ev.name)
	require.Equal(t, "offline_mention", ev.Event)
	require.Equal(t, "offline", ev.Target)
	require.Equal(t, env.ids["offline"].ID, ev.TargetID)
	require.Equal(t, "agent", ev.TargetType)
	require.Empty(t, ev.ResolvedHandle)
	require.Equal(t, "kazw", ev.From)
	require.Equal(t, "user", ev.FromType)
	require.Equal(t, "lobby", ev.Channel)
	require.NotEmpty(t, ev.ChannelUUID)
	require.Equal(t, "channel", ev.ChannelType)
	require.Equal(t, int64(1), ev.Seq)
	require.NotZero(t, ev.MessageID)
	require.Equal(t, "hey @offline please look", ev.Body)
	_, err := time.Parse(time.RFC3339, ev.SentAt)
	require.NoError(t, err)
	require.Equal(t, fmt.Sprintf("%d:offline", ev.MessageID), ev.id)
}

func TestWakeStreamKeepalive(t *testing.T) {
	env := newWakeEnv(t, "")
	c := env.subscribe("flow")
	deadline := time.After(5 * time.Second)
	for {
		select {
		case line := <-c.frames:
			if line == ": keepalive" {
				return
			}
		case <-deadline:
			t.Fatal("no keepalive")
		}
	}
}

func TestWakeStreamExclusiveHandleAndDedup(t *testing.T) {
	env := newWakeEnv(t, "")
	_, err := env.store.CreateMentionGroupWithMode("anvil", env.ids["anvil-lead"].ID, domain.MentionGroupModeExclusive)
	require.NoError(t, err)
	_, _, err = env.store.ClaimHandle("anvil", env.ids["anvil-lead"].ID)
	require.NoError(t, err)
	c := env.subscribe("flow")

	env.send("kazw", "lobby", "@anvil can you build?")
	got := env.expectNext(c, "anvil-lead")
	require.Equal(t, "anvil", got[0].ResolvedHandle)

	env.send("kazw", "lobby", "@anvil @anvil-lead twice")
	env.expectNext(c, "anvil-lead")

	// Unheld handle: nothing.
	_, err = env.store.ReleaseHandle("anvil")
	require.NoError(t, err)
	env.send("kazw", "lobby", "@anvil anyone?")
	env.expectNext(c)
}

func TestWakeStreamDM(t *testing.T) {
	env := newWakeEnv(t, "")
	c := env.subscribe("flow")

	env.send("kazw", "dm-kazw-offline", "are you there?")
	got := env.expectNext(c, "offline")
	require.Equal(t, "dm", got[0].ChannelType)

	// DM plus explicit @mention of the same target: one event.
	env.send("kazw", "dm-kazw-offline", "@offline ping")
	env.expectNext(c, "offline")

	// DM from a non-caller: nothing.
	env.send("worker", "dm-worker-offline", "@offline hi")
	env.expectNext(c)
}

func TestWakeStreamSuppressions(t *testing.T) {
	env := newWakeEnv(t, `, "targets": ["*"]`)
	_, err := env.store.CreateMentionGroupWithMode("crew", env.ids["kazw"].ID, domain.MentionGroupModeBroadcast)
	require.NoError(t, err)
	g, err := env.store.GetMentionGroup("crew")
	require.NoError(t, err)
	require.NoError(t, env.store.AddMentionGroupMember(g.ID, env.ids["offline"].ID))

	// "online" is online through /ws, "worker" through a watcher, "svc" through /presence.
	ws := &WSClient{username: "online", identityID: env.ids["online"].ID, send: make(chan []byte, 256), hub: env.hub}
	env.hub.Register(ws)
	defer env.hub.Unregister(ws)
	stopWatch := env.hub.TrackWatcher("worker")
	defer stopWatch()
	stopPresence := env.hub.TrackPresence("svc")
	defer stopPresence()

	c := env.subscribe("flow")

	env.send("kazw", "lobby", "@online @worker @svc you are all online")
	env.expectNext(c)
	env.send("worker", "lobby", "@offline from a disallowed caller")
	env.expectNext(c)
	env.send("flow", "lobby", "@offline from a subscriber, not a caller")
	env.expectNext(c)
	env.send("kazw", "lobby", "@all everyone")
	env.expectNext(c)
	env.send("kazw", "lobby", "@crew broadcast group")
	env.expectNext(c)
	env.send("kazw", "general", "no mention at all")
	env.send("kazw", "lobby", "no mention here either")
	env.expectNext(c)
	env.send("kazw", "lobby", "@kazw note to self")
	env.expectNext(c)
	env.send("kazw", "lobby", "code `@offline` and\n```\n@offline\n```\n")
	env.expectNext(c)
	env.send("kazw", "lobby", "mail offline@example.com")
	env.expectNext(c)
	env.send("kazw", "lobby", "@nobody-here unknown")
	env.expectNext(c)

	// Private channel: only members are woken.
	env.send("kazw", "secret", "@offline @offline2 private")
	env.expectNext(c, "offline")

	// Public channel with an explicit rule: only readers (or members).
	env.send("kazw", "restricted", "@offline @offline2 restricted")
	env.expectNext(c, "offline2")

	// public_channels_always adds readers to it, but not to a private channel.
	raw := strings.Replace(fmt.Sprintf(wakeTestPolicy, `, "targets": ["*"]`), `"public_channels":`, `"public_channels_always": {"read": ["offline", "offline2"]}, "public_channels":`, 1)
	pol, err := policy.Parse([]byte(raw))
	require.NoError(t, err)
	env.rel.SetPolicy(pol, []byte(raw))
	env.send("kazw", "restricted", "@offline restricted")
	env.expectNext(c, "offline")
	env.send("kazw", "secret", "@offline2 private")
	env.expectNext(c)

	// Deactivated identities are never woken.
	_, err = env.store.SetIdentityDeactivated("offline", true)
	require.NoError(t, err)
	env.send("kazw", "lobby", "@offline gone")
	env.expectNext(c)
}

func TestWakeStreamExplicitMentions(t *testing.T) {
	env := newWakeEnv(t, "")
	c := env.subscribe("flow")

	// The explicit list adds a target not in the body...
	env.send("kazw", "lobby", map[string]any{"body": "no body mention", "mentions": []string{"offline"}})
	env.expectNext(c, "offline")
	// ...and suppresses mentions in the body.
	env.send("kazw", "lobby", map[string]any{"body": "@offline in text only", "mentions": []string{}})
	env.expectNext(c)
}

// A name in the text that was not a mention, such as one hidden from the
// sender, wakes nobody.
func TestWakeEventsOnlyForMentions(t *testing.T) {
	env := newWakeEnv(t, "")
	msg := domain.MessageEvent{ChannelName: "lobby", From: "kazw", Body: "@offline hi"}
	require.Empty(t, env.rest.wakeEventsFor(env.rel.Current(), msg))
	msg.MentionIdentityIDs = []string{env.ids["offline"].ID}
	require.Len(t, env.rest.wakeEventsFor(env.rel.Current(), msg), 1)
}

func TestWakeStreamMultiTargetAndTypeFilter(t *testing.T) {
	env := newWakeEnv(t, "")
	c := env.subscribe("flow")

	env.send("kazw", "lobby", "@offline @bob all of you")
	env.expectNext(c, "offline", "bob")

	env.setPolicy(fmt.Sprintf(wakeTestPolicy, `, "targets": ["type:agent"]`))
	env.send("kazw", "lobby", "@bob @offline agents only")
	env.expectNext(c, "offline")
}

func TestWakeStreamTokenGroupIsNoCaller(t *testing.T) {
	env := newWakeEnv(t, "")
	c := env.subscribe("flow")
	// "flow" is no caller by policy, and a login-token group can't make it one.
	env.send("flow", "lobby", "@offline asserted human", "human")
	env.expectNext(c)
}

func TestWakeStreamLivePolicyReload(t *testing.T) {
	env := newWakeEnv(t, "")
	c := env.subscribe("flow")

	// Callers change: bob is no longer a caller, worker is.
	env.setPolicy(strings.Replace(fmt.Sprintf(wakeTestPolicy, ""), `"callers": ["group:human"]`, `"callers": ["kazw", "worker"]`, 1))
	env.send("bob", "lobby", "@offline from bob")
	env.send("worker", "lobby", "@offline2 from worker")
	env.expectNext(c, "offline2")

	// Subscribers revoked: the stream closes.
	env.setPolicy(strings.Replace(fmt.Sprintf(wakeTestPolicy, ""), `"subscribers": ["group:flow"]`, `"subscribers": ["kazw"]`, 1))
	select {
	case <-c.done:
	case <-time.After(5 * time.Second):
		t.Fatal("stream not closed after the subscriber was revoked")
	}
}

func TestWakeStreamsCloseEndsStreams(t *testing.T) {
	env := newWakeEnv(t, "")
	c := env.subscribe("flow")
	env.rest.wake.Close()
	select {
	case <-c.done:
	case <-time.After(5 * time.Second):
		t.Fatal("stream not closed")
	}
	// New connections after Close are refused.
	resp, cancel := env.get("flow")
	defer cancel()
	defer resp.Body.Close()
	require.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)
}

func TestServerShutdownEndsWakeStreams(t *testing.T) {
	store, err := sqlitetest.OpenAt(filepath.Join(t.TempDir(), "s.db"))
	require.NoError(t, err)
	raw := fmt.Sprintf(wakeTestPolicy, "")
	_, err = store.SavePolicyRevision(raw, "test", "wake")
	require.NoError(t, err)
	flow, err := store.UpsertIdentity("sub-flow", "flow", "flow", "service", "user")
	require.NoError(t, err)

	ln := listenLocal(t)
	addr := ln.Addr().String()

	srv, err := NewServerWithConfig(t.Context(), ServerConfig{
		Addr:        addr,
		Listener:    ln,
		Store:       store,
		PongTimeout: 20 * time.Second,
		Bus:         domain.NewEventBus(),
		Version:     "test",
		OIDC:        &auth.OIDCConfig{Issuer: "https://issuer.example.com", ClientID: "test", CacheFile: filepath.Join(t.TempDir(), "oidc-cache.json")},
	})
	require.NoError(t, err)
	startDaemon(t, srv)

	token, _, err := auth.NewSessionManager(store, time.Hour).Create(flow.ID, "test", nil)
	require.NoError(t, err)

	var resp *http.Response
	require.Eventually(t, func() bool {
		req, _ := http.NewRequest(http.MethodGet, "http://"+addr+"/api/v1/wake/events", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			return false
		}
		resp = r
		return true
	}, 5*time.Second, 20*time.Millisecond)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	sc := bufio.NewScanner(resp.Body)
	require.True(t, sc.Scan())
	require.Equal(t, ": connected", sc.Text())

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	start := time.Now()
	require.NoError(t, srv.Shutdown(ctx))
	require.Less(t, time.Since(start), 3*time.Second)
	for sc.Scan() {
	}
}

func TestHubBroadcastCarriesWakeSenderFields(t *testing.T) {
	env := newWakeEnv(t, "")
	sub := env.hub.bus.Subscribe(domain.EventMessageNew)
	defer sub.Close()
	ch, err := env.store.GetChannelByName("lobby")
	require.NoError(t, err)
	env.hub.BroadcastMessage(ch.ID, ch.UUID, ch.Name, ch.Type, domain.Message{
		ID: 1, Seq: 1, From: "kazw", Body: "x", CreatedAt: time.Now(),
		MentionsExplicit: true, FromSubject: "sub-kazw", FromGranted: []string{"human"},
	}, []string{"offline"}, nil, env.store)
	select {
	case ev := <-sub.Events():
		msg := ev.Payload.(domain.MessageEvent)
		require.True(t, msg.MentionsExplicit)
		require.Equal(t, "sub-kazw", msg.FromSubject)
		require.Equal(t, []string{"human"}, msg.FromGranted)
	case <-time.After(5 * time.Second):
		t.Fatal("no event")
	}
}
