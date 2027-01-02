// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/log"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/media"
)

// A poster is a still picture of a 3D model, made by the app that uploads it,
// so that messages show the model without drawing it. It is stored beside the
// file and has no row of its own: a file without one answers 404.
const (
	maxPosterBytes     = 1 << 20
	maxPosterDimension = 2048
)

func posterKey(a domain.Attachment) string { return a.ObjectKey + "_poster" }

func isModel(contentType string) bool { return strings.HasPrefix(contentType, "model/") }

// deleteBlobs deletes the file of an attachment, and its poster if it may have one.
func (m *MediaService) deleteBlobs(ctx context.Context, a domain.Attachment) error {
	err := m.cfg.Store.Delete(ctx, a.ObjectKey)
	if isModel(a.ContentType) {
		err = errors.Join(err, m.cfg.Store.Delete(ctx, posterKey(a)))
	}
	return err
}

// posterType returns the content type of a poster the server accepts, or "".
func posterType(data []byte) string {
	contentType, _ := media.Sniff(data[:min(len(data), media.SniffLen)], "")
	if contentType != "image/webp" && contentType != "image/png" {
		return ""
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > maxPosterDimension || cfg.Height > maxPosterDimension {
		return ""
	}
	return contentType
}

// --- PUT /api/v1/channels/{channel}/attachments/{id}/poster ---
//
// Raw WebP or PNG body: the poster of the caller's own pending 3D model.

func (h *RESTHandler) handlePutAttachmentPoster(w http.ResponseWriter, r *http.Request) {
	m := h.media
	if m == nil {
		http.Error(w, "media uploads are disabled", http.StatusServiceUnavailable)
		return
	}
	_, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	if ok, err := (authorizer{h.store, h.policy}).Has(identity.Username, "upload_media"); err != nil || !ok {
		http.Error(w, "permission denied: upload_media", http.StatusForbidden)
		return
	}
	id := r.PathValue("id")
	if !media.ValidAttachmentID(id) {
		http.Error(w, "invalid attachment id", http.StatusBadRequest)
		return
	}
	ch, err := h.store.GetChannelByRef(r.PathValue("channel"))
	if err != nil {
		http.Error(w, "channel not found", http.StatusNotFound)
		return
	}
	rows, err := h.store.GetAttachments([]string{id})
	if err != nil {
		log.Error("media: get attachment", "attachment", id, "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	// Once the message is sent its files, and so their posters, don't change.
	if len(rows) != 1 || rows[0].Status != domain.AttachmentPending ||
		rows[0].UploaderIdentityID != identity.ID || rows[0].ChannelID != ch.ID {
		http.Error(w, domain.ErrAttachmentUnavailable.Error(), http.StatusNotFound)
		return
	}
	a := rows[0]
	if !isModel(a.ContentType) {
		http.Error(w, "only 3D models have a poster", http.StatusUnprocessableEntity)
		return
	}
	if !m.posters.allow(identity.ID, m.now()) {
		w.Header().Set("Retry-After", "60")
		http.Error(w, "upload rate limit exceeded", http.StatusTooManyRequests)
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxPosterBytes))
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			http.Error(w, fmt.Sprintf("poster exceeds max size (%d bytes)", maxErr.Limit), http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "upload interrupted", http.StatusBadRequest)
		return
	}
	contentType := posterType(data)
	if contentType == "" {
		http.Error(w, fmt.Sprintf("a poster is a WebP or PNG image of at most %d pixels a side", maxPosterDimension), http.StatusUnsupportedMediaType)
		return
	}
	if err := m.cfg.Store.Put(r.Context(), posterKey(a), bytes.NewReader(data), int64(len(data)), contentType); err != nil {
		log.Error("media: store poster", "attachment", a.ID, "err", err)
		http.Error(w, "upload failed", http.StatusInternalServerError)
		return
	}
	if err := h.store.SetFileBytes(r.Context(), domain.FilePoster, a.ID, int64(len(data))); err != nil {
		log.Warn("media: record poster size", "attachment", a.ID, "err", err)
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- GET /media/{id}/poster (signature-authorized; no session) ---
//
// Takes the query of the file's own /media/{id} link: who may fetch the file
// may see its picture.

func (m *MediaService) handleServePoster(w http.ResponseWriter, r *http.Request) {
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
	if err != nil || a.Removal != nil || !isModel(a.ContentType) {
		http.NotFound(w, r)
		return
	}
	if m.cfg.DirectOnly {
		// Checked when it was stored. Browsers go by the content of a picture, and a
		// missing poster is the store's 404.
		m.redirectToStore(w, r, posterKey(*a), "image/webp", "inline")
		return
	}
	data, err := m.readBlob(r.Context(), posterKey(*a), maxPosterBytes)
	if err != nil {
		if errors.Is(err, media.ErrNotFound) {
			http.NotFound(w, r)
			return
		}
		log.Warn("media: read poster", "attachment", id, "err", err)
		http.Error(w, "media unavailable", http.StatusBadGateway)
		return
	}
	contentType := posterType(data)
	if contentType == "" {
		http.NotFound(w, r)
		return
	}
	sum := sha256.Sum256(data)
	hdr := w.Header()
	hdr.Set("Content-Type", contentType)
	hdr.Set("Content-Disposition", "inline")
	hdr.Set("X-Content-Type-Options", "nosniff")
	hdr.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	hdr.Set("Referrer-Policy", "no-referrer")
	hdr.Set("Cache-Control", fmt.Sprintf("private, max-age=%d", max(0, int(time.Unix(exp, 0).Sub(m.now())/time.Second))))
	hdr.Set("ETag", `"`+hex.EncodeToString(sum[:])+`"`)
	http.ServeContent(w, r, "", a.CreatedAt, bytes.NewReader(data))
}

// readBlob reads a small object whole, from a store of either kind.
func (m *MediaService) readBlob(ctx context.Context, key string, limit int64) ([]byte, error) {
	var body io.ReadCloser
	switch s := m.cfg.Store.(type) {
	case media.SeekOpener:
		f, err := s.Open(ctx, key)
		if err != nil {
			return nil, err
		}
		body = f
	case media.RangeGetter:
		obj, err := s.Get(ctx, key, "", "")
		if err != nil {
			return nil, err
		}
		if obj.Body == nil {
			return nil, media.ErrNotFound
		}
		body = obj.Body
	default: // unreachable: NewMediaService checks the store is servable
		return nil, media.ErrUnservable
	}
	defer body.Close()
	data, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err == nil && int64(len(data)) > limit {
		err = errors.New("media: object is larger than expected")
	}
	return data, err
}
