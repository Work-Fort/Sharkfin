// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/media"
)

type promptFixture struct {
	store              domain.Store
	hub                *Hub
	svc                *promptService
	asker, kaz, bob    *domain.Identity
	agent, svcAcct     *domain.Identity
	outsider           *domain.Identity
	chID, privID       int64
	archID             int64
	authOf             func(*domain.Identity) auth.Identity
	mux                *http.ServeMux
	doReq              func(who *domain.Identity, method, target, body string) *httptest.ResponseRecorder
	ask                func(req askRequest) *sharkfinv1.AskQuestionResponse
	answer             func(who *domain.Identity, msgID int64, choices []string, other *string) (*sharkfinv1.AnswerQuestionResponse, int, error)
	defaultQuestionReq askRequest
}

func newPromptFixture(t *testing.T) *promptFixture {
	t.Helper()
	store, hub, _ := notifTestSetup(t)
	return newPromptFixtureOn(t, store, hub)
}

func newPromptFixtureOn(t *testing.T, store domain.Store, hub *Hub) *promptFixture {
	t.Helper()
	f := &promptFixture{store: store, hub: hub}
	mk := func(name, typ string) *domain.Identity {
		id, err := store.UpsertIdentity("uuid-"+name, name, name, typ, "user")
		require.NoError(t, err)
		return id
	}
	f.asker = mk("asker", "agent")
	f.kaz = mk("kazw", "user")
	f.bob = mk("bob", "user")
	f.agent = mk("other-agent", "agent")
	f.svcAcct = mk("bot", "service")
	f.outsider = mk("outsider", "user")
	members := []string{f.asker.ID, f.kaz.ID, f.bob.ID, f.agent.ID, f.svcAcct.ID}
	var err error
	f.chID, err = store.CreateChannel("design", true, members, "channel")
	require.NoError(t, err)
	f.privID, err = store.CreateChannel("secret", false, members, "channel")
	require.NoError(t, err)
	f.archID, err = store.CreateChannel("old", true, members, "channel")
	require.NoError(t, err)
	f.svc = &promptService{store: store, hub: hub, bus: hub.bus}
	f.authOf = func(i *domain.Identity) auth.Identity {
		return auth.Identity{ID: i.AuthID, Username: i.Username, DisplayName: i.Username, Type: i.Type}
	}
	f.defaultQuestionReq = askRequest{
		Channel:  "design",
		Question: "Where should the emoji button go?",
		Options: []domain.PromptOption{
			{ID: "A", Label: "Beside Send"}, {ID: "B", Label: "Inside a + menu"}, {Label: "Only while typing"},
		},
	}
	f.ask = func(req askRequest) *sharkfinv1.AskQuestionResponse {
		t.Helper()
		res, status, err := f.svc.Ask(f.authOf(f.asker), f.asker, req)
		require.NoError(t, err, "status %d", status)
		return res
	}
	f.answer = func(who *domain.Identity, msgID int64, choices []string, other *string) (*sharkfinv1.AnswerQuestionResponse, int, error) {
		return f.svc.Answer(f.authOf(who), who, answerRequest{MessageID: msgID, Choices: choices, OtherText: other})
	}

	rest := NewRESTHandler(store, hub, nil)
	f.mux = http.NewServeMux()
	f.mux.HandleFunc("POST /api/v1/channels/{channel}/messages", rest.handleSendMessage)
	f.mux.HandleFunc("GET /api/v1/channels/{channel}/messages", rest.handleListMessages)
	f.mux.HandleFunc("POST /api/v1/channels/{channel}/ask", rest.handleAsk)
	f.mux.HandleFunc("POST /api/v1/channels/{channel}/messages/{seq}/a2ui-respond", rest.handleAnswer)
	f.mux.HandleFunc("POST /api/v1/messages/{id}/a2ui-respond", rest.handleAnswer)
	f.doReq = func(who *domain.Identity, method, target, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, bytes.NewReader([]byte(body)))
		req = req.WithContext(auth.ContextWithIdentity(req.Context(), f.authOf(who)))
		rec := httptest.NewRecorder()
		f.mux.ServeHTTP(rec, req)
		return rec
	}
	return f
}

