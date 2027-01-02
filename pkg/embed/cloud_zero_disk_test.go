// SPDX-License-Identifier: Apache-2.0
package embed_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"image"
	"image/png"
	"io"
	"io/fs"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/daemon"
	"github.com/Work-Fort/sharkfin/pkg/embed"
	"github.com/Work-Fort/sharkfin/pkg/infra/s3media/s3fake"
	"github.com/Work-Fort/sharkfin/pkg/media/webptest"
)

// webPage answers every request for a link preview.
type webPage struct{}

func (webPage) RoundTrip(r *http.Request) (*http.Response, error) {
	contentType, body := "text/html", `<title>A page</title><link rel="icon" href="/icon.svg">`
	if strings.HasSuffix(r.URL.Path, ".svg") {
		contentType, body = "image/svg+xml", `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 8 8"><rect width="8" height="8" fill="red"/></svg>`
	}
	return &http.Response{
		StatusCode: 200, Header: http.Header{"Content-Type": {contentType}}, Body: io.NopCloser(strings.NewReader(body)), ContentLength: -1, Request: r,
	}, nil
}

// scratchDatabase makes a Postgres database for one test.
func scratchDatabase(t *testing.T) string {
	t.Helper()
	dsn := os.Getenv("SHARKFIN_DB")
	if !strings.HasPrefix(dsn, "postgres") {
		t.Skip("SHARKFIN_DB is not a Postgres DSN")
	}
	u, err := url.Parse(dsn)
	require.NoError(t, err)
	admin, err := sql.Open("pgx", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = admin.Close() })
	name := fmt.Sprintf("embed_zero_disk_%d", time.Now().UnixNano())
	_, err = admin.Exec("CREATE DATABASE " + name)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := admin.Exec("DROP DATABASE " + name + " WITH (FORCE)")
		require.NoError(t, err)
	})
	u.Path = "/" + name
	return u.String()
}

// TestCloudModeZeroHostDisk runs a Fort as WorkFort Cloud does, where only
// PostgreSQL may use the host's disk. Temporary files fail, and the working and
// home directories have to stay empty. It changes the environment of the
// process, so it can't be parallel.
func TestCloudModeZeroHostDisk(t *testing.T) {
	t.Run("postgres", func(t *testing.T) {
		testZeroHostDisk(t, embed.Config{DatabaseDSN: scratchDatabase(t), Stateless: true, Media: &daemon.MediaConfig{}})
	})
	// Runs without a Postgres too. Only the database itself is on the disk.
	t.Run("sqlite", func(t *testing.T) {
		testZeroHostDisk(t, embed.Config{DatabaseDSN: filepath.Join(t.TempDir(), "s.db"), Media: &daemon.MediaConfig{DirectOnly: true}})
	})
}

