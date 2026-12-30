// SPDX-License-Identifier: Apache-2.0
package client

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestRESTClientWebhookFormats(t *testing.T) {
	var asked string
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/webhooks", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		asked = r.Method + " " + string(body)
		_, _ = io.WriteString(w, `{"id":"w1","url":"https://a.example","active":true,"format":"legacy"}`)
	})
	mux.HandleFunc("PATCH /api/v1/webhooks/{id}", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("id") != "w1" {
			http.Error(w, "webhook not found", http.StatusNotFound)
			return
		}
		body, _ := io.ReadAll(r.Body)
		asked = r.Method + " " + string(body)
		_, _ = io.WriteString(w, `{"id":"w1","url":"https://a.example","active":true,"format":"proto"}`)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c := NewRESTClient(srv.URL, WithAPIKey("tok"))
	ctx := context.Background()

	want := Webhook{ID: "w1", URL: "https://a.example", Active: true, Format: WebhookFormatLegacy}
	if got, err := c.CreateWebhook(ctx, "https://a.example", ""); err != nil || *got != want {
		t.Fatalf("CreateWebhook = %+v, %v", got, err)
	}
	if asked != `POST {"url":"https://a.example"}` {
		t.Errorf("without a format asked %s", asked)
	}
	if _, err := c.CreateWebhook(ctx, "https://a.example", WebhookFormatProto); err != nil {
		t.Fatal(err)
	}
	if asked != `POST {"format":"proto","url":"https://a.example"}` {
		t.Errorf("with a format asked %s", asked)
	}
	want.Format = WebhookFormatProto
	if got, err := c.SetWebhookFormat(ctx, "w1", WebhookFormatProto); err != nil || *got != want {
		t.Fatalf("SetWebhookFormat = %+v, %v", got, err)
	}
	if asked != `PATCH {"format":"proto"}` {
		t.Errorf("SetWebhookFormat asked %s", asked)
	}
	if _, err := c.SetWebhookFormat(ctx, "other", WebhookFormatProto); !errors.Is(err, ErrNotFound) {
		t.Errorf("SetWebhookFormat(other) err = %v, want ErrNotFound", err)
	}
}

func TestRESTClientAPIKeys(t *testing.T) {
	const key = `"id":"k1","name":"ci","principal":"bot","key_prefix":"sfk_ab","scopes":["agent-build"],"created_at":"2026-01-01T00:00:00Z"`
	var asked string
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/api-keys", func(w http.ResponseWriter, r *http.Request) {
		asked = r.URL.RequestURI()
		_, _ = io.WriteString(w, `[{`+key+`,"revoked_at":"2026-01-02T00:00:00Z"}]`)
	})
	mux.HandleFunc("POST /api/v1/api-keys", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		asked = string(body)
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{`+key+`,"key":"sfk_test-secret"}`)
	})
	mux.HandleFunc("DELETE /api/v1/api-keys/{id}", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("id") != "k1" {
			http.Error(w, "api key not found", http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c := NewRESTClient(srv.URL, WithAPIKey("tok"))
	ctx := context.Background()

	keys, err := c.ListAPIKeys(ctx, "bot")
	if err != nil || len(keys) != 1 {
		t.Fatalf("ListAPIKeys = %+v, %v", keys, err)
	}
	if k := keys[0]; k.ID != "k1" || k.Principal != "bot" || k.ExpiresAt != nil || k.RevokedAt == nil {
		t.Errorf("ListAPIKeys[0] = %+v", k)
	}
	if asked != "/api/v1/api-keys?principal=bot" {
		t.Errorf("ListAPIKeys(bot) asked %s", asked)
	}
	if _, err := c.ListAPIKeys(ctx, ""); err != nil || asked != "/api/v1/api-keys" {
		t.Errorf("ListAPIKeys() asked %s, err %v", asked, err)
	}

	req := CreateAPIKeyRequest{Name: "ci", Principal: "bot", Scopes: []string{"agent-build"}}
	made, err := c.CreateAPIKey(ctx, req)
	if err != nil || made.Key != "sfk_test-secret" || made.ID != "k1" {
		t.Fatalf("CreateAPIKey = %+v, %v", made, err)
	}
	if asked != `{"name":"ci","principal":"bot","scopes":["agent-build"]}` {
		t.Errorf("CreateAPIKey without expiry asked %s", asked)
	}
	at := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	req.ExpiresAt = &at
	if _, err := c.CreateAPIKey(ctx, req); err != nil {
		t.Fatal(err)
	}
	if asked != `{"name":"ci","principal":"bot","scopes":["agent-build"],"expires_at":"2027-01-01T00:00:00Z"}` {
		t.Errorf("CreateAPIKey asked %s", asked)
	}

	if err := c.RevokeAPIKey(ctx, "k1"); err != nil {
		t.Fatal(err)
	}
	if err := c.RevokeAPIKey(ctx, "other"); !errors.Is(err, ErrNotFound) {
		t.Errorf("RevokeAPIKey(other) err = %v, want ErrNotFound", err)
	}
}
