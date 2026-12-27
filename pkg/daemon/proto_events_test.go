// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	commonv1 "github.com/Work-Fort/Proto/gen/go/workfort/common/v1"
	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/Work-Fort/Proto/wire"
	"google.golang.org/protobuf/proto"

	"github.com/Work-Fort/sharkfin/cmd/watch"
	"github.com/Work-Fort/sharkfin/pkg/domain"
)

func intPtr(v int) *int       { return &v }
func i64Ptr(v int64) *int64   { return &v }
func strPtr(v string) *string { return &v }

// decodeKeys decodes a JSON object into its raw fields.
func decodeKeys(t *testing.T, b []byte) map[string]json.RawMessage {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("decode %s: %v", b, err)
	}
	return m
}

func assertNoCamelCase(t *testing.T, b []byte) {
	t.Helper()
	for _, k := range []string{"channelUuid", "messageId", "sentAt", "sizeBytes", "mentionIdentityIds", "a2uiSurfaces", "upToId", "replyMessageId", "occurredAt", "previousHolder"} {
		if strings.Contains(string(b), `"`+k+`"`) {
			t.Fatalf("found lowerCamelCase key %q in %s", k, b)
		}
	}
}

// ---- commonv1.Notification / NotificationDismissed -------------------------

func TestNotificationToProtoDecodesThroughWireAndWatch(t *testing.T) {
	p := notificationPayload{
		ID: 9007199254740993, Seq: 17,
		Channel: "general", ChannelUUID: "ch-uuid", ChannelType: "channel",
		From: "alice", FromType: "user", Title: "#general", Body: "hello",
		Urgency: "active", Route: "/chat/ch-uuid/17",
		SentAt:      "2026-12-17T10:00:00.5Z",
		Attachments: []attachmentBrief{{ID: "att_1", Filename: "a.png", ContentType: "image/png", SizeBytes: 2048}},
	}
	n, err := notificationToProto(p)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := wire.Marshal(n)
	if err != nil {
		t.Fatal(err)
	}
	assertNoCamelCase(t, raw)
	keys := decodeKeys(t, raw)
	if string(keys["id"]) != `"9007199254740993"` {
		t.Fatalf("id must be a decimal string, got %s", keys["id"])
	}
	if _, ok := keys["seq"]; ok {
		t.Fatalf("seq must live in metadata: %s", raw)
	}
	if string(keys["sent_at"]) != `"2026-12-17T10:00:00.500Z"` {
		t.Fatalf("sent_at = %s", keys["sent_at"])
	}

	var back commonv1.Notification
	if err := wire.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if !proto.Equal(&back, n) {
		t.Fatalf("round trip mismatch\n got: %v\nwant: %v", &back, n)
	}
	if got := back.GetMetadata().GetFields()["seq"].GetNumberValue(); got != 17 {
		t.Fatalf("metadata.seq = %v", got)
	}

	w, err := watch.DecodeNotification(raw)
	if err != nil {
		t.Fatalf("watch decode: %v", err)
	}
	if w.ID != p.ID || w.Seq != 17 || w.Channel != "general" || w.From != "alice" || w.Body != "hello" || w.Urgency != "active" {
		t.Fatalf("watch decoded %+v", w)
	}
	if len(w.Attachments) != 1 || w.Attachments[0].ID != "att_1" || w.Attachments[0].SizeBytes != 2048 {
		t.Fatalf("watch attachments %+v", w.Attachments)
	}
}

func TestNotificationToProtoOmitsEmptyMetadata(t *testing.T) {
	n, err := notificationToProto(notificationPayload{ID: 1, Channel: "c", SentAt: "2026-12-17T10:00:00Z"})
	if err != nil {
		t.Fatal(err)
	}
	if n.Metadata != nil {
		t.Fatalf("metadata should be nil without seq/attachments: %v", n.Metadata)
	}
	if _, err := notificationToProto(notificationPayload{ID: 1, SentAt: "nope"}); err == nil {
		t.Fatal("expected error for bad sent_at")
	}
}

