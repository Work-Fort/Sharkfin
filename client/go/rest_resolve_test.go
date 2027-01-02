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

const resolveResponseJSON = `{"message_id":123,"seq":45,"channel":"design","channel_uuid":"u-1","summary":"Approved in Flow by @kazw","resolved_by":"kazw","silent":true,"source":"flow","response":{"message_id":123,"responder":"kazw","choices":["A"],"other_text":"Approved in Flow by @kazw","responded_at":"2026-12-19T10:00:00Z"}}`

func TestRESTClientResolve(t *testing.T) {
	var paths []string
	var bodies []map[string]any
	mux := http.NewServeMux()
	handler := func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		bodies = append(bodies, b)
		w.Write([]byte(resolveResponseJSON))
	}
	mux.HandleFunc("POST /api/v1/channels/{channel}/messages/{seq}/a2ui-resolve", handler)
	mux.HandleFunc("POST /api/v1/messages/{id}/a2ui-resolve", handler)
	mux.HandleFunc("POST /api/v1/messages/999/a2ui-resolve", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "question already answered", http.StatusConflict)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c := NewRESTClient(srv.URL)

	silent := false
	res, err := c.ResolveBySeq(context.Background(), "design", 45, ResolvePromptRequest{
		Summary: "Approved in Flow by @kazw", ResolvedBy: "kazw", Silent: &silent, Choices: []string{"A"}, Source: "flow",
	})
	if err != nil {
		t.Fatalf("ResolveBySeq: %v", err)
	}
	if res.MessageID != 123 || res.Seq != 45 || res.Channel != "design" || res.ChannelUUID != "u-1" ||
		res.ResolvedBy != "kazw" || !res.Silent || res.Source != "flow" || res.Summary != "Approved in Flow by @kazw" {
		t.Errorf("res = %+v", res)
	}
	if res.Response.Responder != "kazw" || !reflect.DeepEqual(res.Response.Choices, []string{"A"}) || res.Response.ReplyMessageID != nil {
		t.Errorf("response = %+v", res.Response)
	}
	want := map[string]any{"summary": "Approved in Flow by @kazw", "resolved_by": "kazw", "silent": false, "choices": []any{"A"}, "source": "flow"}
	if !reflect.DeepEqual(bodies[0], want) {
		t.Errorf("body = %v", bodies[0])
	}

	// Defaults are omitted so the server applies them (silent: true).
	if _, err := c.ResolveByID(context.Background(), 123, ResolvePromptRequest{Summary: "done", ResolvedBy: "kazw"}); err != nil {
		t.Fatalf("ResolveByID: %v", err)
	}
	if !reflect.DeepEqual(bodies[1], map[string]any{"summary": "done", "resolved_by": "kazw"}) {
		t.Errorf("body = %v", bodies[1])
	}
	if paths[0] != "/api/v1/channels/design/messages/45/a2ui-resolve" || paths[1] != "/api/v1/messages/123/a2ui-resolve" {
		t.Errorf("paths = %v", paths)
	}

	_, err = c.ResolveByID(context.Background(), 999, ResolvePromptRequest{Summary: "x", ResolvedBy: "kazw"})
	if !errors.Is(err, ErrConflict) {
		t.Errorf("err = %v, want ErrConflict", err)
	}
}