func strp(s string) *string { return &s }

func TestPrompt_AskBuildsBodyAndCard(t *testing.T) {
	f := newPromptFixture(t)
	req := f.defaultQuestionReq
	req.For = []string{"kazw"}
	req.Other = true
	res := f.ask(req)
	require.Equal(t, "design", res.Channel)
	require.Equal(t, "C", res.Prompt.Options[2].Id)

	msg, err := f.store.GetMessageByID(res.Id)
	require.NoError(t, err)
	// Older clients only show the text: it must read as the full question.
	require.Equal(t, "@kazw Where should the emoji button go?\n- A: Beside Send\n- B: Inside a + menu\n- C: Only while typing\n- Other: free text answer", msg.Body)
	require.Contains(t, msg.Mentions, "kazw")
	p, ok := domain.ParsePrompt(msg.Metadata)
	require.True(t, ok)
	require.Equal(t, []string{"kazw"}, p.For)
	var meta map[string]json.RawMessage
	require.NoError(t, json.Unmarshal([]byte(*msg.Metadata), &meta))
	require.Contains(t, string(meta["a2ui"]), "updateComponents")
}

func TestPrompt_AskRefusals(t *testing.T) {
	f := newPromptFixture(t)
	cases := []struct {
		name   string
		who    *domain.Identity
		mutate func(*askRequest)
		status int
	}{
		{"one option", f.asker, func(r *askRequest) { r.Options = r.Options[:1] }, http.StatusBadRequest},
		{"duplicate ids", f.asker, func(r *askRequest) { r.Options[1].ID = "a" }, http.StatusBadRequest},
		{"empty question", f.asker, func(r *askRequest) { r.Question = " " }, http.StatusBadRequest},
		{"long label", f.asker, func(r *askRequest) { r.Options[0].Label = strings.Repeat("x", 201) }, http.StatusBadRequest},
		{"unknown for", f.asker, func(r *askRequest) { r.For = []string{"nobody"} }, http.StatusBadRequest},
		{"image not attached", f.asker, func(r *askRequest) { r.Options[0].Image = media.NewAttachmentID() }, http.StatusBadRequest},
		{"archived", f.asker, func(r *askRequest) { r.Channel = "old" }, http.StatusConflict},
		{"private non-member", f.outsider, func(r *askRequest) { r.Channel = "secret" }, http.StatusForbidden},
	}
	_, err := f.store.SetChannelArchived(f.archID, true, "asker")
	require.NoError(t, err)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := f.defaultQuestionReq
			req.Options = append([]domain.PromptOption(nil), req.Options...)
			tc.mutate(&req)
			_, status, err := f.svc.Ask(f.authOf(tc.who), tc.who, req)
			require.Error(t, err)
			require.Equal(t, tc.status, status, err.Error())
		})
	}
}

func TestPrompt_ClientCannotSetReservedKeys(t *testing.T) {
	f := newPromptFixture(t)
	for _, key := range []string{"a2ui", "a2ui_prompt", "a2ui_answer"} {
		rec := f.doReq(f.asker, http.MethodPost, "/api/v1/channels/design/messages",
			`{"body":"fake","metadata":{"`+key+`":{"kind":"question","options":[{"id":"A","label":"x"}]}}}`)
		require.Equal(t, http.StatusBadRequest, rec.Code, key+": "+rec.Body.String())
	}
}

