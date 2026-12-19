// SPDX-License-Identifier: Apache-2.0
package client

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

const checklistToggleJSON = `{"message_id":123,"seq":45,"channel":"design","item_id":"A","checked":true,"changed":true,"done":1,"total":3,"completed":false,"checklist_state":[{"item_id":"A","checked":true,"checked_by":"kazw","checked_at":"2026-12-19T10:00:00Z"}],"reply_id":130,"reply_seq":46}`

func TestRESTClientChecklist(t *testing.T) {
	var paths []string
	var bodies []map[string]any
	mux := http.NewServeMux()
	handler := func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		bodies = append(bodies, b)
		_, _ = w.Write([]byte(checklistToggleJSON))
	}
	mux.HandleFunc("POST /api/v1/channels/{channel}/messages/{seq}/a2ui-checklist", handler)
	mux.HandleFunc("POST /api/v1/messages/{id}/a2ui-checklist", handler)
	mux.HandleFunc("POST /api/v1/messages/999/a2ui-checklist", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "question already answered", http.StatusConflict)
	})
	mux.HandleFunc("POST /api/v1/channels/{channel}/ask", func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		bodies = append(bodies, b)
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":1,"seq":2,"channel":"design","body":"b","prompt":{"kind":"checklist","mode":"checklist","question":"q","options":[{"id":"A","label":"x"}]}}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c := NewRESTClient(srv.URL)

	res, err := c.ToggleChecklistBySeq(context.Background(), "design", 45, "A", true)
	if err != nil {
		t.Fatalf("ToggleChecklistBySeq: %v", err)
	}
	if res.Done != 1 || res.Total != 3 || !res.Changed || res.ReplySeq != 46 || len(res.ChecklistState) != 1 || res.ChecklistState[0].CheckedBy != "kazw" {
		t.Errorf("res = %+v", res)
	}
	if !reflect.DeepEqual(bodies[0], map[string]any{"item_id": "A", "checked": true}) {
		t.Errorf("body = %v", bodies[0])
	}
	if _, err := c.ToggleChecklistByID(context.Background(), 123, "A", false); err != nil {
		t.Fatalf("ToggleChecklistByID: %v", err)
	}
	if !reflect.DeepEqual(bodies[1], map[string]any{"item_id": "A", "checked": false}) {
		t.Errorf("body = %v", bodies[1])
	}
	if paths[0] != "/api/v1/channels/design/messages/45/a2ui-checklist" || paths[1] != "/api/v1/messages/123/a2ui-checklist" {
		t.Errorf("paths = %v", paths)
	}
	if _, err := c.ToggleChecklistByID(context.Background(), 999, "A", true); !errors.Is(err, ErrConflict) {
		t.Errorf("err = %v, want ErrConflict", err)
	}

	asked, err := c.Ask(context.Background(), "design", "q", AskOpts{Options: []PromptOption{{Label: "x"}}, Checklist: true})
	if err != nil {
		t.Fatalf("Ask: %v", err)
	}
	if asked.Prompt.Kind != "checklist" || bodies[2]["checklist"] != true {
		t.Errorf("asked = %+v body = %v", asked, bodies[2])
	}
}