func testZeroHostDisk(t *testing.T, cfg embed.Config) {
	// Nothing can be created below a file, not even by root, for whom a mode of
	// 0500 means nothing.
	dir := t.TempDir()
	blocker, work, home := filepath.Join(dir, "file"), filepath.Join(dir, "work"), filepath.Join(dir, "home")
	require.NoError(t, os.WriteFile(blocker, nil, 0o400))
	require.NoError(t, os.Mkdir(work, 0o700))
	require.NoError(t, os.Mkdir(home, 0o700))
	tmp := filepath.Join(blocker, "tmp")
	t.Setenv("TMPDIR", tmp)
	t.Setenv("HOME", home)
	for _, name := range []string{"XDG_CACHE_HOME", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME"} {
		t.Setenv(name, filepath.Join(home, name))
	}
	t.Chdir(work) // writable, so that a write whose error is only logged shows
	_, err := os.CreateTemp("", "x")
	require.Error(t, err, "temporary files must fail here")
	requireNoFiles := func(when string) {
		t.Helper()
		for _, d := range []string{work, home} {
			require.NoError(t, filepath.WalkDir(d, func(path string, _ fs.DirEntry, err error) error {
				if err == nil && path != d {
					t.Errorf("%s: %s was written", when, path)
				}
				return err
			}))
		}
		_, err := os.Stat(tmp)
		require.Error(t, err)
	}

	iss := newIssuer(t, "sharkfin")
	s3 := s3fake.New(t)
	cfg.FortID, cfg.Version, cfg.PublicURL = "fort-cloud", "v0.0.0-cloud", "https://chat.example.com"
	cfg.OIDC = &auth.OIDCConfig{Issuer: iss.url, Audiences: []string{iss.audience}, RefreshInterval: 20 * time.Millisecond}
	cfg.BootstrapSuperAdmins = auth.ParseBootstrapSuperAdmins("sub:sub-alice")
	cfg.Media.Store, cfg.Media.TempDir = s3.Store, tmp
	cfg.LinkPreviewTransport = webPage{}
	cfg.Push = &daemon.PushConfig{RelayOrigin: "https://push.example.com"}
	cfg.EmbeddedUI = fstest.MapFS{"dist/index.html": {Data: []byte("<title>cloud</title>")}}
	if cfg.Stateless { // even a cache file that the issuers file names is left out
		cfg.OIDCIssuersFile = filepath.Join(dir, "issuers.json")
		require.NoError(t, os.WriteFile(cfg.OIDCIssuersFile, fmt.Appendf(nil,
			`{"issuers": [{"issuer": %q, "client_id": "sharkfin", "hosts": ["guests.example.com"], "jwks_cache_file": %q}]}`,
			newIssuer(t, "sharkfin").url, filepath.Join(work, "keys.json")), 0o600))
	}
	mod := start(t, cfg)
	base := serve(t, mod.Handler())
	requireNoFiles("start")
	step := func(name string, f func()) {
		t.Helper()
		t.Log(name)
		f()
		requireNoFiles(name)
	}

	alice := iss.token(t, "alice")
	send := func(want int, method, path, contentType string, body []byte) []byte {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), method, base+path, bytes.NewReader(body))
		require.NoError(t, err)
		if !strings.HasPrefix(path, "/media/") { // the signature is enough
			req.Header.Set("Authorization", "Bearer "+alice)
		}
		req.Header.Set("Content-Type", contentType)
		res, err := http.DefaultClient.Do(req) // follows redirects to the store
		require.NoError(t, err)
		defer res.Body.Close()
		data, err := io.ReadAll(res.Body)
		require.NoError(t, err)
		require.Equal(t, want, res.StatusCode, "%s %s: %s", method, path, data)
		return data
	}
	// sendJSON returns the answer as an object.
	sendJSON := func(want int, method, path string, body any) map[string]any {
		t.Helper()
		var raw []byte
		if body != nil {
			var err error
			raw, err = json.Marshal(body)
			require.NoError(t, err)
		}
		out := map[string]any{}
		if data := send(want, method, path, "application/json", raw); len(data) > 0 {
			require.NoError(t, json.Unmarshal(data, &out), "%s", data)
		}
		return out
	}
	get := func(path string) map[string]any { t.Helper(); return sendJSON(200, "GET", path, nil) }
	sendForm := func(want int, method, path, contentType string, file []byte, fields ...string) map[string]any {
		t.Helper()
		var b bytes.Buffer
		w := multipart.NewWriter(&b)
		for i := 0; i < len(fields); i += 2 {
			require.NoError(t, w.WriteField(fields[i], fields[i+1]))
		}
		part, err := w.CreatePart(textproto.MIMEHeader{"Content-Disposition": {`form-data; name="file"; filename="x"`}, "Content-Type": {contentType}})
		require.NoError(t, err)
		_, err = part.Write(file)
		require.NoError(t, err)
		require.NoError(t, w.Close())
		out := map[string]any{}
		require.NoError(t, json.Unmarshal(send(want, method, path, w.FormDataContentType(), b.Bytes()), &out))
		return out
	}

	step("UI and health", func() {
		require.Contains(t, string(send(200, "GET", "/", "", nil)), "cloud")
		send(200, "GET", "/ui/health", "", nil)
		send(200, "GET", "/v1/health", "", nil)
	})
	step("sign-in key refresh", func() {
		get("/api/v1/me/status")
		old := alice
		iss.rotate(t)
		alice = iss.token(t, "alice")
		require.Eventually(t, func() bool {
			status, _ := call(t, "GET", base+"/api/v1/me/status", alice, "")
			return status == 200
		}, 10*time.Second, 10*time.Millisecond)
		requireStatus(t, 401, "GET", base+"/api/v1/me/status", old, "")
	})
	step("policy", func() {
		sendJSON(200, "PUT", "/api/v1/admin/policy", map[string]any{"policy": `{
			"groups": {"super_admin": ["sub-alice"]},
			"channels": [{"channel": "*", "read": ["*"], "write": ["*"], "manage": ["group:super_admin"]}]
		}`})
		report := get("/api/v1/admin/policy/activation")
		out := sendJSON(200, "POST", "/api/v1/admin/policy/activation", map[string]any{
			"base_revision": report["revision"], "report_sha256": report["report_sha256"], "accept_differences": true,
		})
		require.Equal(t, true, out["active"])
	})
	step("push sender key", func() {
		require.NotEmpty(t, get("/api/v1/push/sender-info")["sender_key_id"])
	})
	sendJSON(201, "POST", "/api/v1/channels", map[string]any{"name": "cloud", "public": true})
	step("messages and link previews", func() {
		sendJSON(201, "POST", "/api/v1/channels/cloud/messages", map[string]any{"body": "see https://page.example/x"})
		var list string
		require.Eventually(t, func() bool {
			list = string(send(200, "GET", "/api/v1/channels/cloud/messages", "", nil))
			return strings.Contains(list, "A page")
		}, 10*time.Second, 10*time.Millisecond)
		_, path, ok := strings.Cut(list, `"/api/v1/messages/`)
		require.True(t, ok, "the preview has an icon: %s", list)
		path, _, _ = strings.Cut(path, `"`)
		require.NotEmpty(t, send(200, "GET", "/api/v1/messages/"+path, "", nil))
	})
	var picture bytes.Buffer
	require.NoError(t, png.Encode(&picture, image.NewNRGBA(image.Rect(0, 0, 64, 64))))
	step("avatar", func() {
		ref := sendForm(200, "PUT", "/api/v1/me/avatar", "image/png", picture.Bytes())["avatar_ref"].(string)
		require.NotEmpty(t, send(200, "GET", "/api/v1/avatars/"+ref, "", nil))
		send(204, "DELETE", "/api/v1/me/avatar", "", nil)
	})
	step("custom emoji and sticker", func() {
		for kind, size := range map[string]int{"EMOJI": 128, "STICKER": 512} {
			out := sendForm(201, "POST", "/api/v1/custom-media", "image/webp", webptest.Animated(t, size, size, 2),
				"kind", "CUSTOM_MEDIA_KIND_"+kind, "name", "cloud_"+strings.ToLower(kind), "alt_text", "A cloud", "scope", "CUSTOM_MEDIA_SCOPE_FORT")
			path := "/api/v1/custom-media/" + out["id"].(string)
			require.NotEmpty(t, send(200, "GET", path+"/content", "", nil))
			require.NotEmpty(t, send(200, "GET", path+"/still", "", nil))
		}
	})

	const uploads = "/api/v1/channels/cloud/attachments"
	// attach uploads a file to the store and returns its ID.
	attach := func(name, contentType string, data []byte) string {
		t.Helper()
		up := sendJSON(201, "POST", uploads+"/direct-uploads", map[string]any{"filename": name, "declared_content_type": contentType, "size_bytes": len(data)})
		req, err := http.NewRequestWithContext(t.Context(), up["method"].(string), up["upload_url"].(string), bytes.NewReader(data))
		require.NoError(t, err)
		for k, v := range up["headers"].(map[string]any) {
			if k != "Content-Length" {
				req.Header.Set(k, v.(string))
			}
		}
		res, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		require.NoError(t, res.Body.Close())
		require.Equal(t, 200, res.StatusCode)
		out := sendJSON(201, "POST", uploads+"/direct-uploads/"+up["upload_id"].(string)+"/commit", map[string]any{})
		return out["attachment"].(map[string]any)["id"].(string)
	}
	step("attachment", func() {
		id := attach("a.png", "image/png", picture.Bytes())
		link := get("/api/v1/attachments/" + id + "?proxy=true")["url"].(string)
		require.Equal(t, picture.Bytes(), send(200, "GET", link[strings.Index(link, "/media/"):], "", nil))
		send(204, "DELETE", uploads+"/"+id, "", nil)
		send(404, "GET", "/api/v1/attachments/"+id, "", nil)
	})
	step("3D model with a poster", func() {
		id := attach("part.stl", "", bytes.Repeat([]byte("s"), 200))
		send(204, "PUT", uploads+"/"+id+"/poster", "image/png", picture.Bytes())
		link := get("/api/v1/attachments/" + id + "?proxy=true")["url"].(string)
		link = strings.Replace(link[strings.Index(link, "/media/"):], "?", "/poster?", 1)
		require.Equal(t, picture.Bytes(), send(200, "GET", link, "", nil))
		sendJSON(201, "POST", "/api/v1/channels/cloud/messages", map[string]any{"body": "a part", "attachment_ids": []string{id}})
	})
	step("an upload through the server is refused", func() {
		send(409, "POST", uploads+"?filename=a.txt", "text/plain", []byte("hello"))
	})

	require.NoError(t, mod.Close(context.Background()))
	requireNoFiles("close")
}

