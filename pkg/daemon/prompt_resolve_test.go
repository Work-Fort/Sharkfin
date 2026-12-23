// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

func (f *promptFixture) routeResolve(t *testing.T) {
	t.Helper()
	rest := NewRESTHandler(f.store, f.hub, nil)
	if f.svc.policy != nil {
		rest.SetPolicy(f.svc.policy)
	}
	f.mux = http.NewServeMux()
	f.mux.HandleFunc("POST /api/v1/channels/{channel}/messages/{seq}/a2ui-resolve", rest.handleResolvePrompt)
	f.mux.HandleFunc("POST /api/v1/messages/{id}/a2ui-resolve", rest.handleResolvePrompt)
	f.mux.HandleFunc("POST /api/v1/messages/{id}/a2ui-respond", rest.handleAnswer)
}

func (f *promptFixture) withPolicy(t *testing.T, doc string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "policy.hujson")
	require.NoError(t, os.WriteFile(path, []byte(doc), 0o600))
	rel, err := policy.NewReloader(t.Context(), path, 0)
	require.NoError(t, err)
	f.svc.policy = rel
	f.hub.SetPolicy(rel)
}

func resolvePath(id int64) string {
	return "/api/v1/messages/" + strconv.FormatInt(id, 10) + "/a2ui-resolve"
}

type resolveResp struct {
	MessageID   int64                 `json:"message_id"`
	Seq         int64                 `json:"seq"`
	Channel     string                `json:"channel"`
	ChannelUUID string                `json:"channel_uuid"`
	Summary     string                `json:"summary"`
	ResolvedBy  string                `json:"resolved_by"`
	Silent      bool                  `json:"silent"`
	Source      *string               `json:"source"`
	Response    domain.PromptResponse `json:"response"`
}

