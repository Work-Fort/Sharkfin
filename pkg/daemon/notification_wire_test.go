// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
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

var camelKeyRE = regexp.MustCompile(`"[a-z]+[A-Z][A-Za-z]*"\s*:`)

// assertSnakeCaseKeys fails if any JSON object key in raw is camelCase.
func assertSnakeCaseKeys(t *testing.T, raw []byte) {
	t.Helper()
	require.False(t, camelKeyRE.Match(raw), "frame has camelCase keys: %s", raw)
}

// decodeNotifFrame decodes a /notifications/subscribe notification frame as
// workfort.common.v1.Notification (and via the sharkfin watch decoder),
// asserting the common.v1 wire contract, and returns it as the legacy
// in-process payload shape for convenient assertions.
func decodeNotifFrame(t *testing.T, raw []byte) notificationPayload {
	t.Helper()
	assertSnakeCaseKeys(t, raw)

	var top map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(raw, &top))
	require.NotContains(t, top, "seq", "seq must live in metadata: %s", raw)
	require.NotContains(t, top, "attachments", "attachments must live in metadata: %s", raw)
	var idStr string
	require.NoError(t, json.Unmarshal(top["id"], &idStr), "id must be a decimal string: %s", raw)

	var pn commonv1.Notification
	require.NoError(t, wire.Unmarshal(raw, &pn))
	id, err := strconv.ParseInt(pn.GetId(), 10, 64)
	require.NoError(t, err)

	wn, err := watch.DecodeNotification(raw)
	require.NoError(t, err)
	require.Equal(t, id, wn.ID)

	p := notificationPayload{
		ID:          id,
		Seq:         wn.Seq,
		Channel:     pn.GetChannel(),
		ChannelUUID: pn.GetChannelUuid(),
		ChannelType: pn.GetChannelType(),
		From:        pn.GetFrom(),
		FromType:    pn.GetFromType(),
		Title:       pn.GetTitle(),
		Body:        pn.GetBody(),
		Urgency:     pn.GetUrgency(),
		Route:       pn.GetRoute(),
		Sound:       pn.GetSound(),
	}
	// Notification.sound names a ServiceManifest.notification_sounds key:
	// "urgent" for active, "default" for passive notifications.
	switch p.Urgency {
	case "active":
		require.Equal(t, "urgent", p.Sound, "active notification sound: %s", raw)
	case "passive":
		require.Equal(t, "default", p.Sound, "passive notification sound: %s", raw)
	}
	var sound string
	require.NoError(t, json.Unmarshal(top["sound"], &sound), "sound must be a top-level string: %s", raw)
	require.Equal(t, p.Sound, sound)
	if pn.GetSentAt() != nil {
		p.SentAt = pn.GetSentAt().AsTime().Format(time.RFC3339Nano)
	}
	if md := pn.GetMetadata().GetFields(); md != nil {
		if s, ok := md["seq"]; ok {
			require.Equal(t, float64(wn.Seq), s.GetNumberValue())
		}
	}
	for _, a := range wn.Attachments {
		p.Attachments = append(p.Attachments, attachmentBrief{
			ID: a.ID, Filename: a.Filename, ContentType: a.ContentType, SizeBytes: a.SizeBytes,
		})
	}
	return p
}

// decodeDismissFrame decodes a dismiss frame as
// workfort.common.v1.NotificationDismissed (and via the watch decoder).
func decodeDismissFrame(t *testing.T, raw []byte) dismissPayload {
	t.Helper()
	assertSnakeCaseKeys(t, raw)

	var top map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(raw, &top))
	var upToStr string
	require.NoError(t, json.Unmarshal(top["up_to_id"], &upToStr), "up_to_id must be a decimal string: %s", raw)

	var pd commonv1.NotificationDismissed
	require.NoError(t, wire.Unmarshal(raw, &pd))
	upTo, err := strconv.ParseInt(pd.GetUpToId(), 10, 64)
	require.NoError(t, err)

	wn, err := watch.DecodeNotification(raw)
	require.NoError(t, err)
	require.Equal(t, "dismiss", wn.Type)
	require.Equal(t, upTo, wn.UpToID)

	return dismissPayload{Type: pd.GetType(), Channel: pd.GetChannel(), ChannelUUID: pd.GetChannelUuid(), UpToID: upTo}
}

