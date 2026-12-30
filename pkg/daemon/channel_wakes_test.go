// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// optIn lets posts in channel wake an agent.
func (e *wakeEnv) optIn(agent, channel string) {
	e.t.Helper()
	ch, err := e.store.GetChannelByRef(channel)
	require.NoError(e.t, err)
	_, _, err = e.store.SetChannelWake(ch.ID, e.ids[agent].ID, time.Now())
	require.NoError(e.t, err)
}

func (e *wakeEnv) level(agent, channel, level string) {
	e.t.Helper()
	ch, err := e.store.GetChannelByRef(channel)
	require.NoError(e.t, err)
	require.NoError(e.t, e.store.SetChannelNotifyLevel(ch.ID, e.ids[agent].ID, level))
}

// session connects agent the way `sharkfin watch` does, with query such as
// "since=5", and returns the connection.
func (e *wakeEnv) session(agent, query string) *websocket.Conn {
	e.t.Helper()
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(e.srv.URL, "http")+"/notifications/subscribe?"+query,
		http.Header{"X-Test-User": {agent}})
	require.NoError(e.t, err)
	e.t.Cleanup(func() { conn.Close() })
	return conn
}

// stop ends a session and waits until its agent is offline.
func (e *wakeEnv) stop(agent string, conn *websocket.Conn) {
	e.t.Helper()
	conn.Close()
	require.Eventually(e.t, func() bool { return !presenceEntryFor(e.hub, e.rest.presence, *e.ids[agent]).Online }, 5*time.Second, 5*time.Millisecond)
}

// gotN waits for want notifications. Use it for posts sent while the session is
// connected: got's pong may overtake those.
func (e *wakeEnv) gotN(conn *websocket.Conn, want int) (out []notificationPayload) {
	e.t.Helper()
	require.NoError(e.t, conn.SetReadDeadline(time.Now().Add(20*time.Second)))
	for len(out) < want {
		_, raw, err := conn.ReadMessage()
		require.NoError(e.t, err, "got %d of %d notifications: %v", len(out), want, bodies(out))
		if string(raw) == `{"type":"pong"}` || strings.HasPrefix(string(raw), `{"type":"dismiss"`) {
			continue
		}
		out = append(out, decodeNotifFrame(e.t, raw))
	}
	return out
}