func TestDismissToProto(t *testing.T) {
	d := dismissToProto(dismissPayload{Type: "dismiss", Channel: "general", ChannelUUID: "u", UpToID: 77})
	raw, err := wire.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != `{"type":"dismiss","channel":"general","channel_uuid":"u","up_to_id":"77"}` {
		t.Fatalf("got %s", raw)
	}
	var back commonv1.NotificationDismissed
	if err := wire.Unmarshal(raw, &back); err != nil || !proto.Equal(&back, d) {
		t.Fatalf("round trip: %v %v", &back, err)
	}
	w, err := watch.DecodeNotification(raw)
	if err != nil || w.Type != "dismiss" || w.UpToID != 77 {
		t.Fatalf("watch decode: %+v %v", w, err)
	}
}

// ---- workfort.sharkfin.v1 events ------------------------------------------

func TestProtoAttachmentBrief(t *testing.T) {
	a := protoAttachmentBrief(domain.Attachment{
		ID: "att_1", Filename: "v.mp4", ContentType: "video/mp4", SizeBytes: 5000,
		ObjectKey: "secret/key", Backend: "s3", SHA256: "abc",
		Width: intPtr(640), Height: intPtr(480), DurationMS: i64Ptr(1500),
	})
	raw, err := wire.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"id":"att_1","filename":"v.mp4","content_type":"video/mp4","size_bytes":"5000","width":640,"height":480,"duration_ms":"1500"}`
	if string(raw) != want {
		t.Fatalf("\n got: %s\nwant: %s", raw, want)
	}
	plain := protoAttachmentBrief(domain.Attachment{ID: "att_2", Filename: "a.txt", ContentType: "text/plain", SizeBytes: 3})
	if plain.Width != nil || plain.Height != nil || plain.DurationMs != nil {
		t.Fatalf("optional dims must be absent: %v", plain)
	}
}

func TestMessagePostedStandardWebhookRoundTrip(t *testing.T) {
	sent := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	meta := `{"source":"ci","a2ui":[{"surfaceUpdate":{"surfaceId":"q1"}}],"a2ui_prompt":{"kind":"choice"}}`
	ev := domain.MessageEvent{
		ChannelUUID: "ch-uuid", ChannelName: "general", ChannelType: "channel", ChannelAccess: domain.ChannelAccess{Public: true},
		From: "alice", FromType: "agent", Body: "hi @bob",
		MessageID: 9007199254740993, MessageSeq: 12, SentAt: sent,
		Mentions: []string{"bob"}, MentionIdentityIDs: []string{"id-bob"},
		ThreadID: i64Ptr(5), Metadata: &meta,
		Attachments: []domain.Attachment{{ID: "att_1", Filename: "a.png", ContentType: "image/png", SizeBytes: 10, Width: intPtr(2), Height: intPtr(3)}},
	}
	m, err := buildMessagePosted(ev, messagePostedOptions{SenderID: "id-alice", MentionsExplicit: true, Labels: map[string]string{"team": "workfort"}})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := marshalMessagePostedWebhook(m)
	if err != nil {
		t.Fatal(err)
	}
	assertNoCamelCase(t, raw)
	env := decodeKeys(t, raw)
	if string(env["type"]) != `"message.posted"` || string(env["timestamp"]) != `"2026-12-17T10:00:00Z"` {
		t.Fatalf("envelope: %s", raw)
	}
	data := decodeKeys(t, env["data"])
	for k, want := range map[string]string{
		"message_id": `"9007199254740993"`, "seq": `"12"`, "thread_id": `"5"`,
		"channel_uuid": `"ch-uuid"`, "channel_public": `true`, "mentions_explicit": `true`,
		"sent_at": `"2026-12-17T10:00:00Z"`, "labels": `{"team":"workfort"}`,
		"metadata":      `{"a2ui_prompt":{"kind":"choice"},"source":"ci"}`,
		"a2ui_surfaces": `[{"surfaceUpdate":{"surfaceId":"q1"}}]`,
		"meta":          `{"source":"sharkfin","subject":"channels/ch-uuid/messages/9007199254740993"}`,
		"sender":        `{"id":"id-alice","username":"alice","kind":"agent"}`,
	} {
		if string(data[k]) != want {
			t.Errorf("data.%s = %s, want %s", k, data[k], want)
		}
	}

	var back sharkfinv1.MessagePosted
	typ, ts, err := wire.UnmarshalStandardWebhook(raw, &back)
	if err != nil {
		t.Fatal(err)
	}
	if typ != "message.posted" || !ts.Equal(sent) || !proto.Equal(&back, m) {
		t.Fatalf("round trip mismatch: %s %v\n got: %v\nwant: %v", typ, ts, &back, m)
	}
	if back.GetAttachments()[0].GetWidth() != 2 || back.GetAttachments()[0].DurationMs != nil {
		t.Fatalf("attachment: %v", back.GetAttachments()[0])
	}
}

func TestMessagePostedOptionalFieldsOmitted(t *testing.T) {
	m, err := buildMessagePosted(domain.MessageEvent{
		ChannelName: "dm-a-b", ChannelType: "dm", From: "a", FromType: "user", Body: "x",
		MessageID: 3, MessageSeq: 1, SentAt: time.Unix(0, 0),
	}, messagePostedOptions{})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := wire.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	data := decodeKeys(t, raw)
	for _, k := range []string{"thread_id", "metadata", "a2ui_surfaces", "labels", "attachments", "mentions", "channel_public", "mentions_explicit"} {
		if _, ok := data[k]; ok {
			t.Errorf("%s must be omitted: %s", k, raw)
		}
	}
	if !strings.Contains(string(data["meta"]), `"subject":"channels/dm-a-b/messages/3"`) {
		t.Fatalf("subject falls back to channel name: %s", data["meta"])
	}

	bad := "not json"
	if _, err := buildMessagePosted(domain.MessageEvent{Metadata: &bad, SentAt: time.Unix(0, 0)}, messagePostedOptions{}); err == nil {
		t.Fatal("expected error for invalid metadata JSON")
	}
}

func TestHandleChangedStandardWebhookRoundTrip(t *testing.T) {
	at := time.Date(2026, 12, 17, 11, 0, 0, 123000000, time.UTC)
	h, err := buildHandleChanged(handleChangedInput{
		Change: HandleChange{Slug: "sharkfin-lead", Holder: "agent-b", PreviousHolder: "agent-a", Changed: true},
		Mode:   "single", Action: "claim",
		Actor:      &commonv1.ActorRef{Id: "id-b", Username: "agent-b", Kind: "agent"},
		OccurredAt: at,
		Metadata:   map[string]any{"reason": "lease"},
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := marshalHandleChangedWebhook(h)
	if err != nil {
		t.Fatal(err)
	}
	assertNoCamelCase(t, raw)
	env := decodeKeys(t, raw)
	if string(env["type"]) != `"handle.changed"` {
		t.Fatalf("type: %s", env["type"])
	}
	data := decodeKeys(t, env["data"])
	for k, want := range map[string]string{
		"slug": `"sharkfin-lead"`, "previous_holder": `"agent-a"`, "changed": `true`,
		"occurred_at": `"2026-12-17T11:00:00.123Z"`, "metadata": `{"reason":"lease"}`,
		"meta": `{"source":"sharkfin","subject":"handles/sharkfin-lead"}`,
	} {
		if string(data[k]) != want {
			t.Errorf("data.%s = %s, want %s", k, data[k], want)
		}
	}
	var back sharkfinv1.HandleChanged
	typ, ts, err := wire.UnmarshalStandardWebhook(raw, &back)
	if err != nil || typ != "handle.changed" || !ts.Equal(at) || !proto.Equal(&back, h) {
		t.Fatalf("round trip: %v %s %v\n got: %v\nwant: %v", err, typ, ts, &back, h)
	}

	rel, err := buildHandleChanged(handleChangedInput{Change: HandleChange{Slug: "x"}, Action: "release", OccurredAt: at})
	if err != nil {
		t.Fatal(err)
	}
	rraw, _ := wire.Marshal(rel)
	for _, k := range []string{"holder", "previous_holder", "changed", "actor", "metadata"} {
		if _, ok := decodeKeys(t, rraw)[k]; ok {
			t.Errorf("%s must be omitted: %s", k, rraw)
		}
	}
}

func TestA2UIRespondedStandardWebhookRoundTrip(t *testing.T) {
	at := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	question := `{"a2ui":[{"surfaceUpdate":{"surfaceId":"q"}}],"a2ui_prompt":{"kind":"question"}}`
	ev := domain.PromptRespondedEvent{
		ChannelUUID: "ch-uuid", ChannelName: "sharkfin", ChannelType: "channel", ChannelAccess: domain.ChannelAccess{Public: true},
		MessageID: 9007199254740993, MessageSeq: 40, Summary: "A, C - also D",
		Response: domain.PromptResponse{
			MessageID: 9007199254740993, Responder: "kazw", Choices: []string{"A", "C"},
			OtherText: strPtr("also D"), ReplyMessageID: i64Ptr(9007199254740995), ReplySeq: i64Ptr(41),
			RespondedAt: at,
		},
	}
	r, err := buildA2UIResponded(ev, a2uiRespondedInput{
		Responder:        &commonv1.ActorRef{Id: "id-kaz", Username: "kazw", Kind: "user"},
		QuestionMetadata: &question,
		Metadata:         map[string]any{"kind": "question"},
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := marshalA2UIRespondedWebhook(r)
	if err != nil {
		t.Fatal(err)
	}
	assertNoCamelCase(t, raw)
	env := decodeKeys(t, raw)
	if string(env["type"]) != `"a2ui.responded"` || string(env["timestamp"]) != `"2026-12-17T12:00:00Z"` {
		t.Fatalf("envelope: %s", raw)
	}
	data := decodeKeys(t, env["data"])
	for k, want := range map[string]string{
		"message_id": `"9007199254740993"`, "seq": `"40"`,
		"reply_message_id": `"9007199254740995"`, "reply_seq": `"41"`,
		"choices": `["A","C"]`, "other_text": `"also D"`, "summary": `"A, C - also D"`,
		"responded_at": `"2026-12-17T12:00:00Z"`, "channel_public": `true`,
		"a2ui_surfaces": `[{"surfaceUpdate":{"surfaceId":"q"}}]`, "metadata": `{"kind":"question"}`,
		"responder": `{"id":"id-kaz","username":"kazw","kind":"user"}`,
		"meta":      `{"source":"sharkfin","subject":"channels/ch-uuid/messages/9007199254740993"}`,
	} {
		if string(data[k]) != want {
			t.Errorf("data.%s = %s, want %s", k, data[k], want)
		}
	}
	var back sharkfinv1.A2UIResponded
	typ, ts, err := wire.UnmarshalStandardWebhook(raw, &back)
	if err != nil || typ != "a2ui.responded" || !ts.Equal(at) || !proto.Equal(&back, r) {
		t.Fatalf("round trip: %v %s %v\n got: %v\nwant: %v", err, typ, ts, &back, r)
	}

	// Minimal response: optionals absent, responder falls back to username.
	ev.Response = domain.PromptResponse{Responder: "kazw", Choices: []string{"B"}, RespondedAt: at}
	min, err := buildA2UIResponded(ev, a2uiRespondedInput{})
	if err != nil {
		t.Fatal(err)
	}
	mraw, _ := wire.Marshal(min)
	mkeys := decodeKeys(t, mraw)
	for _, k := range []string{"other_text", "reply_message_id", "reply_seq", "a2ui_surfaces", "metadata", "source"} {
		if _, ok := mkeys[k]; ok {
			t.Errorf("%s must be omitted: %s", k, mraw)
		}
	}
	if string(mkeys["responder"]) != `{"username":"kazw"}` {
		t.Fatalf("responder fallback: %s", mkeys["responder"])
	}
}