func TestPrompt_AnswerRefusals(t *testing.T) {
	f := newPromptFixture(t)
	forKaz := f.defaultQuestionReq
	forKaz.For = []string{"kazw"}
	q := f.ask(forKaz)
	open := f.ask(f.defaultQuestionReq)
	plain, _, err := f.store.SendMessage(f.chID, f.asker.ID, "not a question", nil, nil, nil)
	require.NoError(t, err)

	cases := []struct {
		name    string
		who     *domain.Identity
		msgID   int64
		choices []string
		other   *string
		status  int
		is      error
	}{
		{"not listed in for", f.bob, q.Id, []string{"A"}, nil, http.StatusForbidden, domain.ErrPromptNotForYou},
		{"agent with empty for", f.agent, open.Id, []string{"A"}, nil, http.StatusForbidden, domain.ErrPromptNotForYou},
		{"service with empty for", f.svcAcct, open.Id, []string{"A"}, nil, http.StatusForbidden, domain.ErrPromptNotForYou},
		{"unknown option", f.kaz, q.Id, []string{"Z"}, nil, http.StatusBadRequest, domain.ErrInvalidAnswer},
		{"two choices without multi", f.kaz, q.Id, []string{"A", "B"}, nil, http.StatusBadRequest, domain.ErrInvalidAnswer},
		{"free text without other", f.kaz, q.Id, nil, strp("somewhere else"), http.StatusBadRequest, domain.ErrInvalidAnswer},
		{"no choice", f.kaz, q.Id, nil, nil, http.StatusBadRequest, domain.ErrInvalidAnswer},
		{"not a question", f.kaz, plain, []string{"A"}, nil, http.StatusBadRequest, domain.ErrNotAPrompt},
		{"no channel access", f.outsider, q.Id, []string{"A"}, nil, http.StatusForbidden, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, status, err := f.answer(tc.who, tc.msgID, tc.choices, tc.other)
			require.Error(t, err)
			require.Equal(t, tc.status, status, err.Error())
			if tc.is != nil {
				require.ErrorIs(t, err, tc.is)
			}
		})
	}

	// Nothing was stored by the refusals.
	rs, err := f.store.ListPromptResponses(q.Id)
	require.NoError(t, err)
	require.Empty(t, rs)
}

func TestPrompt_AnswerNoSendPermission(t *testing.T) {
	f := newPromptFixture(t)
	q := f.ask(f.defaultQuestionReq)
	require.NoError(t, f.store.CreateRole("mute"))
	require.NoError(t, f.store.GrantPermission("mute", "history"))
	require.NoError(t, f.store.SetUserRole("kazw", "mute"))
	_, status, err := f.answer(f.kaz, q.Id, []string{"A"}, nil)
	require.Error(t, err)
	require.Equal(t, http.StatusForbidden, status)
}

func TestPrompt_AnswerArchived(t *testing.T) {
	f := newPromptFixture(t)
	req := f.defaultQuestionReq
	req.Channel = "old"
	q := f.ask(req)
	_, err := f.store.SetChannelArchived(f.archID, true, "asker")
	require.NoError(t, err)
	_, status, err := f.answer(f.kaz, q.Id, []string{"A"}, nil)
	require.ErrorIs(t, err, domain.ErrChannelArchived)
	require.Equal(t, http.StatusConflict, status)
}

