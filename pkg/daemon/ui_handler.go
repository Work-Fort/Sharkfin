// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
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
	Version          string   `json:"version,omitempty"`
	UIHash           string   `json:"ui_hash,omitempty"`
}

func computeUIHash(uiDir string, embeddedFS fs.FS) string {
	candidates := []string{"index.html", "remoteEntry.js"}
	h := sha256.New()
	hashedAny := false
	for _, name := range candidates {
		var data []byte
		if uiDir != "" {
			b, err := os.ReadFile(filepath.Join(uiDir, name))
			if err == nil {
				data = b
			}
		} else if embeddedFS != nil {
			f, err := embeddedFS.Open("dist/" + name)
			if err == nil {
				b, readErr := io.ReadAll(io.LimitReader(f, 4<<20))
				_ = f.Close()
				if readErr == nil {
					data = b
				}
			}
		}
		if len(data) > 0 {
			hashedAny = true
			_, _ = h.Write([]byte(name))
			_, _ = h.Write([]byte{0})
			_, _ = h.Write(data)
		}
	}
	if !hashedAny {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// registerUIRoutes adds the /ui/health probe and static file serving.
// If uiDir is set, files are served from disk (dev mode).
// Otherwise, embeddedFS is used (production mode with go:embed).
// If both are empty/nil, only /ui/health is registered.
func registerUIRoutes(mux *http.ServeMux, uiDir string, embeddedFS fs.FS, version string) {
	uiHash := computeUIHash(uiDir, embeddedFS)
	mux.HandleFunc("GET /ui/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-cache")
		json.NewEncoder(w).Encode(uiHealthResponse{
			Status:           "ok",
			Name:             "sharkfin",
			Label:            "Chat",
			Route:            "/chat",
			WSPaths:          []string{"/ws", "/presence"},
			NotificationPath: "/notifications/subscribe",
			Version:          version,
			UIHash:           uiHash,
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
			spa := func(w http.ResponseWriter, r *http.Request) {
				r2 := r.Clone(r.Context())
				r2.URL.Path = "/"
				r2.URL.RawPath = "/"
				served.ServeHTTP(w, r2)
			}
			mux.HandleFunc("GET /channels/{channel}", spa)
			// Short permalinks: /c/<channel> and /c/<channel>/<seq>.
			mux.HandleFunc("GET /c/{channel}", spa)
			mux.HandleFunc("GET /c/{channel}/{seq}", spa)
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
