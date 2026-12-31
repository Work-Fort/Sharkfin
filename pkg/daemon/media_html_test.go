// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra/s3media"
	"github.com/Work-Fort/sharkfin/pkg/infra/s3util"
	"github.com/Work-Fort/sharkfin/pkg/media"
)

const testHTML = "<!DOCTYPE html><title>Guide</title><script>document.title = 'ran'</script>"

func newHTMLFixture(t *testing.T, blobs media.Store) *mediaFixture {
	t.Helper()
	f := newMediaFixture(t, blobs, MediaConfig{})
	f.mux.HandleFunc("GET /media/{id}/html-preview", f.media.handleHTMLPreview)
	f.mux.HandleFunc("GET /media/{id}/html-preview-scripts", f.media.handleHTMLPreviewScripts)
	return f
}

// previewURL is what the web app makes of a file's own link.
func previewURL(link, route string) string { return strings.Replace(link, "?", "/"+route+"?", 1) }

var htmlRoutes = map[string]string{
	"html-preview": "sandbox; default-src 'none'; style-src 'unsafe-inline' data:; img-src data:; font-src data:; " +
		"media-src data:; connect-src 'none'; frame-src 'none'; worker-src 'none'; child-src 'none'; object-src 'none'; " +
		"form-action 'none'; base-uri 'none'; frame-ancestors 'self'",
	"html-preview-scripts": "sandbox allow-scripts; default-src 'none'; script-src 'unsafe-inline'; " +
		"style-src 'unsafe-inline' data:; img-src data:; font-src data:; media-src data:; connect-src 'none'; " +
		"frame-src 'none'; worker-src 'none'; child-src 'none'; object-src 'none'; form-action 'none'; base-uri 'none'; frame-ancestors 'self'",
}

func requireHTMLPreview(t *testing.T, f *mediaFixture, link, body string) {
	t.Helper()
	for route, csp := range htmlRoutes {
		rec := f.do("", http.MethodGet, previewURL(link, route), nil, nil)
		require.Equal(t, http.StatusOK, rec.Code, route)
		require.Equal(t, body, rec.Body.String(), route)
		for name, want := range map[string]string{
			"Content-Type":            "text/html; charset=utf-8",
			"Content-Disposition":     "inline",
			"Content-Security-Policy": csp,
			"X-Content-Type-Options":  "nosniff",
			"Referrer-Policy":         "no-referrer",
			"X-DNS-Prefetch-Control":  "off",
			"Permissions-Policy":      "camera=(), microphone=(), geolocation=()",
			"Cache-Control":           "no-store",
		} {
			require.Equal(t, []string{want}, rec.Header().Values(name), "%s: %s", route, name)
		}
	}
}

// requireNoPreview expects both routes to refuse the file.
func requireNoPreview(t *testing.T, f *mediaFixture, link string, code int) {
	t.Helper()
	for route := range htmlRoutes {
		rec := f.do("", http.MethodGet, previewURL(link, route), nil, nil)
		require.Equal(t, code, rec.Code, route)
		require.NotContains(t, rec.Header().Get("Content-Type"), "text/html", route)
	}
}

func TestHtmlRawDownloadNeverExecutesOnSharkfinOrigin(t *testing.T) {
	f := newHTMLFixture(t, nil)

	// However it is named and typed, the file's own link only downloads it, under a policy that lets nothing run.
	for _, tc := range []struct{ name, declared, data string }{
		{"guide.html", "text/html", testHTML},
		{"guide.html", media.OctetStream, testHTML},
		{"GUIDE.HTM", "text/html", testHTML},
		{"fragment.html", "text/html", "Just text, then <script>alert(1)</script>"},
	} {
		code, att := f.upload(t, "alice", "open", tc.name, tc.declared, []byte(tc.data))
		require.Equal(t, http.StatusCreated, code)
		rec := f.do("", http.MethodGet, att.Url, nil, nil)
		require.Equal(t, http.StatusOK, rec.Code)
		require.True(t, strings.HasPrefix(rec.Header().Get("Content-Disposition"), "attachment"), tc.name)
		require.Equal(t, "default-src 'none'; sandbox", rec.Header().Get("Content-Security-Policy"))
		require.NotContains(t, rec.Header().Get("Content-Type"), "text/html")
		requireHTMLPreview(t, f, att.Url, tc.data)
	}

	// Opened as anything but a frame, by a rewritten link, the previews only download the file too.
	_, framed := f.upload(t, "alice", "open", "guide.html", "text/html", []byte(testHTML))
	for route, csp := range htmlRoutes {
		for _, dest := range []string{"document", "embed", "object", "empty"} {
			rec := f.do("", http.MethodGet, previewURL(framed.Url, route), nil, map[string]string{"Sec-Fetch-Dest": dest})
			require.Equal(t, http.StatusOK, rec.Code)
			require.True(t, strings.HasPrefix(rec.Header().Get("Content-Disposition"), "attachment"), "%s: %s", route, dest)
			require.Equal(t, []string{"default-src 'none'; sandbox"}, rec.Header().Values("Content-Security-Policy"))
			require.NotContains(t, rec.Header().Get("Content-Type"), "text/html")
			require.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
		}
		rec := f.do("", http.MethodGet, previewURL(framed.Url, route), nil, map[string]string{"Sec-Fetch-Dest": "iframe"})
		require.Equal(t, "inline", rec.Header().Get("Content-Disposition"))
		require.Equal(t, csp, rec.Header().Get("Content-Security-Policy"))
	}

	// Only with the signature of this file's link, while it is valid.
	_, att := f.upload(t, "alice", "open", "guide.html", "text/html", []byte(testHTML))
	_, other := f.upload(t, "alice", "open", "other.html", "text/html", []byte(testHTML))
	requireNoPreview(t, f, "/media/"+att.Id+"?", http.StatusForbidden)
	requireNoPreview(t, f, att.Url+"0", http.StatusForbidden)
	requireNoPreview(t, f, strings.Replace(other.Url, other.Id, att.Id, 1), http.StatusForbidden)
	now := f.media.now
	f.media.now = func() time.Time { return now().Add(30 * 24 * time.Hour) }
	requireNoPreview(t, f, att.Url, http.StatusForbidden)
	f.media.now = now

	// Nothing but HTML.
	for name, data := range map[string][]byte{
		"notes.txt":      []byte("hello"),
		"guide.html.txt": []byte(testHTML),
		"guide":          []byte(testHTML),
		"picture.html":   testPNG(t, 4, 4),
	} {
		_, att := f.upload(t, "alice", "open", name, "text/html", data)
		requireNoPreview(t, f, att.Url, http.StatusUnsupportedMediaType)
	}
}

