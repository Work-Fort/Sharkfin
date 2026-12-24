// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/media"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

// A service (such as Flow) may post question cards with pictures over REST.
func TestPrompt_ServiceAsksOverREST(t *testing.T) {
	f := newPromptFixture(t)
	rest := NewRESTHandler(f.store, f.hub, nil)
	rest.media = &MediaService{}
	f.mux = http.NewServeMux()
	f.mux.HandleFunc("POST /api/v1/channels/{channel}/ask", rest.handleAsk)

	id := media.NewAttachmentID()
	w, h := 10, 10
	require.NoError(t, f.store.CreateAttachment(&domain.Attachment{
		ID: id, UploaderIdentityID: f.svcAcct.ID, ChannelID: f.chID, Backend: "fs",
		ObjectKey: "media/" + id, Filename: id + ".png", ContentType: "image/png",
		SizeBytes: 1, SHA256: "x", Width: &w, Height: &h, CreatedAt: time.Now(),
	}))

	body := `{"question":"Approve the cut?","options":[{"id":"A","label":"Approve","image":"` + id + `"},{"id":"B","label":"Rework"}],"for":["kazw"],"other":true,"attachment_ids":["` + id + `"]}`
	rec := f.doReq(f.svcAcct, http.MethodPost, "/api/v1/channels/design/ask", body)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	var res map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &res))
	for _, k := range []string{"id", "seq", "channel", "channel_uuid", "body", "prompt"} {
		require.Contains(t, res, k)
	}
	var asked sharkfinv1.AskQuestionResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &asked))
	require.NotZero(t, asked.Id)
	require.NotZero(t, asked.Seq)
	msg, err := f.store.GetMessageByID(asked.Id)
	require.NoError(t, err)
	require.Equal(t, "bot", msg.From)
	require.Len(t, msg.Attachments, 1)
}

func TestPrompt_ServiceAskRefusals(t *testing.T) {
	t.Run("no send_message", func(t *testing.T) {
		f := newPromptFixture(t)
		svc, err := f.store.UpsertIdentity("uuid-mute-svc", "mute-svc", "mute-svc", "service", "user")
		require.NoError(t, err)
		require.NoError(t, f.store.RevokePermission(svc.Role, "send_message"))
		rec := f.doReq(svc, http.MethodPost, "/api/v1/channels/design/ask",
			`{"question":"Pick","options":[{"label":"A"},{"label":"B"}]}`)
		require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
	})
	t.Run("policy denies write", func(t *testing.T) {
		f := newPromptFixture(t)
		pol, err := policy.Parse([]byte(`{"channels":[{"channel":"design","read":["*"],"write":["kazw"]}]}`))
		require.NoError(t, err)
		rest := NewRESTHandler(f.store, f.hub, nil)
		rest.SetPolicy(policy.NewDynamicReloader(pol, []byte(`{}`)))
		f.mux = http.NewServeMux()
		f.mux.HandleFunc("POST /api/v1/channels/{channel}/ask", rest.handleAsk)
		rec := f.doReq(f.svcAcct, http.MethodPost, "/api/v1/channels/design/ask",
			`{"question":"Pick","options":[{"label":"A"},{"label":"B"}]}`)
		require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
	})
}
