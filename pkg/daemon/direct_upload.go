// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"image"
	"net/http"
	"regexp"
	"strings"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/charmbracelet/log"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/media"
)

// A direct upload goes from the client to the object store, to a staging key. The
// commit checks the file, has the store copy it to a key that nobody can write
// to, and adds the attachment. Its bytes never pass through here, except the
// first few of a picture.
const (
	stagingPrefix = "pending/"
	blobPrefix    = "blobs/"

	directURLTTL = 15 * time.Minute
	// directCommitTimeout is less than directCommitMargin, the time before the
	// expiry in which no commit starts. So none is running when the files of an
	// expired upload are deleted.
	directCommitTimeout = 5 * time.Minute
	directCommitMargin  = 10 * time.Minute
	// directLateAfter is later than an upload that began in time can still arrive.
	directLateAfter = 24 * time.Hour
	// maxDirectUpload is the most an object store takes in one request.
	maxDirectUpload int64 = 5 << 30

	maxDirectRequestBytes    = 64 << 10
	maxDeclaredTypeLength    = 255
	directCommitsPerMinute   = 4 * mediaUploadsPerMinute
	directUploadSweepBatch   = 100
	directUploadIDPrefix     = "upl_"
	errDirectUploadsDisabled = "direct uploads are not available: send the file to the server"
)

var (
	sha256Hex = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)

	errNotUploaded   = errors.New("the file has not been uploaded")
	errUploadChanged = errors.New("the uploaded file is not the one that was announced")
)

// directUploader returns the store that clients upload to themselves, or nil
// when files go through the server.
func (m *MediaService) directUploader() media.DirectUploader {
	if m.cfg.S3Proxy {
		return nil
	}
	d, _ := m.cfg.Store.(media.DirectUploader)
	return d
}

// directUploadCaller checks who may upload to the channel of the request. After a
// refusal, which it has written, the identity is nil.
func (h *RESTHandler) directUploadCaller(w http.ResponseWriter, r *http.Request) (*domain.Identity, *domain.Channel) {
	if h.media == nil {
		http.Error(w, "media uploads are disabled", http.StatusServiceUnavailable)
		return nil, nil
	}
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return nil, nil
	}
	if ok, err := (authorizer{h.store, h.policy}).Has(identity.Username, "upload_media"); err != nil || !ok {
		http.Error(w, "permission denied: upload_media", http.StatusForbidden)
		return nil, nil
	}
	ch, err := h.store.GetChannelByRef(r.PathValue("channel"))
	if err != nil {
		http.Error(w, "channel not found", http.StatusNotFound)
		return nil, nil
	}
	if status, err := canWriteChannel(h.store, h.policy, caller, ch, identity.ID); err != nil {
		http.Error(w, err.Error(), status)
		return nil, nil
	}
	if h.media.directUploader() == nil {
		http.Error(w, errDirectUploadsDisabled, http.StatusNotImplemented)
		return nil, nil
	}
	return identity, ch
}

func protoHints(width, height *int32, durationMS *int64) (h mediaHints, err error) {
	dimension := func(name string, v *int32) *int {
		if v == nil {
			return nil
		}
		if *v <= 0 || *v > maxMediaHintDimension {
			err = fmt.Errorf("invalid %s", name)
		}
		n := int(*v)
		return &n
	}
	h.width, h.height, h.durationMS = dimension("width", width), dimension("height", height), durationMS
	if durationMS != nil && (*durationMS <= 0 || *durationMS > maxMediaHintDurationMS) {
		err = errors.New("invalid duration_ms")
	}
	return h, err
}

// --- POST /api/v1/channels/{channel}/attachments/direct-uploads ---

