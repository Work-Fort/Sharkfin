// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/Work-Fort/Proto/wire"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/media"
)

// camelJSON is m with each field's json_name as its key, which readers accept.
func camelJSON(t *testing.T, m proto.Message) string {
	t.Helper()
	b, err := protojson.Marshal(m)
	require.NoError(t, err)
	return string(b)
}

func wireJSON(t *testing.T, m proto.Message) string {
	t.Helper()
	b, err := wire.Marshal(m)
	require.NoError(t, err)
	return string(b)
}

// requireProtoAnswer checks that an answer of today has only keys and values
// its generated type knows, and decodes it.
func requireProtoAnswer(t *testing.T, body []byte, m proto.Message) {
	t.Helper()
	require.NoError(t, protojson.Unmarshal(body, m), "%s", body)
}

func newServiceCallFixture(t *testing.T) (*promptFixture, *RESTHandler) {
	t.Helper()
	f := newPromptFixture(t)
	rest := NewRESTHandler(f.store, f.hub, nil)
	f.mux = http.NewServeMux()
	f.mux.HandleFunc("POST /api/v1/auth/session", rest.handleCreateSession)
	f.mux.HandleFunc("GET /api/v1/auth/session", rest.handleGetSession)
	f.mux.HandleFunc("POST /api/v1/auth/register", rest.handleRegisterIdentity)
	f.mux.HandleFunc("POST /api/v1/channels", rest.handleCreateChannel)
	f.mux.HandleFunc("PATCH /api/v1/channels/{channel}", rest.handleUpdateChannel)
	f.mux.HandleFunc("POST /api/v1/channels/{channel}/messages", rest.handleSendMessage)
	f.mux.HandleFunc("POST /api/v1/channels/{channel}/ask", rest.handleAsk)
	f.mux.HandleFunc("POST /api/v1/channels/{channel}/messages/{seq}/a2ui-resolve", rest.handleResolvePrompt)
	f.mux.HandleFunc("POST /api/v1/messages/{id}/a2ui-resolve", rest.handleResolvePrompt)
	f.mux.HandleFunc("POST /api/v1/channels/{channel}/messages/{seq}/reactions", rest.handlePostReaction)
	f.mux.HandleFunc("POST /api/v1/webhooks", rest.handleRegisterWebhook)
	f.mux.HandleFunc("GET /api/v1/webhooks", rest.handleListWebhooks)
	return f, rest
}

func (f *promptFixture) call(t *testing.T, status int, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec := f.doReq(f.svcAcct, method, target, body)
	require.Equal(t, status, rec.Code, "%s\n%s", body, rec.Body.String())
	return rec
}

func TestServiceCall_SendMessage(t *testing.T) {
	f, _ := newServiceCallFixture(t)
	const path = "/api/v1/channels/design/messages"
	var root sharkfinv1.SendMessageResponse
	requireProtoAnswer(t, f.call(t, http.StatusCreated, http.MethodPost, path, `{"body":"root"}`).Body.Bytes(), &root)
	require.NotZero(t, root.GetId())

	meta, err := structpb.NewStruct(map[string]any{"k": 1.0})
	require.NoError(t, err)
	mentions, err := structpb.NewList([]any{"bob"})
	require.NoError(t, err)
	req := &sharkfinv1.SendMessageRequest{
		Body: "reply @kazw", Metadata: meta, ThreadId: proto.Int64(root.GetId()),
		Mentions: mentions, ReplyTo: []string{"kazw"},
	}
	id := strconv.FormatInt(root.GetId(), 10)
	require.Contains(t, wireJSON(t, req), `"thread_id":"`+id+`"`)

	for name, tc := range map[string]struct {
		key  string
		body func(*sharkfinv1.SendMessageRequest) string
	}{
		"wire":      {"k-wire", func(m *sharkfinv1.SendMessageRequest) string { return wireJSON(t, m) }},
		"json_name": {"k-camel", func(m *sharkfinv1.SendMessageRequest) string { return camelJSON(t, m) }},
		"hand-written": {"k-hand", func(*sharkfinv1.SendMessageRequest) string {
			return `{"body":"reply @kazw","metadata":{"k":1},"thread_id":` + id +
				`,"attachment_ids":[],"idempotency_key":"k-hand","mentions":["bob"],"reply_to":["kazw"],"a2ui":null,"for":null,"new_key":1}`
		}},
	} {
		t.Run(name, func(t *testing.T) {
			req.IdempotencyKey = proto.String(tc.key)
			body := tc.body(req)
			var sent, again sharkfinv1.SendMessageResponse
			requireProtoAnswer(t, f.call(t, http.StatusCreated, http.MethodPost, path, body).Body.Bytes(), &sent)
			requireProtoAnswer(t, f.call(t, http.StatusOK, http.MethodPost, path, body).Body.Bytes(), &again)
			require.Equal(t, sent.GetId(), again.GetId(), "the idempotency key was not read")
			msg, err := f.store.GetMessageByID(sent.GetId())
			require.NoError(t, err)
			require.Equal(t, "reply @kazw", msg.Body)
			require.NotNil(t, msg.ThreadID)
			require.Equal(t, root.GetId(), *msg.ThreadID)
			require.True(t, msg.MentionsExplicit)
			require.Contains(t, *msg.Metadata, `"k":1`)
			require.Equal(t, []string{"kazw"}, domain.ParseReplyToPtr(msg.Metadata))
		})
	}
}

