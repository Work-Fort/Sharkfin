// SPDX-License-Identifier: Apache-2.0
package client

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRESTClientPresence(t *testing.T) {
	var gotQuery, gotBody string
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/presence", func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		w.Write([]byte(`{"users":[{"username":"a","type":"agent","online":true,"state":"working","work_item":"wi_1","last_seen":"2026-12-14T00:00:00Z","connections":{"ws":1,"watch":2,"presence":false}}]}`))
	})
	mux.HandleFunc("GET /api/v1/presence/{target}", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("target") != "sharkfin" {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		w.Write([]byte(`{"username":"agent-sharkfin-claude","type":"agent","online":true,"connections":{"ws":0,"watch":1,"presence":false},"resolved_handle":"sharkfin"}`))
	})
	mux.HandleFunc("PUT /api/v1/me/state", func(w http.ResponseWriter, r *http.Request) {
		var b map[string]string
		_ = json.NewDecoder(r.Body).Decode(&b)
		raw, _ := json.Marshal(b)
		gotBody = string(raw)
		w.Write([]byte(`{"username":"me","type":"agent","online":false,"state":"waking","work_item":"wi_2","connections":{"ws":0,"watch":0,"presence":false}}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c := NewRESTClient(srv.URL, WithAPIKey("tok"))
	ctx := context.Background()

	online := true
	users, err := c.ListPresence(ctx, &PresenceListOptions{Online: &online, Type: "agent"})
	if err != nil {
		t.Fatal(err)
	}
	if gotQuery != "online=true&type=agent" {
		t.Errorf("query = %q", gotQuery)
	}
	if len(users) != 1 || users[0].WorkItem != "wi_1" || users[0].Connections.Watch != 2 {
		t.Errorf("users = %+v", users)
	}

	e, err := c.GetPresence(ctx, "@sharkfin")
	if err != nil {
		t.Fatal(err)
	}
	if e.ResolvedHandle != "sharkfin" || e.Username != "agent-sharkfin-claude" {
		t.Errorf("entry = %+v", e)
	}
	if _, err := c.GetPresence(ctx, "nobody"); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetPresence(nobody) err = %v, want ErrNotFound", err)
	}

	me, err := c.SetMyState(ctx, "waking", "wi_2")
	if err != nil {
		t.Fatal(err)
	}
	if gotBody != `{"state":"waking","work_item":"wi_2"}` || me.State != "waking" {
		t.Errorf("body = %s, entry = %+v", gotBody, me)
	}
}
