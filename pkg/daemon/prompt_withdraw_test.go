// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

func answerPath(id int64) string {
	return "/api/v1/messages/" + strconv.FormatInt(id, 10) + "/a2ui-respond"
}

func TestPromptWithdraw_ByAsker(t *testing.T) {
	f := newPromptFixture(t)
	f.routeResolve(t)
	q := f.ask(f.defaultQuestionReq)
	sub := f.hub.bus.Subscribe(domain.EventMessageNew, domain.EventPromptResponded, domain.EventPromptWithdrawn)
	defer sub.Close()

	rec := f.doReq(f.asker, http.MethodPost, resolvePath(q.Id), `{"withdrawn":true,"summary":" Asked in the wrong channel "}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var res resolveResp
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &res))
	require.Equal(t, "asker", res.ResolvedBy)
	require.True(t, res.Response.Withdrawn)
	require.Equal(t, "asker", res.Response.Responder)
	require.Equal(t, "Asked in the wrong channel", *res.Response.Reason)
	require.Empty(t, res.Response.Choices)
	require.Nil(t, res.Response.OtherText, "a reason must not look like a free text answer")

	// One a2ui.withdrawn event: no a2ui.responded, no chat message.
	select {
	case ev := <-sub.Events():
		require.Equal(t, domain.EventPromptWithdrawn, ev.Type)
		require.Equal(t, q.Id, ev.Payload.(domain.PromptWithdrawnEvent).MessageID)
	case <-time.After(2 * time.Second):
		t.Fatal("a2ui.withdrawn not published")
	}
	select {
	case ev := <-sub.Events():
		t.Fatalf("unexpected event %s", ev.Type)
	case <-time.After(100 * time.Millisecond):
	}

	// A late answer and a second withdrawal are conflicts; history has the withdrawal.
	rec = f.doReq(f.kaz, http.MethodPost, answerPath(q.Id), `{"choices":["B"]}`)
	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), domain.ErrPromptAnswered.Error())
	rec = f.doReq(f.asker, http.MethodPost, resolvePath(q.Id), `{"withdrawn":true}`)
	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
	msgs, err := f.store.GetMessages(f.chID, nil, nil, 50, nil)
	require.NoError(t, err)
	require.Len(t, msgs, 1)
	require.Len(t, msgs[0].PromptResponses, 1)
	require.True(t, msgs[0].PromptResponses[0].Withdrawn)
}

func TestPromptWithdraw_NoReason(t *testing.T) {
	f := newPromptFixture(t)
	f.routeResolve(t)
	q := f.ask(f.defaultQuestionReq)
	rec := f.doReq(f.asker, http.MethodPost, resolvePath(q.Id), `{"withdrawn":true}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.NotContains(t, rec.Body.String(), `"reason"`)
}

func TestPromptWithdraw_RefusedForOthers(t *testing.T) {
	f := newPromptFixture(t)
	f.routeResolve(t)
	q := f.ask(f.defaultQuestionReq)
	for _, who := range []*domain.Identity{f.svcAcct, f.kaz, f.agent} {
		rec := f.doReq(who, http.MethodPost, resolvePath(q.Id), `{"withdrawn":true}`)
		require.Equal(t, http.StatusForbidden, rec.Code, who.Username+": "+rec.Body.String())
	}
	rs, err := f.store.ListPromptResponses(q.Id)
	require.NoError(t, err)
	require.Empty(t, rs)
}

func TestPromptWithdraw_RefusedAfterAnswer(t *testing.T) {
	f := newPromptFixture(t)
	f.routeResolve(t)
	q := f.ask(f.defaultQuestionReq)
	rec := f.doReq(f.kaz, http.MethodPost, answerPath(q.Id), `{"choices":["B"]}`)
	require.Less(t, rec.Code, 300, rec.Body.String())
	rec = f.doReq(f.asker, http.MethodPost, resolvePath(q.Id), `{"withdrawn":true,"summary":"x"}`)
	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
	rs, err := f.store.ListPromptResponses(q.Id)
	require.NoError(t, err)
	require.Len(t, rs, 1)
	require.False(t, rs[0].Withdrawn)
	require.Equal(t, []string{"B"}, rs[0].Choices)
}

func TestPromptWithdraw_Validation(t *testing.T) {
	f := newPromptFixture(t)
	f.routeResolve(t)
	q := f.ask(f.defaultQuestionReq)
	for name, body := range map[string]string{
		"with choices":   `{"withdrawn":true,"choices":["A"]}`,
		"not silent":     `{"withdrawn":true,"silent":false}`,
		"someone else":   `{"withdrawn":true,"resolved_by":"kazw"}`,
		"reason too big": `{"withdrawn":true,"summary":"` + strings.Repeat("x", domain.MaxPromptOtherLen+1) + `"}`,
	} {
		rec := f.doReq(f.asker, http.MethodPost, resolvePath(q.Id), body)
		require.Equal(t, http.StatusBadRequest, rec.Code, name+": "+rec.Body.String())
	}
}

func TestPromptWithdraw_WebhookIsNotAnAnswer(t *testing.T) {
	f, flowSvc, flowRec := newServiceAskerFixture(t)
	f.routeResolve(t)
	botRec := newHookRecorder(t)
	_, err := f.store.RegisterWebhook(f.svcAcct.ID, botRec.srv.URL, "")
	require.NoError(t, err)

	q := f.serviceAsk(t, flowSvc)
	rec := f.doReq(flowSvc, http.MethodPost, resolvePath(q.Id), `{"withdrawn":true,"summary":"Gate cancelled","source":"flow"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	require.Eventually(t, func() bool { return len(botRec.events("a2ui.withdrawn")) == 1 }, 2*time.Second, 20*time.Millisecond)
	ev := botRec.events("a2ui.withdrawn")[0]
	require.JSONEq(t, `"Gate cancelled"`, string(ev["reason"]))
	require.JSONEq(t, `"flow"`, string(ev["source"]))
	require.JSONEq(t, strconv.FormatInt(q.Id, 10), string(ev["question_message_id"]))
	for _, k := range []string{"selected_ids", "other_text", "responder"} {
		require.NotContains(t, ev, k)
	}

	// Nobody hears a2ui.responded, and whoever withdrew gets no echo.
	time.Sleep(200 * time.Millisecond)
	require.Empty(t, botRec.events("a2ui.responded"))
	require.Empty(t, flowRec.events("a2ui.responded"))
	require.Empty(t, flowRec.events("a2ui.withdrawn"))
}