// What encoding/json let through still works.
func TestServiceCall_LenientBodies(t *testing.T) {
	f, _ := newServiceCallFixture(t)
	for name, tc := range map[string]struct{ body, want string }{
		"repeated key":        {`{"body":"first","body":"last"}`, "last"},
		"repeated nested key": {`{"body":"x","metadata":{"a":1,"a":2}}`, "x"},
		"lone surrogate":      {`{"body":"cut \ud83d"}`, "cut \ufffd"},
		"invalid UTF-8":       {"{\"body\":\"cut \xf0\x9f\"}", "cut \ufffd\ufffd"},
		"trailing data":       {`{"body":"x"} trailing`, "x"},
		"null members":        {`{"body":"x","metadata":null,"thread_id":null,"attachment_ids":null,"idempotency_key":null,"reply_to":null}`, "x"},
	} {
		t.Run(name, func(t *testing.T) {
			var sent sharkfinv1.SendMessageResponse
			requireProtoAnswer(t, f.call(t, http.StatusCreated, http.MethodPost, "/api/v1/channels/design/messages", tc.body).Body.Bytes(), &sent)
			require.Equal(t, tc.want, sent.GetBody())
		})
	}
	for _, body := range []string{``, `null`, `[]`, `{}`, `{"body":5}`} {
		f.call(t, http.StatusBadRequest, http.MethodPost, "/api/v1/channels/design/messages", body)
	}
}

func TestServiceCall_CreateChannelAndRegister(t *testing.T) {
	f, _ := newServiceCallFixture(t)
	require.NoError(t, f.store.GrantPermission(f.svcAcct.Role, "create_channel"))
	for name, body := range map[string]string{
		"wire":         wireJSON(t, &sharkfinv1.CreateChannelRequest{Name: "wire", Public: proto.Bool(false), Members: []string{"kazw"}}),
		"hand-written": `{"name":"hand-written","public":false,"parent":"","members":["kazw"],"team":""}`,
	} {
		rec := f.call(t, http.StatusCreated, http.MethodPost, "/api/v1/channels", body)
		var ch sharkfinv1.CreateChannelResponse
		requireProtoAnswer(t, rec.Body.Bytes(), &ch)
		require.Equal(t, name, ch.GetName())
		require.False(t, ch.GetPublic())
		member, err := f.store.IsChannelMember(ch.GetId(), f.kaz.ID)
		require.NoError(t, err)
		require.True(t, member)
	}
	var who sharkfinv1.RegisteredIdentity
	requireProtoAnswer(t, f.call(t, http.StatusCreated, http.MethodPost, "/api/v1/auth/register", "").Body.Bytes(), &who)
	require.Equal(t, "bot", who.GetUsername())
	require.Equal(t, "service", who.GetType())
}