// The same files as in "agrees with the server" in web/test/lib/documents.test.ts.
func TestIsHTMLFile(t *testing.T) {
	for _, tc := range []struct {
		filename, contentType string
		want                  bool
	}{
		{"page.html", "text/html", true},
		{"page", "text/html", true},
		{"page.txt", "Text/HTML; charset=utf-8", true},
		{"guide.html", "application/octet-stream", true},
		{"GUIDE.HTM", "text/plain; charset=utf-8", true},
		{"guide", "application/octet-stream", false},
		{"page.html.txt", "text/plain", false},
		{"page.xhtml", "application/octet-stream", false},
		{"page.html", "image/png", false},
		{"page.html", "application/xhtml+xml", false},
	} {
		require.Equal(t, tc.want, isHTMLFile(&domain.Attachment{Filename: tc.filename, ContentType: tc.contentType}),
			"%s %s", tc.filename, tc.contentType)
	}
}

func TestHTMLPreviewSizeLimit(t *testing.T) {
	f := newHTMLFixture(t, nil)
	page := append([]byte(testHTML), bytes.Repeat([]byte(" "), maxHTMLPreviewBytes-len(testHTML))...)
	_, att := f.upload(t, "alice", "open", "large.html", "text/html", page)
	require.Equal(t, http.StatusOK, f.do("", http.MethodGet, previewURL(att.Url, "html-preview"), nil, nil).Code)
	_, att = f.upload(t, "alice", "open", "larger.html", "text/html", append(page, ' '))
	requireNoPreview(t, f, att.Url, http.StatusRequestEntityTooLarge)
}

func TestHTMLPreviewOfRemovedFile(t *testing.T) {
	f := newHTMLFixture(t, nil)
	_, att := f.upload(t, "alice", "open", "guide.html", "text/html", []byte(testHTML))
	requireHTMLPreview(t, f, att.Url, testHTML)
	rec := f.do("alice", http.MethodPost, "/api/v1/channels/open/messages",
		strings.NewReader(`{"body":"","attachment_ids":["`+att.Id+`"]}`), nil)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body)
	a, err := f.store.GetAttachment(att.Id)
	require.NoError(t, err)
	ch, err := f.store.GetChannelByID(a.ChannelID)
	require.NoError(t, err)
	_, err = f.store.RemoveAttachments(t.Context(), domain.RemovalPlan{
		AttachmentIDs: []string{att.Id}, ChannelRevisions: map[string]int64{ch.UUID: 0},
	}, domain.RemovalRetention, nil, time.Now())
	require.NoError(t, err)
	requireNoPreview(t, f, att.Url, http.StatusNotFound)
}

// With object storage the preview still comes from the daemon, with its headers.
func TestHTMLPreviewOnS3(t *testing.T) {
	backend := s3mem.New()
	require.NoError(t, backend.CreateBucket("media"))
	srv := httptest.NewServer(gofakes3.New(backend).Server())
	t.Cleanup(srv.Close)
	s3store, err := s3media.NewS3Store(s3media.S3Config{Config: s3util.Config{
		Bucket: "media", Region: "us-east-1", Endpoint: srv.URL, AccessKey: "AKIATEST", SecretKey: "secret",
	}})
	require.NoError(t, err)
	f := newHTMLFixture(t, s3store)
	_, att := f.upload(t, "alice", "open", "guide.html", "text/html", []byte(testHTML))
	a, err := f.store.GetAttachment(att.Id)
	require.NoError(t, err)
	link, _, err := f.media.url(context.Background(), *a, "attachment", true)
	require.NoError(t, err)
	requireHTMLPreview(t, f, link, testHTML)
}