// got returns what a session received so far. The server answers a ping only
// after the whole replay, but may answer it before a post sent live: read those
// with gotN first.
func (e *wakeEnv) got(conn *websocket.Conn) (out []notificationPayload) {
	e.t.Helper()
	require.NoError(e.t, conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"ping"}`)))
	require.NoError(e.t, conn.SetReadDeadline(time.Now().Add(20*time.Second)))
	for {
		_, raw, err := conn.ReadMessage()
		require.NoError(e.t, err)
		if string(raw) == `{"type":"pong"}` {
			return out
		}
		if strings.HasPrefix(string(raw), `{"type":"dismiss"`) {
			continue
		}
		out = append(out, decodeNotifFrame(e.t, raw))
	}
}

func bodies(list []notificationPayload) []string {
	out := []string{}
	for _, n := range list {
		out = append(out, n.Body)
	}
	return out
}

func TestChannelWake_StartsOnceAndDeliversOnce(t *testing.T) {
	env := newWakeEnv(t, "")
	env.optIn("offline", "lobby")
	env.level("offline", "lobby", domain.NotifyMentions)
	env.level("offline", "team", domain.NotifyMentions)
	flow, second := env.subscribe("flow"), env.subscribe("root")

	env.send("kazw", "team", "not opted in")
	env.send("worker", "lobby", "from an agent")
	env.send("svc", "lobby", "from a service")
	env.send("kazw", "lobby", "please look")
	env.send("kazw", "lobby", "and @bob too")

	first := flow.next()
	require.Equal(t, wakeEventOfflineChannelMessage, first.name)
	require.Equal(t, wakeEventOfflineChannelMessage, first.Event)
	require.Equal(t, "offline", first.Target)
	require.Equal(t, env.ids["offline"].ID, first.TargetID)
	require.Equal(t, "lobby", first.Channel)
	require.Equal(t, fmt.Sprintf("%d:offline", first.MessageID), first.id)
	require.Empty(t, first.Body)
	// The last post woke bob, who is mentioned, and the opted-in agent.
	last := []wakeEventPayload{flow.next(), flow.next()}
	require.ElementsMatch(t, []string{"bob " + wakeEventOfflineMention, "offline " + wakeEventOfflineChannelMessage},
		[]string{last[0].Target + " " + last[0].Event, last[1].Target + " " + last[1].Event})
	require.Equal(t, first.MessageID, second.next().MessageID, "every subscriber gets the same event")

	// First boot: what woke it, and no other history.
	session := env.session("offline", "")
	list := env.got(session)
	require.Equal(t, []string{"please look", "and @bob too"}, bodies(list))
	require.Equal(t, first.MessageID, list[0].ID)
	require.Equal(t, "New message in #lobby", list[0].Title)
	require.Equal(t, domain.UrgencyPassive, list[0].Urgency)

	// Online, its ordinary level decides again.
	env.send("kazw", "lobby", "while online")
	env.send("kazw", "lobby", "@offline while online")
	live := env.gotN(session, 1)
	require.Equal(t, []string{"@offline while online"}, bodies(live))
	require.Empty(t, env.got(session))
	// The stream checks who is offline when it reads a post, so let it read
	// these before the agent stops.
	require.Empty(t, env.expectNext(flow))
	env.stop("offline", session)

	session = env.session("offline", fmt.Sprintf("since=%d", live[0].ID))
	require.Empty(t, env.got(session), "nothing twice after a reconnect")
	env.stop("offline", session)
	require.Empty(t, env.expectNext(flow))
}

func TestChannelWake_MutedChannelWithMention(t *testing.T) {
	env := newWakeEnv(t, "")
	env.optIn("offline", "lobby")
	env.level("offline", "lobby", domain.NotifyNone)
	flow := env.subscribe("flow")

	env.send("kazw", "lobby", "@offline look")
	ev := flow.next()
	require.Equal(t, wakeEventOfflineMention, ev.Event, "the mention wins")
	require.Equal(t, "@offline look", ev.Body)
	env.expectNext(flow)

	list := env.got(env.session("offline", "since=0"))
	require.Equal(t, []string{"@offline look"}, bodies(list))
	require.Equal(t, "Mention in #lobby", list[0].Title)
}

func TestChannelWake_ReplayReadsEveryPage(t *testing.T) {
	env := newWakeEnv(t, "")
	env.optIn("offline", "lobby")
	env.level("offline", "lobby", domain.NotifyMentions)
	env.level("offline", "team", domain.NotifyAll)
	const n = notifReplayPage + 20
	var want []string
	for i := range n {
		body := fmt.Sprintf("post %d", i)
		if i%50 == 0 {
			env.send("kazw", "lobby", body)
		} else {
			env.send("kazw", "team", body)
		}
		want = append(want, body)
	}
	env.send("kazw", "lobby", "last")
	session := env.session("offline", "since=0")
	env.send("kazw", "team", "live")
	want = append(want, "last", "live")
	require.Equal(t, want, bodies(env.gotN(session, len(want))), "wakes and ordinary posts in one order")
	require.Empty(t, env.got(session), "nothing twice")
}

func TestChannelWake_PostWhileStarting(t *testing.T) {
	env := newWakeEnv(t, "")
	env.optIn("offline", "lobby")
	env.level("offline", "lobby", domain.NotifyMentions)
	session := env.session("offline", "since=0")
	require.Empty(t, env.got(session))

	// Decided while it was offline, but published after it connected, and after
	// a later message moved its cursor.
	ch, err := env.store.GetChannelByRef("lobby")
	require.NoError(t, err)
	early, seq, err := env.store.SendMessage(ch.ID, env.ids["kazw"].ID, "early", nil, nil, nil)
	require.NoError(t, err)
	env.send("kazw", "lobby", "@offline later")
	require.Equal(t, []string{"@offline later"}, bodies(env.gotN(session, 1)))
	require.Empty(t, env.got(session))
	optIns, err := env.store.ListChannelWakesOfChannel(ch.ID)
	require.NoError(t, err)
	wakes, err := env.store.RecordChannelWakes(early, []domain.ChannelWake{{IdentityID: env.ids["offline"].ID, Username: "offline", Generation: optIns[0].Generation}}, time.Now())
	require.NoError(t, err)
	env.hub.bus.Publish(domain.Event{Type: domain.EventMessageNew, Payload: domain.MessageEvent{
		ChannelUUID: ch.UUID, ChannelName: ch.Name, ChannelType: ch.Type, ChannelAccess: ch.Access(),
		From: "kazw", FromType: "user", Body: "early", MessageID: early, MessageSeq: seq, SentAt: time.Now(), ChannelWakes: wakes,
	}})
	require.Equal(t, []string{"early"}, bodies(env.gotN(session, 1)))
	require.Empty(t, env.got(session), "nothing twice")
}

// What was true when the message was posted is checked again on delivery.
func TestChannelWake_DeliveryChecksAgain(t *testing.T) {
	for name, change := range map[string]func(e *wakeEnv, ch *domain.Channel){
		"opted out": func(e *wakeEnv, ch *domain.Channel) {
			_, err := e.store.RemoveChannelWake(ch.ID, e.ids["offline"].ID)
			require.NoError(e.t, err)
		},
		"opted out and in again": func(e *wakeEnv, ch *domain.Channel) {
			_, err := e.store.RemoveChannelWake(ch.ID, e.ids["offline"].ID)
			require.NoError(e.t, err)
			e.optIn("offline", "secret")
		},
		"archived": func(e *wakeEnv, ch *domain.Channel) {
			_, err := e.store.SetChannelArchived(ch.ID, true, "root")
			require.NoError(e.t, err)
		},
		"policy forbids reading": func(e *wakeEnv, _ *domain.Channel) {
			e.setPolicy(strings.Replace(fmt.Sprintf(wakeTestPolicy, ""), `"secret", "read": ["group:human", "group:agents"]`, `"secret", "read": ["group:human"]`, 1))
		},
		"no wakes for it any more": func(e *wakeEnv, _ *domain.Channel) {
			e.setPolicy(fmt.Sprintf(wakeTestPolicy, `, "targets": ["worker"]`))
		},
		"now a worker": func(e *wakeEnv, _ *domain.Channel) {
			meta := `{"hold_target":"worker:wkr_1"}`
			require.NoError(e.t, e.store.SetIdentityMetadata(e.ids["offline"].ID, &meta))
		},
	} {
		t.Run(name, func(t *testing.T) {
			env := newWakeEnv(t, "")
			env.optIn("offline", "secret")
			env.level("offline", "secret", domain.NotifyMentions)
			flow := env.subscribe("flow")
			env.send("kazw", "secret", "look")
			require.Equal(t, wakeEventOfflineChannelMessage, flow.next().Event)
			ch, err := env.store.GetChannelByRef("secret")
			require.NoError(t, err)
			change(env, ch)
			require.Empty(t, env.got(env.session("offline", "since=0")))
		})
	}
}

func TestChannelWake_ReplayHorizon(t *testing.T) {
	env := newWakeEnv(t, "")
	env.optIn("offline", "lobby")
	env.level("offline", "lobby", domain.NotifyMentions)
	env.send("kazw", "lobby", "look")
	// Someone else reading as this identity proves nothing about this session.
	ch, err := env.store.GetChannelByRef("lobby")
	require.NoError(t, err)
	require.NoError(t, env.store.MarkRead(env.ids["offline"].ID, ch.ID, nil))
	read := func() []string {
		s := env.session("offline", "since=0&dismiss=1")
		defer env.stop("offline", s)
		require.NoError(t, s.SetReadDeadline(time.Now().Add(5*time.Second)))
		out := []string{}
		for _, n := range env.got(s) {
			if n.Body != "" {
				out = append(out, n.Body)
			}
		}
		return out
	}
	stop := make(chan struct{})
	pruneChannelWakes(env.store, time.Now().Add(domain.DefaultChannelWakeReplay-time.Minute), stop)
	require.Equal(t, []string{"look"}, read())
	_, err = SetServerSetting(env.store, domain.SettingChannelWakeReplay, "48h")
	require.NoError(t, err)
	pruneChannelWakes(env.store, time.Now().Add(47*time.Hour), stop)
	require.Equal(t, []string{"look"}, read())
	pruneChannelWakes(env.store, time.Now().Add(49*time.Hour), stop)
	require.Empty(t, read())
	list, err := env.store.ListChannelWakesOfChannel(ch.ID)
	require.NoError(t, err)
	require.Len(t, list, 1, "the opt-in stays")

	for _, bad := range []string{"soon", "1s"} {
		_, err = SetServerSetting(env.store, domain.SettingChannelWakeReplay, bad)
		require.Error(t, err)
	}
}