func TestServiceCall_ChannelUnknownFields(t *testing.T) {
	f, _ := newServiceCallFixture(t)
	require.NoError(t, f.store.SetUserRole("bot", "admin"))
	const channels, design = "/api/v1/channels", "/api/v1/channels/design"

	for _, tc := range []struct{ method, target, body, field string }{
		{http.MethodPost, channels, `{"name":"ops","description":"x"}`, "description"},
		{http.MethodPost, channels, `{"name":"ops","team_slug":"x","team_id":"x"}`, "team_id"},
		{http.MethodPatch, design, `{"public":false,"team_id":"x"}`, "team_id"},
		{http.MethodPatch, design, `{"team_slug":"x"}`, "team_slug"},
		{http.MethodPatch, design, `{"name":"renamed","description":null}`, "description"},
	} {
		rec := f.call(t, http.StatusBadRequest, tc.method, tc.target, tc.body)
		require.Equal(t, `unknown field "`+tc.field+`"`, strings.TrimSpace(rec.Body.String()), tc.body)
	}
	_, err := f.store.GetChannelByName("ops")
	require.ErrorIs(t, err, domain.ErrChannelNotFound)
	ch, err := f.store.GetChannelByID(f.chID)
	require.NoError(t, err)
	require.Equal(t, "design", ch.Name)
	require.True(t, ch.Public)

	for name, key := range map[string]string{"snake": "display_name", "camel": "displayName"} {
		f.call(t, http.StatusCreated, http.MethodPost, channels, `{"name":"`+name+`","public":true,"`+key+`":"Created"}`)
		ch, err := f.store.GetChannelByName(name)
		require.NoError(t, err)
		require.Equal(t, "Created", ch.DisplayName)

		f.call(t, http.StatusOK, http.MethodPatch, channels+"/"+name, `{"`+key+`":"Changed"}`)
		ch, err = f.store.GetChannelByName(name)
		require.NoError(t, err)
		require.Equal(t, "Changed", ch.DisplayName)
	}
	f.call(t, http.StatusOK, http.MethodPatch, design, `{"public":false}`)
}

func TestServiceCall_Webhooks(t *testing.T) {
	f, _ := newServiceCallFixture(t)
	const path = "/api/v1/webhooks"
	for body, format := range map[string]string{
		wireJSON(t, &sharkfinv1.RegisterWebhookRequest{Url: "http://a.invalid/1"}):                                "legacy",
		wireJSON(t, &sharkfinv1.RegisterWebhookRequest{Url: "http://a.invalid/2", Format: proto.String("proto")}): "proto",
		`{"url":"http://a.invalid/3","format":null}`:                                                              "legacy",
	} {
		var hook sharkfinv1.MessageWebhook
		requireProtoAnswer(t, f.call(t, http.StatusCreated, http.MethodPost, path, body).Body.Bytes(), &hook)
		require.Equal(t, format, hook.GetFormat())
		require.True(t, hook.GetActive())
	}
	for _, body := range []string{`{}`, `{"url":"http://a.invalid/4","format":""}`, `{"url":"http://a.invalid/4","format":5}`} {
		f.call(t, http.StatusBadRequest, http.MethodPost, path, body)
	}
	// Still a bare array; each element has the type.
	var list []json.RawMessage
	require.NoError(t, json.Unmarshal(f.call(t, http.StatusOK, http.MethodGet, path, "").Body.Bytes(), &list))
	require.Len(t, list, 3)
	for _, raw := range list {
		requireProtoAnswer(t, raw, &sharkfinv1.MessageWebhook{})
	}
}

