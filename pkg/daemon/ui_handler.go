// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	commonv1 "github.com/Work-Fort/Proto/gen/go/workfort/common/v1"
	"github.com/Work-Fort/Proto/wire"
	"google.golang.org/protobuf/proto"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

func computeUIHash(uiDir string, embeddedFS fs.FS) string {
	candidates := []string{"index.html", "remoteEntry.js", "sounds/default.wav", "sounds/urgent.wav", "sounds/critical.wav"}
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

// uiHealthManifest is the workfort.common.v1.ServiceManifest served on
// GET /ui/health. Scope's and Pylon's service trackers decode it to discover
// the frontend route, WebSocket paths and notification endpoint. Empty
// version and ui_hash are left unset so the wire encoding omits them.
func uiHealthManifest(version, uiHash string) *commonv1.ServiceManifest {
	m := &commonv1.ServiceManifest{
		Status:           proto.String("ok"),
		Name:             "sharkfin",
		Label:            "Sharkfin",
		Route:            "/chat",
		Icon:             "message-circle",
		WsPaths:          []string{"/ws", "/presence"},
		NotificationPath: proto.String("/notifications/subscribe"),
		NotificationSounds: map[string]string{
			domain.SoundDefault:  "/ui/sounds/default.wav",
			domain.SoundUrgent:   "/ui/sounds/urgent.wav",
			domain.SoundCritical: "/ui/sounds/critical.wav",
		},
		Capabilities:        []string{sharedPolicyContract, delegationContract, optInContract},
		CapabilityBasePaths: map[string]string{sharedPolicyContract: sharedPolicyBase},
	}
	if version != "" {
		m.Version = proto.String(version)
	}
	if uiHash != "" {
		m.UiHash = proto.String(uiHash)
	}
	return m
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
		body, err := wire.Marshal(uiHealthManifest(version, uiHash))
		if err != nil {
			http.Error(w, "manifest encode failed", http.StatusInternalServerError)
			return
		}
		_, _ = w.Write(body)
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
		served := contentSecurityPolicy(cacheControl(fileServer))
		mux.Handle("/ui/", http.StripPrefix("/ui/", served))
		if hasIndex {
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
			// The statistics page.
			mux.HandleFunc("GET /stats", spa)
			// The storage page and Decisions. Not served in place: index.html names its assets relative to
			// its own path. The UI puts the path back in the address bar.
			mux.Handle("GET /chat/storage", http.RedirectHandler("/?view=storage", http.StatusFound))
			mux.Handle("GET /chat/decisions", http.RedirectHandler("/?view=decisions", http.StatusFound))
		}
	}
}

// uiContentSecurityPolicy lets the web UI run its own scripts only: none inline,
// and no eval. 'wasm-unsafe-eval' allows WebAssembly, which reads STEP files for
// the 3D model viewer. Plugins and a <base> elsewhere would be ways around it.
const uiContentSecurityPolicy = "script-src 'self' 'wasm-unsafe-eval'; object-src 'none'; base-uri 'self'"

// contentSecurityPolicy sends the policy with every file of the web UI: a worker
// goes by the one its own script came with. In Scope the page's is Scope's.
func contentSecurityPolicy(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", uiContentSecurityPolicy)
		next.ServeHTTP(w, r)
	})
}

// cacheControl wraps a file server with appropriate Cache-Control headers.
// Content-hashed assets get immutable caching; everything else gets no-cache.
func cacheControl(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		// Pin the WAV type: Go's built-in MIME table has no .wav entry, so it
		// would otherwise depend on the host's mime.types (often audio/x-wav).
		if strings.HasSuffix(path, ".wav") {
			w.Header().Set("Content-Type", "audio/wav")
		}
		if strings.HasPrefix(path, "assets/") || strings.HasPrefix(path, "/assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		next.ServeHTTP(w, r)
	})
}
