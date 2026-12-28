// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// TestCriticalNotify_Classification checks which messages are critical in
// every mode, both on the stream and in message.new's notify.
func TestCriticalNotify_Classification(t *testing.T) {
	store, hub, wh := notifTestSetup(t)
	f := newNotifModeFixture(t, store, hub)
	srv := notifServer(t, wh, nil)
	channel := func(name, level string) int64 {
		id, err := store.CreateChannel(name, true, []string{f.alice.ID, f.bob.ID}, "channel")
		require.NoError(t, err)
		require.NoError(t, store.SetChannelNotifyLevel(id, f.alice.ID, level))
		require.NoError(t, store.SetChannelNotifyCritical(id, f.alice.ID, true))
		return id
	}
	all, mentions, muted := channel("crit-all", "all"), channel("crit-mentions", "mentions"), channel("crit-muted", "none")
	// Only the recipient's own flag counts.
	require.NoError(t, store.SetChannelNotifyCritical(f.starred, f.bob.ID, true))

	const critical, none = "critical", "none"
	cases := []struct {
		name    string
		channel int64
		mention bool
		meta    *string
		want    string
	}{
		{"all", all, false, nil, critical},
		{"all mention", all, true, nil, critical},
		{"all alert", all, false, &alertMetaJSON, critical},
		{"mentions", mentions, false, nil, none},
		{"mentions mention", mentions, true, nil, critical},
		{"muted", muted, false, nil, none},
		{"muted mention", muted, true, nil, none},
		{"not flagged", f.unstarred, true, nil, "active"},
		{"flagged by the sender", f.starred, true, nil, "active"},
		{"dm", f.dmID, false, nil, critical},
	}
	require.NoError(t, store.SetChannelNotifyCritical(f.dmID, f.alice.ID, true))

	for _, mode := range []string{domain.NotifyModeAll, domain.NotifyModeStarredMentions, domain.NotifyModeMentions, domain.NotifyModeNone} {
		t.Run(mode, func(t *testing.T) {
			require.NoError(t, store.SetNotificationPreferences(f.alice.ID, domain.NotificationPreferences{DesktopMode: mode, MobileMode: mode, DefaultChannelNotifyLevel: "mentions"}))
			client := hubClient(t, hub, f.alice)
			desktop, mobile := dialNotif(t, srv, "?surface=desktop"), dialNotif(t, srv, "?surface=mobile")
			defer desktop.Close()
			defer mobile.Close()
			ids := make([]int64, len(cases))
			for i, c := range cases {
				ids[i] = f.send(t, c.channel, c.name, c.mention, c.meta)
			}
			notifies := messageNotifies(t, client)
			for surface, stream := range map[string]*notifStream{"desktop": desktop, "mobile": mobile} {
				got := map[int64]notificationPayload{}
				for _, n := range readNotifs(t, stream) {
					got[n.ID] = n
				}
				for i, c := range cases {
					want := c.want
					if mode == domain.NotifyModeNone {
						want = none
					}
					require.Equal(t, want, notifies[ids[i]], c.name)
					n, ok := got[ids[i]]
					require.Equal(t, want != none, ok, "%s %s", surface, c.name)
					if ok {
						require.Equal(t, want, n.Urgency, "%s %s", surface, c.name)
						require.Equal(t, map[string]string{"critical": "critical", "active": "urgent"}[want], n.Sound, "%s %s", surface, c.name)
					}
				}
			}
		})
	}

	// A muted DM stays silent.
	require.NoError(t, store.SetChannelNotifyLevel(f.dmID, f.alice.ID, domain.NotifyNone))
	stream := dialNotif(t, srv, "?level=all")
	f.send(t, f.dmID, "muted dm", false, nil)
	require.Empty(t, readNotifs(t, stream))
}

