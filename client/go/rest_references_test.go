// SPDX-License-Identifier: Apache-2.0
package client

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRESTClientListMessageReferences(t *testing.T) {
	var asked string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r.URL.RequestURI()
		if r.URL.Path == "/api/v1/channels/dev/messages/13/references" {
			http.Error(w, "message not found", http.StatusNotFound)
			return
		}
		_, _ = io.WriteString(w, `{"target_channel_uuid":"u","target_channel":"dev","target_seq":"12","references":[{
			"message":{"id":"9007199254740993","seq":"3","channel":"ops","from":"a","body":"#dev#12","sent_at":"t",
				"attachments":[{"id":"1","size_bytes":"5","url":"/media/1"}],
				"prompt_responses":[{"message_id":"8","reply_seq":"4"}]},
			"channel_uuid":"o","channel_display_name":"Operations"}],"next_cursor":"n"}`)
	}))
	defer srv.Close()
	c := NewRESTClient(srv.URL, WithAPIKey("tok"))

	page, err := c.ListMessageReferences(context.Background(), "dev", 12, &ReferencesOpts{Limit: 1, Order: "desc", Cursor: "c"})
	if err != nil {
		t.Fatal(err)
	}
	if want := "/api/v1/channels/dev/messages/12/references?cursor=c&limit=1&order=desc"; asked != want {
		t.Errorf("asked %s, want %s", asked, want)
	}
	if page.TargetChannelUUID != "u" || page.TargetChannel != "dev" || page.TargetSeq != 12 || page.NextCursor != "n" || len(page.References) != 1 {
		t.Fatalf("page = %+v", page)
	}
	r := page.References[0]
	m := r.Message
	if r.ChannelUUID != "o" || r.ChannelDisplayName != "Operations" || m.ID != 9007199254740993 || m.Seq != 3 || m.Channel != "ops" {
		t.Errorf("reference = %+v", r)
	}
	if len(m.Attachments) != 1 || m.Attachments[0].ID != "1" || m.Attachments[0].SizeBytes != 5 || m.Attachments[0].URL != srv.URL+"/media/1" {
		t.Errorf("attachments = %+v", m.Attachments)
	}
	if len(m.PromptResponses) != 1 || m.PromptResponses[0].MessageID != 8 || *m.PromptResponses[0].ReplySeq != 4 {
		t.Errorf("responses = %+v", m.PromptResponses)
	}

	_, err = c.ListMessageReferences(context.Background(), "dev", 13, nil)
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}
