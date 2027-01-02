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

func TestRESTClientServiceCard(t *testing.T) {
	card := &ServiceCard{
		Layout: "full", Tone: "danger", Icon: "x_circle", Title: "Checks failed",
		Actor:  &ServiceCardActor{Username: "sam", DisplayName: "Sam", Verb: "commented"},
		Notice: &ServiceCardNotice{Text: "Changes tests"},
		Items:  []ServiceCardItem{{Label: "image", ActionLabel: "See the log", URL: "https://example.com/log"}},
		Action: &ServiceCardLink{Label: "Open run", URL: "/runs/7"}, ItemsOverflowCount: 7,
	}
	var sent map[string]json.RawMessage
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/channels/{channel}/messages", func(w http.ResponseWriter, r *http.Request) {
		sent = nil
		if err := json.NewDecoder(r.Body).Decode(&sent); err != nil {
			t.Errorf("decode: %v", err)
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":1,"seq":1}`))
	})
	mux.HandleFunc("GET /api/v1/channels/{channel}/messages", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`[{"id":1,"from":"svc","body":"text","sent_at":"","service_card":` + string(sent["service_card"]) + `}]`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c := NewRESTClient(srv.URL, WithAPIKey("tok"))

	if _, err := c.SendMessage(context.Background(), "general", "text", &SendOpts{ServiceCard: card}); err != nil {
		t.Fatal(err)
	}
	msgs, err := c.ListMessages(context.Background(), "general", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 1 || !reflect.DeepEqual(msgs[0].ServiceCard, card) {
		t.Fatalf("got %+v", msgs)
	}

	if _, err := c.SendMessage(context.Background(), "general", "text", &SendOpts{}); err != nil {
		t.Fatal(err)
	}
	if _, ok := sent["service_card"]; ok {
		t.Fatal("a message without a card sent one")
	}
}
