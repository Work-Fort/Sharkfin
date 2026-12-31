// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	commonv1 "github.com/Work-Fort/Proto/gen/go/workfort/common/v1"
	"github.com/Work-Fort/Proto/wire"
)

func TestUIHealthReturnsManifest(t *testing.T) {
	mux := http.NewServeMux()
	registerUIRoutes(mux, "", nil, "v0.28.0")

	req := httptest.NewRequest("GET", "/ui/health", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("expected application/json, got %s", ct)
	}

	var health commonv1.ServiceManifest
	if err := wire.Unmarshal(rec.Body.Bytes(), &health); err != nil {
		t.Fatalf("decode health response: %v", err)
	}
	if health.Name != "sharkfin" {
		t.Fatalf("expected name=sharkfin, got %s", health.Name)
	}
	if health.Label != "Sharkfin" {
		t.Fatalf("expected label=Sharkfin, got %s", health.Label)
	}
	if health.Route != "/chat" {
		t.Fatalf("expected route=/chat, got %s", health.Route)
	}
	if len(health.WsPaths) != 2 || health.WsPaths[0] != "/ws" || health.WsPaths[1] != "/presence" {
		t.Fatalf("expected ws_paths=[/ws, /presence], got %v", health.WsPaths)
	}
	if health.GetNotificationPath() != "/notifications/subscribe" {
		t.Fatalf("expected notification_path=/notifications/subscribe, got %s", health.GetNotificationPath())
	}
	if health.GetVersion() != "v0.28.0" {
		t.Fatalf("expected version=v0.28.0, got %s", health.GetVersion())
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-cache" {
		t.Fatalf("expected Cache-Control=no-cache, got %q", cc)
	}
}

func TestUIStaticFileServing(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "test.js"), []byte("console.log('hi')"), 0644); err != nil {
		t.Fatal(err)
	}

	mux := http.NewServeMux()
	registerUIRoutes(mux, dir, nil, "")

	req := httptest.NewRequest("GET", "/ui/test.js", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if body := rec.Body.String(); body != "console.log('hi')" {
		t.Fatalf("unexpected body: %s", body)
	}
}

func TestUINoStaticWhenDirEmpty(t *testing.T) {
	mux := http.NewServeMux()
	registerUIRoutes(mux, "", nil, "")

	req := httptest.NewRequest("GET", "/ui/test.js", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code == http.StatusOK {
		t.Fatalf("expected non-200 when uiDir is empty, got %d", rec.Code)
	}
}

func TestUIEmbeddedFS(t *testing.T) {
	fsys := fstest.MapFS{
		"dist/test.js": &fstest.MapFile{Data: []byte("embedded")},
	}

	mux := http.NewServeMux()
	registerUIRoutes(mux, "", fsys, "")

	req := httptest.NewRequest("GET", "/ui/test.js", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if body := rec.Body.String(); body != "embedded" {
		t.Fatalf("unexpected body: %s", body)
	}
}

func TestUIRootAndAssetsEmbeddedFS(t *testing.T) {
	fsys := fstest.MapFS{
		"dist/index.html":     &fstest.MapFile{Data: []byte("<html>sharkfin</html>")},
		"dist/remoteEntry.js": &fstest.MapFile{Data: []byte("remote")},
		"dist/assets/app.js":  &fstest.MapFile{Data: []byte("asset-js")},
	}

	mux := http.NewServeMux()
	registerUIRoutes(mux, "", fsys, "v0.28.0")

	req := httptest.NewRequest("GET", "/ui/health", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	var health commonv1.ServiceManifest
	if err := wire.Unmarshal(rec.Body.Bytes(), &health); err != nil {
		t.Fatal(err)
	}
	if health.GetUiHash() == "" {
		t.Fatalf("expected non-empty ui_hash when embedded dist exists")
	}

	req = httptest.NewRequest("GET", "/", nil)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.String() != "<html>sharkfin</html>" {
		t.Fatalf("GET / expected 200 HTML, got %d %q", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest("GET", "/assets/app.js", nil)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.String() != "asset-js" {
		t.Fatalf("GET /assets/app.js expected 200 asset-js, got %d %q", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest("GET", "/ui/remoteEntry.js", nil)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.String() != "remote" {
		t.Fatalf("GET /ui/remoteEntry.js expected 200 remote, got %d %q", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest("GET", "/nonexistent", nil)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET /nonexistent expected 404, got %d", rec.Code)
	}

	req = httptest.NewRequest("GET", "/channels/sharkfin", nil)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.String() != "<html>sharkfin</html>" {
		t.Fatalf("GET /channels/sharkfin expected 200 HTML, got %d %q", rec.Code, rec.Body.String())
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-cache" {
		t.Fatalf("GET /channels/sharkfin Cache-Control = %q, want no-cache", cc)
	}

	for _, path := range []string{"/c/sharkfin", "/c/sharkfin/42", "/stats"} {
		req = httptest.NewRequest("GET", path, nil)
		rec = httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || rec.Body.String() != "<html>sharkfin</html>" {
			t.Fatalf("GET %s expected 200 HTML, got %d %q", path, rec.Code, rec.Body.String())
		}
	}
}

func TestUIRootReturns404WithoutIndex(t *testing.T) {
	fsys := fstest.MapFS{
		"dist/test.js": &fstest.MapFile{Data: []byte("embedded")},
	}

	mux := http.NewServeMux()
	registerUIRoutes(mux, "", fsys, "")

	req := httptest.NewRequest("GET", "/", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET / without index.html expected 404, got %d", rec.Code)
	}

	req = httptest.NewRequest("GET", "/ui/test.js", nil)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /ui/test.js expected 200, got %d", rec.Code)
	}
}

// The STEP reader of the 3D model viewer is WebAssembly, which script-src must
// allow, for the page and for the worker it runs in. JavaScript's eval stays off.
func TestUIContentSecurityPolicy(t *testing.T) {
	fsys := fstest.MapFS{
		"dist/index.html":    &fstest.MapFile{Data: []byte("<html>sharkfin</html>")},
		"dist/assets/app.js": &fstest.MapFile{Data: []byte("asset-js")},
	}
	mux := http.NewServeMux()
	registerUIRoutes(mux, "", fsys, "")

	for _, path := range []string{"/", "/ui/", "/channels/general", "/c/general/42", "/stats", "/ui/assets/app.js", "/assets/app.js"} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s expected 200, got %d", path, rec.Code)
		}
		var scriptSrc []string
		for _, directive := range strings.Split(rec.Header().Get("Content-Security-Policy"), ";") {
			if f := strings.Fields(directive); len(f) > 0 && f[0] == "script-src" {
				scriptSrc = f[1:]
			}
		}
		if want := []string{"'self'", "'wasm-unsafe-eval'"}; !slices.Equal(scriptSrc, want) {
			t.Errorf("GET %s script-src = %q, want %q", path, scriptSrc, want)
		}
	}
}

// index.html names its assets relative to its own path, so the storage page and
// Decisions are reached through the root.
func TestUIPageRoutes(t *testing.T) {
	mux := http.NewServeMux()
	registerUIRoutes(mux, "", fstest.MapFS{"dist/index.html": {Data: []byte("<html></html>")}}, "")
	for _, page := range []string{"storage", "decisions"} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/chat/"+page, nil))
		if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/?view="+page {
			t.Errorf("%s: got %d to %q", page, rec.Code, rec.Header().Get("Location"))
		}
	}
}
