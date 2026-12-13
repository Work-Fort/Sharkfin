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
	var watches []watchInfo
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &watches))
	byName := map[string]watchInfo{}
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
