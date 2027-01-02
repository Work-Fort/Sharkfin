// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

type hookRecorder struct {
	mu     sync.Mutex
	bodies [][]byte
	srv    *httptest.Server
}

func newHookRecorder(t *testing.T) *hookRecorder {
	t.Helper()
	r := &hookRecorder{}
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		b, _ := io.ReadAll(req.Body)
		r.mu.Lock()
		r.bodies = append(r.bodies, b)
		r.mu.Unlock()
	}))
	t.Cleanup(r.srv.Close)
	return r
}

// events returns the raw payloads of the given event type.
func (r *hookRecorder) events(event string) []map[string]json.RawMessage {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []map[string]json.RawMessage
	for _, b := range r.bodies {
		var m map[string]json.RawMessage
		if json.Unmarshal(b, &m) != nil {
			continue
		}
		if string(m["event"]) == `"`+event+`"` {
			out = append(out, m)
		}
	}
	return out
}

// newServiceAskerFixture has a service ("flow-svc") with a webhook ask in
// #design, which it has not joined.
func newServiceAskerFixture(t *testing.T) (*promptFixture, *domain.Identity, *hookRecorder) {
	t.Helper()
	f := newPromptFixture(t)
	flowSvc, err := f.store.UpsertIdentity("uuid-flow-svc", "flow-svc", "flow-svc", "service", "user")
	require.NoError(t, err)
	rec := newHookRecorder(t)
	_, err = f.store.RegisterWebhook(flowSvc.ID, rec.srv.URL, "")
	require.NoError(t, err)
	sub := NewWebhookSubscriber(f.hub.bus, f.store)
	t.Cleanup(sub.Close)
	return f, flowSvc, rec
}

func (f *promptFixture) serviceAsk(t *testing.T, who *domain.Identity) *sharkfinv1.AskQuestionResponse {
	t.Helper()
	req := f.defaultQuestionReq
	req.For = []string{"kazw"}
	req.Other = true
	res, status, err := f.svc.Ask(f.authOf(who), who, req)
	require.NoError(t, err, "status %d", status)
	return res
}

func TestPromptWebhook_ChoiceToNonMemberAsker(t *testing.T) {
	f, flowSvc, rec := newServiceAskerFixture(t)
	isMember, err := f.store.IsChannelMember(f.chID, flowSvc.ID)
	require.NoError(t, err)
	require.False(t, isMember)

	q := f.serviceAsk(t, flowSvc)
	ans, status, err := f.answer(f.kaz, q.Id, []string{"A"}, nil)
	require.NoError(t, err, "status %d", status)

	require.Eventually(t, func() bool { return len(rec.events("a2ui.responded")) == 1 }, 2*time.Second, 20*time.Millisecond)
	ev := rec.events("a2ui.responded")[0]

	ch, err := f.store.GetChannelByName("design")
	require.NoError(t, err)
	msg, err := f.store.GetMessageByID(q.Id)
	require.NoError(t, err)
	require.Len(t, msg.PromptResponses, 1)
	resp := msg.PromptResponses[0]
	require.NotNil(t, resp.ReplyMessageID)
	require.NotNil(t, resp.ReplySeq)
	_ = ans

	want := map[string]any{
		"event":               "a2ui.responded",
		"channel_id":          float64(ch.ID),
		"channel_uuid":        ch.UUID,
		"channel_name":        "design",
		"channel_type":        "public",
		"question_message_id": float64(q.Id),
		"question_seq":        float64(q.Seq),
		"reply_message_id":    float64(*resp.ReplyMessageID),
		"reply_seq":           float64(*resp.ReplySeq),
		"responder":           "kazw",
		"responder_type":      "user",
		"selected_ids":        []any{"A"},
		"response_id":         float64(resp.ID),
		"responded_at":        resp.RespondedAt.UTC().Format(time.RFC3339),
	}
	got := map[string]any{}
	for k, v := range ev {
		var x any
		require.NoError(t, json.Unmarshal(v, &x))
		got[k] = x
	}
	require.Equal(t, want, got)
}

func TestPromptWebhook_OtherOnlyAnswer(t *testing.T) {
	f, flowSvc, rec := newServiceAskerFixture(t)
	q := f.serviceAsk(t, flowSvc)
	_, status, err := f.answer(f.kaz, q.Id, nil, strp("Trim the intro"))
	require.NoError(t, err, "status %d", status)

	require.Eventually(t, func() bool { return len(rec.events("a2ui.responded")) == 1 }, 2*time.Second, 20*time.Millisecond)
	ev := rec.events("a2ui.responded")[0]
	require.JSONEq(t, `[]`, string(ev["selected_ids"]))
	require.JSONEq(t, `"Trim the intro"`, string(ev["other_text"]))
}

func TestPromptWebhook_DedupedWhenAskerIsMember(t *testing.T) {
	f, flowSvc, rec := newServiceAskerFixture(t)
	require.NoError(t, f.store.AddChannelMember(f.chID, flowSvc.ID))
	q := f.serviceAsk(t, flowSvc)
	_, status, err := f.answer(f.kaz, q.Id, []string{"B"}, nil)
	require.NoError(t, err, "status %d", status)

	require.Eventually(t, func() bool { return len(rec.events("a2ui.responded")) >= 1 }, 2*time.Second, 20*time.Millisecond)
	time.Sleep(200 * time.Millisecond)
	require.Len(t, rec.events("a2ui.responded"), 1)
}

// Service members of the channel are told about answers to questions
// they did not ask.
func TestPromptWebhook_ChannelServiceMembers(t *testing.T) {
	f := newPromptFixture(t)
	rec := newHookRecorder(t)
	_, err := f.store.RegisterWebhook(f.svcAcct.ID, rec.srv.URL, "") // bot is a member of #design
	require.NoError(t, err)
	sub := NewWebhookSubscriber(f.hub.bus, f.store)
	t.Cleanup(sub.Close)

	q := f.serviceAsk(t, f.asker)
	_, status, err := f.answer(f.kaz, q.Id, []string{"A"}, nil)
	require.NoError(t, err, "status %d", status)
	require.Eventually(t, func() bool { return len(rec.events("a2ui.responded")) == 1 }, 2*time.Second, 20*time.Millisecond)
	// message.new still arrives for the answer message.
	require.Eventually(t, func() bool { return len(rec.events("message.new")) >= 1 }, 2*time.Second, 20*time.Millisecond)
}