func (h *RESTHandler) handleInitDirectUpload(w http.ResponseWriter, r *http.Request) {
	identity, ch := h.directUploadCaller(w, r)
	if identity == nil {
		return
	}
	m := h.media
	if !m.limiter.allow(identity.ID, m.now()) {
		w.Header().Set("Retry-After", "60")
		http.Error(w, "upload rate limit exceeded", http.StatusTooManyRequests)
		return
	}
	var req sharkfinv1.InitDirectUploadRequest
	if _, err := decodeRequest(http.MaxBytesReader(w, r.Body, maxDirectRequestBytes), &req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	hints, err := protoHints(req.Width, req.Height, req.DurationMs)
	switch limit := min(m.MaxUpload(), maxDirectUpload); {
	case err != nil:
	case req.GetSizeBytes() <= 0:
		err = errors.New("size_bytes must be the size of the file, and not 0")
	case req.GetSizeBytes() > limit:
		http.Error(w, fmt.Sprintf("file exceeds max upload size (%d bytes)", limit), http.StatusRequestEntityTooLarge)
		return
	case len(req.GetDeclaredContentType()) > maxDeclaredTypeLength:
		err = errors.New("declared_content_type is too long")
	case req.GetSha256() != "" && !sha256Hex.MatchString(req.GetSha256()):
		err = errors.New("sha256 must have 64 hexadecimal digits")
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	now := m.now().UTC()
	id, attachmentID := directUploadIDPrefix+rand.Text(), media.NewAttachmentID()
	u := domain.DirectUpload{
		ID: id, AttachmentID: attachmentID, UploaderIdentityID: identity.ID, ChannelID: ch.ID,
		Backend: m.cfg.Store.Backend(), StagingKey: stagingPrefix + id, ObjectKey: blobPrefix + attachmentID,
		Filename: media.SanitizeFilename(req.GetFilename()), DeclaredType: req.GetDeclaredContentType(), SizeBytes: req.GetSizeBytes(),
		Width: hints.width, Height: hints.height, DurationMS: hints.durationMS, CreatedAt: now,
		ExpiresAt: now.Add(directURLTTL + media.TransferTimeout(req.GetSizeBytes()) + directCommitMargin),
	}
	u.LateAt = u.ExpiresAt.Add(directLateAfter)
	signed, err := m.directUploader().PresignUpload(r.Context(), u.StagingKey, u.SizeBytes, directURLTTL)
	if err == nil {
		// Before the reservation, so that whatever happens next, the end of the row
		// releases it.
		err = h.store.CreateDirectUpload(r.Context(), u)
	}
	if err != nil {
		log.Error("media: start direct upload", "err", err)
		http.Error(w, "upload failed", http.StatusInternalServerError)
		return
	}
	if m.cfg.Quota != nil {
		if err := m.cfg.Quota.Reserve(r.Context(), u.ObjectKey, u.SizeBytes); err != nil {
			if derr := h.store.DeleteDirectUpload(context.WithoutCancel(r.Context()), u.ID); derr != nil {
				log.Warn("media: forget direct upload", "upload", u.ID, "err", derr)
			}
			if errors.Is(err, media.ErrQuotaExceeded) {
				http.Error(w, "storage quota exceeded", http.StatusInsufficientStorage)
				return
			}
			log.Error("media: reserve quota", "upload", u.ID, "err", err)
			w.Header().Set("Retry-After", "5")
			http.Error(w, "upload failed", http.StatusServiceUnavailable)
			return
		}
	}
	writeWire(w, http.StatusCreated, &sharkfinv1.InitDirectUploadResponse{
		UploadId: u.ID, UploadUrl: signed.URL, Method: signed.Method, Headers: signed.Headers,
		ExpiresAt: timestamppb.New(now.Add(directURLTTL).Truncate(time.Second)),
	})
}

// --- POST /api/v1/channels/{channel}/attachments/direct-uploads/{upload_id}/commit ---
//
// Answers 201, or 200 when an earlier commit added the attachment.

func (h *RESTHandler) handleCommitDirectUpload(w http.ResponseWriter, r *http.Request) {
	identity, ch := h.directUploadCaller(w, r)
	if identity == nil {
		return
	}
	m := h.media
	if !m.commits.allow(identity.ID, m.now()) {
		w.Header().Set("Retry-After", "60")
		http.Error(w, "upload rate limit exceeded", http.StatusTooManyRequests)
		return
	}
	var req sharkfinv1.CommitDirectUploadRequest
	if _, err := decodeRequest(http.MaxBytesReader(w, r.Body, maxDirectRequestBytes), &req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	hints, err := protoHints(req.Width, req.Height, req.DurationMs)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(directCommitTimeout + media.ResponseGrace))
	// A commit that began is finished, also for a client that is gone.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), directCommitTimeout)
	defer cancel()

	u, err := h.store.GetDirectUpload(ctx, r.PathValue("upload_id"))
	// Another person's upload, or one to another channel, looks like none.
	if err == nil && (u.UploaderIdentityID != identity.ID || u.ChannelID != ch.ID) {
		err = domain.ErrDirectUploadNotFound
	}
	var a *domain.Attachment
	created := false
	if err == nil {
		a, created, err = m.commitDirectUpload(ctx, u, hints)
	}
	switch {
	case err == nil:
	case errors.Is(err, domain.ErrDirectUploadNotFound), errors.Is(err, domain.ErrAttachmentUnavailable):
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	case errors.Is(err, errNotUploaded), errors.Is(err, errUploadChanged):
		http.Error(w, err.Error(), http.StatusConflict)
		return
	default:
		// The file and the reservation stay, for the next try.
		log.Error("media: commit direct upload", "upload", r.PathValue("upload_id"), "err", err)
		w.Header().Set("Retry-After", "5")
		http.Error(w, "upload could not be completed, try again", http.StatusServiceUnavailable)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeJSON(w, status, &sharkfinv1.UploadAttachmentResponse{Attachment: m.attachmentViews(ctx, []domain.Attachment{*a})[0]})
}

// commitDirectUpload makes the uploaded file an attachment, or returns the one
// that an earlier commit made. Each step can be repeated after a failure.
func (m *MediaService) commitDirectUpload(ctx context.Context, u *domain.DirectUpload, hints mediaHints) (a *domain.Attachment, created bool, err error) {
	if u.CommittedAt != nil {
		return m.committedUpload(ctx, u)
	}
	if !m.now().Before(u.ExpiresAt.Add(-directCommitMargin)) {
		return nil, false, domain.ErrDirectUploadNotFound
	}
	contentType, width, height, err := m.promoteUpload(ctx, u)
	if errors.Is(err, errUploadChanged) || errors.Is(err, errNotUploaded) {
		// Another commit may have moved the file meanwhile, and may be done by now.
		if now, gerr := m.store.GetDirectUpload(ctx, u.ID); gerr == nil && now.CommittedAt != nil {
			return m.committedUpload(ctx, now)
		}
		contentType, width, height, err = m.promoteUpload(ctx, u)
	}
	if err != nil {
		return nil, false, err
	}

	a = &domain.Attachment{
		ID: u.AttachmentID, UploaderIdentityID: u.UploaderIdentityID, ChannelID: u.ChannelID,
		Backend: u.Backend, ObjectKey: u.ObjectKey, Filename: u.Filename, ContentType: contentType, SizeBytes: u.SizeBytes,
		Width: width, Height: height, CreatedAt: m.now().UTC(),
	}
	if a.Width == nil && (strings.HasPrefix(contentType, "image/") || strings.HasPrefix(contentType, "video/")) {
		a.Width, a.Height = firstOf(hints.width, u.Width), firstOf(hints.height, u.Height)
	}
	if strings.HasPrefix(contentType, "video/") || strings.HasPrefix(contentType, "audio/") {
		a.DurationMS = firstOf(hints.durationMS, u.DurationMS)
	}
	err = m.store.CommitDirectUpload(ctx, u.ID, a, m.now())
	if errors.Is(err, domain.ErrDirectUploadCommitted) {
		return m.committedUpload(ctx, u)
	}
	if err != nil {
		return nil, false, err
	}
	// The end of the row deletes it again, should this fail.
	if err := m.cfg.Store.Delete(ctx, u.StagingKey); err != nil {
		log.Warn("media: delete staged upload", "upload", u.ID, "err", err)
	}
	m.settleUpload(ctx, u)
	return a, true, nil
}

func firstOf[T any](a, b *T) *T {
	if a != nil {
		return a
	}
	return b
}

// committedUpload returns the attachment of an upload that is committed.
func (m *MediaService) committedUpload(ctx context.Context, u *domain.DirectUpload) (*domain.Attachment, bool, error) {
	a, err := m.store.GetAttachment(u.AttachmentID)
	if err != nil {
		return nil, false, err
	}
	if a.Removal != nil {
		return nil, false, domain.ErrAttachmentUnavailable
	}
	if !u.Settled {
		m.settleUpload(ctx, u)
	}
	return a, false, nil
}

// settleUpload tells the quota that the upload is in use. The sweeper tries again
// after a failure: until then the reservation counts.
func (m *MediaService) settleUpload(ctx context.Context, u *domain.DirectUpload) {
	var err error
	if m.cfg.Quota != nil {
		// Without its attachment the file goes, and what it used is released.
		if _, err = m.store.GetAttachment(u.AttachmentID); err == nil {
			err = m.cfg.Quota.Commit(ctx, u.ObjectKey)
		} else if errors.Is(err, domain.ErrAttachmentUnavailable) {
			err = nil
		}
	}
	if err == nil {
		err = m.store.SettleDirectUpload(ctx, u.ID)
	}
	if err != nil {
		log.Warn("media: settle direct upload", "upload", u.ID, "err", err)
	}
}

// promoteUpload checks the staged file and copies it to its final key. A file that
// an interrupted commit left at the final key is used as it is.
func (m *MediaService) promoteUpload(ctx context.Context, u *domain.DirectUpload) (contentType string, width, height *int, err error) {
	d := m.directUploader()
	key := u.ObjectKey
	info, err := d.Head(ctx, key)
	if errors.Is(err, media.ErrNotFound) {
		key = u.StagingKey
		if info, err = d.Head(ctx, key); errors.Is(err, media.ErrNotFound) {
			err = errNotUploaded
		}
	}
	if err != nil {
		return "", nil, nil, err
	}
	if info.Size != u.SizeBytes {
		return "", nil, nil, errUploadChanged
	}

	contentType = media.DeclaredType(u.DeclaredType, u.Filename)
	if media.IsRaster(contentType) {
		head, err := d.ReadStart(ctx, key, info.ETag, media.DirectSniffBytes)
		if err != nil {
			return "", nil, nil, uploadChanged(err)
		}
		contentType, _ = media.Sniff(head, "")
		if media.IsRaster(contentType) {
			if cfg, _, err := image.DecodeConfig(bytes.NewReader(head)); err == nil && cfg.Width > 0 && cfg.Height > 0 {
				width, height = &cfg.Width, &cfg.Height
			}
		}
	}
	if key == u.StagingKey {
		// Only the object that was checked, and never over another copy.
		if err := d.Promote(ctx, u.StagingKey, u.ObjectKey, info.ETag); err != nil {
			return "", nil, nil, uploadChanged(err)
		}
	}
	return contentType, width, height, nil
}

func uploadChanged(err error) error {
	if errors.Is(err, media.ErrPrecondition) || errors.Is(err, media.ErrNotFound) {
		return errUploadChanged
	}
	return err
}

// --- sweeping ---

// sweepDirectUploads gives up expired uploads. That queues what they stored.
func (m *MediaService) sweepDirectUploads(ctx context.Context) {
	unsettled, err := m.store.ListUnsettledDirectUploads(ctx, directUploadSweepBatch)
	if err != nil {
		log.Warn("media: list unsettled uploads", "err", err)
	}
	for i := range unsettled {
		m.settleUpload(ctx, &unsettled[i])
	}
	for ctx.Err() == nil {
		n, err := m.store.ExpireDirectUploads(ctx, m.now(), directUploadSweepBatch)
		if err != nil {
			log.Warn("media: expire uploads", "err", err)
		}
		if n < directUploadSweepBatch {
			return
		}
	}
}

// sweepObjects deletes the objects whose rows are gone. One that can't be deleted
// now stays queued.
func (m *MediaService) sweepObjects(ctx context.Context) {
	backend, after := m.cfg.Store.Backend(), int64(0)
	for ctx.Err() == nil {
		due, err := m.store.DueObjectDeletions(ctx, backend, m.now(), after, directUploadSweepBatch)
		if err != nil {
			log.Warn("media: list objects to delete", "err", err)
			return
		}
		for _, o := range due {
			after = o.ID
			err := m.cfg.Store.Delete(ctx, o.ObjectKey)
			if o.Poster {
				err = errors.Join(err, m.cfg.Store.Delete(ctx, posterKey(domain.Attachment{ObjectKey: o.ObjectKey})))
			}
			if err == nil {
				err = m.objectDeleted(ctx, backend, o.ObjectKey)
			}
			if err != nil {
				log.Warn("media: delete object", "key", o.ObjectKey, "err", err)
			}
		}
		if len(due) < directUploadSweepBatch {
			return
		}
	}
}

// objectDeleted releases what a deleted object used of the quota, and takes it off
// the queue.
func (m *MediaService) objectDeleted(ctx context.Context, backend, key string) error {
	if m.cfg.Quota != nil && strings.HasPrefix(key, blobPrefix) {
		if err := m.cfg.Quota.Release(ctx, key); err != nil {
			return fmt.Errorf("release quota: %w", err)
		}
	}
	return m.store.ForgetObjectDeletions(ctx, backend, key, m.now())
}
