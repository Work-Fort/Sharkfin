// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"net/http"
	"strconv"
	"sync"
	"testing"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

func (f *promptFixture) routeChecklist() {
	rest := NewRESTHandler(f.store, f.hub, nil)
	f.mux.HandleFunc("POST /api/v1/messages/{id}/a2ui-checklist", rest.handleChecklistToggle)
	f.mux.HandleFunc("POST /api/v1/channels/{channel}/messages/{seq}/a2ui-checklist", rest.handleChecklistToggle)
	f.mux.HandleFunc("POST /api/v1/messages/{id}/a2ui-resolve", rest.handleResolvePrompt)
}

func checklistPath(id int64) string {
	return "/api/v1/messages/" + strconv.FormatInt(id, 10) + "/a2ui-checklist"
}

func (f *promptFixture) askChecklist(t *testing.T, other bool) *sharkfinv1.AskQuestionResponse {
	t.Helper()
	return f.ask(askRequest{
		Channel:   "design",
		Question:  "Release steps",
		Checklist: true,
		Other:     other,
		For:       []string{"kazw"},
		Options:   []domain.PromptOption{{Label: "Tag"}, {Label: "Build image"}, {ID: "dep", Label: "Deploy"}},
	})
}

func (f *promptFixture) toggle(t *testing.T, who *domain.Identity, msgID int64, item string, checked bool) (*sharkfinv1.ToggleChecklistItemResponse, int, error) {
	t.Helper()
	return f.svc.ToggleChecklist(f.authOf(who), who, checklistToggleRequest{MessageID: msgID, ItemID: item, Checked: &checked})
}

func TestChecklist_AskBuildsTaskListAndCard(t *testing.T) {
	f := newPromptFixture(t)
	res := f.askChecklist(t, true)
	require.Equal(t, domain.PromptKindChecklist, res.Prompt.Kind)
	require.Equal(t, domain.PromptModeChecklist, res.Prompt.Mode)

	msg, err := f.store.GetMessageByID(res.Id)
	require.NoError(t, err)
	require.Equal(t, "@kazw Release steps\n- [ ] A: Tag\n- [ ] B: Build image\n- [ ] dep: Deploy\n(Other: free text notes allowed)", msg.Body)
	p, ok := domain.ParsePrompt(msg.Metadata)
	require.True(t, ok)
	require.True(t, p.IsChecklist())
	require.Contains(t, *msg.Metadata, `"component":"CheckBox"`)
}

func TestChecklist_AskRefusals(t *testing.T) {
	f := newPromptFixture(t)
	_, status, err := f.svc.Ask(f.authOf(f.asker), f.asker, askRequest{
		Channel: "design", Question: "q", Checklist: true, Multi: true, Options: []domain.PromptOption{{Label: "x"}},
	})
	require.Error(t, err)
	require.Equal(t, http.StatusBadRequest, status)
	require.Contains(t, err.Error(), "mutually exclusive")

	// A single item is enough for a checklist.
	_, _, err = f.svc.Ask(f.authOf(f.asker), f.asker, askRequest{
		Channel: "design", Question: "q", Checklist: true, Options: []domain.PromptOption{{Label: "only"}},
	})
	require.NoError(t, err)

	_, status, err = f.svc.Ask(f.authOf(f.asker), f.asker, askRequest{Channel: "design", Question: "q", Checklist: true})
	require.Error(t, err)
	require.Equal(t, http.StatusBadRequest, status)
}

