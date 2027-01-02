// SPDX-License-Identifier: Apache-2.0
package client

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRESTClientPreferences(t *testing.T) {
	asked, answer := "", `{"decisions_newest_first":true}`
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		asked = r.Method + " " + r.URL.Path + " " + string(body)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, answer)
	}))
	defer srv.Close()
	c := NewRESTClient(srv.URL, WithAPIKey("tok"))
	ctx := context.Background()

	if p, err := c.GetMyPreferences(ctx); err != nil || !p.DecisionsNewestFirst {
		t.Fatalf("GetMyPreferences = %+v, %v", p, err)
	}
	if asked != "GET /api/v1/me/preferences " {
		t.Errorf("GetMyPreferences asked %q", asked)
	}
	off := false
	answer = `{"decisions_newest_first":false}`
	if p, err := c.UpdateMyPreferences(ctx, UserPreferencesPatch{DecisionsNewestFirst: &off}); err != nil || p.DecisionsNewestFirst {
		t.Fatalf("UpdateMyPreferences = %+v, %v", p, err)
	}
	if asked != `PATCH /api/v1/me/preferences {"decisions_newest_first":false}` {
		t.Errorf("UpdateMyPreferences asked %q", asked)
	}
	if _, err := c.UpdateMyPreferences(ctx, UserPreferencesPatch{}); err != nil {
		t.Fatal(err)
	}
	if asked != `PATCH /api/v1/me/preferences {}` {
		t.Errorf("an empty patch asked %q", asked)
	}
	status = http.StatusInternalServerError
	if _, err := c.GetMyPreferences(ctx); err == nil {
		t.Error("GetMyPreferences hid an error")
	}
	if _, err := c.UpdateMyPreferences(ctx, UserPreferencesPatch{DecisionsNewestFirst: &off}); err == nil {
		t.Error("UpdateMyPreferences hid an error")
	}
}

func TestEventAsUserPreferences(t *testing.T) {
	for _, want := range []bool{true, false} {
		data, _ := json.Marshal(map[string]any{"preferences": map[string]bool{"decisions_newest_first": want}})
		p, err := Event{Type: "user_preferences.updated", Data: data}.AsUserPreferences()
		if err != nil || p.DecisionsNewestFirst != want {
			t.Errorf("AsUserPreferences(%s) = %+v, %v", data, p, err)
		}
	}
	if _, err := (Event{Data: json.RawMessage(`[]`)}).AsUserPreferences(); err == nil {
		t.Error("AsUserPreferences accepted an array")
	}
}