func TestPromptResolve_AskerSilentDefault(t *testing.T) {
	f := newPromptFixture(t)
	f.routeResolve(t)
	req := f.defaultQuestionReq
	req.For = []string{"kazw"}
	q := f.ask(req)
	sub := f.hub.bus.Subscribe(domain.EventMessageNew, domain.EventPromptResponded)
	defer sub.Close()

	// The asker resolves its own question with no policy at all; summary is
	// kept even though the question takes no free text.
	rec := f.doReq(f.asker, http.MethodPost, resolvePath(q.ID),
		`{"summary":" Approved in Flow by @kazw ","resolved_by":"kazw","choices":["a"],"source":"flow"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var res resolveResp
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &res))
	require.Equal(t, q.ID, res.MessageID)
	require.Equal(t, q.Seq, res.Seq)
	require.Equal(t, "design", res.Channel)
	require.NotEmpty(t, res.ChannelUUID)
	require.Equal(t, "Approved in Flow by @kazw", res.Summary)
	require.Equal(t, "kazw", res.ResolvedBy)
	require.True(t, res.Silent)
	require.NotNil(t, res.Source)
	require.Equal(t, "flow", *res.Source)
	require.Equal(t, "kazw", res.Response.Responder)
	require.Equal(t, []string{"A"}, res.Response.Choices)
	require.Equal(t, "Approved in Flow by @kazw", *res.Response.OtherText)
	require.Nil(t, res.Response.ReplyMessageID)

	// a2ui.responded is broadcast; no chat message is posted.
	var got *domain.PromptRespondedEvent
	timeout := time.After(2 * time.Second)
	for got == nil {
		select {
		case ev := <-sub.Events():
			switch p := ev.Payload.(type) {
			case domain.MessageEvent:
				t.Fatalf("silent resolve posted a message: %q", p.Body)
			case domain.PromptRespondedEvent:
				got = &p
			}
		case <-timeout:
			t.Fatal("a2ui.responded not published")
		}
	}
	require.Equal(t, q.ID, got.MessageID)
	require.Equal(t, "flow", got.Source)
	require.Equal(t, f.asker.ID, got.ResolverIdentityID)
	require.Equal(t, "user", got.ResponderType)
	msgs, err := f.store.GetMessages(f.chID, nil, nil, 50, nil)
	require.NoError(t, err)
	require.Len(t, msgs, 1)
	require.Len(t, msgs[0].PromptResponses, 1)

	// Locked: re-resolve and a later answer are conflicts.
	rec = f.doReq(f.asker, http.MethodPost, resolvePath(q.ID), `{"summary":"again","resolved_by":"kazw"}`)
	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
	rec = f.doReq(f.kaz, http.MethodPost, "/api/v1/messages/"+strconv.FormatInt(q.ID, 10)+"/a2ui-respond", `{"choices":["B"]}`)
	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
}

func TestPromptResolve_NotSilentPostsReply(t *testing.T) {
	f := newPromptFixture(t)
	f.routeResolve(t)
	q := f.ask(f.defaultQuestionReq)
	sub := f.hub.bus.Subscribe(domain.EventMessageNew)
	defer sub.Close()

	path := "/api/v1/channels/design/messages/" + strconv.FormatInt(q.Seq, 10) + "/a2ui-resolve"
	rec := f.doReq(f.asker, http.MethodPost, path,
		`{"summary":"Done in Flow","resolved_by":"kazw","silent":false,"choices":["B"],"source":"flow"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var res resolveResp
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &res))
	require.False(t, res.Silent)
	require.NotNil(t, res.Response.ReplyMessageID)
	require.NotNil(t, res.Response.ReplySeq)

	want := "@asker Resolved #design#" + strconv.FormatInt(q.Seq, 10) + " by @kazw: Done in Flow (via flow)"
	select {
	case ev := <-sub.Events():
		p := ev.Payload.(domain.MessageEvent)
		require.Equal(t, want, p.Body)
		require.Equal(t, "asker", p.From)
		require.Equal(t, *res.Response.ReplyMessageID, p.MessageID)
		require.NotNil(t, p.Metadata)
		var meta map[string]map[string]any
		require.NoError(t, json.Unmarshal([]byte(*p.Metadata), &meta))
		ans := meta[domain.PromptAnswerKey]
		require.Equal(t, float64(q.ID), ans["message_id"])
		require.Equal(t, float64(q.Seq), ans["seq"])
		require.Equal(t, []any{"B"}, ans["choices"])
		require.Equal(t, "Done in Flow", ans["other_text"])
		require.Equal(t, "kazw", ans["resolved_by"])
		require.Equal(t, "flow", ans["source"])
	case <-time.After(2 * time.Second):
		t.Fatal("reply not broadcast")
	}
}