func TestChecklist_TickUntickCompleteLock(t *testing.T) {
	f := newPromptFixture(t)
	q := f.askChecklist(t, false)
	sub := f.hub.bus.Subscribe(domain.EventMessageNew, domain.EventChecklistUpdated, domain.EventPromptResponded)
	defer sub.Close()

	res, status, err := f.toggle(t, f.kaz, q.Id, "a", true)
	require.NoError(t, err, "status %d", status)
	require.True(t, res.Changed)
	require.Equal(t, "A", res.ItemId)
	require.EqualValues(t, 1, res.Done)
	require.EqualValues(t, 3, res.Total)
	require.False(t, res.Completed)
	reply, err := f.store.GetMessageByID(res.ReplyId)
	require.NoError(t, err)
	require.Equal(t, "@asker Checked off [1/3] on #design#"+strconv.FormatInt(q.Seq, 10)+": A - Tag", reply.Body)
	require.Contains(t, reply.Mentions, "asker")
	require.Contains(t, *reply.Metadata, domain.ChecklistEventKey)

	// Ticking again is a no-op: no message.
	res, _, err = f.toggle(t, f.kaz, q.Id, "A", true)
	require.NoError(t, err)
	require.False(t, res.Changed)
	require.Zero(t, res.ReplyId)

	res, _, err = f.toggle(t, f.kaz, q.Id, "A", false)
	require.NoError(t, err)
	require.True(t, res.Changed)
	require.EqualValues(t, 0, res.Done)
	reply, err = f.store.GetMessageByID(res.ReplyId)
	require.NoError(t, err)
	require.Equal(t, "@asker Unchecked [0/3] on #design#"+strconv.FormatInt(q.Seq, 10)+": A - Tag", reply.Body)

	for _, id := range []string{"A", "B"} {
		_, _, err = f.toggle(t, f.kaz, q.Id, id, true)
		require.NoError(t, err)
	}
	// History hydration of in-progress state.
	msg, err := f.store.GetMessageByID(q.Id)
	require.NoError(t, err)
	require.Len(t, msg.ChecklistState, 2)
	require.Empty(t, msg.PromptResponses)

	res, _, err = f.toggle(t, f.kaz, q.Id, "dep", true)
	require.NoError(t, err)
	require.True(t, res.Completed)
	require.NotNil(t, res.Response)
	require.Equal(t, []string{"A", "B", "dep"}, res.Response.Choices)
	require.Equal(t, "Completed checklist (3/3): A - Tag, B - Build image, dep - Deploy", *res.Response.OtherText)
	require.Equal(t, res.ReplyId, *res.Response.ReplyMessageId)
	reply, err = f.store.GetMessageByID(res.ReplyId)
	require.NoError(t, err)
	require.Equal(t, "@asker Completed checklist #design#"+strconv.FormatInt(q.Seq, 10)+" (3/3): A - Tag, B - Build image, dep - Deploy", reply.Body)

	// Locked: further ticks are conflicts.
	_, status, err = f.toggle(t, f.kaz, q.Id, "A", false)
	require.ErrorIs(t, err, domain.ErrPromptAnswered)
	require.Equal(t, http.StatusConflict, status)

	var updates, responded int
	timeout := time.After(2 * time.Second)
	for updates < 5 || responded < 1 {
		select {
		case ev := <-sub.Events():
			switch p := ev.Payload.(type) {
			case domain.ChecklistUpdatedEvent:
				updates++
				require.Equal(t, q.Id, p.MessageID)
			case domain.PromptRespondedEvent:
				responded++
				require.Equal(t, q.Id, p.MessageID)
			}
		case <-timeout:
			t.Fatalf("events: %d updates, %d responded", updates, responded)
		}
	}
}

func TestChecklist_Refusals(t *testing.T) {
	f := newPromptFixture(t)
	q := f.askChecklist(t, false)

	_, status, err := f.toggle(t, f.bob, q.Id, "A", true)
	require.ErrorIs(t, err, domain.ErrPromptNotForYou)
	require.Equal(t, http.StatusForbidden, status)

	_, status, err = f.toggle(t, f.kaz, q.Id, "Z", true)
	require.ErrorIs(t, err, domain.ErrUnknownChecklistItem)
	require.Equal(t, http.StatusBadRequest, status)

	_, status, err = f.svc.ToggleChecklist(f.authOf(f.kaz), f.kaz, checklistToggleRequest{MessageID: q.Id, ItemID: "A"})
	require.Error(t, err)
	require.Equal(t, http.StatusBadRequest, status)

	plain := f.ask(f.defaultQuestionReq)
	_, status, err = f.toggle(t, f.kaz, plain.Id, "A", true)
	require.ErrorIs(t, err, domain.ErrNotAChecklist)
	require.Equal(t, http.StatusBadRequest, status)

	// Without a for list only people may tick.
	open := f.ask(askRequest{Channel: "design", Question: "q", Checklist: true, Options: []domain.PromptOption{{Label: "x"}}})
	_, status, err = f.toggle(t, f.agent, open.Id, "A", true)
	require.ErrorIs(t, err, domain.ErrPromptNotForYou)
	require.Equal(t, http.StatusForbidden, status)
	_, _, err = f.toggle(t, f.bob, open.Id, "A", true)
	require.NoError(t, err)
}

func TestChecklist_NoteDoesNotLock(t *testing.T) {
	f := newPromptFixture(t)
	q := f.askChecklist(t, true)
	_, _, err := f.toggle(t, f.kaz, q.Id, "A", true)
	require.NoError(t, err)

	res, status, err := f.answer(f.kaz, q.Id, nil, strp("Image build is slow today"))
	require.NoError(t, err, "status %d", status)
	require.Zero(t, res.Response, "a note carries no answer")
	reply, err := f.store.GetMessageByID(res.NoteMessageId)
	require.NoError(t, err)
	require.Equal(t, "@asker Note on #design#"+strconv.FormatInt(q.Seq, 10)+": Image build is slow today", reply.Body)

	msg, err := f.store.GetMessageByID(q.Id)
	require.NoError(t, err)
	require.Empty(t, msg.PromptResponses, "a note must not lock the checklist")

	// Still interactive; choices on a checklist answer are refused.
	_, _, err = f.toggle(t, f.kaz, q.Id, "B", true)
	require.NoError(t, err)
	_, status, err = f.answer(f.kaz, q.Id, []string{"A"}, nil)
	require.Error(t, err)
	require.Equal(t, http.StatusBadRequest, status)

	// Notes need --other.
	q2 := f.askChecklist(t, false)
	_, status, err = f.answer(f.kaz, q2.Id, nil, strp("hi"))
	require.Error(t, err)
	require.Equal(t, http.StatusBadRequest, status)
}

