// SPDX-License-Identifier: Apache-2.0
package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

func TestRESTClientReplyTo(t *testing.T) {
	got := map[string][]string{}
	mux := http.NewServeMux()
	record := func(key string, status int, resp any) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			var body struct {
				ReplyTo []string `json:"reply_to"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatalf("decode: %v", err)
			}
			got[key] = body.ReplyTo
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(resp)
		}
	}
	mux.HandleFunc("POST /api/v1/channels/{channel}/messages", record("send", http.StatusCreated, map[string]any{"id": 1, "seq": 1}))
	mux.HandleFunc("POST /api/v1/channels/{channel}/ask", record("ask", http.StatusCreated, map[string]any{"id": 2, "seq": 2}))
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := NewRESTClient(srv.URL, WithAPIKey("tok"))
	ctx := context.Background()
	if _, err := c.SendMessage(ctx, "general", "hi", &SendOpts{ReplyTo: []string{"flow", "kazw"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Ask(ctx, "general", "q", AskOpts{Options: []PromptOption{{Label: "x"}, {Label: "y"}}, ReplyTo: []string{"sharkfin"}}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got["send"], []string{"flow", "kazw"}) || !reflect.DeepEqual(got["ask"], []string{"sharkfin"}) {
		t.Fatalf("reply_to on the wire = %v", got)
	}
	if _, err := c.SendMessage(ctx, "general", "hi", nil); err != nil {
		t.Fatal(err)
	}
	if got["send"] != nil {
		t.Fatalf("reply_to sent without ReplyTo: %v", got["send"])
	}
}