func TestPrompt_AnswerPostsMessageMentioningAsker(t *testing.T) {
	f := newPromptFixture(t)
	q := f.ask(f.defaultQuestionReq)
	sub := f.hub.bus.Subscribe(domain.EventMessageNew, domain.EventPromptResponded)
	defer sub.Close()

	res, status, err := f.answer(f.kaz, q.Id, []string{"b"}, nil)
	require.NoError(t, err, "status %d", status)
	require.Equal(t, "B - Inside a + menu", res.Summary)
	require.Equal(t, []string{"B"}, res.Response.Choices)
	require.Equal(t, "kazw", res.Response.Responder)
	require.NotNil(t, res.Response.ReplySeq)

	var gotMsg *domain.MessageEvent
	var gotResp *domain.PromptRespondedEvent
	timeout := time.After(2 * time.Second)
	for gotMsg == nil || gotResp == nil {
		select {
		case ev := <-sub.Events():
			switch p := ev.Payload.(type) {
			case domain.MessageEvent:
				gotMsg = &p
			case domain.PromptRespondedEvent:
				gotResp = &p
			}
		case <-timeout:
			t.Fatal("events not published")
		}
	}
	// The asker's watch wakes on the mention, even at mentions level.
	want := "@asker Answer to #design#" + strconv.FormatInt(q.Seq, 10) + ": B - Inside a + menu"
	require.Equal(t, want, gotMsg.Body)
	require.Contains(t, gotMsg.MentionIdentityIDs, f.asker.ID)
	require.Nil(t, gotMsg.ThreadID)
	require.Equal(t, q.Id, gotResp.MessageID)

	// The asker's unread mentions include the answer.
	unread, err := f.store.GetUnreadMessages(f.asker.ID, &f.chID, true, nil)
	require.NoError(t, err)
	require.NotEmpty(t, unread)
	require.Equal(t, want, unread[len(unread)-1].Body)

	// Answered: a second answer is a conflict.
	_, status, err = f.answer(f.bob, q.Id, []string{"A"}, nil)
	require.ErrorIs(t, err, domain.ErrPromptAnswered)
	require.Equal(t, http.StatusConflict, status)
}

func TestPrompt_MultiAndOther(t *testing.T) {
	f := newPromptFixture(t)
	req := f.defaultQuestionReq
	req.Multi = true
	req.Other = true
	q := f.ask(req)
	res, _, err := f.answer(f.kaz, q.Id, []string{"A", "C"}, strp("  and a menu  "))
	require.NoError(t, err)
	require.Equal(t, "A - Beside Send, C - Only while typing, Other - and a menu", res.Summary)
	require.Equal(t, "and a menu", *res.Response.OtherText)
}

func TestPrompt_ConcurrentAnswersOneWins(t *testing.T) {
	f := newPromptFixture(t)
	q := f.ask(f.defaultQuestionReq)
	people := []*domain.Identity{f.kaz, f.bob}
	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := range errs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, _, errs[i] = f.answer(people[i%2], q.Id, []string{"A"}, nil)
		}(i)
	}
	wg.Wait()
	ok := 0
	for _, err := range errs {
		if err == nil {
			ok++
			continue
		}
		require.True(t, errors.Is(err, domain.ErrPromptAnswered), err.Error())
	}
	require.Equal(t, 1, ok)
	rs, err := f.store.ListPromptResponses(q.Id)
	require.NoError(t, err)
	require.Len(t, rs, 1)
	// Exactly one answer message was posted.
	msgs, err := f.store.GetMessages(f.chID, nil, nil, 50, nil)
	require.NoError(t, err)
	answers := 0
	for _, m := range msgs {
		if strings.Contains(m.Body, "Answer to #design#") {
			answers++
		}
	}
	require.Equal(t, 1, answers)
}

func TestPrompt_REST_HistoryAfterAnswer(t *testing.T) {
	f := newPromptFixture(t)
	rec := f.doReq(f.asker, http.MethodPost, "/api/v1/channels/design/ask",
		`{"question":"Pick one","options":[{"label":"Red"},{"label":"Blue"}],"for":["kazw"]}`)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	var asked sharkfinv1.AskQuestionResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &asked))

	path := "/api/v1/channels/design/messages/" + strconv.FormatInt(asked.Seq, 10) + "/a2ui-respond"
	rec = f.doReq(f.bob, http.MethodPost, path, `{"choices":["A"]}`)
	require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
	rec = f.doReq(f.kaz, http.MethodPost, path, `{"choices":["B"]}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	rec = f.doReq(f.kaz, http.MethodPost, "/api/v1/messages/"+strconv.FormatInt(asked.Id, 10)+"/a2ui-respond", `{"choices":["A"]}`)
	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())

	rec = f.doReq(f.kaz, http.MethodGet, "/api/v1/channels/design/messages", "")
	require.Equal(t, http.StatusOK, rec.Code)
	var msgs []struct {
		ID              int64                   `json:"id"`
		Body            string                  `json:"body"`
		PromptResponses []domain.PromptResponse `json:"prompt_responses"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &msgs))
	var found bool
	for _, m := range msgs {
		if m.ID == asked.Id {
			found = true
			require.Len(t, m.PromptResponses, 1)
			require.Equal(t, []string{"B"}, m.PromptResponses[0].Choices)
			require.Equal(t, "kazw", m.PromptResponses[0].Responder)
		}
	}
	require.True(t, found)
}