func TestChecklist_ResolveLocksOpenChecklist(t *testing.T) {
	f := newPromptFixture(t)
	f.routeChecklist()
	q := f.askChecklist(t, false)
	rec := f.doReq(f.kaz, http.MethodPost, checklistPath(q.Id), `{"item_id":"A","checked":true}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	rec = f.doReq(f.asker, http.MethodPost, resolvePath(q.Id), `{"summary":"Done in Flow","resolved_by":"kazw","choices":["A","B"]}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	rec = f.doReq(f.kaz, http.MethodPost, checklistPath(q.Id), `{"item_id":"B","checked":true}`)
	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
	rec = f.doReq(f.asker, http.MethodPost, resolvePath(q.Id), `{"summary":"again","resolved_by":"kazw"}`)
	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
}

func TestChecklist_REST_HistoryHydration(t *testing.T) {
	f := newPromptFixture(t)
	f.routeChecklist()
	rec := f.doReq(f.asker, http.MethodPost, "/api/v1/channels/design/ask",
		`{"question":"Steps","options":[{"label":"One"},{"label":"Two"}],"checklist":true,"for":["kazw"]}`)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	var asked sharkfinv1.AskQuestionResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &asked))
	require.Equal(t, "checklist", asked.Prompt.Kind)

	rec = f.doReq(f.kaz, http.MethodPost, "/api/v1/channels/design/messages/"+strconv.FormatInt(asked.Seq, 10)+"/a2ui-checklist",
		`{"item_id":"B","checked":true}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var tick sharkfinv1.ToggleChecklistItemResponse
	requireProtoAnswer(t, rec.Body.Bytes(), &tick)
	require.EqualValues(t, 1, tick.Done)
	require.EqualValues(t, 2, tick.Total)

	rec = f.doReq(f.kaz, http.MethodPost, checklistPath(asked.Id), `{"item_id":"nope","checked":true}`)
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())

	rec = f.doReq(f.kaz, http.MethodGet, "/api/v1/channels/design/messages", "")
	require.Equal(t, http.StatusOK, rec.Code)
	var msgs []struct {
		ID             int64                       `json:"id"`
		ChecklistState []domain.ChecklistItemState `json:"checklist_state"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &msgs))
	var found bool
	for _, m := range msgs {
		if m.ID == asked.Id {
			found = true
			require.Len(t, m.ChecklistState, 1)
			require.Equal(t, "B", m.ChecklistState[0].ItemID)
			require.True(t, m.ChecklistState[0].Checked)
			require.Equal(t, "kazw", m.ChecklistState[0].CheckedBy)
		}
	}
	require.True(t, found)
}

func TestChecklist_ConcurrentLastTicksCompleteOnce(t *testing.T) {
	f := newPromptFixture(t)
	q := f.ask(askRequest{
		Channel: "design", Question: "Pair", Checklist: true, For: []string{"kazw", "bob"},
		Options: []domain.PromptOption{{Label: "One"}, {Label: "Two"}},
	})
	var wg sync.WaitGroup
	results := make([]*sharkfinv1.ToggleChecklistItemResponse, 2)
	for i, who := range []*domain.Identity{f.kaz, f.bob} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			checked := true
			res, _, err := f.svc.ToggleChecklist(f.authOf(who), who, checklistToggleRequest{MessageID: q.Id, ItemID: string(rune('A' + i)), Checked: &checked})
			require.NoError(t, err)
			results[i] = res
		}()
	}
	wg.Wait()
	completed := 0
	for _, r := range results {
		if r.Completed {
			completed++
		}
	}
	require.Equal(t, 1, completed)
	rs, err := f.store.ListPromptResponses(q.Id)
	require.NoError(t, err)
	require.Len(t, rs, 1)
}

func TestChecklist_MCPAskRequest(t *testing.T) {
	ask, errText := mcpAskRequest(map[string]any{
		"channel": "design", "question": "Steps", "options": []any{"Tag", "Deploy"}, "checklist": true,
	})
	require.Empty(t, errText)
	require.True(t, ask.Checklist)
}
