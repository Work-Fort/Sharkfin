// SPDX-License-Identifier: Apache-2.0
package client

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestRESTClientSearchMessages(t *testing.T) {
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.RequestURI())
		switch r.URL.Query().Get("q") {
		case "nothing":
			_, _ = w.Write([]byte(`{"results":[]}`))
		case "":
			http.Error(w, "q is required", http.StatusBadRequest)
		default:
			_, _ = w.Write([]byte(`{"results":[{"message":{"id":"4830","seq":"3","channel":"dm-1","channel_type":"dm","from":"build-agent","from_type":"agent","body":"deploy\ndone","thread_id":"4829","attachments":[{"id":"att_1","filename":"plan.png","size_bytes":"2048"}],"sent_at":"2026-12-01T08:59:59Z"},"channel_uuid":"u","channel_display_name":"D","snippet":"deploy done"}],"next_cursor":"n"}`))
		}
	}))
	defer srv.Close()
	c := NewRESTClient(srv.URL, WithAPIKey("tok"))
	ctx := context.Background()

	page, err := c.SearchMessages(ctx, "deploy done", &SearchMessagesOptions{
		Channel: "dm-1", From: "build-agent", Limit: 10, Cursor: "c",
		After:  time.Date(2026, 12, 1, 9, 0, 0, 5, time.FixedZone("", 3600)),
		Before: time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	want := "/api/v1/messages/search?after=2026-12-01T08%3A00%3A00.000000005Z&before=2026-12-02T00%3A00%3A00Z&channel=dm-1&cursor=c&from=build-agent&limit=10&q=deploy+done"
	if asked[0] != want {
		t.Errorf("asked %q, want %q", asked[0], want)
	}
	if len(page.Results) != 1 || page.NextCursor != "n" {
		t.Fatalf("page = %+v", page)
	}
	hit := page.Results[0]
	if hit.ChannelUUID != "u" || hit.ChannelDisplayName != "D" || hit.Snippet != "deploy done" {
		t.Errorf("hit = %+v", hit)
	}
	m := hit.Message
	if m.ID != 4830 || m.Seq != 3 || m.ThreadID == nil || *m.ThreadID != 4829 || m.Channel != "dm-1" || m.Body != "deploy\ndone" {
		t.Errorf("message = %+v", m)
	}
	if len(m.Attachments) != 1 || m.Attachments[0].SizeBytes != 2048 || m.Attachments[0].Filename != "plan.png" {
		t.Errorf("attachments = %+v", m.Attachments)
	}

	page, err = c.SearchMessages(ctx, "nothing", nil)
	if err != nil || len(page.Results) != 0 || page.NextCursor != "" {
		t.Errorf("page = %+v, err = %v", page, err)
	}
	var refused *ServerError
	if _, err := c.SearchMessages(ctx, "", nil); !errors.As(err, &refused) {
		t.Errorf("err = %v, want a ServerError", err)
	}
}