func TestPrompt_PicturesLinkToOptions(t *testing.T) {
	f := newPromptFixture(t)
	f.svc.mediaEnabled = true
	ids := []string{media.NewAttachmentID(), media.NewAttachmentID()}
	w, h := 10, 10
	for _, id := range ids {
		require.NoError(t, f.store.CreateAttachment(&domain.Attachment{
			ID: id, UploaderIdentityID: f.asker.ID, ChannelID: f.chID, Backend: "fs",
			ObjectKey: "media/" + id, Filename: id + ".png", ContentType: "image/png",
			SizeBytes: 1, SHA256: "x", Width: &w, Height: &h, CreatedAt: time.Now(),
		}))
	}
	req := f.defaultQuestionReq
	req.Options = []domain.PromptOption{{ID: "A", Label: "one", Image: ids[0]}, {ID: "B", Label: "two", Image: ids[1]}}
	req.AttachmentIDs = ids
	q := f.ask(req)
	msg, err := f.store.GetMessageByID(q.Id)
	require.NoError(t, err)
	require.Len(t, msg.Attachments, 2)
	p, ok := domain.ParsePrompt(msg.Metadata)
	require.True(t, ok)
	require.Equal(t, ids[0], p.Options[0].Image)
	require.Equal(t, ids[1], p.Options[1].Image)
	require.Contains(t, msg.Body, "- A: one (picture)")
}

func (f *promptFixture) attachments(t *testing.T, kinds ...string) []string {
	t.Helper()
	f.svc.mediaEnabled = true
	ids := make([]string, len(kinds))
	for i, ct := range kinds {
		ids[i] = media.NewAttachmentID()
		ext := ".png"
		if strings.HasPrefix(ct, "video/") {
			ext = ".mp4"
		}
		w, h := 16, 9
		require.NoError(t, f.store.CreateAttachment(&domain.Attachment{
			ID: ids[i], UploaderIdentityID: f.asker.ID, ChannelID: f.chID, Backend: "fs",
			ObjectKey: "media/" + ids[i], Filename: ids[i] + ext, ContentType: ct,
			SizeBytes: 1, SHA256: "x", Width: &w, Height: &h, CreatedAt: time.Now(),
		}))
	}
	return ids
}

func TestPrompt_SingleCutReviewWithPromptMedia(t *testing.T) {
	f := newPromptFixture(t)
	ids := f.attachments(t, "video/mp4")
	q := f.ask(askRequest{
		Channel: "design", Question: "Review this cut", For: []string{"kazw"},
		Options: []domain.PromptOption{{Label: "Approve"}}, Other: true, OtherLabel: "Notes",
		Media: ids[0], AttachmentIDs: ids,
	})
	msg, err := f.store.GetMessageByID(q.Id)
	require.NoError(t, err)
	require.Equal(t, "@kazw Review this cut (media)\n- A: Approve\n- Notes: free text answer", msg.Body)
	p, ok := domain.ParsePrompt(msg.Metadata)
	require.True(t, ok)
	require.Equal(t, ids[0], p.Media)
	require.Equal(t, "Notes", p.OtherLabel)
	require.Contains(t, *msg.Metadata, `"label":"Notes"`)

	res, status, err := f.answer(f.kaz, q.Id, nil, strp("tighten the intro"))
	require.NoError(t, err, "status %d", status)
	require.Equal(t, "Notes - tighten the intro", res.Summary)
}

