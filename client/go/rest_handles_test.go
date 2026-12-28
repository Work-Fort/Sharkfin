// SPDX-License-Identifier: Apache-2.0
package client

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRESTClientDeleteHandle(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("DELETE /api/v1/handles/{slug}", func(w http.ResponseWriter, r *http.Request) {
		switch r.PathValue("slug") {
		case "free":
			w.WriteHeader(http.StatusNoContent)
		case "held":
			http.Error(w, "handle is held", http.StatusConflict)
		default:
			http.Error(w, "handle not found", http.StatusNotFound)
		}
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c := NewRESTClient(srv.URL, WithAPIKey("tok"))
	ctx := context.Background()

	if err := c.DeleteHandle(ctx, "@free"); err != nil {
		t.Fatal(err)
	}
	if err := c.DeleteHandle(ctx, "held"); !errors.Is(err, ErrConflict) {
		t.Errorf("DeleteHandle(held) err = %v, want ErrConflict", err)
	}
	if err := c.DeleteHandle(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Errorf("DeleteHandle(missing) err = %v, want ErrNotFound", err)
	}
}
