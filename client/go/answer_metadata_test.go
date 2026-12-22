// SPDX-License-Identifier: Apache-2.0
package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/gorilla/websocket"
)

var workerSender = map[string]any{"account": "claude-work", "profile_revision": "13"}

func TestRESTClientAnswersCarrySenderMetadata(t *testing.T) {
	got := map[string]map[string]any{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		got[r.URL.Path] = b
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	c, ctx := NewRESTClient(srv.URL), context.Background()

	if _, err := c.SendAnswerBySeq(ctx, "dev", 4, AnswerRequest{Choices: []string{"A"}, SenderMetadata: workerSender}); err != nil {
		t.Fatal(err)
	}
	toggle := ChecklistToggleRequest{ItemID: "A", Checked: true, SenderMetadata: workerSender}
	if _, err := c.SendChecklistToggleBySeq(ctx, "dev", 5, toggle); err != nil {
		t.Fatal(err)
	}
	if _, err := c.SendChecklistToggleByID(ctx, 9, toggle); err != nil {
		t.Fatal(err)
	}
	if _, err := c.AnswerBySeq(ctx, "dev", 6, []string{"A"}, nil); err != nil {
		t.Fatal(err)
	}
	tick := map[string]any{"item_id": "A", "checked": true, "sender_metadata": workerSender}
	want := map[string]map[string]any{
		"/api/v1/channels/dev/messages/4/a2ui-respond":   {"choices": []any{"A"}, "sender_metadata": workerSender},
		"/api/v1/channels/dev/messages/5/a2ui-checklist": tick,
		"/api/v1/messages/9/a2ui-checklist":              tick,
		"/api/v1/channels/dev/messages/6/a2ui-respond":   {"choices": []any{"A"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("bodies:\n got %v\nwant %v", got, want)
	}
}

func TestClientAnswersCarrySenderMetadata(t *testing.T) {
	got := map[string]map[string]any{}
	up := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			var req struct {
				Type string         `json:"type"`
				Ref  string         `json:"ref"`
				D    map[string]any `json:"d"`
			}
			if conn.ReadJSON(&req) != nil {
				return
			}
			got[req.Type] = req.D
			_ = conn.WriteJSON(map[string]any{"type": "reply", "ref": req.Ref, "ok": true, "d": map[string]any{}})
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	c, err := Dial(ctx, "ws"+srv.URL[len("http"):])
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	if _, err := c.SendAnswer(ctx, "dev", 4, AnswerRequest{Choices: []string{"A"}, SenderMetadata: workerSender}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.SendChecklistToggle(ctx, "dev", 5, ChecklistToggleRequest{ItemID: "A", SenderMetadata: workerSender}); err != nil {
		t.Fatal(err)
	}
	want := map[string]map[string]any{
		"a2ui_respond":          {"channel": "dev", "seq": 4.0, "choices": []any{"A"}, "sender_metadata": workerSender},
		"a2ui_checklist_toggle": {"channel": "dev", "seq": 5.0, "item_id": "A", "checked": false, "sender_metadata": workerSender},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("requests:\n got %v\nwant %v", got, want)
	}
}