func TestPrompt_OptionMediaAndRefusals(t *testing.T) {
	f := newPromptFixture(t)
	ids := f.attachments(t, "video/mp4", "image/png", "video/mp4")
	q := f.ask(askRequest{
		Channel: "design", Question: "Which cut?",
		Options:       []domain.PromptOption{{Label: "One", Media: ids[0]}, {Label: "Two", Image: ids[1]}},
		AttachmentIDs: ids[:2],
	})
	msg, err := f.store.GetMessageByID(q.Id)
	require.NoError(t, err)
	require.Contains(t, msg.Body, "- A: One (media)")
	require.Contains(t, msg.Body, "- B: Two (picture)")

	for name, req := range map[string]askRequest{
		"one option without other":  {Channel: "design", Question: "q", Options: []domain.PromptOption{{Label: "x"}}},
		"media not attached":        {Channel: "design", Question: "q", Options: []domain.PromptOption{{Label: "x"}, {Label: "y"}}, Media: ids[2], AttachmentIDs: ids[:1]},
		"image and media":           {Channel: "design", Question: "q", Options: []domain.PromptOption{{Label: "x", Image: ids[1], Media: ids[0]}, {Label: "y"}}, AttachmentIDs: ids[:2]},
		"other label without other": {Channel: "design", Question: "q", Options: []domain.PromptOption{{Label: "x"}, {Label: "y"}}, OtherLabel: "Notes"},
	} {
		_, status, err := f.svc.Ask(f.authOf(f.asker), f.asker, req)
		require.Error(t, err, name)
		require.Equal(t, http.StatusBadRequest, status, name)
	}
}

func TestPrompt_REST_MediaAndOtherLabel(t *testing.T) {
	f := newPromptFixture(t)
	ids := f.attachments(t, "video/mp4")
	rec := f.doReq(f.asker, http.MethodPost, "/api/v1/channels/design/ask",
		`{"question":"Review","options":[{"label":"Approve"}],"other":true,"other_label":"Notes","media":"`+ids[0]+`","attachment_ids":["`+ids[0]+`"]}`)
	// The REST fixture runs without a media backend.
	require.Equal(t, http.StatusServiceUnavailable, rec.Code, rec.Body.String())
	rec = f.doReq(f.asker, http.MethodPost, "/api/v1/channels/design/ask",
		`{"question":"Review","options":[{"label":"Approve"}],"other":true,"other_label":"Notes"}`)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	var asked sharkfinv1.AskQuestionResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &asked))
	require.Equal(t, "Notes", asked.Prompt.OtherLabel)
	require.Equal(t, "Review\n- A: Approve\n- Notes: free text answer", asked.Body)
}

func TestPrompt_MCPAskRequest(t *testing.T) {
	ask, errText := mcpAskRequest(map[string]any{
		"channel": "design", "question": "Which cut?", "options": []any{"A:One", "Two", "C:Three"},
		"other": true, "other_label": "Notes", "media": "att_p",
		"images": []any{"A=att_i"}, "option_media": []any{"b=att_v", "C=att_w"},
	})
	require.Empty(t, errText)
	require.Equal(t, "att_p", ask.Media)
	require.Equal(t, "Notes", ask.OtherLabel)
	require.Equal(t, "att_i", ask.Options[0].Image)
	require.Equal(t, "att_v", ask.Options[1].Media)
	require.Equal(t, "att_w", ask.Options[2].Media)

	_, errText = mcpAskRequest(map[string]any{"channel": "d", "question": "q", "options": []any{"A:x"}, "option_media": []any{"Z=att"}})
	require.Contains(t, errText, "unknown option")
	_, errText = mcpAskRequest(map[string]any{"channel": "d", "question": "q", "options": []any{"A:x"}, "option_media": []any{"att"}})
	require.Contains(t, errText, "ID=attachment_id")
}