func TestServiceCall_QuestionCards(t *testing.T) {
	f, rest := newServiceCallFixture(t)
	rest.media = &MediaService{}
	const (
		pic  = "att_00000000-0000-4000-8000-000000000001"
		clip = "att_00000000-0000-4000-8000-000000000002"
	)
	// attach stores the two files again: an attachment belongs to one message.
	attach := func(t *testing.T) (string, string) {
		t.Helper()
		return addPendingAttachment(t, f, "image/png"), addPendingAttachment(t, f, "video/mp4")
	}
	want := `{"question":"Approve the cut?","options":[{"id":"A","label":"Approve","image":"` + pic + `"},{"id":"B","label":"Rework","media":"` + clip +
		`"}],"other":true,"other_label":"Notes","for":["kazw"],"attachment_ids":["` + pic + `","` + clip + `"],"sender_metadata":{"model":"m1"},"reply_to":["bob"]}`
	req := &sharkfinv1.AskQuestionRequest{
		Question: "Approve the cut?",
		Options:  []*sharkfinv1.QuestionOption{{Id: "A", Label: "Approve", Image: pic}, {Id: "B", Label: "Rework", Media: clip}},
		Other:    true, OtherLabel: "Notes", For: []string{"kazw"}, AttachmentIds: []string{pic, clip},
		SenderMetadata: &structpb.Struct{Fields: map[string]*structpb.Value{"model": structpb.NewStringValue("m1")}},
		ReplyTo:        []string{"bob"},
	}
	require.Equal(t, want, wireJSON(t, req), "the exact wire body of AskQuestionRequest")

	for name, body := range map[string]string{
		"wire":      want,
		"json_name": camelJSON(t, req),
		"hand-written": `{"channel":"ignored","multi":false,"checklist":false,"media":"",` +
			strings.TrimPrefix(want, "{"),
	} {
		t.Run(name, func(t *testing.T) {
			a, b := attach(t)
			body := strings.NewReplacer(pic, a, clip, b).Replace(body)
			var asked sharkfinv1.AskQuestionResponse
			requireProtoAnswer(t, f.call(t, http.StatusCreated, http.MethodPost, "/api/v1/channels/design/ask", body).Body.Bytes(), &asked)
			require.True(t, asked.GetPrompt().GetOther())
			require.Equal(t, "Notes", asked.GetPrompt().GetOtherLabel())
			require.Equal(t, a, asked.GetPrompt().GetOptions()[0].GetImage())
			require.Equal(t, b, asked.GetPrompt().GetOptions()[1].GetMedia())
			msg, err := f.store.GetMessageByID(asked.GetId())
			require.NoError(t, err)
			require.Len(t, msg.Attachments, 2)
			require.Equal(t, []string{"bob"}, domain.ParseReplyToPtr(msg.Metadata))
			require.Contains(t, *msg.Metadata, `"model":"m1"`)
		})
	}
}

func TestServiceCall_ResolveQuestion(t *testing.T) {
	f, _ := newServiceCallFixture(t)
	req := &sharkfinv1.ResolveQuestionRequest{
		Summary: "Approved", ResolvedBy: "kazw", Silent: proto.Bool(false), Choices: []string{"A"}, Source: "flow",
	}
	for name, body := range map[string]string{
		"wire":         wireJSON(t, req),
		"json_name":    camelJSON(t, req),
		"hand-written": `{"summary":"Approved","withdrawn":false,"resolved_by":"kazw","silent":false,"choices":["A"],"source":"flow"}`,
	} {
		t.Run(name, func(t *testing.T) {
			var asked sharkfinv1.AskQuestionResponse
			requireProtoAnswer(t, f.call(t, http.StatusCreated, http.MethodPost, "/api/v1/channels/design/ask",
				`{"question":"Ship?","options":[{"id":"A","label":"Yes"},{"id":"B","label":"No"}]}`).Body.Bytes(), &asked)
			var res sharkfinv1.ResolveQuestionResponse
			path := "/api/v1/channels/design/messages/" + strconv.FormatInt(asked.GetSeq(), 10) + "/a2ui-resolve"
			requireProtoAnswer(t, f.call(t, http.StatusOK, http.MethodPost, path, body).Body.Bytes(), &res)
			require.Equal(t, "kazw", res.GetResolvedBy())
			require.Equal(t, "flow", res.GetSource())
			require.False(t, res.GetSilent(), "an explicit false must post the reply")
			require.NotZero(t, res.GetResponse().GetReplySeq())
			require.Equal(t, []string{"A"}, res.GetResponse().GetChoices())
			f.call(t, http.StatusConflict, http.MethodPost, path, body)
		})
	}
}

func TestServiceCall_Reaction(t *testing.T) {
	f, _ := newServiceCallFixture(t)
	var sent sharkfinv1.SendMessageResponse
	requireProtoAnswer(t, f.call(t, http.StatusCreated, http.MethodPost, "/api/v1/channels/design/messages", `{"body":"x"}`).Body.Bytes(), &sent)
	path := "/api/v1/channels/design/messages/" + strconv.FormatInt(sent.GetSeq(), 10) + "/reactions"
	for _, tc := range []struct {
		body           string
		added, changed bool
	}{
		{wireJSON(t, &sharkfinv1.AddReactionRequest{Emoji: "👍"}), true, true},
		{`{"emoji":"👍","toggle":false}`, true, false},
		{wireJSON(t, &sharkfinv1.AddReactionRequest{Emoji: "👍", Toggle: true}), false, true},
	} {
		var res sharkfinv1.AddReactionResponse
		requireProtoAnswer(t, f.call(t, http.StatusOK, http.MethodPost, path, tc.body).Body.Bytes(), &res)
		require.Equal(t, tc.changed, res.GetChanged(), tc.body)
		require.Equal(t, tc.added, res.GetAdded(), tc.body)
	}
}