// Critical notifications skip ?delay=, live and on replay; others wait.
func TestCriticalNotify_SkipsDelay(t *testing.T) {
	store, hub, wh := notifTestSetup(t)
	f := newNotifModeFixture(t, store, hub)
	srv := notifServer(t, wh, nil)
	require.NoError(t, store.SetChannelNotifyCritical(f.starred, f.alice.ID, true))
	cursor := f.send(t, f.unstarred, "before", false, nil)

	urgencies := func(stream *notifStream) map[int64]string {
		out := map[int64]string{}
		deadline := time.After(400 * time.Millisecond)
		for {
			select {
			case raw := <-stream.frames:
				if strings.Contains(string(raw), `"urgency"`) {
					n := decodeNotifFrame(t, raw)
					out[n.ID] = n.Urgency
				}
			case <-deadline:
				return out
			}
		}
	}

	live := dialNotif(t, srv, "?delay=45s")
	f.send(t, f.unstarred, "active @alice", true, nil)
	id := f.send(t, f.starred, "critical", false, nil)
	require.Equal(t, map[int64]string{id: "critical"}, urgencies(live))

	replay := dialNotif(t, srv, "?delay=45s&since="+jsonNumber(cursor))
	require.Equal(t, map[int64]string{id: "critical"}, urgencies(replay))

	// Read elsewhere in the meantime: not replayed.
	require.NoError(t, store.MarkRead(f.alice.ID, f.starred, &id))
	require.Empty(t, urgencies(dialNotif(t, srv, "?delay=45s&since="+jsonNumber(cursor))))
}

func TestCriticalNotify_REST(t *testing.T) {
	store, hub, _ := notifTestSetup(t)
	rest := NewRESTHandler(store, hub, nil)
	f := newNotifModeFixture(t, store, hub)
	_, err := store.CreateChannel("open", true, []string{f.bob.ID}, "channel")
	require.NoError(t, err)

	mux := http.NewServeMux()
	mux.HandleFunc("PUT /api/v1/channels/{channel}/notify", rest.handleSetChannelNotify)
	mux.HandleFunc("GET /api/v1/channels/{channel}", rest.handleGetChannel)
	mux.HandleFunc("GET /api/v1/watches", rest.handleListWatches)
	do := func(method, target, body string) (int, map[string]any, string) {
		t.Helper()
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		req = req.WithContext(auth.ContextWithIdentity(req.Context(), auth.Identity{ID: "uuid-alice", Username: "alice", DisplayName: "Alice", Type: "user"}))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		var obj map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &obj)
		return rec.Code, obj, rec.Body.String()
	}
	set := func(channel, body, level string, critical bool) {
		t.Helper()
		code, res, raw := do("PUT", "/api/v1/channels/"+channel+"/notify", body)
		require.Equal(t, 200, code, raw)
		require.Equal(t, level, res["notify_level"])
		require.Equal(t, critical, res["notify_critical"])
	}

	set("noise", `{"level":"all"}`, "all", false)
	set("noise", `{"notify_critical":true}`, "all", true)
	_, ch, _ := do("GET", "/api/v1/channels/noise", "")
	require.Equal(t, true, ch["notify_critical"])
	_, _, watches := do("GET", "/api/v1/watches", "")
	require.Equal(t, 1, strings.Count(watches, `"notify_critical":true`), watches)
	// Callers that don't know the flag leave it alone.
	set("noise", `{"level":"mentions"}`, "mentions", true)
	set("noise", `{"level":"all","notify_critical":false}`, "all", false)
	_, ch, _ = do("GET", "/api/v1/channels/noise", "")
	require.NotContains(t, ch, "notify_critical")
	set(f.dmName, `{"notify_critical":true}`, "all", true)

	// The flag alone needs a membership; with a level the channel is joined.
	code, _, _ := do("PUT", "/api/v1/channels/open/notify", `{"notify_critical":true}`)
	require.Equal(t, http.StatusConflict, code)
	set("open", `{"level":"mentions","notify_critical":true}`, "mentions", true)

	for _, bad := range []string{`{}`, `{"level":"critical"}`, `{"level":"all","notify_critical":"yes"}`, `{"notify_critical":true,"duration":"10m"}`} {
		code, _, _ := do("PUT", "/api/v1/channels/noise/notify", bad)
		require.Equal(t, http.StatusBadRequest, code, bad)
	}
}