// readNotif reads one frame and decodes it as a common.v1 Notification.
func readNotif(t *testing.T, conn *websocket.Conn) notificationPayload {
	t.Helper()
	_, raw, err := conn.ReadMessage()
	require.NoError(t, err)
	return decodeNotifFrame(t, raw)
}

// readDismiss reads one frame and decodes it as a common.v1 NotificationDismissed.
func readDismiss(t *testing.T, conn *websocket.Conn) dismissPayload {
	t.Helper()
	_, raw, err := conn.ReadMessage()
	require.NoError(t, err)
	return decodeDismissFrame(t, raw)
}

// TestNotificationSubscribe_CommonV1WireFormat verifies that replayed and live
// notification frames and dismiss frames are emitted as
// workfort.common.v1.Notification / NotificationDismissed.
func TestNotificationSubscribe_CommonV1WireFormat(t *testing.T) {
	store, hub, wh := notifTestSetup(t)
	alice, err := store.UpsertIdentity("uuid-alice", "alice", "Alice", "user", "user")
	require.NoError(t, err)
	bob, err := store.UpsertIdentity("uuid-bob", "bob", "Bob", "user", "user")
	require.NoError(t, err)

	chID, err := store.CreateChannel("wire", true, []string{alice.ID, bob.ID}, "channel")
	require.NoError(t, err)
	watchAll(t, store, chID, alice.ID)
	ch, err := store.GetChannelByName("wire")
	require.NoError(t, err)

	m1, seq1, err := store.SendMessage(chID, bob.ID, "replayed @alice", nil, []string{alice.ID}, nil)
	require.NoError(t, err)
	require.Positive(t, seq1)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := auth.ContextWithIdentity(r.Context(), auth.Identity{ID: alice.AuthID, Username: "alice", Type: "user"})
		wh.handleNotificationSubscribe(w, r.WithContext(ctx))
	}))
	defer srv.Close()

	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"?since=0&dismiss=1", nil)
	require.NoError(t, err)
	defer conn.Close()

	// Replayed frame.
	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	replayed := readNotif(t, conn)
	require.Equal(t, m1, replayed.ID)
	require.Equal(t, seq1, replayed.Seq)
	require.Equal(t, "wire", replayed.Channel)
	require.Equal(t, ch.UUID, replayed.ChannelUUID)
	require.Equal(t, "channel", replayed.ChannelType)
	require.Equal(t, "bob", replayed.From)
	require.Equal(t, "user", replayed.FromType)
	require.Equal(t, "active", replayed.Urgency)
	require.Equal(t, "urgent", replayed.Sound)
	require.NotEmpty(t, replayed.SentAt)
	require.NotEmpty(t, replayed.Route)

	// Live frame with attachments and seq.
	m2, seq2, err := store.SendMessage(chID, bob.ID, "", nil, nil, nil)
	require.NoError(t, err)
	hub.BroadcastMessage(chID, ch.UUID, "wire", "channel", domain.Message{
		ID: m2, Seq: seq2, ChannelID: chID, IdentityID: bob.ID, From: "bob", FromType: "user",
		CreatedAt:   time.Now(),
		Attachments: []domain.Attachment{{ID: "att_1", Filename: "shot.png", ContentType: "image/png", SizeBytes: 42}},
	}, nil, nil, store)

	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, liveRaw, err := conn.ReadMessage()
	require.NoError(t, err)
	live := decodeNotifFrame(t, liveRaw)
	require.Equal(t, m2, live.ID)
	require.Equal(t, seq2, live.Seq)
	require.Equal(t, []attachmentBrief{{ID: "att_1", Filename: "shot.png", ContentType: "image/png", SizeBytes: 42}}, live.Attachments)
	var pn commonv1.Notification
	require.NoError(t, wire.Unmarshal(liveRaw, &pn))
	atts := pn.GetMetadata().GetFields()["attachments"].GetListValue().GetValues()
	require.Len(t, atts, 1)
	require.Equal(t, "att_1", atts[0].GetStructValue().GetFields()["id"].GetStringValue())

	// Dismiss frame on mark-read.
	require.NoError(t, markReadAndBroadcast(store, hub, ch, alice.ID, "alice", "user", &m2))
	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	d := readDismiss(t, conn)
	require.Equal(t, "dismiss", d.Type)
	require.Equal(t, "wire", d.Channel)
	require.Equal(t, ch.UUID, d.ChannelUUID)
	require.Equal(t, m2, d.UpToID)
}