func TestServiceCall_Attachments(t *testing.T) {
	f := newMediaFixture(t, nil, MediaConfig{})
	var cfg sharkfinv1.MediaConfig
	rec := f.do("alice", http.MethodGet, "/api/v1/media/config", nil, nil)
	requireProtoAnswer(t, rec.Body.Bytes(), &cfg)
	require.True(t, cfg.GetEnabled())
	require.NotZero(t, cfg.GetMaxUploadBytes())

	rec = f.do("alice", http.MethodPost, "/api/v1/channels/open/attachments?filename=a.png", strings.NewReader(string(testPNG(t, 4, 3))),
		map[string]string{"Content-Type": "image/png"})
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	var up sharkfinv1.UploadAttachmentResponse
	requireProtoAnswer(t, rec.Body.Bytes(), &up)
	id := up.GetAttachment().GetId()

	req := &sharkfinv1.SendMessageRequest{AttachmentIds: []string{id}}
	rec = f.do("alice", http.MethodPost, "/api/v1/channels/open/messages", strings.NewReader(camelJSON(t, req)), nil)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	var sent sharkfinv1.SendMessageResponse
	requireProtoAnswer(t, rec.Body.Bytes(), &sent)
	require.Equal(t, id, sent.GetAttachments()[0].GetId())

	for _, body := range []string{
		wireJSON(t, &sharkfinv1.CreateAttachmentUrlsRequest{Ids: []string{id}, Disposition: "attachment", Proxy: true}),
		wireJSON(t, &sharkfinv1.CreateAttachmentUrlsRequest{Ids: []string{id}}),
		`{"ids":["` + id + `"],"disposition":"attachment","proxy":false}`,
	} {
		rec = f.do("alice", http.MethodPost, "/api/v1/attachments/urls", strings.NewReader(body), nil)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var urls sharkfinv1.CreateAttachmentUrlsResponse
		requireProtoAnswer(t, rec.Body.Bytes(), &urls)
		require.NotEmpty(t, urls.GetUrls()[id].GetUrl())
	}
}