func TestRESTClientGetAttachment(t *testing.T) {
	var queries []string
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/attachments/{id}", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("id") != "att_1" {
			http.Error(w, "attachment not found", http.StatusNotFound)
			return
		}
		queries = append(queries, r.URL.RawQuery)
		w.Write([]byte(`{"id":"att_1","filename":"cut.mp4","content_type":"video/mp4","size_bytes":42,"width":1920,"height":1080,"duration_ms":5000,"inline":true,"url":"/media/att_1?sig=1","url_expires_at":"2026-12-19T11:00:00Z","status":"attached","channel":"design","channel_uuid":"u-1"}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c := NewRESTClient(srv.URL)

	m, err := c.GetAttachment(context.Background(), "att_1", nil)
	if err != nil {
		t.Fatalf("GetAttachment: %v", err)
	}
	if m.ID != "att_1" || m.Filename != "cut.mp4" || m.ContentType != "video/mp4" || m.SizeBytes != 42 ||
		*m.Width != 1920 || *m.Height != 1080 || *m.DurationMS != 5000 || !m.Inline ||
		m.Status != "attached" || m.Channel != "design" || m.ChannelUUID != "u-1" || m.URLExpiresAt != "2026-12-19T11:00:00Z" {
		t.Errorf("m = %+v", m)
	}
	if m.URL != srv.URL+"/media/att_1?sig=1" {
		t.Errorf("url = %q, want absolute", m.URL)
	}
	if _, err := c.GetAttachment(context.Background(), "att_1", &GetAttachmentOpts{Disposition: DispositionAttachment, Proxy: true}); err != nil {
		t.Fatalf("GetAttachment: %v", err)
	}
	if queries[0] != "" || queries[1] != "disposition=attachment&proxy=true" {
		t.Errorf("queries = %v", queries)
	}
	if _, err := c.GetAttachment(context.Background(), "att_2", nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

func TestRESTClientWithdraw(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Write([]byte(`{"message_id":123,"seq":45,"channel":"design","resolved_by":"asker","response":{"message_id":123,"responder":"asker","choices":[],"withdrawn":true,"reason":"moved"}}`))
	}))
	defer srv.Close()
	res, err := NewRESTClient(srv.URL).ResolveBySeq(context.Background(), "design", 45, ResolvePromptRequest{Withdrawn: true, Summary: "moved"})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(body, map[string]any{"withdrawn": true, "summary": "moved"}) {
		t.Errorf("body = %v", body)
	}
	if !res.Response.Withdrawn || res.Response.Reason == nil || *res.Response.Reason != "moved" {
		t.Errorf("response = %+v", res.Response)
	}
}

func TestRESTClientDecisionCard(t *testing.T) {
	bodies := map[string]map[string]any{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		bodies[r.URL.Path] = b
		switch r.URL.Path {
		case "/api/v1/messages/123/a2ui-outcome":
			w.Write([]byte(`{"message_id":123,"response":{"id":7,"message_id":123,"responder":"kazw","choices":["A"],"note":"Nice","outcome":{"verb":"approved","steps":[{"label":"Build","state":"current"}]},"responded_at":"2026-12-19T10:00:00Z"}}`))
		case "/api/v1/messages/124/a2ui-outcome":
			http.Error(w, "question not answered", http.StatusConflict)
		default:
			w.Write([]byte(`{"id":123,"seq":45,"channel":"design"}`))
		}
	}))
	defer srv.Close()
	c := NewRESTClient(srv.URL)
	ctx := context.Background()

	_, err := c.Ask(ctx, "design", "Right?", AskOpts{
		Options: []PromptOption{{Label: "Approve", AllowNote: true}, {Label: "Send back", RequiresNote: true}},
		Header:  &PromptHeader{Title: "Work", Icon: "workflow"},
		Steps:   []PromptStep{{Label: "Build", State: PromptStepUpcoming}},
	})
	if err != nil {
		t.Fatalf("Ask: %v", err)
	}
	ask := bodies["/api/v1/channels/design/ask"]
	if !reflect.DeepEqual(ask["header"], map[string]any{"title": "Work", "icon": "workflow"}) ||
		!reflect.DeepEqual(ask["steps"], []any{map[string]any{"label": "Build", "state": "upcoming"}}) ||
		!reflect.DeepEqual(ask["options"], []any{map[string]any{"label": "Approve", "allow_note": true}, map[string]any{"label": "Send back", "requires_note": true}}) {
		t.Errorf("ask = %v", ask)
	}

	out := PromptOutcome{Verb: "approved", Steps: []PromptStep{{Label: "Build", State: PromptStepCurrent}}}
	res, err := c.UpdatePromptOutcome(ctx, 123, UpdatePromptOutcomeRequest{ResponseID: 7, Outcome: out})
	if err != nil {
		t.Fatalf("UpdatePromptOutcome: %v", err)
	}
	if res.Response.ID != 7 || res.Response.Note != "Nice" || !reflect.DeepEqual(res.Response.Outcome, &out) {
		t.Errorf("response = %+v", res.Response)
	}
	if _, err := c.UpdatePromptOutcome(ctx, 124, UpdatePromptOutcomeRequest{Outcome: out}); !errors.Is(err, ErrConflict) {
		t.Errorf("unanswered: %v", err)
	}
}