func TestPromptResolve_NotSilentWithoutSource(t *testing.T) {
	f := newPromptFixture(t)
	f.routeResolve(t)
	q := f.ask(f.defaultQuestionReq)
	rec := f.doReq(f.asker, http.MethodPost, resolvePath(q.ID), `{"resolved_by":"kazw","silent":false,"choices":["A"]}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var res resolveResp
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &res))
	require.Nil(t, res.Source)
	require.Equal(t, "A - Beside Send", res.Summary)
	require.Nil(t, res.Response.OtherText)
	msgs, err := f.store.GetMessages(f.chID, nil, nil, 50, nil)
	require.NoError(t, err)
	require.Len(t, msgs, 2)
	require.Equal(t, "@asker Resolved #design#"+strconv.FormatInt(q.Seq, 10)+" by @kazw: A - Beside Send", msgs[1].Body)
}

func TestPromptResolve_Authorization(t *testing.T) {
	f := newPromptFixture(t)
	f.routeResolve(t)
	q := f.ask(f.defaultQuestionReq)
	body := `{"summary":"x","resolved_by":"kazw"}`

	// Neither asker nor resolver: forbidden (even a person in the channel).
	for _, who := range []*domain.Identity{f.svcAcct, f.kaz, f.agent} {
		rec := f.doReq(who, http.MethodPost, resolvePath(q.ID), body)
		require.Equal(t, http.StatusForbidden, rec.Code, who.Username+": "+rec.Body.String())
	}
	// Outsider in a private channel: forbidden by channel ACL.
	req := f.defaultQuestionReq
	req.Channel = "secret"
	pq := f.ask(req)
	rec := f.doReq(f.outsider, http.MethodPost, resolvePath(pq.ID), body)
	require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
	// Missing message: 404.
	rec = f.doReq(f.asker, http.MethodPost, resolvePath(999999), body)
	require.Equal(t, http.StatusNotFound, rec.Code, rec.Body.String())

	// Without a policy, manage_roles holders may resolve.
	require.NoError(t, f.store.CreateRole("resolver"))
	require.NoError(t, f.store.GrantPermission("resolver", "manage_roles"))
	require.NoError(t, f.store.GrantPermission("resolver", "send_message"))
	require.NoError(t, f.store.SetUserRole("bot", "resolver"))
	rec = f.doReq(f.svcAcct, http.MethodPost, resolvePath(q.ID), body)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
}

func TestPromptResolve_PolicyResolver(t *testing.T) {
	f := newPromptFixture(t)
	f.withPolicy(t, `{
		"groups": {"orchestrators": ["bot"]},
		"public_channels": {"read": ["*"], "write": ["*"]},
		"channels": [{"channel": "secret", "read": ["*"], "write": ["*"]}],
		"prompts": {"resolvers": ["group:orchestrators"]}
	}`)
	f.routeResolve(t)
	q := f.ask(f.defaultQuestionReq)
	body := `{"summary":"x","resolved_by":"kazw"}`
	rec := f.doReq(f.agent, http.MethodPost, resolvePath(q.ID), body)
	require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
	rec = f.doReq(f.svcAcct, http.MethodPost, resolvePath(q.ID), body)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
}

func TestPromptResolve_PolicyChannelDenied(t *testing.T) {
	f := newPromptFixture(t)
	f.withPolicy(t, `{
		"groups": {"orchestrators": ["bot"]},
		"public_channels": {"read": ["*"], "write": ["asker"]},
		"prompts": {"resolvers": ["group:orchestrators"]}
	}`)
	f.routeResolve(t)
	q := f.ask(f.defaultQuestionReq)
	rec := f.doReq(f.svcAcct, http.MethodPost, resolvePath(q.ID), `{"summary":"x","resolved_by":"kazw"}`)
	require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
}

func TestPromptResolve_Archived(t *testing.T) {
	f := newPromptFixture(t)
	f.routeResolve(t)
	req := f.defaultQuestionReq
	req.Channel = "old"
	q := f.ask(req)
	_, err := f.store.SetChannelArchived(f.archID, true, "asker")
	require.NoError(t, err)
	rec := f.doReq(f.asker, http.MethodPost, resolvePath(q.ID), `{"summary":"x","resolved_by":"kazw"}`)
	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
}

func TestPromptResolve_NotSilentNeedsSendPermission(t *testing.T) {
	f := newPromptFixture(t)
	f.routeResolve(t)
	q := f.ask(f.defaultQuestionReq)
	require.NoError(t, f.store.CreateRole("mute"))
	require.NoError(t, f.store.GrantPermission("mute", "history"))
	require.NoError(t, f.store.SetUserRole("asker", "mute"))
	rec := f.doReq(f.asker, http.MethodPost, resolvePath(q.ID), `{"summary":"x","resolved_by":"kazw","silent":false}`)
	require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
	// Silent resolves need no send permission.
	rec = f.doReq(f.asker, http.MethodPost, resolvePath(q.ID), `{"summary":"x","resolved_by":"kazw"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
}

func TestPromptResolve_Validation(t *testing.T) {
	f := newPromptFixture(t)
	f.routeResolve(t)
	q := f.ask(f.defaultQuestionReq)
	multi := f.defaultQuestionReq
	multi.Multi = true
	mq := f.ask(multi)
	plain, _, err := f.store.SendMessage(f.chID, f.asker.ID, "not a question", nil, nil, nil)
	require.NoError(t, err)

	cases := []struct {
		name  string
		msgID int64
		body  string
	}{
		{"bad json", q.ID, `{`},
		{"null body", q.ID, `null`},
		{"missing resolved_by", q.ID, `{"summary":"x"}`},
		{"blank resolved_by", q.ID, `{"summary":"x","resolved_by":"  "}`},
		{"unknown resolved_by", q.ID, `{"summary":"x","resolved_by":"nobody"}`},
		{"no summary or choices", q.ID, `{"resolved_by":"kazw"}`},
		{"blank summary no choices", q.ID, `{"resolved_by":"kazw","summary":"   "}`},
		{"long summary", q.ID, `{"resolved_by":"kazw","summary":"` + strings.Repeat("x", domain.MaxPromptOtherLen+1) + `"}`},
		{"bad utf8 summary", q.ID, `{"resolved_by":"kazw","summary":"\xff"}`},
		{"unknown choice", q.ID, `{"resolved_by":"kazw","choices":["Z"]}`},
		{"duplicate choice", mq.ID, `{"resolved_by":"kazw","choices":["A","a"]}`},
		{"two choices single", q.ID, `{"resolved_by":"kazw","choices":["A","B"]}`},
		{"bad source", q.ID, `{"resolved_by":"kazw","summary":"x","source":"flow bot"}`},
		{"long source", q.ID, `{"resolved_by":"kazw","summary":"x","source":"` + strings.Repeat("a", 65) + `"}`},
		{"not a question", plain, `{"resolved_by":"kazw","summary":"x"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := f.doReq(f.asker, http.MethodPost, resolvePath(tc.msgID), tc.body)
			require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
		})
	}
	rs, err := f.store.ListPromptResponses(q.ID)
	require.NoError(t, err)
	require.Empty(t, rs)

	// Multi takes several choices.
	rec := f.doReq(f.asker, http.MethodPost, resolvePath(mq.ID), `{"resolved_by":"kazw","choices":["A","C"],"source":" flow-1.x_y "}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var res resolveResp
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &res))
	require.Equal(t, []string{"A", "C"}, res.Response.Choices)
	require.Equal(t, "flow-1.x_y", *res.Source)
}

func TestPromptResolve_WebhookNoSelfEcho(t *testing.T) {
	f, flowSvc, flowRec := newServiceAskerFixture(t)
	f.routeResolve(t)
	botRec := newHookRecorder(t)
	_, err := f.store.RegisterWebhook(f.svcAcct.ID, botRec.srv.URL, "")
	require.NoError(t, err)

	q := f.serviceAsk(t, flowSvc)
	rec := f.doReq(flowSvc, http.MethodPost, resolvePath(q.ID), `{"summary":"Approved in Flow","resolved_by":"kazw","choices":["A"],"source":"flow"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	// Another subscriber (a service member of the channel) hears it, with source.
	require.Eventually(t, func() bool { return len(botRec.events("a2ui.responded")) == 1 }, 2*time.Second, 20*time.Millisecond)
	ev := botRec.events("a2ui.responded")[0]
	require.JSONEq(t, `"flow"`, string(ev["source"]))
	require.JSONEq(t, `"kazw"`, string(ev["responder"]))
	require.JSONEq(t, `["A"]`, string(ev["selected_ids"]))
	require.JSONEq(t, `0`, string(ev["reply_message_id"]))

	// The resolver (the asker here) gets no echo.
	time.Sleep(200 * time.Millisecond)
	require.Empty(t, flowRec.events("a2ui.responded"))

	// A normal answer still reaches the asker, with no source.
	q2 := f.serviceAsk(t, flowSvc)
	_, status, err := f.answer(f.kaz, q2.ID, []string{"B"}, nil)
	require.NoError(t, err, "status %d", status)
	require.Eventually(t, func() bool { return len(flowRec.events("a2ui.responded")) == 1 }, 2*time.Second, 20*time.Millisecond)
	_, hasSource := flowRec.events("a2ui.responded")[0]["source"]
	require.False(t, hasSource)
}