// The answers keep every key they had, also when the value is empty.
func TestServiceCall_Session(t *testing.T) {
	f, rest := newServiceCallFixture(t)
	rest.SetSessions(auth.NewSessionManager(f.store, time.Hour))
	id, err := f.store.UpsertIdentity("uuid-plain", "plain", "", "service", "user")
	require.NoError(t, err)
	f.doReq(id, http.MethodGet, "/api/v1/auth/session", "") // the first call fills in the name and role
	id, err = f.store.GetIdentityByUsername("plain")
	require.NoError(t, err)
	identity := `{"display_name":` + strconv.Quote(id.DisplayName) + `,"groups":[],"id":"` + id.ID + `","role":"` + id.Role + `","type":"service","username":"plain"}`

	rec := f.doReq(id, http.MethodPost, "/api/v1/auth/session", "")
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	var created sharkfinv1.CreateSessionResponse
	requireProtoAnswer(t, rec.Body.Bytes(), &created)
	_, err = time.Parse(time.RFC3339, created.GetExpiresAt())
	require.NoError(t, err)
	require.NotEmpty(t, created.GetToken())
	require.Equal(t, `{"expires_at":"`+created.GetExpiresAt()+`","identity":`+identity+`,"token":"`+created.GetToken()+`"}`+"\n", rec.Body.String())

	rec = f.doReq(id, http.MethodGet, "/api/v1/auth/session", "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	requireProtoAnswer(t, rec.Body.Bytes(), &sharkfinv1.GetSessionResponse{})
	require.Equal(t, `{"auth_method":"","identity":`+identity+`}`+"\n", rec.Body.String(), "expires_at is only for session tokens")
}

func TestServiceCall_WakeEvent(t *testing.T) {
	b, err := json.Marshal(WakeEvent{Event: wakeEventOfflineMention, Target: "a", ResolvedHandle: "h", Seq: 7, MessageID: 9, SentAt: "2026-12-23T00:00:00Z"})
	require.NoError(t, err)
	var ev sharkfinv1.WakeEvent
	requireProtoAnswer(t, b, &ev)
	require.EqualValues(t, 9, ev.GetMessageId())
}

func TestDecodeRequestKeepsRawMembers(t *testing.T) {
	var m sharkfinv1.SendMessageRequest
	members, err := decodeRequest(strings.NewReader(`{"body":"x","mentions":null,"a2ui":[{"n":12345678901234567890}]}`), &m)
	require.NoError(t, err)
	require.Contains(t, members, "mentions")
	require.Nil(t, m.GetMentions())
	require.Equal(t, `[{"n":12345678901234567890}]`, string(members["a2ui"]))
	_, err = decodeRequest(strings.NewReader(""), &m)
	require.ErrorIs(t, err, io.EOF)
	for body, want := range map[string]string{
		`{"body":"x","mentions":"kaz"}`:  `"mentions" has the wrong type`,
		`{"body":"x","thread_id":"abc"}`: `"thread_id" has the wrong type`,
		`{"body":"x","for":[null]}`:      `"for" has the wrong type`,
		`[]`:                             "must be an object",
	} {
		_, err = decodeRequest(strings.NewReader(body), &sharkfinv1.SendMessageRequest{})
		require.ErrorContains(t, err, want)
	}
}

func TestDecodeKnownRequestNamesUnknownField(t *testing.T) {
	err := decodeKnownRequest(strings.NewReader(`{"name":"ops","team_slug":"x","team_id":"x"}`), &sharkfinv1.CreateChannelRequest{})
	require.ErrorIs(t, err, errUnknownField)
	require.EqualError(t, err, `unknown field "team_id"`)
	require.NoError(t, decodeKnownRequest(strings.NewReader(`{"name":"ops","displayName":"Ops"}`), &sharkfinv1.CreateChannelRequest{}))
	require.ErrorIs(t, decodeKnownRequest(strings.NewReader(""), &sharkfinv1.CreateChannelRequest{}), io.EOF)
}

func addPendingAttachment(t *testing.T, f *promptFixture, contentType string) string {
	t.Helper()
	id := media.NewAttachmentID()
	require.NoError(t, f.store.CreateAttachment(&domain.Attachment{
		ID: id, UploaderIdentityID: f.svcAcct.ID, ChannelID: f.chID, Backend: "fs",
		ObjectKey: "media/" + id, Filename: id, ContentType: contentType,
		SizeBytes: 1, SHA256: "x", CreatedAt: time.Now(),
	}))
	return id
}

func TestServiceCall_UpdateWebhook(t *testing.T) {
	f, rest := newServiceCallFixture(t)
	f.mux.HandleFunc("PATCH /api/v1/webhooks/{id}", rest.handleUpdateWebhook)
	var hook sharkfinv1.MessageWebhook
	requireProtoAnswer(t, f.call(t, http.StatusCreated, http.MethodPost, "/api/v1/webhooks", `{"url":"https://flow.example/hook","format":"legacy"}`).Body.Bytes(), &hook)
	path := "/api/v1/webhooks/" + hook.GetId()

	for _, body := range []string{``, `null`, `[]`, `{}`, `{"format":null}`, `{"format":""}`, `{"format":5}`, `{"format":"xml"}`} {
		require.Contains(t, f.call(t, http.StatusBadRequest, http.MethodPatch, path, body).Body.String(), webhookFormatError, body)
	}
	f.call(t, http.StatusNotFound, http.MethodPatch, "/api/v1/webhooks/nope", `{"format":"proto"}`)

	for body, want := range map[string]string{
		wireJSON(t, &sharkfinv1.UpdateWebhookRequest{Format: "proto"}): "proto",
		`{"format":"legacy","new_key":1}`:                              "legacy",
	} {
		rec := f.call(t, http.StatusOK, http.MethodPatch, path, body)
		require.JSONEq(t, `{"id":"`+hook.GetId()+`","url":"https://flow.example/hook","format":"`+want+`","active":true}`, rec.Body.String())
	}
}
