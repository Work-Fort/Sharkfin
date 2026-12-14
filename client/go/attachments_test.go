// SPDX-License-Identifier: Apache-2.0
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestResolveURL(t *testing.T) {
	cases := []struct {
		base, in, want string
	}{
		{"http://h:16000", "/media/a1?exp=1&sig=x", "http://h:16000/media/a1?exp=1&sig=x"},
		{"http://h:16000/", "/media/a1", "http://h:16000/media/a1"},
		{"https://h/prefix", "/media/a1", "https://h/prefix/media/a1"},
		{"http://h", "https://bucket.s3.example/obj?X-Amz-Signature=1", "https://bucket.s3.example/obj?X-Amz-Signature=1"},
		{"http://h", "//cdn.example/x", "//cdn.example/x"},
		{"http://h", "", ""},
	}
	for _, tc := range cases {
		if got := resolveURL(tc.base, tc.in); got != tc.want {
			t.Errorf("resolveURL(%q, %q) = %q, want %q", tc.base, tc.in, got, tc.want)
		}
	}
	c := NewRESTClient("ws://h:16000/ws")
	if got := c.ResolveURL("/media/x"); got != "http://h:16000/media/x" {
		t.Errorf("RESTClient.ResolveURL = %q", got)
	}
}

// nonSeeker hides bytes.Reader's concrete type so NewRequest cannot
// infer Content-Length — exercising the true streaming path.
type nonSeeker struct{ r io.Reader }

func (n nonSeeker) Read(p []byte) (int, error) { return n.r.Read(p) }

func TestRESTClientUploadAttachment(t *testing.T) {
	payload := []byte("\x89PNG\r\n\x1a\nfake image bytes")
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/channels/{channel}/attachments", func(w http.ResponseWriter, r *http.Request) {
		if got := r.PathValue("channel"); got != "general" {
			t.Errorf("channel = %q", got)
		}
		q := r.URL.Query()
		if q.Get("filename") != "cat pic.png" || q.Get("width") != "640" || q.Get("height") != "480" || q.Has("duration_ms") {
			t.Errorf("query = %v", q)
		}
		if got := r.Header.Get("Content-Type"); got != "image/png" {
			t.Errorf("Content-Type = %q", got)
		}
		if got := r.Header.Get("Authorization"); got != "ApiKey-v1 tok" {
			t.Errorf("Authorization = %q", got)
		}
		if r.ContentLength != int64(len(payload)) {
			t.Errorf("ContentLength = %d, want %d", r.ContentLength, len(payload))
		}
		body, _ := io.ReadAll(r.Body)
		if !bytes.Equal(body, payload) {
			t.Errorf("body = %q", body)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		w.Write([]byte(`{"attachment":{"id":"att1","filename":"cat pic.png","content_type":"image/png","size_bytes":24,"width":640,"height":480,"inline":true,"url":"/media/att1?exp=9&disp=inline&sig=s","url_expires_at":"2026-12-14T10:15:00Z"}}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := NewRESTClient(srv.URL, WithAPIKey("tok"))
	w, h := 640, 480
	a, err := c.UploadAttachment(context.Background(), "general", "cat pic.png", nonSeeker{bytes.NewReader(payload)}, &UploadOpts{
		ContentType: "image/png", Size: int64(len(payload)), Width: &w, Height: &h,
	})
	if err != nil {
		t.Fatalf("UploadAttachment: %v", err)
	}
	if a.ID != "att1" || !a.Inline || a.SizeBytes != 24 || a.Width == nil || *a.Width != 640 {
		t.Errorf("attachment = %+v", a)
	}
	if want := srv.URL + "/media/att1?exp=9&disp=inline&sig=s"; a.URL != want {
		t.Errorf("URL = %q, want %q", a.URL, want)
	}
	if a.URLExpiresAt != "2026-12-14T10:15:00Z" {
		t.Errorf("URLExpiresAt = %q", a.URLExpiresAt)
	}
}

func TestRESTClientUploadAttachmentStreamsUnknownLength(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/channels/{channel}/attachments", func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength != -1 {
			t.Errorf("ContentLength = %d, want -1 (chunked)", r.ContentLength)
		}
		if got := r.Header.Get("Content-Type"); got != "application/octet-stream" {
			t.Errorf("Content-Type = %q", got)
		}
		if r.URL.Query().Get("duration_ms") != "1500" {
			t.Errorf("duration_ms = %q", r.URL.Query().Get("duration_ms"))
		}
		n, _ := io.Copy(io.Discard, r.Body)
		if n != 5 {
			t.Errorf("read %d bytes", n)
		}
		w.WriteHeader(http.StatusCreated)
		w.Write([]byte(`{"attachment":{"id":"a2","filename":"x.bin","content_type":"application/octet-stream","size_bytes":5,"inline":false,"url":"https://s3.example/k?sig=1"}}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := NewRESTClient(srv.URL)
	d := int64(1500)
	a, err := c.UploadAttachment(context.Background(), "general", "x.bin", nonSeeker{strings.NewReader("hello")}, &UploadOpts{DurationMS: &d})
	if err != nil {
		t.Fatalf("UploadAttachment: %v", err)
	}
	if a.URL != "https://s3.example/k?sig=1" {
		t.Errorf("absolute URL rewritten: %q", a.URL)
	}
}

func TestRESTClientUploadAttachmentTooLarge(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "file exceeds max upload size (10 bytes)", http.StatusRequestEntityTooLarge)
	}))
	defer srv.Close()

	c := NewRESTClient(srv.URL)
	_, err := c.UploadAttachment(context.Background(), "general", "big", strings.NewReader("0123456789abc"), nil)
	var serr *ServerError
	if !errors.As(err, &serr) || serr.Status != http.StatusRequestEntityTooLarge {
		t.Fatalf("err = %v, want 413 ServerError", err)
	}
}

