// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/media"
)

const textCard = `[{"version":"1.0","createSurface":{"surfaceId":"main","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","components":[{"id":"root","component":"Text","text":"hello"}]}}]`

func sendCard(f *promptFixture, body, card string, atts []string) *httpRec {
	req := map[string]any{"body": body, "a2ui": json.RawMessage(card)}
	if atts != nil {
		req["attachment_ids"] = atts
	}
	b, _ := json.Marshal(req)
	return &httpRec{f.doReq(f.asker, http.MethodPost, "/api/v1/channels/design/messages", string(b))}
}

type httpRec struct{ *httptest.ResponseRecorder }

func TestAgentCard_RESTStoresUnderOwnKey(t *testing.T) {
	f := newPromptFixture(t)
	rec := sendCard(f, "a card", textCard, nil)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	msgs, err := f.store.GetMessages(f.chID, nil, nil, 10, nil)
	require.NoError(t, err)
	last := msgs[len(msgs)-1]
	require.NotNil(t, last.Metadata)
	var md map[string]json.RawMessage
	require.NoError(t, json.Unmarshal([]byte(*last.Metadata), &md))
	require.Contains(t, md, domain.AgentCardKey)
	require.NotContains(t, md, "a2ui")
	require.NotContains(t, md, "a2ui_prompt")
	_, isPrompt := domain.ParsePrompt(last.Metadata)
	require.False(t, isPrompt)
}

func TestAgentCard_RESTRefusals(t *testing.T) {
	f := newPromptFixture(t)
	for name, tc := range map[string]struct{ body, card string }{
		"no text":      {"", textCard},
		"v0.9":         {"x", `[{"version":"v0.9","createSurface":{"surfaceId":"main","catalogId":"c","components":[]}}]`},
		"button":       {"x", `[{"version":"1.0","createSurface":{"surfaceId":"main","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","components":[{"id":"root","component":"Button","child":"t","action":{"functionCall":{"@call":"formatString","args":{"value":"x"}}}},{"id":"t","component":"Text","text":"x"}]}}]`},
		"remote image": {"x", `[{"version":"1.0","createSurface":{"surfaceId":"main","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","components":[{"id":"root","component":"Image","url":"https://example.com/a.png"}]}}]`},
		"not json":     {"x", `"nope"`},
	} {
		t.Run(name, func(t *testing.T) {
			rec := sendCard(f, tc.body, tc.card, nil)
			require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			if tc.body == "" {
				return // refused before the card is read
			}
			var out struct {
				Errors []map[string]any `json:"errors"`
			}
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out), rec.Body.String())
			require.NotEmpty(t, out.Errors)
			require.Contains(t, out.Errors[0], "code")
			require.Contains(t, out.Errors[0], "message")
		})
	}
}

func TestAgentCard_AttachmentNameBecomesID(t *testing.T) {
	f := newPromptFixture(t)
	id := media.NewAttachmentID()
	w, h := 4, 4
	require.NoError(t, f.store.CreateAttachment(&domain.Attachment{
		ID: id, UploaderIdentityID: f.asker.ID, ChannelID: f.chID, Backend: "fs",
		ObjectKey: "media/" + id, Filename: "pic.png", ContentType: "image/png",
		SizeBytes: 1, SHA256: "x", Width: &w, Height: &h, CreatedAt: time.Now(),
	}))
	card := `[{"version":"1.0","createSurface":{"surfaceId":"main","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","components":[{"id":"root","component":"Image","url":"attachment:pic.png"}]}}]`
	md, err := applyAgentCard(f.store, nil, json.RawMessage(card), "pic", []string{id})
	require.NoError(t, err)
	require.Contains(t, *md, "attachment:"+id)
	require.NotContains(t, *md, "pic.png")

	// a name that is not attached is refused
	_, err = applyAgentCard(f.store, nil, json.RawMessage(card), "pic", nil)
	require.Error(t, err)
	require.True(t, isCardError(err))
}

func TestAgentCard_ClientCannotSetKeyDirectly(t *testing.T) {
	f := newPromptFixture(t)
	rec := f.doReq(f.asker, http.MethodPost, "/api/v1/channels/design/messages",
		`{"body":"x","metadata":{"a2ui_card":{"surfaceId":"main"}}}`)
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
}
