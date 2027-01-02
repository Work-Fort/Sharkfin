// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

const decisionAsk = `{"question":"Should every wrong field say what is wrong?","for":["kazw"],
	"options":[{"id":"A","label":"Approve","allow_note":true},{"id":"B","label":"Send back","requires_note":true}],
	"header":{"title":"Show what is wrong below each field","subtitle":"Workflows · Design review · wi_40069c56","icon":"workflow","action_label":"Open","action_url":"/forts/home/flow/items/wi_40069c56"},
	"steps":[{"label":"Drawing","state":"done"},{"label":"Your decision","state":"current"},{"label":"Build","state":"upcoming"}]%s}`

const movedOutcome = `{"verb":"approved","detail":"The work moved to Build.","steps":[{"label":"Your decision","state":"done"},{"label":"Build","state":"current"}]}`

func newDecisionFixture(t *testing.T) *promptFixture {
	t.Helper()
	f := newPromptFixture(t)
	f.routeResolve(t)
	rest := NewRESTHandler(f.store, f.hub, nil)
	f.mux.HandleFunc("POST /api/v1/channels/{channel}/ask", rest.handleAsk)
	f.mux.HandleFunc("GET /api/v1/channels/{channel}/messages", rest.handleListMessages)
	f.mux.HandleFunc("POST /api/v1/messages/{id}/a2ui-outcome", rest.handleUpdatePromptOutcome)
	return f
}

