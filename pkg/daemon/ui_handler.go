// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"strings"
)

// uiHealthResponse is the JSON body the shell's service tracker expects
// from GET /ui/health. The tracker decodes this to discover the service's
// frontend manifest and WebSocket paths for proxying.
type uiHealthResponse struct {
	Status           string   `json:"status"`
	Name             string   `json:"name"`
	Label            string   `json:"label"`
	Route            string   `json:"route"`
	WSPaths          []string `json:"ws_paths"`
	NotificationPath string   `json:"notification_path,omitempty"`
}

// registerUIRoutes adds the /ui/health probe and static file serving.
// If uiDir is set, files are served from disk (dev mode).
// Otherwise, embeddedFS is used (production mode with go:embed).
// If both are empty/nil, only /ui/health is registered.
func registerUIRoutes(mux *http.ServeMux, uiDir string, embeddedFS fs.FS) {
	mux.HandleFunc("GET /ui/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(uiHealthResponse{
			Status:           "ok",
			Name:             "sharkfin",
			Label:            "Chat",
			Route:            "/chat",
			WSPaths:          []string{"/ws", "/presence"},
			NotificationPath: "/notifications/subscribe",
		})
	})

	var fileServer http.Handler
	var hasIndex bool
	if uiDir != "" {
		dirFS := http.Dir(uiDir)
		fileServer = http.FileServer(dirFS)
		if f, err := dirFS.Open("index.html"); err == nil {
			hasIndex = true
			_ = f.Close()
		}
	} else if embeddedFS != nil {
		sub, err := fs.Sub(embeddedFS, "dist")
		if err == nil {
			fileServer = http.FileServer(http.FS(sub))
			if _, statErr := fs.Stat(sub, "index.html"); statErr == nil {
				hasIndex = true
			}
		}
	}

	if fileServer != nil {
		mux.Handle("/ui/", http.StripPrefix("/ui/", cacheControl(fileServer)))
		if hasIndex {
			served := cacheControl(fileServer)
			mux.Handle("GET /{$}", served)
			mux.Handle("GET /assets/", served)
			mux.HandleFunc("GET /channels/{channel}", func(w http.ResponseWriter, r *http.Request) {
				r2 := r.Clone(r.Context())
				r2.URL.Path = "/"
				r2.URL.RawPath = "/"
				served.ServeHTTP(w, r2)
			})
		}
	}
}

// cacheControl wraps a file server with appropriate Cache-Control headers.
// Content-hashed assets get immutable caching; everything else gets no-cache.
func cacheControl(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if strings.HasPrefix(path, "assets/") || strings.HasPrefix(path, "/assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		next.ServeHTTP(w, r)
	})
}
