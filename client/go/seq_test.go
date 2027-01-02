// SPDX-License-Identifier: Apache-2.0
package client

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRESTClientSeq(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/channels/{channel}/messages", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(map[string]any{"id": 900, "seq": 7, "channel": r.PathValue("channel")})
	})
	mux.HandleFunc("GET /api/v1/channels/{channel}/messages", func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("before_seq"); got != "5" {
			t.Errorf("before_seq = %q, want 5", got)
		}
		if got := r.URL.Query().Get("after_seq"); got != "2" {
			t.Errorf("after_seq = %q, want 2", got)
		}
		json.NewEncoder(w).Encode([]map[string]any{{"id": 800, "seq": 3, "from": "a", "body": "x", "sent_at": "t"}})
	})
	mux.HandleFunc("GET /api/v1/channels/{channel}/messages/{seq}", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"id": 801, "seq": 4, "channel": r.PathValue("channel"), "from": "a", "body": "y", "sent_at": "t"})
	})
	mux.HandleFunc("POST /api/v1/channels/{channel}/messages/{seq}/reactions", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		if body["emoji"] != "+1" || body["toggle"] != true {
			t.Errorf("body = %v", body)
		}
		json.NewEncoder(w).Encode(map[string]any{"message_id": 801, "seq": 4, "channel": "dev", "added": true, "changed": true, "reactions": []any{}})
	})
	mux.HandleFunc("DELETE /api/v1/channels/{channel}/messages/{seq}/reactions/{emoji}", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("emoji") != "👍" {
			t.Errorf("emoji = %q", r.PathValue("emoji"))
		}
		json.NewEncoder(w).Encode(map[string]any{"message_id": 801, "seq": 4, "channel": "dev", "reactions": []any{}})
	})
	mux.HandleFunc("GET /api/v1/channels/{channel}/messages/{seq}/reactions", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"message_id": 801, "seq": 4, "channel": "dev", "reactions": []any{map[string]any{"emoji": "👍", "count": 1, "users": []string{"a"}}}})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c := NewRESTClient(srv.URL, WithAPIKey("tok"))
	ctx := context.Background()

	sent, err := c.SendMessageResult(ctx, "dev", "hi", nil)
	if err != nil || sent.ID != 900 || sent.Seq != 7 || sent.Channel != "dev" {
		t.Fatalf("SendMessageResult = %+v, %v", sent, err)
	}
	b, a := int64(5), int64(2)
	msgs, err := c.ListMessages(ctx, "dev", &HistoryOpts{BeforeSeq: &b, AfterSeq: &a})
	if err != nil || len(msgs) != 1 || msgs[0].Seq != 3 {
		t.Fatalf("ListMessages = %+v, %v", msgs, err)
	}
	m, err := c.GetMessageBySeq(ctx, "dev", 4)
	if err != nil || m.ID != 801 || m.Seq != 4 || m.Channel != "dev" {
		t.Fatalf("GetMessageBySeq = %+v, %v", m, err)
	}
	res, err := c.AddReactionBySeq(ctx, "dev", 4, "+1", true)
	if err != nil || res.Seq != 4 || !res.Added {
		t.Fatalf("AddReactionBySeq = %+v, %v", res, err)
	}
	if _, err := c.RemoveReactionBySeq(ctx, "dev", 4, "👍"); err != nil {
		t.Fatalf("RemoveReactionBySeq: %v", err)
	}
	res, err = c.ListReactionsBySeq(ctx, "dev", 4)
	if err != nil || len(res.Reactions) != 1 || res.Reactions[0].Count != 1 {
		t.Fatalf("ListReactionsBySeq = %+v, %v", res, err)
	}
}

func TestBatchListReactions(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got = r.Method + " " + r.URL.Path + " " + string(body)
		if strings.Contains(string(body), "[]") {
			io.WriteString(w, `{"messages":[]}`)
			return
		}
		io.WriteString(w, `{"messages":[{"message_id":801,"seq":4,"channel":"dev","reactions":[{"emoji":"👍","count":1,"users":["a"]}]}]}`)
	}))
	defer srv.Close()
	c := NewRESTClient(srv.URL, WithAPIKey("tok"))

	list, err := c.BatchListReactions(context.Background(), []int64{801, 802})
	if err != nil || len(list) != 1 || list[0].MessageID != 801 || list[0].Seq != 4 || len(list[0].Reactions) != 1 || list[0].Reactions[0].Emoji != "👍" {
		t.Fatalf("BatchListReactions = %+v, %v", list, err)
	}
	if want := `POST /api/v1/messages/reactions/batch {"message_ids":[801,802]}`; got != want {
		t.Fatalf("asked %s, want %s", got, want)
	}
	if list, err = c.BatchListReactions(context.Background(), nil); err != nil || len(list) != 0 {
		t.Fatalf("no IDs: %+v, %v", list, err)
	}
	if want := `POST /api/v1/messages/reactions/batch {"message_ids":[]}`; got != want {
		t.Fatalf("asked %s, want %s", got, want)
	}
}
