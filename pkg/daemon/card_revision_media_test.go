// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/stretchr/testify/require"
)

// An old revision is read with the card message's own attachments (and links), so
// an image card is not shown without its pictures.
func TestCardRevision_ReturnsTheMessagesAttachments(t *testing.T) {
	f := newMediaFixture(t, nil, MediaConfig{})
	f.mux.HandleFunc("GET /api/v1/channels/{channel}/messages/{seq}/card-revisions/{revision}", f.rest.handleCardRevision)

	code, att := f.upload(t, "alice", "open", "pic.png", "image/png", testPNG(t, 8, 8))
	require.Equal(t, http.StatusCreated, code)
	card := `[{"version":"1.0","createSurface":{"surfaceId":"main","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","components":[{"id":"root","component":"Image","url":"attachment:pic.png"}]}}]`
	payload, _ := json.Marshal(map[string]any{"body": "an image card", "a2ui": json.RawMessage(card), "attachment_ids": []string{att.Id}})
	rec := f.do("alice", http.MethodPost, "/api/v1/channels/open/messages", bytes.NewReader(payload), nil)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	var sent struct{ Seq int64 }
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &sent))

	// Anyone who can read the channel gets the revision with the pictures and their links.
	rec = f.do("bob", http.MethodGet, "/api/v1/channels/open/messages/"+itoa(sent.Seq)+"/card-revisions/1", nil, nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var view struct {
		Attachments []*sharkfinv1.Attachment `json:"attachments"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &view))
	require.Len(t, view.Attachments, 1, rec.Body.String())
	require.Equal(t, att.Id, view.Attachments[0].Id)
	require.True(t, strings.HasPrefix(view.Attachments[0].Url, "/media/"+att.Id+"?"), view.Attachments[0].Url)

	// A reader who cannot read the channel gets nothing at all.
	rec = f.do("eve", http.MethodGet, "/api/v1/channels/secret/messages/1/card-revisions/1", nil, nil)
	require.NotEqual(t, http.StatusOK, rec.Code)
}
