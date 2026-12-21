// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	commonv1 "github.com/Work-Fort/Proto/gen/go/workfort/common/v1"
	"github.com/Work-Fort/Proto/wire"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/cmd/watch"
	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// TestNotificationSubscribe_CarriesCardAction checks that the reply a card
// action posts reaches /notifications/subscribe with its a2ui_card_action
// object in Notification.metadata, on replay and live, and that only the
// action object is forwarded (no A2UI surface, no typed input).
func TestNotificationSubscribe_CarriesCardAction(t *testing.T) {
	c := newCardFx(t, nil)
	wh := NewWSHandler(c.store, c.hub, NewPresenceHandler(20*time.Second), 20*time.Second, "test")

	// Replayed: bob acts before the asker subscribes.
	code, out := c.act(c.bob, actionBody("c1", "ok", "approve", nil))
	require.Equal(t, http.StatusOK, code, out)
	replayActionID := out["action_id"]

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := auth.ContextWithIdentity(r.Context(), auth.Identity{ID: c.asker.AuthID, Username: "asker", Type: "agent"})
		wh.handleNotificationSubscribe(w, r.WithContext(ctx))
	}))
	defer srv.Close()
	conn, _, err := websocket.DefaultDialer.Dial(fmt.Sprintf("ws%s?since=%d", strings.TrimPrefix(srv.URL, "http"), c.id), nil)
	require.NoError(t, err)
	defer conn.Close()

	check := func(label string, wantActionID any, wantName string) {
		t.Helper()
		require.NoError(t, conn.SetReadDeadline(time.Now().Add(2*time.Second)))
		_, raw, err := conn.ReadMessage()
		require.NoError(t, err, label)
		require.NotContains(t, string(raw), secretInput, label)
		require.NotContains(t, string(raw), "surfaceId", "%s: only the action object is forwarded: %s", label, raw)
		var pn commonv1.Notification
		require.NoError(t, wire.Unmarshal(raw, &pn), label)
		v, ok := pn.GetMetadata().GetFields()[domain.CardActionKey]
		require.True(t, ok, "%s: notification metadata lacks %s: %s", label, domain.CardActionKey, raw)
		got := v.GetStructValue().AsMap()
		require.EqualValues(t, c.id, got["message_id"], label)
		require.EqualValues(t, c.seq, got["seq"], label)
		require.EqualValues(t, 1, got["revision"], label)
		require.Equal(t, wantName, got["name"], label)
		require.EqualValues(t, wantActionID, got["action_id"], label)
		require.Equal(t, "fixed", got["text"], label)
		require.Len(t, got, 6, "%s: %v", label, got)

		wn, err := watch.DecodeNotification(raw)
		require.NoError(t, err, label)
		require.EqualValues(t, c.id, wn.A2UICardAction["message_id"], label)
		require.EqualValues(t, wantActionID, wn.A2UICardAction["action_id"], label)
	}
	check("replay", replayActionID, "approve")

	// Live: kazw acts while the asker is subscribed.
	code, out = c.act(c.kaz, actionBody("c2", "ok", "approve", nil))
	require.Equal(t, http.StatusOK, code, out)
	check("live", out["action_id"], "approve")
}

// TestNotificationToProto_NoCardActionWithoutKey keeps ordinary messages lean.
func TestNotificationToProto_NoCardActionWithoutKey(t *testing.T) {
	md := `{"a2ui":[{"version":"1.0"}]}`
	require.Nil(t, cardActionFromMetadata(&md))
	require.Nil(t, cardActionFromMetadata(nil))
	n, err := notificationToProto(notificationPayload{ID: 1, Channel: "c", SentAt: "2026-12-17T10:00:00Z"})
	require.NoError(t, err)
	require.Nil(t, n.GetMetadata())
}
