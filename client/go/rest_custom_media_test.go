// SPDX-License-Identifier: Apache-2.0
package client

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

const wireSticker = `{"id":"cm_1","kind":"CUSTOM_MEDIA_KIND_STICKER","scope":"CUSTOM_MEDIA_SCOPE_TEAM","team_id":"tm_1","name":"ship-it","alt_text":"Ship it","animated":true,"width":320,"height":200,"bytes":"2048","media_url":"/api/v1/custom-media/cm_1/content","still_url":"/api/v1/custom-media/cm_1/still","created_at":"2026-12-01T09:00:00Z"}`

func TestRESTClientCustomMedia(t *testing.T) {
	var asked, parts []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.Method+" "+r.URL.RequestURI())
		switch r.Method {
		case http.MethodGet:
			_, _ = io.WriteString(w, `{"assets":[`+wireSticker+`],"next_cursor":"7"}`)
		case http.MethodPost:
			mr, err := r.MultipartReader()
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			for p, err := mr.NextPart(); err == nil; p, err = mr.NextPart() {
				v, _ := io.ReadAll(p)
				parts = append(parts, p.FormName()+"="+string(v)+p.Header.Get("Content-Type"))
			}
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, wireSticker)
		case http.MethodDelete:
			if strings.HasSuffix(r.URL.Path, "/gone") {
				http.Error(w, "no such custom emoji or sticker", http.StatusNotFound)
				return
			}
			_, _ = io.WriteString(w, `{"id":"cm_1","retired":true}`)
		}
	}))
	defer srv.Close()
	c := NewRESTClient(srv.URL, WithAPIKey("tok"))
	ctx := context.Background()
	want := CustomMediaAsset{
		ID: "cm_1", Kind: CustomMediaSticker, TeamID: "tm_1", Name: "ship-it", AltText: "Ship it", Animated: true, Width: 320, Height: 200,
		Bytes: 2048, CreatedAt: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC),
		MediaURL: srv.URL + "/api/v1/custom-media/cm_1/content", StillURL: srv.URL + "/api/v1/custom-media/cm_1/still",
	}

	page, err := c.ListCustomMedia(ctx, &ListCustomMediaOptions{Kind: CustomMediaSticker, Query: "ship", TeamID: "tm_1", Limit: 10, Cursor: "9"})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Assets) != 1 || page.Assets[0] != want || page.NextCursor != "7" {
		t.Errorf("page = %+v", page)
	}
	if _, err := c.ListCustomMedia(ctx, &ListCustomMediaOptions{FortOnly: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ListCustomMedia(ctx, nil); err != nil {
		t.Fatal(err)
	}

	asset, err := c.UploadCustomMedia(ctx, strings.NewReader("DATA:"), UploadCustomMediaOptions{Kind: CustomMediaSticker, Name: "ship-it", AltText: "Ship it", TeamID: "tm_1"})
	if err != nil || *asset != want {
		t.Errorf("asset = %+v, err = %v", asset, err)
	}
	wantParts := []string{"scope=CUSTOM_MEDIA_SCOPE_TEAM", "team_id=tm_1", "kind=CUSTOM_MEDIA_KIND_STICKER", "name=ship-it", "alt_text=Ship it", "file=DATA:image/webp"}
	if !reflect.DeepEqual(parts, wantParts) {
		t.Errorf("parts = %q, want %q", parts, wantParts)
	}

	if err := c.RetireCustomMedia(ctx, "cm_1"); err != nil {
		t.Error(err)
	}
	if err := c.RetireCustomMedia(ctx, "gone"); !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want not found", err)
	}
	wantAsked := []string{
		"GET /api/v1/custom-media?cursor=9&kind=CUSTOM_MEDIA_KIND_STICKER&limit=10&q=ship&team_id=tm_1",
		"GET /api/v1/custom-media?scope=CUSTOM_MEDIA_SCOPE_FORT",
		"GET /api/v1/custom-media",
		"POST /api/v1/custom-media",
		"DELETE /api/v1/custom-media/cm_1",
		"DELETE /api/v1/custom-media/gone",
	}
	if !reflect.DeepEqual(asked, wantAsked) {
		t.Errorf("asked = %q, want %q", asked, wantAsked)
	}
}
