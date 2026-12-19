// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"net/http"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

func TestReplyTo_AnswerMentionsReplyToTargets(t *testing.T) {
	f := newPromptFixture(t)
	req := f.defaultQuestionReq
	req.ReplyTo = []string{"@bob", " other-agent", "BOB"}
	q := f.ask(req)
	msg, err := f.store.GetMessageByID(q.ID)
	require.NoError(t, err)
	require.Equal(t, []string{"bob", "other-agent"}, domain.ParseReplyTo(*msg.Metadata))
	_, ok := domain.ParsePrompt(msg.Metadata)
	require.True(t, ok, "reply_to must not clobber a2ui_prompt")

	res, status, err := f.answer(f.kaz, q.ID, []string{"A"}, nil)
	require.NoError(t, err, "status %d", status)
	reply, err := f.store.GetMessageByID(*res.Response.ReplyMessageID)
	require.NoError(t, err)
	require.Equal(t, "@bob @other-agent Answer to #design#"+strconv.FormatInt(q.Seq, 10)+": A - Beside Send", reply.Body)
	require.ElementsMatch(t, []string{"bob", "other-agent"}, reply.Mentions)
}

func TestReplyTo_AnswerWithoutReplyToMentionsAsker(t *testing.T) {
	f := newPromptFixture(t)
	q := f.ask(f.defaultQuestionReq)
	res, _, err := f.answer(f.kaz, q.ID, []string{"B"}, nil)
	require.NoError(t, err)
	reply, err := f.store.GetMessageByID(*res.Response.ReplyMessageID)
	require.NoError(t, err)
	require.Equal(t, "@asker Answer to #design#"+strconv.FormatInt(q.Seq, 10)+": B - Inside a + menu", reply.Body)
}

func TestReplyTo_ChecklistRepliesMentionTargets(t *testing.T) {
	f := newPromptFixture(t)
	q := f.ask(askRequest{
		Channel: "design", Question: "Release steps", Checklist: true, Other: true,
		Options: []domain.PromptOption{{ID: "A", Label: "Tag"}, {ID: "B", Label: "Deploy"}},
		ReplyTo: []string{"bob"},
	})
	seq := strconv.FormatInt(q.Seq, 10)

	res, status, err := f.toggle(t, f.kaz, q.ID, "A", true)
	require.NoError(t, err, "status %d", status)
	reply, err := f.store.GetMessageByID(res.ReplyID)
	require.NoError(t, err)
	require.Equal(t, "@bob Checked off [1/2] on #design#"+seq+": A - Tag", reply.Body)
	require.Equal(t, []string{"bob"}, reply.Mentions)

	note, _, err := f.answer(f.kaz, q.ID, nil, strp("slow build"))
	require.NoError(t, err)
	reply, err = f.store.GetMessageByID(note.NoteMessageID)
	require.NoError(t, err)
	require.Equal(t, "@bob Note on #design#"+seq+": slow build", reply.Body)

	res, _, err = f.toggle(t, f.kaz, q.ID, "B", true)
	require.NoError(t, err)
	reply, err = f.store.GetMessageByID(res.ReplyID)
	require.NoError(t, err)
	require.Equal(t, "@bob Completed checklist #design#"+seq+" (2/2): A - Tag, B - Deploy", reply.Body)
}

func TestReplyTo_AskRefusesInvalid(t *testing.T) {
	f := newPromptFixture(t)
	for _, body := range []string{
		`{"question":"q","options":[{"label":"x"},{"label":"y"}],"reply_to":["bad target"]}`,
		`{"question":"q","options":[{"label":"x"},{"label":"y"}],"reply_to":["a","b","c","d","e","f","g","h","i","j","k"]}`,
	} {
		rec := f.doReq(f.asker, http.MethodPost, "/api/v1/channels/design/ask", body)
		require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
		require.Contains(t, rec.Body.String(), "reply_to")
	}
}

func TestReplyTo_RESTSendStoresAndValidates(t *testing.T) {
	f := newPromptFixture(t)
	rec := f.doReq(f.asker, http.MethodPost, "/api/v1/channels/design/messages",
		`{"body":"ping","metadata":{"custom":1,"reply_to":["old"]},"reply_to":["@flow","kazw"]}`)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	var sent struct {
		ID int64 `json:"id"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &sent))
	msg, err := f.store.GetMessageByID(sent.ID)
	require.NoError(t, err)
	require.Equal(t, []string{"flow", "kazw"}, domain.ParseReplyTo(*msg.Metadata))
	require.Contains(t, *msg.Metadata, `"custom":1`)

	// metadata.reply_to alone is validated too.
	rec = f.doReq(f.asker, http.MethodPost, "/api/v1/channels/design/messages", `{"body":"x","metadata":{"reply_to":["a b"]}}`)
	require.Equal(t, http.StatusBadRequest, rec.Code)
	rec = f.doReq(f.asker, http.MethodPost, "/api/v1/channels/design/messages", `{"body":"x","reply_to":["\n"]}`)
	require.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestReplyTo_MCPAskRequest(t *testing.T) {
	ask, errText := mcpAskRequest(map[string]any{
		"channel": "design", "question": "q", "options": []any{"A:x", "B:y"}, "reply_to": []any{"flow", "@kazw"},
	})
	require.Empty(t, errText)
	require.Equal(t, []string{"flow", "@kazw"}, ask.ReplyTo)
}
