// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"errors"
	"net/http"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// failingHandles makes the handle lookup fail while everything else works.
type failingHandles struct{ domain.Store }

func (failingHandles) ListHeldHandles(string) ([]string, error) { return nil, errors.New("boom") }

var sendSeq int

func replyToOf(m *string) []string { return domain.ParseReplyToPtr(m) }

// sendAs sends body on every path as alice, returning the stored reply_to per path.
func sendAll(t *testing.T, e *metadataEnv, channel string, extra map[string]any) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	sendSeq++
	tag := strconv.Itoa(sendSeq)
	for _, p := range []string{"REST", "WS", "MCP"} {
		body := "msg " + tag + " via " + p
		switch p {
		case "REST":
			payload := `{"body":"` + body + `"`
			if v, ok := extra["reply_to"]; ok {
				payload += `,"reply_to":["` + v.(string) + `"]`
			}
			if v, ok := extra["metadata"]; ok {
				payload += `,"metadata":` + v.(string)
			}
			rec := e.http(http.MethodPost, "/api/v1/channels/"+channel+"/messages", payload+"}")
			require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
		case "WS":
			d := map[string]any{"channel": channel, "body": body}
			if v, ok := extra["reply_to"]; ok {
				d["reply_to"] = []string{v.(string)}
			}
			if v, ok := extra["metadata"]; ok {
				d["metadata"] = v
			}
			require.True(t, *e.ws("send_message", d).OK)
		case "MCP":
			d := map[string]any{"channel": channel, "message": body}
			if v, ok := extra["reply_to"]; ok {
				d["reply_to"] = []any{v}
			}
			if v, ok := extra["metadata"]; ok {
				d["metadata"] = v
			}
			text, isErr := e.mcpCall(e.mcp.handleSendMessage, d)
			require.False(t, isErr, text)
		}
	}
	ch, err := e.store.GetChannelByName(channel)
	require.NoError(t, err)
	msgs, err := e.store.GetMessages(ch.ID, nil, nil, 100, nil)
	require.NoError(t, err)
	for _, m := range msgs {
		for _, p := range []string{"REST", "WS", "MCP"} {
			if m.Body == "msg "+tag+" via "+p {
				out[p] = replyToOf(m.Metadata)
				if extra["metadata"] != nil {
					require.Contains(t, *m.Metadata, `"keep"`, p)
				}
			}
		}
	}
	return out
}

func TestReplyToHandle_SendHolderGetsHandle(t *testing.T) {
	e := newMetadataEnv(t)
	require.NoError(t, e.store.SetUserType("alice", "agent"))
	alice, err := e.store.GetIdentityByUsername("alice")
	require.NoError(t, err)

	// No handle yet: none.
	for p, got := range sendAll(t, e, "dev", nil) {
		require.Empty(t, got, p)
	}

	// Several handles: the one named like the channel wins, else first by name.
	for _, h := range []string{"zulu", "bravo"} {
		_, _, err = e.store.ClaimHandle(h, alice.ID)
		require.NoError(t, err)
	}
	require.True(t, *e.ws("channel_create", map[string]any{"name": "zulu", "public": true}).OK)
	for p, got := range sendAll(t, e, "dev", map[string]any{"metadata": `{"keep":1}`}) {
		require.Equal(t, []string{"bravo"}, got, p)
	}
	for p, got := range sendAll(t, e, "zulu", nil) {
		require.Equal(t, []string{"zulu"}, got, p)
	}
	// An explicit reply_to wins, including the sender's own username.
	for p, got := range sendAll(t, e, "dev", map[string]any{"reply_to": "alice"}) {
		require.Equal(t, []string{"alice"}, got, p)
	}
	for p, got := range sendAll(t, e, "dev", map[string]any{"metadata": `{"keep":1,"reply_to":["bob"]}`}) {
		require.Equal(t, []string{"bob"}, got, p)
	}

	// Released: none, and stored messages are not rewritten.
	_, err = e.store.ReleaseHandle("bravo")
	require.NoError(t, err)
	_, err = e.store.ReleaseHandle("zulu")
	require.NoError(t, err)
	for p, got := range sendAll(t, e, "dev", nil) {
		require.Empty(t, got, p)
	}

	// Not for people.
	require.NoError(t, e.store.SetUserType("alice", "user"))
	_, _, err = e.store.ClaimHandle("bravo", alice.ID)
	require.NoError(t, err)
	for p, got := range sendAll(t, e, "dev", nil) {
		require.Empty(t, got, p)
	}
}

