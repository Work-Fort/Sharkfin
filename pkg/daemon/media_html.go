// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/media"
)

// maxHTMLPreviewBytes is the largest file the web app's document viewer opens
// (MAX_VIEW_BYTES in web/src/lib/documents.ts).
const maxHTMLPreviewBytes = 25 << 20

// The policies of an HTML preview. "sandbox" gives the page an origin of its
// own, also when it is opened outside the viewer's frame: no cookies, storage
// or access to the app. It loads nothing but what it carries itself, and only
// the app's own pages can frame it.
const (
	htmlPreviewSources = "style-src 'unsafe-inline' data:; img-src data:; font-src data:; media-src data:; " +
		"connect-src 'none'; frame-src 'none'; worker-src 'none'; child-src 'none'; object-src 'none'; " +
		"form-action 'none'; base-uri 'none'; frame-ancestors 'self'"
	htmlPreviewCSP        = "sandbox; default-src 'none'; " + htmlPreviewSources
	htmlPreviewScriptsCSP = "sandbox allow-scripts; default-src 'none'; script-src 'unsafe-inline'; " + htmlPreviewSources
)

// isHTMLFile reports whether an attachment is an HTML file: by its type, or by
// its name where the server stored it as application/octet-stream or text/plain
// (see media.Sniff). The web app offers the preview for the same files
// (documentKind in web/src/lib/documents.ts).
func isHTMLFile(a *domain.Attachment) bool {
	contentType, _, _ := strings.Cut(a.ContentType, ";")
	switch strings.ToLower(strings.TrimSpace(contentType)) {
	case "text/html":
		return true
	case "text/plain", media.OctetStream:
		ext := strings.ToLower(filepath.Ext(a.Filename))
		return ext == ".html" || ext == ".htm"
	}
	return false
}

// --- GET /media/{id}/html-preview, /media/{id}/html-preview-scripts
// (signature-authorized; no session) ---
//
// An HTML file as a page, for the sandboxed frame of the document viewer. Both
// take the query of the file's own /media/{id} link, which itself only ever
// downloads the file. So do these when the browser says that the page is not for
// a frame: a rewritten link can't show a file's page in a tab of its own. With
// DirectOnly there are no pages, only downloads from the store.

func (m *MediaService) handleHTMLPreview(w http.ResponseWriter, r *http.Request) {
	m.serveHTMLPreview(w, r, htmlPreviewCSP)
}

func (m *MediaService) handleHTMLPreviewScripts(w http.ResponseWriter, r *http.Request) {
	m.serveHTMLPreview(w, r, htmlPreviewScriptsCSP)
}

func (m *MediaService) serveHTMLPreview(w http.ResponseWriter, r *http.Request, csp string) {
	id := r.PathValue("id")
	q := r.URL.Query()
	exp, err := strconv.ParseInt(q.Get("exp"), 10, 64)
	if err != nil {
		http.Error(w, "invalid media url", http.StatusForbidden)
		return
	}
	if err := m.signer.Verify(id, exp, q.Get("disp"), q.Get("sig"), m.now()); err != nil {
		http.Error(w, "invalid or expired media url", http.StatusForbidden)
		return
	}
	a, err := m.store.GetAttachment(id)
	if err != nil || a.Removal != nil {
		http.NotFound(w, r)
		return
	}
	if !isHTMLFile(a) {
		http.Error(w, "only HTML files have a preview", http.StatusUnsupportedMediaType)
		return
	}
	if a.SizeBytes > maxHTMLPreviewBytes {
		http.Error(w, "file is too large to preview", http.StatusRequestEntityTooLarge)
		return
	}
	w.Header().Set("Vary", "Sec-Fetch-Dest")
	if dest := r.Header.Get("Sec-Fetch-Dest"); m.cfg.DirectOnly || (dest != "" && dest != "iframe") {
		m.serveBlob(w, r, a, "attachment", "no-store")
		return
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(serveTimeout(a.SizeBytes)))
	hdr := w.Header()
	hdr.Set("Content-Type", "text/html; charset=utf-8")
	hdr.Set("Content-Disposition", "inline")
	hdr.Set("X-Content-Type-Options", "nosniff")
	hdr.Set("Content-Security-Policy", csp)
	hdr.Set("Referrer-Policy", "no-referrer")
	hdr.Set("X-DNS-Prefetch-Control", "off")
	hdr.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
	hdr.Set("Cache-Control", "no-store")
	m.streamBlob(w, r, a)
}
