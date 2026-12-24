// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
)

func TestWatchTTLDeadline(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

	deadline, err := watchTTL{}.deadline(domain.NotifyAll, now)
	require.NoError(t, err)
	require.Nil(t, deadline)

	deadline, err = watchTTL{Duration: "30m"}.deadline(domain.NotifyAll, now)
	require.NoError(t, err)
	require.Equal(t, now.Add(30*time.Minute), *deadline)

	deadline, err = watchTTL{ExpiresAt: "2026-01-02T04:00:00Z"}.deadline(domain.NotifyMentions, now)
	require.NoError(t, err)
	require.Equal(t, time.Date(2026, 1, 2, 4, 0, 0, 0, time.UTC), *deadline)

	for _, bad := range []watchTTL{
		{Duration: "soon"},
		{Duration: "-1m"},
		{Duration: "10ms"},
		{ExpiresAt: "2026-01-02T03:00:00Z"},
		{ExpiresAt: "tomorrow"},
		{Duration: "1m", ExpiresAt: "2026-01-02T04:00:00Z"},
		{Duration: "1m", Permanent: true},
	} {
		_, err := bad.deadline(domain.NotifyAll, now)
		require.Error(t, err, "%+v", bad)
	}
	_, err = watchTTL{Duration: "1m"}.deadline(domain.NotifyNone, now)
	require.Error(t, err)
}

func TestTemporaryWatchRESTAndFanout(t *testing.T) {
	store, hub, wh := notifTestSetup(t)
	rest := NewRESTHandler(store, hub, nil)
	agent, err := store.UpsertIdentity("uuid-agent", "agent-a", "Agent A", "agent", "agent")
	require.NoError(t, err)
	bob, err := store.UpsertIdentity("uuid-bob", "bob", "Bob", "user", "user")
	require.NoError(t, err)
	chID, err := store.CreateChannel("workfort", true, []string{bob.ID}, "channel")
	require.NoError(t, err)

	mux := http.NewServeMux()
	mux.HandleFunc("PUT /api/v1/channels/{channel}/notify", rest.handleSetChannelNotify)
	mux.HandleFunc("GET /api/v1/watches", rest.handleListWatches)
	agentAuth := auth.Identity{ID: "uuid-agent", Username: "agent-a", DisplayName: "Agent A", Type: "agent"}
	do := func(method, target, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		req = req.WithContext(auth.ContextWithIdentity(req.Context(), agentAuth))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
	const notify = "/api/v1/channels/workfort/notify"

	require.Equal(t, http.StatusBadRequest, do(http.MethodPut, notify, `{"level":"all","duration":"soon"}`).Code)

	rec := do(http.MethodPut, notify, `{"level":"all","duration":"30m"}`)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), `"expires_at"`)

	rec = do(http.MethodGet, "/api/v1/watches", "")
	var watches []*sharkfinv1.ChannelWatch
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &watches))
	byName := map[string]*sharkfinv1.ChannelWatch{}
	for _, w := range watches {
		byName[w.Channel] = w
	}
	require.NotEmpty(t, byName["workfort"].ExpiresAt)
	require.InDelta(t, 1800, byName["workfort"].RemainingSeconds, 5)

	noise := domain.MessageEvent{ChannelName: "workfort", ChannelType: "channel", From: "bob", Body: "noise", MessageID: 1}
	mention := domain.MessageEvent{ChannelName: "workfort", ChannelType: "channel", From: "bob", Body: "hi @agent-a", Mentions: []string{"agent-a"}, MessageID: 2}
	require.NotNil(t, wh.classifyNotification(noise, "agent-a", agent.ID))

	require.NoError(t, store.SetTemporaryChannelNotifyLevel(chID, agent.ID, domain.NotifyAll, time.Now().Add(-time.Second)))
	require.Nil(t, wh.classifyNotification(noise, "agent-a", agent.ID))
	require.NotNil(t, wh.classifyNotification(mention, "agent-a", agent.ID))

	// Without a duration the watch is permanent, as older clients expect.
	require.Equal(t, http.StatusOK, do(http.MethodPut, notify, `{"level":"all"}`).Code)
	rec = do(http.MethodGet, "/api/v1/watches", "")
	require.NotContains(t, rec.Body.String(), "expires_at")
	require.NotNil(t, wh.classifyNotification(noise, "agent-a", agent.ID))
}

func TestWatchSweeperRevertsExpiredWatches(t *testing.T) {
	store, _, _ := notifTestSetup(t)
	agent, err := store.UpsertIdentity("uuid-agent", "agent-a", "Agent A", "agent", "agent")
	require.NoError(t, err)
	chID, err := store.CreateChannel("workfort", true, nil, "channel")
	require.NoError(t, err)
	require.NoError(t, store.SetTemporaryChannelNotifyLevel(chID, agent.ID, domain.NotifyAll, time.Now().Add(-time.Minute)))

	// The sweep on startup picks up watches that expired while the daemon was down.
	sweeper := newWatchSweeper(store, time.Hour)
	sweeper.Close()

	n, err := store.ExpireChannelWatches(time.Now())
	require.NoError(t, err)
	require.Zero(t, n)
}

func TestNotifyRejectsNonMemberPrivateAndDM(t *testing.T) {
	store, hub, _ := notifTestSetup(t)
	rest := NewRESTHandler(store, hub, nil)
	alice, err := store.UpsertIdentity("uuid-alice", "alice", "Alice", "user", "user")
	require.NoError(t, err)
	bob, err := store.UpsertIdentity("uuid-bob", "bob", "Bob", "user", "user")
	require.NoError(t, err)
	eve, err := store.UpsertIdentity("uuid-eve", "eve", "Eve", "user", "user")
	require.NoError(t, err)

	privID, err := store.CreateChannel("secret-room", false, []string{alice.ID}, "channel")
	require.NoError(t, err)
	dmName, _, err := store.OpenDM(alice.ID, bob.ID, bob.Username)
	require.NoError(t, err)

	mux := http.NewServeMux()
	mux.HandleFunc("PUT /api/v1/channels/{channel}/notify", rest.handleSetChannelNotify)
	do := func(id auth.Identity, ch, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPut, "/api/v1/channels/"+ch+"/notify", strings.NewReader(body))
		req = req.WithContext(auth.ContextWithIdentity(req.Context(), id))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	aliceAuth := auth.Identity{ID: "uuid-alice", Username: "alice", DisplayName: "Alice", Type: "user"}
	eveAuth := auth.Identity{ID: "uuid-eve", Username: "eve", DisplayName: "Eve", Type: "user"}

	// Non-member cannot join a private channel or someone else's DM via notify.
	require.Equal(t, http.StatusForbidden, do(eveAuth, "secret-room", `{"level":"all","duration":"10m"}`).Code)
	require.Equal(t, http.StatusForbidden, do(eveAuth, dmName, `{"level":"all"}`).Code)
	isMember, err := store.IsChannelMember(privID, eve.ID)
	require.NoError(t, err)
	require.False(t, isMember)

	// Existing members can still change notify level on private channels and DMs.
	require.Equal(t, http.StatusOK, do(aliceAuth, "secret-room", `{"level":"mentions","duration":"10m"}`).Code)
	require.Equal(t, http.StatusOK, do(aliceAuth, dmName, `{"level":"none"}`).Code)
}
