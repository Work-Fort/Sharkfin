// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/Work-Fort/Proto/wire"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// registerHook registers a webhook for who over REST. An empty format is left
// out of the request.
func (f *promptFixture) registerHook(t *testing.T, who *domain.Identity, format string) *hookRecorder {
	t.Helper()
	f.mux.HandleFunc("POST /hooks/"+who.Username, NewRESTHandler(f.store, f.hub, nil).handleRegisterWebhook)
	rec := newHookRecorder(t)
	body := map[string]string{"url": rec.srv.URL}
	if format != "" {
		body["format"] = format
	}
	b, _ := json.Marshal(body)
	res := f.doReq(who, http.MethodPost, "/hooks/"+who.Username, string(b))
	require.Equal(t, http.StatusCreated, res.Code, res.Body.String())
	return rec
}

func (f *promptFixture) subscribeWebhooks(t *testing.T) {
	t.Helper()
	sub := NewWebhookSubscriber(f.hub.bus, f.store)
	t.Cleanup(sub.Close)
}

func (r *hookRecorder) all() [][]byte {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.bodies)
}

// waitProto waits for a Standard Webhooks body of the given type and decodes
// its data into dst.
func (r *hookRecorder) waitProto(t *testing.T, typ string, dst proto.Message) []byte {
	t.Helper()
	var raw []byte
	require.Eventually(t, func() bool {
		for _, b := range r.all() {
			if got, _, err := wire.PeekStandardWebhook(b); err == nil && got == typ {
				raw = b
				return true
			}
		}
		return false
	}, 2*time.Second, 20*time.Millisecond, "no %s in Proto form", typ)
	_, _, err := wire.UnmarshalStandardWebhook(raw, dst)
	require.NoError(t, err)
	return raw
}

func TestWebhookFormat_ProtoAnswerByPersonHasNoSource(t *testing.T) {
	f, flowSvc, _ := newServiceAskerFixture(t)
	hook := f.registerHook(t, f.svcAcct, "proto")
	q := f.serviceAsk(t, flowSvc)
	_, status, err := f.answer(f.kaz, q.Id, []string{"A"}, nil)
	require.NoError(t, err, "status %d", status)

	var got sharkfinv1.A2UIResponded
	raw := hook.waitProto(t, "a2ui.responded", &got)
	require.Nil(t, got.Source, "%s", raw)
	require.Equal(t, "sharkfin", got.GetMeta().GetSource())
	require.Equal(t, idString(q.Id), got.MessageId)
	require.Equal(t, q.Seq, got.Seq)
	require.Equal(t, "design", got.Channel)
	require.Equal(t, []string{"A"}, got.Choices)
	require.Nil(t, got.OtherText)
	require.Equal(t, "A - Beside Send", got.Summary)
	require.Equal(t, f.kaz.ID, got.GetResponder().GetId())
	require.Equal(t, "kazw", got.GetResponder().GetUsername())
	require.Equal(t, "user", got.GetResponder().GetKind())
	require.NotEmpty(t, got.GetReplyMessageId())
	require.NotEmpty(t, got.GetA2UiSurfaces().GetValues())

	// The answer message arrives in Proto form too, and nothing flat does.
	var msg sharkfinv1.MessagePosted
	require.Eventually(t, func() bool {
		for _, b := range hook.all() {
			if typ, _, err := wire.UnmarshalStandardWebhook(b, &msg); err == nil && typ == "message.posted" && msg.MessageId == got.GetReplyMessageId() {
				return true
			}
		}
		return false
	}, 2*time.Second, 20*time.Millisecond)
	require.Equal(t, f.kaz.ID, msg.GetSender().GetId())
	require.Equal(t, "kazw", msg.GetSender().GetUsername())
	require.Equal(t, "user", msg.GetSender().GetKind())
	require.Empty(t, hook.events("a2ui.responded"))
	require.Empty(t, hook.events("message.new"))
}

