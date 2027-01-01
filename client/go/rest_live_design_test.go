// SPDX-License-Identifier: Apache-2.0
package client

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func TestRESTClientLiveDesigns(t *testing.T) {
	const session = `{"id":"ld_1","channel_id":"u","channel":"design","owner_identity_id":"i","owner":"cad-dev","owner_type":"agent","title":"Bracket","kind":"artifact","status":"live","revision":"9007199254740993","message_id":"4201","started_at":"2026-12-31T05:00:00Z","updated_at":"2026-12-31T05:04:00Z","attachment_id":"att_3"}`
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		asked = append(asked, r.Method+" "+r.URL.RequestURI()+" "+string(body))
		switch r.URL.Path {
		case "/api/v1/channels/design/live-designs":
			_, _ = io.WriteString(w, `{"sessions":[`+session+`]}`)
		case "/api/v1/live-designs/ld_1/errors":
			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, `{"recorded":true}`)
		default:
			_, _ = io.WriteString(w, session)
		}
	}))
	defer srv.Close()
	c := NewRESTClient(srv.URL, WithAPIKey("tok"))
	ctx := context.Background()
	check := func(d *LiveDesign, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		if d.ID != "ld_1" || d.Revision != 9007199254740993 || d.MessageID != 4201 || d.AttachmentID != "att_3" {
			t.Errorf("design = %+v", d)
		}
	}
	check(c.StartLiveDesign(ctx, StartLiveDesign{Channel: "design", Title: "Bracket", Kind: LiveDesignArtifact, AttachmentID: "att_3"}))
	check(c.GetLiveDesign(ctx, "ld_1"))
	revision, title := int64(4), "New"
	check(c.PublishLiveDesign(ctx, "ld_1", LiveDesignRevision{Revision: &revision, Title: &title}))
	check(c.EndLiveDesign(ctx, "ld_1", ""))
	check(c.EndLiveDesign(ctx, "ld_1", "att_9"))
	list, err := c.ListLiveDesigns(ctx, "design")
	if err != nil || len(list) != 1 {
		t.Fatalf("list = %+v, err = %v", list, err)
	}
	check(&list[0], nil)
	if ok, err := c.ReportLiveDesignError(ctx, "ld_1", 3, "bad", "No faces"); err != nil || !ok {
		t.Errorf("recorded = %v, err = %v", ok, err)
	}
	want := []string{
		`POST /api/v1/live-designs {"channel":"design","title":"Bracket","kind":"artifact","attachment_id":"att_3"}`,
		`GET /api/v1/live-designs/ld_1 `,
		`PATCH /api/v1/live-designs/ld_1 {"revision":4,"title":"New"}`,
		`POST /api/v1/live-designs/ld_1/end {}`,
		`POST /api/v1/live-designs/ld_1/end {"ended_snapshot_attachment_id":"att_9"}`,
		`GET /api/v1/channels/design/live-designs `,
		`POST /api/v1/live-designs/ld_1/errors {"code":"bad","message":"No faces","revision":"3"}`,
	}
	if !slices.Equal(asked, want) {
		t.Errorf("asked %q\nwant %q", asked, want)
	}

	changed, err := Event{Type: LiveDesignChangedEvent, Data: json.RawMessage(`{"session":` + session + `}`)}.AsLiveDesignChanged()
	check(changed, err)
	failed, err := Event{Type: LiveDesignErrorEvent, Data: json.RawMessage(`{"session_id":"ld_1","revision":"3","code":"bad","message":"No faces"}`)}.AsLiveDesignError()
	if err != nil || failed.Revision != 3 || failed.SessionID != "ld_1" || failed.Code != "bad" {
		t.Errorf("error event = %+v, err = %v", failed, err)
	}
}

func TestRESTClientLiveDesignCanWrite(t *testing.T) {
	for body, want := range map[string]bool{`{"id":"ld_1","can_write":true}`: true, `{"id":"ld_1"}`: false} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, body) }))
		d, err := NewRESTClient(srv.URL).GetLiveDesign(context.Background(), "ld_1")
		srv.Close()
		if err != nil || d.CanWrite != want {
			t.Errorf("%s: design = %+v, err = %v", body, d, err)
		}
	}
}

func TestRESTClientCheckLiveDesignOwnerSession(t *testing.T) {
	var asked, answer string
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		asked = r.Method + " " + r.URL.RequestURI() + " " + string(body)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, answer)
	}))
	defer srv.Close()
	c := NewRESTClient(srv.URL, WithAPIKey("tok"))

	answer = `{"outcome":"live","status":"live","session_id":"ld_1"}`
	got, err := c.CheckLiveDesignOwnerSession(context.Background(), LiveDesignOwnerCheck{SessionID: "ld_1", ChannelID: "u", PreviewRef: "pvw_1"})
	if err != nil || *got != (LiveDesignOwnerSession{Outcome: LiveDesignOwnerLive, Status: "live", SessionID: "ld_1"}) {
		t.Errorf("got %+v, err = %v", got, err)
	}
	if want := `POST /api/v1/live-designs/owner-check {"session_id":"ld_1","channel_id":"u","preview_ref":"pvw_1"}`; asked != want {
		t.Errorf("asked %q, want %q", asked, want)
	}

	answer = `{"outcome":"live","status":"live","session_id":"ld_1","can_write":true}`
	got, err = c.CheckLiveDesignOwnerSession(context.Background(), LiveDesignOwnerCheck{SessionID: "ld_1", ChannelID: "u", ExpectedOwnerAuthID: "mtls:cad-dev"})
	if err != nil || *got != (LiveDesignOwnerSession{Outcome: LiveDesignOwnerLive, Status: "live", SessionID: "ld_1", CanWrite: true}) {
		t.Errorf("got %+v, err = %v", got, err)
	}
	if want := `POST /api/v1/live-designs/owner-check {"session_id":"ld_1","channel_id":"u","expected_owner_auth_id":"mtls:cad-dev"}`; asked != want {
		t.Errorf("asked %q, want %q", asked, want)
	}

	for _, outcome := range []string{LiveDesignOwnerInactive, LiveDesignOwnerIndeterminate} {
		answer = `{"outcome":"` + outcome + `"}`
		got, err = c.CheckLiveDesignOwnerSession(context.Background(), LiveDesignOwnerCheck{SessionID: "ld_1", ChannelID: "u"})
		if err != nil || *got != (LiveDesignOwnerSession{Outcome: outcome}) {
			t.Errorf("got %+v, err = %v", got, err)
		}
	}
	if want := `POST /api/v1/live-designs/owner-check {"session_id":"ld_1","channel_id":"u"}`; asked != want {
		t.Errorf("asked %q, want %q", asked, want)
	}

	status, answer = http.StatusForbidden, "permission denied"
	if got, err = c.CheckLiveDesignOwnerSession(context.Background(), LiveDesignOwnerCheck{SessionID: "ld_1", ChannelID: "u"}); err == nil {
		t.Errorf("a refusal gave %+v", got)
	}
}