// TestCloudModeFileWriters lists the functions that can write a file, in all code
// of this module that embed can reach. None of them may run with
// embed.Config.Stateless: before adding one here, make sure of that.
func TestCloudModeFileWriters(t *testing.T) {
	t.Parallel()
	want := map[string]bool{
		"pkg/auth/oidc.go saveCache": true, // only with a CacheFile
		"pkg/daemon/media.go ingest": true, // not with DirectOnly
		"pkg/media/fs.go NewFSStore": true, // only with a DataDir
		"pkg/media/fs.go Put":        true,
		"pkg/media/fs.go Delete":     true,
	}
	osWriters := map[string]bool{
		"Create": true, "CreateTemp": true, "MkdirTemp": true, "WriteFile": true, "Mkdir": true, "MkdirAll": true, "OpenFile": true, "OpenRoot": true,
		"Rename": true, "Link": true, "Symlink": true, "CopyFS": true, "Truncate": true, "Chmod": true, "Remove": true, "RemoveAll": true,
	}
	// net/http puts what doesn't fit in memory in temporary files.
	formReaders := map[string]bool{"ParseMultipartForm": true, "FormFile": true, "FormValue": true, "PostFormValue": true, "ReadForm": true}

	out, err := exec.CommandContext(t.Context(), "go", "list", "-deps", "-f",
		`{{if .Module}}{{if .Module.Main}}{{$d := .Dir}}{{range .GoFiles}}{{$d}}/{{.}}{{"\n"}}{{end}}{{end}}{{end}}`, ".").Output()
	require.NoError(t, err)
	files := strings.Fields(string(out))
	require.Greater(t, len(files), 50)
	root, err := filepath.Abs("../..")
	require.NoError(t, err)
	got := map[string]bool{}
	fset := token.NewFileSet()
	for _, name := range files {
		file, err := parser.ParseFile(fset, name, nil, 0)
		require.NoError(t, err)
		rel, err := filepath.Rel(root, name)
		require.NoError(t, err)
		for _, decl := range file.Decls {
			where := filepath.ToSlash(rel) + " "
			if fn, ok := decl.(*ast.FuncDecl); ok {
				where += fn.Name.Name
			}
			ast.Inspect(decl, func(n ast.Node) bool {
				sel, ok := n.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				pkg, _ := sel.X.(*ast.Ident)
				if formReaders[sel.Sel.Name] || (pkg != nil && pkg.Name == "os" && osWriters[sel.Sel.Name]) {
					got[where] = true
				}
				return true
			})
		}
	}
	require.Equal(t, want, got)
}