func TestReplyToHandle_DMGetsNone(t *testing.T) {
	e := newMetadataEnv(t)
	require.NoError(t, e.store.SetUserType("alice", "agent"))
	alice, _ := e.store.GetIdentityByUsername("alice")
	bob, err := e.store.UpsertIdentity("uuid-bob", "bob", "bob", "user", "user")
	require.NoError(t, err)
	_, _, err = e.store.ClaimHandle("lead", alice.ID)
	require.NoError(t, err)
	dmName, _, err := e.store.OpenDM(alice.ID, bob.ID, "bob")
	require.NoError(t, err)
	ch, err := e.store.GetChannelByName(dmName)
	require.NoError(t, err)
	for p, got := range sendAll(t, e, ch.Name, nil) {
		require.Empty(t, got, p)
	}
}

func TestReplyToHandle_LookupFailureStillSends(t *testing.T) {
	f := newPromptFixture(t)
	_, _, err := f.store.ClaimHandle("lead", f.asker.ID)
	require.NoError(t, err)
	rest := NewRESTHandler(failingHandles{f.store}, f.hub, nil)
	f.mux = http.NewServeMux()
	f.mux.HandleFunc("POST /api/v1/channels/{channel}/messages", rest.handleSendMessage)
	rec := f.doReq(f.asker, http.MethodPost, "/api/v1/channels/design/messages", `{"body":"hi","metadata":{"keep":1}}`)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
}

func TestReplyToHandle_NonAgentsGetNone(t *testing.T) {
	f := newPromptFixture(t)
	for _, who := range []*domain.Identity{f.kaz, f.svcAcct} {
		_, _, err := f.store.ClaimHandle("h-"+who.Username, who.ID)
		require.NoError(t, err)
		rec := f.doReq(who, http.MethodPost, "/api/v1/channels/design/messages", `{"body":"hi from `+who.Username+`"}`)
		require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	}
	msgs, err := f.store.GetMessages(f.chID, nil, nil, 10, nil)
	require.NoError(t, err)
	for _, m := range msgs {
		require.Empty(t, replyToOf(m.Metadata), m.Body)
	}
}

func TestReplyToHandle_AskAnswerTickNoteAndHandoff(t *testing.T) {
	f := newPromptFixture(t)
	_, _, err := f.store.ClaimHandle("sharkfin", f.asker.ID)
	require.NoError(t, err)

	q := f.ask(f.defaultQuestionReq)
	msg, err := f.store.GetMessageByID(q.ID)
	require.NoError(t, err)
	require.Equal(t, []string{"sharkfin"}, replyToOf(msg.Metadata))
	_, ok := domain.ParsePrompt(msg.Metadata)
	require.True(t, ok)

	// Explicit reply_to opts out.
	req := f.defaultQuestionReq
	req.ReplyTo = []string{"asker"}
	q2 := f.ask(req)
	msg2, _ := f.store.GetMessageByID(q2.ID)
	require.Equal(t, []string{"asker"}, replyToOf(msg2.Metadata))

	res, _, err := f.answer(f.kaz, q.ID, []string{"A"}, nil)
	require.NoError(t, err)
	reply, err := f.store.GetMessageByID(*res.Response.ReplyMessageID)
	require.NoError(t, err)
	require.Equal(t, "@sharkfin Answer to #design#"+strconv.FormatInt(q.Seq, 10)+": A - Beside Send", reply.Body)
	require.Equal(t, []string{"asker"}, reply.Mentions, "the handle expands to its holder")

	// Checklist: tick and note start with the handle; after a handoff the new holder is notified.
	cl := f.ask(askRequest{
		Channel: "design", Question: "Steps", Checklist: true, Other: true,
		Options: []domain.PromptOption{{ID: "A", Label: "Tag"}, {ID: "B", Label: "Deploy"}},
	})
	seq := strconv.FormatInt(cl.Seq, 10)
	tick, _, err := f.toggle(t, f.kaz, cl.ID, "A", true)
	require.NoError(t, err)
	reply, _ = f.store.GetMessageByID(tick.ReplyID)
	require.Equal(t, "@sharkfin Checked off [1/2] on #design#"+seq+": A - Tag", reply.Body)

	_, _, err = f.store.ClaimHandle("sharkfin", f.agent.ID) // handoff
	require.NoError(t, err)
	note, _, err := f.answer(f.kaz, cl.ID, nil, strp("slow"))
	require.NoError(t, err)
	reply, _ = f.store.GetMessageByID(note.NoteMessageID)
	require.Equal(t, "@sharkfin Note on #design#"+seq+": slow", reply.Body)
	require.Equal(t, []string{"other-agent"}, reply.Mentions, "the new holder is notified")
}