func TestWebhookFormat_ProtoResolvedByServiceHasSource(t *testing.T) {
	f, flowSvc, _ := newServiceAskerFixture(t)
	f.routeResolve(t)
	hook := f.registerHook(t, f.svcAcct, "proto")
	q := f.serviceAsk(t, flowSvc)
	rec := f.doReq(flowSvc, http.MethodPost, resolvePath(q.Id), `{"summary":"Approved in Flow","resolved_by":"kazw","choices":["A"],"source":"flow"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var got sharkfinv1.A2UIResponded
	hook.waitProto(t, "a2ui.responded", &got)
	require.NotNil(t, got.Source)
	require.Equal(t, "flow", got.GetSource())
	require.Equal(t, "Approved in Flow", got.Summary)
	require.Equal(t, "kazw", got.GetResponder().GetUsername())
	require.Nil(t, got.ReplyMessageId)
}

func TestWebhookFormat_ProtoWithdrawnStaysFlat(t *testing.T) {
	f, flowSvc, _ := newServiceAskerFixture(t)
	f.routeResolve(t)
	hook := f.registerHook(t, f.svcAcct, "proto")
	q := f.serviceAsk(t, flowSvc)
	hook.waitProto(t, "message.posted", &sharkfinv1.MessagePosted{})
	rec := f.doReq(flowSvc, http.MethodPost, resolvePath(q.Id), `{"withdrawn":true,"summary":"Gate cancelled","source":"flow"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	require.Eventually(t, func() bool { return len(hook.events("a2ui.withdrawn")) == 1 }, 2*time.Second, 20*time.Millisecond)
	require.JSONEq(t, `"Gate cancelled"`, string(hook.events("a2ui.withdrawn")[0]["reason"]))
}

// Metadata that has no Struct form must not cost the subscriber the message.
func TestWebhookFormat_ProtoMessageWithOddMetadata(t *testing.T) {
	f := newPromptFixture(t)
	f.subscribeWebhooks(t)
	hook := f.registerHook(t, f.svcAcct, "proto")
	f.hub.bus.Publish(domain.Event{Type: domain.EventMessageNew, Payload: domain.MessageEvent{
		ChannelName: "design", ChannelType: "channel", From: "kazw", Body: "hi", MessageID: 9, SentAt: time.Unix(1, 0), Metadata: strp(`[1]`),
	}})
	var got sharkfinv1.MessagePosted
	hook.waitProto(t, "message.posted", &got)
	require.Equal(t, "hi", got.Body)
	require.Nil(t, got.Metadata)
}

func TestWebhookFormat_HandleChangedOnlyToProto(t *testing.T) {
	f := newPromptFixture(t)
	f.subscribeWebhooks(t)
	hook := f.registerHook(t, f.svcAcct, "proto")
	legacy := f.registerHook(t, f.bob, "")

	claude, err := f.store.UpsertIdentity("uuid-claude", "agent-sharkfin-claude", "Claude", "agent", "user")
	require.NoError(t, err)
	svc := &handleService{store: f.store, hub: f.hub}
	_, err = svc.Claim(f.authOf(claude), claude, "sharkfin")
	require.NoError(t, err)

	var got sharkfinv1.HandleChanged
	hook.waitProto(t, "handle.changed", &got)
	require.Equal(t, "sharkfin", got.Slug)
	require.Equal(t, "exclusive", got.Mode)
	require.Equal(t, "claim", got.Action)
	require.Equal(t, "agent-sharkfin-claude", got.Holder)
	require.True(t, got.Changed)
	require.Equal(t, "agent-sharkfin-claude", got.GetActor().GetUsername())
	require.NotNil(t, got.OccurredAt)
	time.Sleep(200 * time.Millisecond)
	require.Empty(t, legacy.all())
}

// A webhook's owner hears only about handle changes between people it may see.
func TestWebhookFormat_HandleChangedRespectsDirectory(t *testing.T) {
	f := newPromptFixture(t)
	f.withPolicy(t, `{"directory": {"read": ["kazw"]}}`)
	sub, err := newWebhookSubscriber(f.hub.bus, f.store, nil, f.svc.policy, nil, auth.ExternalSubjects{})
	require.NoError(t, err)
	t.Cleanup(sub.Close)
	limited := f.registerHook(t, f.svcAcct, "proto")
	full := f.registerHook(t, f.kaz, "proto")

	f.hub.BroadcastHandleChanged(handleChangedInput{
		Change: HandleChange{Slug: "x", Holder: "outsider", Changed: true}, Mode: "exclusive", Action: "claim", OccurredAt: time.Now(),
	})
	full.waitProto(t, "handle.changed", &sharkfinv1.HandleChanged{})
	time.Sleep(200 * time.Millisecond)
	require.Empty(t, limited.all())
}

// A webhook without a format gets exactly the bytes it got before formats
// existed.
func TestWebhookFormat_LegacyBodiesUnchanged(t *testing.T) {
	f := newPromptFixture(t)
	f.subscribeWebhooks(t)
	hook := f.registerHook(t, f.svcAcct, "")
	ch, err := f.store.GetChannelByName("design")
	require.NoError(t, err)
	at := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)

	send := func(typ string, payload any) string {
		t.Helper()
		n := len(hook.all())
		f.hub.bus.Publish(domain.Event{Type: typ, Payload: payload})
		require.Eventually(t, func() bool { return len(hook.all()) == n+1 }, 2*time.Second, 10*time.Millisecond)
		return string(hook.all()[n])
	}
	require.Equal(t,
		fmt.Sprintf(`{"event":"message.new","channel_id":%d,"channel_name":"design","channel_type":"channel","from":"kazw","from_type":"user","message_id":123,"seq":45,"body":"hi \u003cb\u003e","metadata":"{\"k\":1}","sent_at":"2026-12-22T09:00:00Z"}`, ch.ID),
		send(domain.EventMessageNew, domain.MessageEvent{
			ChannelUUID: ch.UUID, ChannelName: "design", ChannelType: "channel", ChannelAccess: domain.ChannelAccess{Public: true},
			From: "kazw", FromType: "user", Body: "hi <b>", MessageID: 123, MessageSeq: 45, SentAt: at, Metadata: strp(`{"k":1}`),
		}))

	ev := domain.PromptRespondedEvent{
		ChannelID: ch.ID, ChannelUUID: ch.UUID, ChannelName: "design", ChannelType: "channel", ChannelAccess: domain.ChannelAccess{Public: true},
		MessageID: 123, MessageSeq: 45, QuestionIdentityID: f.asker.ID, ResponderType: "user", Source: "flow",
		Response: domain.PromptResponse{
			MessageID: 123, Responder: "kazw", Choices: []string{"A"}, OtherText: strp("x"),
			ReplyMessageID: i64Ptr(124), ReplySeq: i64Ptr(46), RespondedAt: at,
		},
	}
	require.Equal(t,
		fmt.Sprintf(`{"event":"a2ui.responded","channel_id":%d,"channel_uuid":%q,"channel_name":"design","channel_type":"public","question_message_id":123,"question_seq":45,"reply_message_id":124,"reply_seq":46,"responder":"kazw","responder_type":"user","selected_ids":["A"],"other_text":"x","responded_at":"2026-12-22T09:00:00Z","source":"flow"}`, ch.ID, ch.UUID),
		send(domain.EventPromptResponded, ev))

	ev.Response = domain.PromptResponse{MessageID: 123, Responder: "bot", Withdrawn: true, Reason: strp("no"), RespondedAt: at}
	ev.ResponderType = "service"
	require.Equal(t,
		fmt.Sprintf(`{"event":"a2ui.withdrawn","channel_id":%d,"channel_uuid":%q,"channel_name":"design","channel_type":"public","question_message_id":123,"question_seq":45,"withdrawn_by":"bot","withdrawn_by_type":"service","reason":"no","withdrawn_at":"2026-12-22T09:00:00Z","source":"flow"}`, ch.ID, ch.UUID),
		send(domain.EventPromptWithdrawn, domain.PromptWithdrawnEvent(ev)))
}