func TestRESTClientDeletePendingAttachment(t *testing.T) {
	var gotPath string
	mux := http.NewServeMux()
	mux.HandleFunc("DELETE /api/v1/channels/{channel}/attachments/{id}", func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.PathValue("channel") + "|" + r.PathValue("id")
		if r.PathValue("id") == "missing" {
			http.Error(w, "attachment not found or not available", http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := NewRESTClient(srv.URL)
	if err := c.DeletePendingAttachment(context.Background(), "general", "att1"); err != nil {
		t.Fatalf("DeletePendingAttachment: %v", err)
	}
	if gotPath != "general|att1" {
		t.Errorf("path = %q", gotPath)
	}
	err := c.DeletePendingAttachment(context.Background(), "general", "missing")
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

func TestRESTClientAttachmentURLs(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/attachments/urls", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			IDs         []string `json:"ids"`
			Disposition string   `json:"disposition"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		if strings.Join(req.IDs, ",") != "a1,a2,nope" || req.Disposition != "attachment" {
			t.Errorf("req = %+v", req)
		}
		w.Write([]byte(`{"urls":{"a1":{"url":"/media/a1?sig=1","url_expires_at":"2026-12-14T10:00:00Z"},"a2":{"url":"https://s3.example/a2","url_expires_at":"2026-12-14T11:00:00Z"}}}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := NewRESTClient(srv.URL)
	urls, err := c.AttachmentURLs(context.Background(), []string{"a1", "a2", "nope"}, DispositionAttachment)
	if err != nil {
		t.Fatalf("AttachmentURLs: %v", err)
	}
	if len(urls) != 2 {
		t.Fatalf("len = %d, want 2", len(urls))
	}
	if urls["a1"].URL != srv.URL+"/media/a1?sig=1" || urls["a1"].URLExpiresAt != "2026-12-14T10:00:00Z" {
		t.Errorf("a1 = %+v", urls["a1"])
	}
	if urls["a2"].URL != "https://s3.example/a2" {
		t.Errorf("a2 = %+v", urls["a2"])
	}
	if _, err := time.Parse(time.RFC3339, urls["a2"].URLExpiresAt); err != nil {
		t.Errorf("expiry not RFC3339: %v", err)
	}
}

func TestRESTClientMediaConfig(t *testing.T) {
	enabled := true
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/media/config", func(w http.ResponseWriter, r *http.Request) {
		if !enabled {
			w.Write([]byte(`{"enabled":false}`))
			return
		}
		w.Write([]byte(`{"enabled":true,"max_upload_bytes":52428800,"max_attachments":10,"inline_types":["image/png"],"pending_ttl_seconds":86400,"image_url_ttl_seconds":900,"av_url_ttl_seconds":3600,"upload_rate_per_minute":30,"supports_range_requests":true}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := NewRESTClient(srv.URL)
	cfg, err := c.MediaConfig(context.Background())
	if err != nil {
		t.Fatalf("MediaConfig: %v", err)
	}
	want := MediaConfig{Enabled: true, MaxUploadBytes: 50 << 20, MaxAttachments: 10, InlineTypes: []string{"image/png"},
		PendingTTLSeconds: 86400, ImageURLTTLSeconds: 900, AVURLTTLSeconds: 3600, UploadRatePerMinute: 30, SupportsRangeRequests: true}
	gotJSON, _ := json.Marshal(cfg)
	wantJSON, _ := json.Marshal(want)
	if string(gotJSON) != string(wantJSON) {
		t.Errorf("cfg = %s\nwant  %s", gotJSON, wantJSON)
	}

	enabled = false
	cfg, err = c.MediaConfig(context.Background())
	if err != nil || cfg.Enabled {
		t.Errorf("disabled cfg = %+v, err = %v", cfg, err)
	}
}

func TestRESTClientSendMessageAttachmentIDs(t *testing.T) {
	var got map[string]any
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/channels/{channel}/messages", func(w http.ResponseWriter, r *http.Request) {
		got = nil
		json.NewDecoder(r.Body).Decode(&got)
		w.WriteHeader(http.StatusCreated)
		w.Write([]byte(`{"id":7}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := NewRESTClient(srv.URL)
	id, err := c.SendMessage(context.Background(), "general", "", &SendOpts{AttachmentIDs: []string{"a1", "a2"}})
	if err != nil || id != 7 {
		t.Fatalf("SendMessage = %d, %v", id, err)
	}
	ids, _ := got["attachment_ids"].([]any)
	if len(ids) != 2 || ids[0] != "a1" || ids[1] != "a2" {
		t.Errorf("attachment_ids = %v", got["attachment_ids"])
	}

	// No attachments: field omitted.
	if _, err := c.SendMessage(context.Background(), "general", "hi", nil); err != nil {
		t.Fatal(err)
	}
	if _, ok := got["attachment_ids"]; ok {
		t.Errorf("attachment_ids sent without attachments: %v", got)
	}
}

func TestRESTClientListMessagesResolvesAttachmentURLs(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/channels/{channel}/messages", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`[{"id":1,"from":"alice","from_type":"user","body":"","sent_at":"2026-12-14T00:00:00Z","attachments":[{"id":"a1","filename":"cat.png","content_type":"image/png","size_bytes":10,"inline":true,"url":"/media/a1?sig=1","url_expires_at":"2026-12-14T00:15:00Z"}]},{"id":2,"from":"bob","body":"plain","sent_at":"2026-12-14T00:01:00Z"}]`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := NewRESTClient(srv.URL)
	msgs, err := c.ListMessages(context.Background(), "general", nil)
	if err != nil {
		t.Fatalf("ListMessages: %v", err)
	}
	if len(msgs) != 2 || len(msgs[0].Attachments) != 1 || len(msgs[1].Attachments) != 0 {
		t.Fatalf("msgs = %+v", msgs)
	}
	a := msgs[0].Attachments[0]
	if a.URL != srv.URL+"/media/a1?sig=1" || a.Filename != "cat.png" || !a.Inline {
		t.Errorf("attachment = %+v", a)
	}
}

// --- WS-backed Client ---

func TestClientSendMessageAttachmentIDs(t *testing.T) {
	gotD := make(chan map[string]any, 1)
	srv, wsURL := mockServer(t, func(conn *websocket.Conn) {
		_, msg, err := conn.ReadMessage()
		if err != nil {
			return
		}
		var req struct {
			Type string         `json:"type"`
			Ref  string         `json:"ref"`
			D    map[string]any `json:"d"`
		}
		json.Unmarshal(msg, &req)
		if req.Type != "send_message" {
			t.Errorf("type = %q", req.Type)
		}
		gotD <- req.D
		reply, _ := json.Marshal(map[string]any{"type": "reply", "ref": req.Ref, "ok": true, "d": map[string]any{"id": 3}})
		conn.WriteMessage(websocket.TextMessage, reply)
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	})
	defer srv.Close()
	c, err := Dial(context.Background(), wsURL)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := c.SendMessage(context.Background(), "general", "", &SendOpts{AttachmentIDs: []string{"a1"}}); err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	d := <-gotD
	ids, _ := d["attachment_ids"].([]any)
	if len(ids) != 1 || ids[0] != "a1" {
		t.Errorf("attachment_ids = %v", d["attachment_ids"])
	}
}

func TestClientHistoryResolvesAttachmentURLs(t *testing.T) {
	srv, wsURL := mockServer(t, func(conn *websocket.Conn) {
		readReqAndReply(t, conn, map[string]any{
			"channel": "general",
			"messages": []map[string]any{{
				"id": 1, "from": "alice", "body": "", "sent_at": "2026-12-14T00:00:00Z",
				"attachments": []map[string]any{{"id": "a1", "filename": "v.mp4", "content_type": "video/mp4", "size_bytes": 99, "duration_ms": 1200, "inline": true, "url": "/media/a1?sig=1", "url_expires_at": "2026-12-14T01:00:00Z"}},
			}},
		})
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	})
	defer srv.Close()
	c, _ := Dial(context.Background(), wsURL)
	defer c.Close()
	msgs, err := c.History(context.Background(), "general", nil)
	if err != nil {
		t.Fatalf("History: %v", err)
	}
	a := msgs[0].Attachments[0]
	if a.URL != srv.URL+"/media/a1?sig=1" || a.DurationMS == nil || *a.DurationMS != 1200 {
		t.Errorf("attachment = %+v", a)
	}
}

func TestClientAttachmentURLsOverWS(t *testing.T) {
	gotD := make(chan map[string]any, 1)
	srv, wsURL := mockServer(t, func(conn *websocket.Conn) {
		_, msg, err := conn.ReadMessage()
		if err != nil {
			return
		}
		var req struct {
			Type string         `json:"type"`
			Ref  string         `json:"ref"`
			D    map[string]any `json:"d"`
		}
		json.Unmarshal(msg, &req)
		if req.Type != "attachment_urls" {
			t.Errorf("type = %q", req.Type)
		}
		gotD <- req.D
		reply, _ := json.Marshal(map[string]any{"type": "reply", "ref": req.Ref, "ok": true, "d": map[string]any{
			"urls": map[string]any{"a1": map[string]any{"url": "/media/a1?sig=2", "url_expires_at": "2026-12-14T02:00:00Z"}},
		}})
		conn.WriteMessage(websocket.TextMessage, reply)
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	})
	defer srv.Close()
	c, _ := Dial(context.Background(), wsURL)
	defer c.Close()
	urls, err := c.AttachmentURLs(context.Background(), []string{"a1"}, "")
	if err != nil {
		t.Fatalf("AttachmentURLs: %v", err)
	}
	d := <-gotD
	if _, ok := d["disposition"]; ok {
		t.Errorf("empty disposition should be omitted: %v", d)
	}
	if urls["a1"].URL != srv.URL+"/media/a1?sig=2" {
		t.Errorf("urls = %+v", urls)
	}
}

func TestClientUploadAndDeleteOverHTTP(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/channels/{channel}/attachments", func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "ApiKey-v1 tok" {
			t.Errorf("Authorization = %q", got)
		}
		io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusCreated)
		w.Write([]byte(`{"attachment":{"id":"a9","filename":"f.txt","content_type":"text/plain","size_bytes":2,"inline":false,"url":"/media/a9?sig=1","url_expires_at":"2026-12-14T00:15:00Z"}}`))
	})
	deleted := false
	mux.HandleFunc("DELETE /api/v1/channels/{channel}/attachments/{id}", func(w http.ResponseWriter, r *http.Request) {
		deleted = r.PathValue("id") == "a9"
		w.WriteHeader(http.StatusNoContent)
	})
	srv, wsURL := mockServerWithREST(t, func(conn *websocket.Conn) {
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}, mux)
	defer srv.Close()
	c, err := Dial(context.Background(), wsURL, WithAPIKey("tok"))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	a, err := c.UploadAttachment(context.Background(), "general", "f.txt", strings.NewReader("hi"), nil)
	if err != nil {
		t.Fatalf("UploadAttachment: %v", err)
	}
	if a.URL != srv.URL+"/media/a9?sig=1" {
		t.Errorf("URL = %q", a.URL)
	}
	if err := c.DeletePendingAttachment(context.Background(), "general", a.ID); err != nil {
		t.Fatalf("DeletePendingAttachment: %v", err)
	}
	if !deleted {
		t.Error("DELETE not received")
	}
}

func TestEventMessageNewResolvesAttachmentURLs(t *testing.T) {
	srv, wsURL := mockServer(t, func(conn *websocket.Conn) {
		push := `{"type":"message.new","d":{"id":5,"channel":"general","channel_type":"channel","from":"alice","body":"","sent_at":"2026-12-14T00:00:00Z","metadata":"{\"k\":1}","attachments":[{"id":"a1","filename":"c.png","content_type":"image/png","size_bytes":9007199254740991,"inline":true,"url":"/media/a1?exp=1&sig=x","url_expires_at":"2026-12-14T00:15:00Z"}]}}`
		conn.WriteMessage(websocket.TextMessage, []byte(push))
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	})
	defer srv.Close()
	c, _ := Dial(context.Background(), wsURL)
	defer c.Close()

	select {
	case ev := <-c.Events():
		m, err := ev.AsMessage()
		if err != nil {
			t.Fatalf("AsMessage: %v", err)
		}
		if len(m.Attachments) != 1 {
			t.Fatalf("attachments = %+v", m.Attachments)
		}
		a := m.Attachments[0]
		if a.URL != srv.URL+"/media/a1?exp=1&sig=x" {
			t.Errorf("URL = %q", a.URL)
		}
		if a.SizeBytes != 9007199254740991 {
			t.Errorf("SizeBytes = %d (precision lost)", a.SizeBytes)
		}
		var raw map[string]any
		json.Unmarshal(ev.Data, &raw)
		if raw["metadata"] != `{"k":1}` {
			t.Errorf("other fields not preserved: %v", raw["metadata"])
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no event")
	}
}