func (f *promptFixture) askDecision(t *testing.T) int64 {
	t.Helper()
	rec := f.doReq(f.asker, http.MethodPost, "/api/v1/channels/design/ask", fmt.Sprintf(decisionAsk, ""))
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	var out struct {
		ID int64 `json:"id"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
	return out.ID
}

func (f *promptFixture) viewer(t *testing.T, who *domain.Identity) *WSClient {
	t.Helper()
	c := &WSClient{username: who.Username, identityID: who.ID, identityType: who.Type, authIdentity: f.authOf(who), send: make(chan []byte, 64), hub: f.hub}
	f.hub.Register(c)
	t.Cleanup(func() { f.hub.Unregister(c) })
	return c
}

// frames returns the data of the events of one type a viewer got so far.
func frames(t *testing.T, c *WSClient, event string) []json.RawMessage {
	t.Helper()
	var out []json.RawMessage
	for len(c.send) > 0 {
		var env struct {
			Type string          `json:"type"`
			D    json.RawMessage `json:"d"`
		}
		require.NoError(t, json.Unmarshal(<-c.send, &env))
		if env.Type == event {
			out = append(out, env.D)
		}
	}
	return out
}

func outcomePath(id int64) string { return fmt.Sprintf("/api/v1/messages/%d/a2ui-outcome", id) }

func (f *promptFixture) stored(t *testing.T, id int64) domain.PromptResponse {
	t.Helper()
	rs, err := f.store.ListPromptResponses(id)
	require.NoError(t, err)
	require.Len(t, rs, 1)
	return rs[0]
}

func TestDecisionCardPromptAndNoteRules(t *testing.T) {
	t.Run("ask refusals", func(t *testing.T) {
		f := newDecisionFixture(t)
		long := strings.Repeat("x", 501)
		header := func(extra string) string { return `"header":{"title":"T"` + extra + `}` }
		for name, part := range map[string]string{
			"no title":              `"header":{"subtitle":"S"}`,
			"long title":            `"header":{"title":"` + long + `"}`,
			"title of two lines":    `"header":{"title":"a\nb"}`,
			"long subtitle":         header(`,"subtitle":"` + long + `"`),
			"unknown icon":          header(`,"icon":"https://x.example/i.png"`),
			"javascript":            header(`,"action_url":"javascript:alert(1)"`),
			"http":                  header(`,"action_url":"http://x.example/"`),
			"protocol relative":     header(`,"action_url":"//x.example/"`),
			"backslash":             header(`,"action_url":"/\\x.example/"`),
			"tab":                   header(`,"action_url":"/\t/x.example/"`),
			"relative":              header(`,"action_url":"items/1"`),
			"user info":             header(`,"action_url":"https://fort@x.example/"`),
			"no host":               header(`,"action_url":"https:///x"`),
			"label without url":     header(`,"action_label":"Open"`),
			"unknown state":         `"steps":[{"label":"Build","state":"active"}]`,
			"step without label":    `"steps":[{"label":" ","state":"done"}]`,
			"long step":             `"steps":[{"label":"` + long + `","state":"done"}]`,
			"too many steps":        `"steps":[` + strings.TrimSuffix(strings.Repeat(`{"label":"s","state":"done"},`, 11), ",") + `]`,
			"checklist with header": `"checklist":true,` + header(""),
			"checklist with steps":  `"checklist":true,"steps":[{"label":"s","state":"done"}]`,
		} {
			rec := f.doReq(f.asker, http.MethodPost, "/api/v1/channels/design/ask", `{"question":"Q","options":[{"label":"Yes"},{"label":"No"}],`+part+`}`)
			require.Equal(t, http.StatusBadRequest, rec.Code, "%s: %s", name, rec.Body)
		}
		rec := f.doReq(f.asker, http.MethodPost, "/api/v1/channels/design/ask", `{"question":"Q","checklist":true,"options":[{"label":"Yes","allow_note":true}]}`)
		require.Equal(t, http.StatusBadRequest, rec.Code, "checklist item with note")
		rec = f.doReq(f.asker, http.MethodPost, "/api/v1/channels/design/ask", `{"question":"Q","options":[{"label":"Yes"},{"label":"No"}],"header":{"title":"T","action_url":"https://x.example/a?b=c#d"}}`)
		require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
		require.Contains(t, rec.Body.String(), `"action_label":"Open"`)
	})

	t.Run("stored prompt", func(t *testing.T) {
		f := newDecisionFixture(t)
		msg, err := f.store.GetMessageByID(f.askDecision(t))
		require.NoError(t, err)
		p, ok := domain.ParsePrompt(msg.Metadata)
		require.True(t, ok)
		require.Equal(t, "workflow", p.Header.Icon)
		require.Equal(t, "/forts/home/flow/items/wi_40069c56", p.Header.ActionURL)
		require.Len(t, p.Steps, 3)
		require.True(t, p.Options[1].AllowNote, "requires_note implies allow_note")
		require.Contains(t, msg.Body, "- B: Send back (needs a note)")
	})

	t.Run("answers", func(t *testing.T) {
		f := newDecisionFixture(t)
		long := strings.Repeat("x", domain.MaxPromptOtherLen+1)
		plain := f.ask(f.defaultQuestionReq)
		withOther := f.defaultQuestionReq
		withOther.Other = true
		withOther.Options = []domain.PromptOption{{ID: "A", Label: "Approve", AllowNote: true}, {ID: "B", Label: "No"}}
		legacy := f.ask(withOther)
		card := f.askDecision(t)
		for name, c := range map[string]struct {
			id   int64
			body string
		}{
			"required note left out (older client)": {card, `{"choices":["B"]}`},
			"required note blank":                   {card, `{"choices":["B"],"note":" \n "}`},
			"required note as other_text":           {card, `{"choices":["B"],"other_text":"why"}`},
			"choice with other_text":                {card, `{"choices":["A"],"other_text":"Looks good"}`},
			"note without a choice":                 {card, `{"note":"Looks good"}`},
			"note too long":                         {card, `{"choices":["A"],"note":"` + long + `"}`},
			"note on a plain question":              {plain.Id, `{"choices":["A"],"note":"x"}`},
			"legacy Approve with other_text":        {legacy.Id, `{"choices":["A"],"other_text":"but change this"}`},
			"note with only other_text":             {legacy.Id, `{"other_text":"x","note":"y"}`},
			"note on an option that takes none":     {legacy.Id, `{"choices":["B"],"note":"y"}`},
		} {
			rec := f.doReq(f.kaz, http.MethodPost, answerPath(c.id), c.body)
			require.Equal(t, http.StatusBadRequest, rec.Code, "%s: %s", name, rec.Body)
			rs, err := f.store.ListPromptResponses(c.id)
			require.NoError(t, err)
			require.Empty(t, rs, name)
		}
		// The refusals used up nothing, and who may answer stays as it was.
		rec := f.doReq(f.bob, http.MethodPost, answerPath(card), `{"choices":["A"]}`)
		require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
		rec = f.doReq(f.kaz, http.MethodPost, answerPath(card), `{"choices":["B"],"note":" Name the field.\nAnd the rule. "}`)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		got := f.stored(t, card)
		require.Equal(t, "Name the field.\nAnd the rule.", got.Note)
		require.Nil(t, got.OtherText)
		question, err := f.store.GetMessageByID(card)
		require.NoError(t, err)
		reply, err := f.store.GetMessageByID(*got.ReplyMessageID)
		require.NoError(t, err)
		require.Contains(t, reply.Body, " Answer to #design#"+strconv.FormatInt(question.Seq, 10)+": Send back: Name the field.\nAnd the rule.")
		require.Contains(t, *reply.Metadata, `"note":"Name the field.\nAnd the rule."`)

		for body, text := range map[string]string{
			`{"choices":["A"]}`:                     ": Approve",
			`{"choices":["A"],"note":"Looks good"}`: ": Approve, with a note: Looks good",
		} {
			id := f.askDecision(t)
			rec = f.doReq(f.kaz, http.MethodPost, answerPath(id), body)
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			reply, err := f.store.GetMessageByID(*f.stored(t, id).ReplyMessageID)
			require.NoError(t, err)
			require.True(t, strings.HasSuffix(reply.Body, text), reply.Body)
		}

		// Without a header or steps the text stays as it was.
		rec = f.doReq(f.kaz, http.MethodPost, answerPath(legacy.Id), `{"choices":["A"],"note":"Nice"}`)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		reply, err = f.store.GetMessageByID(*f.stored(t, legacy.Id).ReplyMessageID)
		require.NoError(t, err)
		require.Contains(t, reply.Body, ": A - Approve. Note: Nice")
	})

	t.Run("note reaches webhooks", func(t *testing.T) {
		ev := domain.PromptRespondedEvent{MessageID: 1, Response: domain.PromptResponse{ID: 7, Choices: []string{"A"}, Note: "Looks good"}}
		r, err := buildA2UIResponded(ev, a2uiRespondedInput{})
		require.NoError(t, err)
		require.Equal(t, "Looks good", r.GetNote())
		require.EqualValues(t, 7, r.GetResponseId())
		require.Nil(t, r.OtherText)

		f, flow, hook := newServiceAskerFixture(t)
		res, _, err := f.svc.Ask(f.authOf(flow), flow, askRequest{Channel: "design", Question: "Q", For: []string{"kazw"},
			Options: []domain.PromptOption{{Label: "Approve", AllowNote: true}, {Label: "Send back", RequiresNote: true}}})
		require.NoError(t, err)
		_, _, err = f.svc.Answer(f.authOf(f.kaz), f.kaz, answerRequest{MessageID: res.Id, Choices: []string{"B"}, Note: "why"})
		require.NoError(t, err)
		require.Eventually(t, func() bool { return len(hook.events("a2ui.responded")) == 1 }, 2*time.Second, 5*time.Millisecond)
		got := hook.events("a2ui.responded")[0]
		require.JSONEq(t, `"why"`, string(got["note"]))
		require.JSONEq(t, strconv.FormatInt(f.stored(t, res.Id).ID, 10), string(got["response_id"]))
		require.NotContains(t, got, "other_text")
	})
}

func TestDecisionCardBidirectionalOutcome(t *testing.T) {
	t.Run("resolved elsewhere", func(t *testing.T) {
		f := newDecisionFixture(t)
		id := f.askDecision(t)
		bob := f.viewer(t, f.bob)
		for _, body := range []string{
			`{"resolved_by":"kazw","choices":["A"],"outcome":{}}`,
			`{"resolved_by":"kazw","choices":["A"],"outcome":{"verb":"approved","steps":[{"label":"Build","state":"moved"}]}}`,
			`{"resolved_by":"kazw","choices":["A"],"outcome":{"verb":"a\nb"}}`,
			`{"resolved_by":"kazw","summary":"ok","note":"no choice"}`,
		} {
			rec := f.doReq(f.asker, http.MethodPost, resolvePath(id), body)
			require.Equal(t, http.StatusBadRequest, rec.Code, "%s: %s", body, rec.Body)
		}
		rec := f.doReq(f.asker, http.MethodPost, resolvePath(id), `{"resolved_by":"kazw","choices":["A"],"source":"flow","note":"Nice","outcome":`+movedOutcome+`}`)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		got := f.stored(t, id)
		require.Equal(t, "Nice", got.Note)
		require.Equal(t, "approved", got.Outcome.Verb)
		require.Len(t, got.Outcome.Steps, 2)
		events := frames(t, bob, "a2ui.responded")
		require.Len(t, events, 1)
		require.Contains(t, string(events[0]), `"detail":"The work moved to Build."`)
	})

	t.Run("answered in chat", func(t *testing.T) {
		f := newDecisionFixture(t)
		id := f.askDecision(t)
		update := func(who *domain.Identity, body string) (int, string) {
			rec := f.doReq(who, http.MethodPost, outcomePath(id), body)
			return rec.Code, rec.Body.String()
		}
		code, body := update(f.asker, `{"outcome":`+movedOutcome+`}`)
		require.Equal(t, http.StatusConflict, code, body)

		rec := f.doReq(f.kaz, http.MethodPost, answerPath(id), `{"choices":["A"],"note":"Nice"}`)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		before := f.stored(t, id)
		require.Nil(t, before.Outcome)
		require.NotZero(t, before.ID)

		// Resolvers may resolve, but only the asker says what an answer led to.
		f.withPolicy(t, `{"groups":{"human":["kazw","bob","outsider"],"agent":["asker","bot","other-agent"]},
			"prompts":{"resolvers":["bot"]},"channels":[{"channel":"*","read":["*"],"write":["*"]}]}`)
		f.routeResolve(t)
		rest := NewRESTHandler(f.store, f.hub, nil)
		rest.SetPolicy(f.svc.policy)
		f.mux.HandleFunc("POST /api/v1/messages/{id}/a2ui-outcome", rest.handleUpdatePromptOutcome)
		for _, who := range []*domain.Identity{f.kaz, f.bob, f.svcAcct, f.agent} {
			code, body = update(who, `{"outcome":`+movedOutcome+`}`)
			require.Equal(t, http.StatusForbidden, code, "%s: %s", who.Username, body)
		}
		for _, bad := range []string{`{}`, `{"outcome":{}}`, `{"outcome":{"verb":"x","steps":[{"label":"a","state":"b"}]}}`} {
			code, body = update(f.asker, bad)
			require.Equal(t, http.StatusBadRequest, code, "%s: %s", bad, body)
		}
		code, body = update(f.asker, fmt.Sprintf(`{"response_id":%d,"outcome":%s}`, before.ID+1, movedOutcome))
		require.Equal(t, http.StatusConflict, code, body)
		require.Nil(t, f.stored(t, id).Outcome)

		kaz, outsider := f.viewer(t, f.kaz), f.viewer(t, f.outsider)
		sub := f.hub.bus.Subscribe(domain.EventPromptResponded, domain.EventMessageNew, domain.EventPromptOutcome)
		defer sub.Close()
		messages, err := f.store.GetMessages(f.chID, nil, nil, 50, nil)
		require.NoError(t, err)

		request := fmt.Sprintf(`{"response_id":%d,"outcome":%s}`, before.ID, movedOutcome)
		code, first := update(f.asker, request)
		require.Equal(t, http.StatusOK, code, first)
		code, second := update(f.asker, request)
		require.Equal(t, http.StatusOK, code, second)
		require.JSONEq(t, first, second)

		after := f.stored(t, id)
		require.Equal(t, "approved", after.Outcome.Verb)
		after.Outcome = nil
		require.Equal(t, before, after, "the answer itself stays")

		events := frames(t, kaz, "a2ui.outcome_updated")
		require.Len(t, events, 1, "the repeated request sends nothing")
		require.Contains(t, string(events[0]), `"note":"Nice"`)
		require.Contains(t, string(events[0]), `"verb":"approved"`)
		require.Len(t, frames(t, outsider, "a2ui.outcome_updated"), 1, "a public channel's readers get it")
		later, err := f.store.GetMessages(f.chID, nil, nil, 50, nil)
		require.NoError(t, err)
		require.Len(t, later, len(messages))
		select {
		case ev := <-sub.Events():
			t.Fatalf("published %s", ev.Type)
		case <-time.After(50 * time.Millisecond):
		}
	})

	t.Run("private channel", func(t *testing.T) {
		f := newDecisionFixture(t)
		req := f.defaultQuestionReq
		req.Channel = "secret"
		q := f.ask(req)
		_, _, err := f.answer(f.kaz, q.Id, []string{"A"}, nil)
		require.NoError(t, err)
		bob, outsider := f.viewer(t, f.bob), f.viewer(t, f.outsider)
		rec := f.doReq(f.asker, http.MethodPost, outcomePath(q.Id), `{"outcome":{"verb":"approved"}}`)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		require.Len(t, frames(t, bob, "a2ui.outcome_updated"), 1)
		require.Empty(t, frames(t, outsider, "a2ui.outcome_updated"))
	})

	t.Run("withdrawn", func(t *testing.T) {
		f := newDecisionFixture(t)
		id := f.askDecision(t)
		rec := f.doReq(f.asker, http.MethodPost, resolvePath(id), `{"withdrawn":true}`)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		rec = f.doReq(f.asker, http.MethodPost, outcomePath(id), `{"outcome":{"verb":"approved"}}`)
		require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
	})
}

// A decision from the question to what it led to, as people and agents read it.
func TestDecisionCardJourney(t *testing.T) {
	f := newDecisionFixture(t)
	pictures := f.attachments(t, "image/png", "image/png", "image/png")
	history := func() string {
		rec := f.doReq(f.bob, http.MethodGet, "/api/v1/channels/design/messages", "")
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		return rec.Body.String()
	}
	// The eligible agent answers as a person does; one that is not named may not.
	for _, decider := range []*domain.Identity{f.kaz, f.agent} {
		req := askRequest{
			Channel: "design", Question: "Right?", For: []string{decider.Username}, AttachmentIDs: pictures,
			Options: []domain.PromptOption{{ID: "A", Label: "Approve", AllowNote: true}, {ID: "B", Label: "Send back", RequiresNote: true}},
			Header:  &domain.PromptHeader{Title: "Work", Icon: "workflow"},
			Steps:   []domain.PromptStep{{Label: "Decision", State: "current"}, {Label: "Build", State: "upcoming"}},
		}
		q := f.ask(req)
		if pictures != nil {
			msg, err := f.store.GetMessageByID(q.Id)
			require.NoError(t, err)
			require.Len(t, msg.Attachments, 3, "the gallery is the message's pictures")
			pictures = nil
		}
		for _, who := range []*domain.Identity{f.bob, f.svcAcct} {
			rec := f.doReq(who, http.MethodPost, answerPath(q.Id), `{"choices":["A"]}`)
			require.Equal(t, http.StatusForbidden, rec.Code, who.Username)
		}
		rec := f.doReq(decider, http.MethodPost, answerPath(q.Id), `{"choices":["A"],"note":"Nice"}`)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		rec = f.doReq(f.asker, http.MethodPost, resolvePath(q.Id), `{"resolved_by":"bob","choices":["B"]}`)
		require.Equal(t, http.StatusConflict, rec.Code, "answered once")
		rec = f.doReq(f.asker, http.MethodPost, outcomePath(q.Id), `{"outcome":`+movedOutcome+`}`)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		got := f.stored(t, q.Id)
		require.Equal(t, decider.Username, got.Responder)
		require.Equal(t, []string{"A"}, got.Choices)
	}
	h := history()
	require.Equal(t, 2, strings.Count(h, `"detail":"The work moved to Build."`), h)
	require.Contains(t, h, `\"title\":\"Work\"`, "the original question stays with its answer")
}
