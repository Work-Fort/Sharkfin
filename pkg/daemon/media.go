// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/gif"  // register GIF for DecodeConfig
	_ "image/jpeg" // register JPEG for DecodeConfig
	_ "image/png"  // register PNG for DecodeConfig
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/charmbracelet/log"
	_ "golang.org/x/image/webp" // register WebP for DecodeConfig

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/media"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

// Media defaults (approved in #sharkfin#4439).
const (
	DefaultMediaMaxUpload  int64 = 50 << 20
	DefaultMediaImageTTL         = 15 * time.Minute
	DefaultMediaAVTTL            = time.Hour
	DefaultMediaPendingTTL       = 24 * time.Hour
	maxURLRefreshIDs             = 100
	mediaSweepInterval           = 10 * time.Minute
	mediaUploadsPerMinute        = 30
	maxMediaHintDimension        = 100_000
	maxMediaHintDurationMS       = 7 * 24 * 3600 * 1000
	mediaSniffBytes              = 3072
	mediaMinServeTimeout         = time.Hour
)

// MediaConfig configures attachment storage and URL signing.
type MediaConfig struct {
	Store      media.Store
	MaxUpload  int64
	ImageTTL   time.Duration // image/* URLs
	AVTTL      time.Duration // video, audio and all other file URLs
	PendingTTL time.Duration
	// S3Proxy streams objects through sharkfind's signed /media route even
	// when the store can presign direct URLs (e.g. browsers can't reach S3).
	// Public share links ignore it and always redirect to presigned URLs.
	S3Proxy bool
	// PublicShareURL is the base of public share links while the
	// public_share_url setting is empty ("" = no public links).
	PublicShareURL string
	// TempDir holds uploads while they are hashed and sniffed ("" = os.TempDir()).
	TempDir string
	// Database keeps files in the server's own database when Store is nil.
	Database bool
	// DirectOnly keeps the bytes of files away from this server: clients upload to
	// the store and download from it, links to this server only redirect there,
	// and HTML files have no preview. Nothing is written to TempDir. It needs a
	// media.DirectUploader that clients can reach, so not S3Proxy.
	DirectOnly bool
	// Quota limits direct uploads. It needs DirectOnly, without which a file could
	// go around it. Model pictures, avatars, emojis and link previews don't count.
	Quota media.UploadQuota
}

// MediaService owns attachment upload, signed URL issuance and serving.
type MediaService struct {
	cfg     MediaConfig
	store   domain.Store
	signer  *media.Signer
	limiter *uploadLimiter
	// posters limits poster uploads, apart from those of the files they go with.
	posters *uploadLimiter
	commits *uploadLimiter
	now     func() time.Time
}

// NewMediaService loads (or generates on first boot) the URL signing key.
func NewMediaService(store domain.Store, cfg MediaConfig) (*MediaService, error) {
	if cfg.Store == nil && cfg.Database {
		if db, ok := store.(interface{ MediaStore() media.Store }); ok {
			cfg.Store = db.MediaStore()
		}
	}
	if cfg.Store == nil {
		return nil, errors.New("media: store is required")
	}
	if _, ok := cfg.Store.(media.DirectUploader); cfg.DirectOnly && (!ok || cfg.S3Proxy) {
		return nil, fmt.Errorf("media: DirectOnly needs a store that clients can reach (backend %q, S3Proxy %t)", cfg.Store.Backend(), cfg.S3Proxy)
	}
	if cfg.Quota != nil && !cfg.DirectOnly {
		return nil, errors.New("media: Quota needs DirectOnly")
	}
	if err := media.CheckServable(cfg.Store); err != nil {
		return nil, fmt.Errorf("%w (backend %q)", err, cfg.Store.Backend())
	}
	if cfg.MaxUpload <= 0 {
		cfg.MaxUpload = DefaultMediaMaxUpload
	}
	if cfg.ImageTTL <= 0 {
		cfg.ImageTTL = DefaultMediaImageTTL
	}
	if cfg.AVTTL <= 0 {
		cfg.AVTTL = DefaultMediaAVTTL
	}
	if cfg.PendingTTL <= 0 {
		cfg.PendingTTL = DefaultMediaPendingTTL
	}
	signer, err := loadMediaSigner(store)
	if err != nil {
		return nil, err
	}
	return &MediaService{
		cfg:     cfg,
		store:   store,
		signer:  signer,
		limiter: newUploadLimiter(mediaUploadsPerMinute, time.Minute),
		posters: newUploadLimiter(mediaUploadsPerMinute, time.Minute),
		commits: newUploadLimiter(directCommitsPerMinute, time.Minute),
		now:     time.Now,
	}, nil
}

func loadMediaSigner(store domain.Store) (*media.Signer, error) {
	raw, _ := store.GetSetting(domain.SettingMediaSigningKey)
	key, err := hex.DecodeString(strings.TrimSpace(raw))
	if err != nil || len(key) < 32 {
		key, err = media.GenerateKey()
		if err != nil {
			return nil, fmt.Errorf("media: generate signing key: %w", err)
		}
		if err := store.SetSetting(domain.SettingMediaSigningKey, hex.EncodeToString(key)); err != nil {
			return nil, fmt.Errorf("media: store signing key: %w", err)
		}
	}
	var previous [][]byte
	if rawPrev, _ := store.GetSetting(domain.SettingMediaSigningKeyPrevious); strings.TrimSpace(rawPrev) != "" {
		if prev, err := hex.DecodeString(strings.TrimSpace(rawPrev)); err == nil && len(prev) >= 32 {
			previous = append(previous, prev)
		}
	}
	return media.NewSigner(key, previous...)
}

// MaxUpload reports the upload cap in bytes: the media_max_upload setting, or
// the startup value while that is unset.
func (m *MediaService) MaxUpload() int64 {
	if m.store != nil {
		if raw, err := m.store.GetSetting(domain.SettingMediaMaxUpload); err == nil && raw != "" {
			if n, err := media.ParseSize(raw); err == nil {
				return n
			}
		}
	}
	return m.cfg.MaxUpload
}

// uploadTimeout is the time allowed to receive and store an upload. An unknown
// length (-1) is treated as the largest allowed upload.
func (m *MediaService) uploadTimeout(contentLength int64) time.Duration {
	if limit := m.MaxUpload(); contentLength < 0 || contentLength > limit {
		contentLength = limit
	}
	return media.TransferTimeout(contentLength)
}

// serveTimeout is the time allowed to send a file of the given size.
func serveTimeout(size int64) time.Duration {
	return max(mediaMinServeTimeout, media.TransferTimeout(size))
}

// ttlFor picks the signed/presigned URL lifetime for a content type. Only
// images (small, usually re-fetched via history) use the short ImageTTL;
// video, audio and every other file attachment (archives, APKs, documents)
// use AVTTL so long, resumable Range downloads outlive their first request.
func (m *MediaService) ttlFor(contentType string) time.Duration {
	if strings.HasPrefix(contentType, "image/") {
		return m.cfg.ImageTTL
	}
	return m.cfg.AVTTL
}

// expiryFor returns an expiry that stays constant within half-TTL windows so
// repeated history loads produce identical URLs (browser cache hits), while
// every issued URL remains valid for at least one full TTL.
func expiryFor(now time.Time, ttl time.Duration) time.Time {
	window := ttl / 2
	if window < time.Second {
		window = time.Second
	}
	return now.Truncate(window).Add(ttl + window)
}

// normalizeDisposition allows inline only for types a browser can't run, and only
// when the content was checked. Players don't mind the other disposition.
func normalizeDisposition(a *domain.Attachment, requested string) string {
	checked := a.SHA256 != "" || media.IsRaster(a.ContentType)
	if requested == "attachment" || !media.InlineTypes[a.ContentType] || !checked {
		return "attachment"
	}
	return "inline"
}

// URL issues a URL for a. Relative ("/media/...") unless the store can
// presign direct URLs and proxying is off.
func (m *MediaService) URL(ctx context.Context, a domain.Attachment, disp string) (string, time.Time, error) {
	return m.url(ctx, a, disp, false)
}

// url is URL, with proxy forcing the daemon's own signed /media route: a
// same-origin URL the web app can fetch() whatever the bucket's CORS rules, except
// with DirectOnly, where that route redirects to the store.
func (m *MediaService) url(ctx context.Context, a domain.Attachment, disp string, proxy bool) (string, time.Time, error) {
	disp = normalizeDisposition(&a, disp)
	// The app would show an HTML file's /media link as a page, which needs a server
	// that sends it.
	if m.cfg.DirectOnly && isHTMLFile(&a) {
		proxy = false
	}
	now := m.now()
	exp := expiryFor(now, m.ttlFor(a.ContentType))
	if p, ok := m.cfg.Store.(media.Presigner); ok && !m.cfg.S3Proxy && !proxy {
		u, err := p.Presign(ctx, a.ObjectKey, exp.Sub(now), a.ContentType, media.ContentDisposition(disp, a.Filename))
		if err != nil {
			return "", time.Time{}, err
		}
		return u, exp, nil
	}
	return m.signer.Path(a.ID, exp, disp), exp, nil
}

// attachmentViews renders attachments for a payload. A nil service (media
// disabled) still returns metadata, just without URLs.
func (m *MediaService) attachmentViews(ctx context.Context, atts []domain.Attachment) []*sharkfinv1.Attachment {
	if len(atts) == 0 {
		return nil
	}
	out := make([]*sharkfinv1.Attachment, 0, len(atts))
	for _, a := range atts {
		v := &sharkfinv1.Attachment{
			Id:          a.ID,
			Filename:    a.Filename,
			ContentType: a.ContentType,
			SizeBytes:   a.SizeBytes,
			Width:       protoInt32(a.Width),
			Height:      protoInt32(a.Height),
			DurationMs:  a.DurationMS,
			Inline:      media.InlineTypes[a.ContentType] && a.Removal == nil,
			Removal:     protoRemoval(a),
		}
		if m != nil && a.Removal == nil {
			if u, exp, err := m.URL(ctx, a, "inline"); err == nil {
				v.Url = u
				v.UrlExpiresAt = exp.UTC().Format(time.RFC3339)
			} else {
				log.Warn("media: issue url", "attachment", a.ID, "err", err)
			}
		}
		out = append(out, v)
	}
	return out
}

// attachmentBrief is the token-lean shape used on notification/watch payloads.
type attachmentBrief struct {
	ID          string `json:"id"`
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	SizeBytes   int64  `json:"size_bytes"`
	// Removal is set on tombstones.
	Removal *removalBrief `json:"removal,omitempty"`
}

// removalBrief is a workfort.sharkfin.v1.AttachmentRemoval.
type removalBrief struct {
	RemovedAt string `json:"removed_at"`
	Reason    string `json:"reason"`
}

func briefRemoval(a domain.Attachment) *removalBrief {
	r := protoRemoval(a)
	if r == nil {
		return nil
	}
	return &removalBrief{RemovedAt: a.Removal.At.UTC().Format(time.RFC3339Nano), Reason: r.Reason.String()}
}

func attachmentBriefs(atts []domain.Attachment) []attachmentBrief {
	if len(atts) == 0 {
		return nil
	}
	out := make([]attachmentBrief, len(atts))
	for i, a := range atts {
		out[i] = attachmentBrief{ID: a.ID, Filename: a.Filename, ContentType: a.ContentType, SizeBytes: a.SizeBytes, Removal: briefRemoval(a)}
	}
	return out
}

// attachmentPreview is a one-line summary for attachment-only messages.
func attachmentPreview(atts []domain.Attachment) string {
	names := make([]string, len(atts))
	for i, a := range atts {
		names[i] = a.Filename
	}
	return media.Preview(names)
}

// orderedAttachments loads ids and returns them in the given order.
func orderedAttachments(store domain.Store, ids []string) []domain.Attachment {
	if len(ids) == 0 {
		return nil
	}
	rows, err := store.GetAttachments(ids)
	if err != nil {
		log.Warn("media: load attachments", "err", err)
		return nil
	}
	byID := make(map[string]domain.Attachment, len(rows))
	for _, a := range rows {
		byID[a.ID] = a
	}
	out := make([]domain.Attachment, 0, len(ids))
	for _, id := range ids {
		if a, ok := byID[id]; ok {
			out = append(out, a)
		}
	}
	return out
}

// validateAttachmentIDs checks shape and count before touching the store.
func validateAttachmentIDs(ids []string) error {
	if len(ids) > domain.MaxAttachmentsPerMessage {
		return fmt.Errorf("too many attachments (max %d)", domain.MaxAttachmentsPerMessage)
	}
	for _, id := range ids {
		if !media.ValidAttachmentID(id) {
			return fmt.Errorf("invalid attachment id %q", id)
		}
	}
	return nil
}

// canReadChannel mirrors the history handlers: policy read access, and
// membership for DMs and private channels (see memberOrOpen).
func canReadChannel(store domain.Store, polRel *policy.Reloader, caller auth.Identity, ch *domain.Channel, identityID string) bool {
	ok, err := checkReadChannel(store, polRel, caller, ch, identityID)
	return err == nil && ok
}

// checkReadChannel is canReadChannel for callers that must tell a failed
// membership read from no access.
func checkReadChannel(store domain.Store, polRel *policy.Reloader, caller auth.Identity, ch *domain.Channel, identityID string) (bool, error) {
	if !checkPolicyChannelAccess(polRel, caller, ch.UUID, ch.Name, ch.Access(), "read") {
		return false, nil
	}
	return memberOrOpen(store, polRel, caller, ch, identityID)
}

// canWriteChannel mirrors the send_message guards (policy write, membership,
// archived channels).
func canWriteChannel(store domain.Store, polRel *policy.Reloader, caller auth.Identity, ch *domain.Channel, identityID string) (int, error) {
	if !checkPolicyChannelAccess(polRel, caller, ch.UUID, ch.Name, ch.Access(), "write") {
		return http.StatusForbidden, errors.New("forbidden by policy")
	}
	if status, err := requireWriteMembership(store, polRel, caller, ch, identityID); err != nil {
		return status, err
	}
	if ch.IsArchived() {
		return http.StatusConflict, domain.ErrChannelArchived
	}
	return 0, nil
}

// attachmentURL is one entry in a URL refresh response.
// RefreshURLs issues fresh URLs for ids the caller may read: attached rows in
// readable channels, or the caller's own pending uploads. Others are omitted.
// With proxy, the URLs are the daemon's signed /media route even for a store
// that presigns (see url).
func (m *MediaService) RefreshURLs(ctx context.Context, polRel *policy.Reloader, caller auth.Identity, identityID string, ids []string, disp string, proxy bool) (map[string]*sharkfinv1.AttachmentUrl, error) {
	if len(ids) > maxURLRefreshIDs {
		return nil, fmt.Errorf("too many ids (max %d)", maxURLRefreshIDs)
	}
	valid := make([]string, 0, len(ids))
	for _, id := range ids {
		if media.ValidAttachmentID(id) {
			valid = append(valid, id)
		}
	}
	out := make(map[string]*sharkfinv1.AttachmentUrl, len(valid))
	if len(valid) == 0 {
		return out, nil
	}
	rows, err := m.store.GetAttachments(valid)
	if err != nil {
		return nil, err
	}
	readable := make(map[int64]bool)
	for _, a := range rows {
		switch a.Status {
		case domain.AttachmentPending:
			if a.UploaderIdentityID != identityID {
				continue
			}
		case domain.AttachmentAttached:
			ok, seen := readable[a.ChannelID]
			if !seen {
				ch, err := m.store.GetChannelByID(a.ChannelID)
				ok = err == nil && canReadChannel(m.store, polRel, caller, ch, identityID)
				readable[a.ChannelID] = ok
			}
			if !ok {
				continue
			}
		default:
			continue
		}
		u, exp, err := m.url(ctx, a, disp, proxy)
		if err != nil {
			log.Warn("media: issue url", "attachment", a.ID, "err", err)
			continue
		}
		out[a.ID] = &sharkfinv1.AttachmentUrl{Url: u, UrlExpiresAt: exp.UTC().Format(time.RFC3339)}
	}
	return out, nil
}

// --- POST /api/v1/channels/{channel}/attachments ---
//
// Raw request body; query: filename (required), width, height, duration_ms
// (optional client hints, used when the server cannot read them itself).

func (h *RESTHandler) handleUploadAttachment(w http.ResponseWriter, r *http.Request) {
	m := h.media
	if m == nil {
		http.Error(w, "media uploads are disabled", http.StatusServiceUnavailable)
		return
	}
	if m.cfg.DirectOnly {
		http.Error(w, "this server only takes direct uploads", http.StatusConflict)
		return
	}
	rc := http.NewResponseController(w)
	// Both deadlines cover receiving and storing the file: net/http keeps
	// reading the connection after the body ends, and an expired read deadline
	// would cancel the request context in the middle of the store.
	deadline := time.Now().Add(m.uploadTimeout(r.ContentLength))
	_ = rc.SetReadDeadline(deadline)
	_ = rc.SetWriteDeadline(deadline.Add(media.ResponseGrace))

	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	if ok, err := (authorizer{h.store, h.policy}).Has(identity.Username, "upload_media"); err != nil || !ok {
		http.Error(w, "permission denied: upload_media", http.StatusForbidden)
		return
	}
	ch, err := h.store.GetChannelByRef(r.PathValue("channel"))
	if err != nil {
		http.Error(w, "channel not found", http.StatusNotFound)
		return
	}
	if status, err := canWriteChannel(h.store, h.policy, caller, ch, identity.ID); err != nil {
		http.Error(w, err.Error(), status)
		return
	}
	if !m.limiter.allow(identity.ID, m.now()) {
		w.Header().Set("Retry-After", "60")
		http.Error(w, "upload rate limit exceeded", http.StatusTooManyRequests)
		return
	}
	limit := m.MaxUpload()
	if r.ContentLength > limit {
		http.Error(w, fmt.Sprintf("file exceeds max upload size (%d bytes)", limit), http.StatusRequestEntityTooLarge)
		return
	}

	q := r.URL.Query()
	filename := media.SanitizeFilename(q.Get("filename"))
	hints, err := parseMediaHints(q.Get("width"), q.Get("height"), q.Get("duration_ms"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	a, status, err := m.ingest(r.Context(), http.MaxBytesReader(w, r.Body, limit), r.Header.Get("Content-Type"), filename, hints)
	if err != nil {
		if status >= 500 {
			log.Error("media: upload", "err", err)
			http.Error(w, "upload failed", status)
			return
		}
		http.Error(w, err.Error(), status)
		return
	}
	a.UploaderIdentityID = identity.ID
	a.ChannelID = ch.ID
	if err := h.store.CreateAttachment(a); err != nil {
		log.Error("media: create attachment row", "err", err)
		_ = m.cfg.Store.Delete(context.Background(), a.ObjectKey)
		http.Error(w, "upload failed", http.StatusInternalServerError)
		return
	}
	views := m.attachmentViews(r.Context(), []domain.Attachment{*a})
	writeJSON(w, http.StatusCreated, &sharkfinv1.UploadAttachmentResponse{Attachment: views[0]})
}

type mediaHints struct {
	width, height *int
	durationMS    *int64
}

func parseMediaHints(width, height, duration string) (mediaHints, error) {
	var h mediaHints
	parseDim := func(name, raw string) (*int, error) {
		if raw == "" {
			return nil, nil
		}
		v, err := strconv.Atoi(raw)
		if err != nil || v <= 0 || v > maxMediaHintDimension {
			return nil, fmt.Errorf("invalid %s", name)
		}
		return &v, nil
	}
	var err error
	if h.width, err = parseDim("width", width); err != nil {
		return h, err
	}
	if h.height, err = parseDim("height", height); err != nil {
		return h, err
	}
	if duration != "" {
		v, err := strconv.ParseInt(duration, 10, 64)
		if err != nil || v <= 0 || v > maxMediaHintDurationMS {
			return h, errors.New("invalid duration_ms")
		}
		h.durationMS = &v
	}
	return h, nil
}

// ingest streams body to a temp file (hashing as it goes), sniffs the type,
// reads image dimensions, and stores the blob. It returns an unsaved row.
func (m *MediaService) ingest(ctx context.Context, body io.Reader, declared, filename string, hints mediaHints) (*domain.Attachment, int, error) {
	tmp, err := os.CreateTemp(m.cfg.TempDir, "sharkfin-upload-*")
	if err != nil {
		return nil, http.StatusInternalServerError, fmt.Errorf("create temp file: %w", err)
	}
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
	}()

	hash := sha256.New()
	size, err := io.Copy(io.MultiWriter(tmp, hash), body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return nil, http.StatusRequestEntityTooLarge, fmt.Errorf("file exceeds max upload size (%d bytes)", maxErr.Limit)
		}
		return nil, http.StatusBadRequest, errors.New("upload interrupted")
	}
	if size == 0 {
		return nil, http.StatusBadRequest, errors.New("empty upload")
	}

	head := make([]byte, mediaSniffBytes)
	n, err := tmp.ReadAt(head, 0)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, http.StatusInternalServerError, fmt.Errorf("read upload: %w", err)
	}
	contentType, _ := media.Sniff(head[:n], declared)
	if !media.InlineTypes[contentType] {
		if model := media.SniffModel(tmp, size, filename); model != "" {
			contentType = model
		}
	}

	a := &domain.Attachment{
		ID:          media.NewAttachmentID(),
		Backend:     m.cfg.Store.Backend(),
		Filename:    filename,
		ContentType: contentType,
		SizeBytes:   size,
		SHA256:      hex.EncodeToString(hash.Sum(nil)),
	}
	switch contentType {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		if _, err := tmp.Seek(0, io.SeekStart); err != nil {
			return nil, http.StatusInternalServerError, err
		}
		if cfg, _, err := image.DecodeConfig(tmp); err == nil && cfg.Width > 0 && cfg.Height > 0 {
			w, h := cfg.Width, cfg.Height
			a.Width, a.Height = &w, &h
		}
	default:
		// Server can't read these cheaply: keep the client's hints as untrusted
		// layout metadata only.
		if strings.HasPrefix(contentType, "image/") || strings.HasPrefix(contentType, "video/") {
			a.Width, a.Height = hints.width, hints.height
		}
		if strings.HasPrefix(contentType, "video/") || strings.HasPrefix(contentType, "audio/") {
			a.DurationMS = hints.durationMS
		}
	}

	now := m.now().UTC()
	a.ObjectKey = fmt.Sprintf("media/%04d/%02d/%s", now.Year(), int(now.Month()), a.ID)
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return nil, http.StatusInternalServerError, err
	}
	if err := m.cfg.Store.Put(ctx, a.ObjectKey, tmp, size, contentType); err != nil {
		return nil, http.StatusInternalServerError, fmt.Errorf("store blob: %w", err)
	}
	return a, 0, nil
}

// --- DELETE /api/v1/channels/{channel}/attachments/{id} ---

func (h *RESTHandler) handleDeletePendingAttachment(w http.ResponseWriter, r *http.Request) {
	if h.media == nil {
		http.Error(w, "media uploads are disabled", http.StatusServiceUnavailable)
		return
	}
	_, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	ch, err := h.store.GetChannelByRef(r.PathValue("channel"))
	if err != nil {
		http.Error(w, "channel not found", http.StatusNotFound)
		return
	}
	a, err := h.store.DeletePendingAttachment(r.PathValue("id"), identity.ID, ch.ID)
	if err != nil {
		if errors.Is(err, domain.ErrAttachmentUnavailable) {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		log.Error("media: delete pending", "err", err)
		http.Error(w, "delete failed", http.StatusInternalServerError)
		return
	}
	h.media.discard(r.Context(), *a)
	w.WriteHeader(http.StatusNoContent)
}

// --- POST /api/v1/attachments/urls ---

func (h *RESTHandler) handleAttachmentURLs(w http.ResponseWriter, r *http.Request) {
	if h.media == nil {
		http.Error(w, "media is disabled", http.StatusServiceUnavailable)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	if !h.requirePermission(w, identity, "history") {
		return
	}
	var req sharkfinv1.CreateAttachmentUrlsRequest
	if _, err := decodeRequest(r.Body, &req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	urls, err := h.media.RefreshURLs(r.Context(), h.policy, caller, identity.ID, req.GetIds(), req.GetDisposition(), req.GetProxy())
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusOK, &sharkfinv1.CreateAttachmentUrlsResponse{Urls: urls})
}

// --- GET /api/v1/attachments/{id} ---
//
// Query: disposition (inline|attachment, default inline), proxy (true|1
// forces the daemon's signed /media route, as for POST /api/v1/attachments/urls).

func (h *RESTHandler) handleGetAttachment(w http.ResponseWriter, r *http.Request) {
	if h.media == nil {
		http.Error(w, "media is disabled", http.StatusServiceUnavailable)
		return
	}
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	if !h.requirePermission(w, identity, "history") {
		return
	}
	id := r.PathValue("id")
	if !media.ValidAttachmentID(id) {
		http.Error(w, "invalid attachment id", http.StatusBadRequest)
		return
	}
	q := r.URL.Query()
	disp := q.Get("disposition")
	switch disp {
	case "":
		disp = "inline"
	case "inline", "attachment":
	default:
		http.Error(w, "disposition must be inline or attachment", http.StatusBadRequest)
		return
	}
	proxy := false
	if v := q.Get("proxy"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			http.Error(w, "proxy must be a boolean", http.StatusBadRequest)
			return
		}
		proxy = b
	}

	rows, err := h.store.GetAttachments([]string{id})
	if err != nil {
		log.Error("rest: get attachment", "attachment", id, "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	// Missing, unreadable and wrong-status attachments all look the same.
	notFound := func() { http.Error(w, "attachment not found", http.StatusNotFound) }
	if len(rows) != 1 || rows[0].ID != id {
		notFound()
		return
	}
	a := rows[0]
	out := &sharkfinv1.AttachmentDetails{
		Id:          a.ID,
		Filename:    a.Filename,
		ContentType: a.ContentType,
		SizeBytes:   a.SizeBytes,
		Width:       protoInt32(a.Width),
		Height:      protoInt32(a.Height),
		DurationMs:  a.DurationMS,
		Inline:      media.InlineTypes[a.ContentType] && a.Removal == nil,
		Status:      a.Status,
		Removal:     protoRemoval(a),
	}
	switch a.Status {
	case domain.AttachmentPending:
		if a.UploaderIdentityID != identity.ID {
			notFound()
			return
		}
	case domain.AttachmentAttached, domain.AttachmentRemoved:
		ch, err := h.store.GetChannelByID(a.ChannelID)
		if err != nil || !canReadChannel(h.store, h.policy, caller, ch, identity.ID) {
			notFound()
			return
		}
		out.Channel, out.ChannelUuid = ch.Name, ch.UUID
	default:
		notFound()
		return
	}
	if a.Removal != nil {
		writeJSON(w, http.StatusOK, out)
		return
	}
	u, exp, err := h.media.url(r.Context(), a, disp, proxy)
	if err != nil {
		log.Error("rest: issue attachment url", "attachment", id, "err", err)
		http.Error(w, "could not issue url", http.StatusInternalServerError)
		return
	}
	out.Url, out.UrlExpiresAt = u, exp.UTC().Format(time.RFC3339)
	writeJSON(w, http.StatusOK, out)
}

// --- GET /api/v1/media/config ---

func (h *RESTHandler) handleMediaConfig(w http.ResponseWriter, r *http.Request) {
	if _, identity := h.callerIdentity(w, r); identity == nil {
		return
	}
	if h.media == nil {
		writeJSON(w, http.StatusOK, map[string]any{"enabled": false})
		return
	}
	types := make([]string, 0, len(media.InlineTypes))
	for t := range media.InlineTypes {
		types = append(types, t)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled":                 true,
		"max_upload_bytes":        h.media.MaxUpload(),
		"max_attachments":         domain.MaxAttachmentsPerMessage,
		"inline_types":            types,
		"pending_ttl_seconds":     int64(h.media.cfg.PendingTTL / time.Second),
		"image_url_ttl_seconds":   int64(h.media.cfg.ImageTTL / time.Second),
		"av_url_ttl_seconds":      int64(h.media.cfg.AVTTL / time.Second),
		"upload_rate_per_minute":  mediaUploadsPerMinute,
		"supports_range_requests": true,
		"direct_upload":           h.media.directUploader() != nil,
	})
}

// --- GET /media/{id} (signature-authorized; no session) ---

func (m *MediaService) handleServe(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	q := r.URL.Query()
	exp, err := strconv.ParseInt(q.Get("exp"), 10, 64)
	if err != nil {
		http.Error(w, "invalid media url", http.StatusForbidden)
		return
	}
	disp := q.Get("disp")
	if err := m.signer.Verify(id, exp, disp, q.Get("sig"), m.now()); err != nil {
		http.Error(w, "invalid or expired media url", http.StatusForbidden)
		return
	}
	a, err := m.store.GetAttachment(id)
	if err != nil || a.Removal != nil {
		http.NotFound(w, r)
		return
	}
	// The signed disposition can only make serving stricter, never inline a
	// type outside the allowlist.
	disp = normalizeDisposition(a, disp)
	remaining := time.Unix(exp, 0).Sub(m.now())
	if remaining < 0 {
		remaining = 0
	}
	m.serveBlob(w, r, a, disp, fmt.Sprintf("private, max-age=%d", int(remaining/time.Second)))
}

// serveBlob streams an attachment the caller was allowed to fetch, with Range
// support on every backend. disp must come from normalizeDisposition. With
// DirectOnly it redirects to the store.
func (m *MediaService) serveBlob(w http.ResponseWriter, r *http.Request, a *domain.Attachment, disp, cacheControl string) {
	if m.cfg.DirectOnly {
		m.redirectToStore(w, r, a.ObjectKey, a.ContentType, media.ContentDisposition(disp, a.Filename))
		return
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(serveTimeout(a.SizeBytes)))
	hdr := w.Header()
	hdr.Set("Content-Type", a.ContentType)
	hdr.Set("Content-Disposition", media.ContentDisposition(disp, a.Filename))
	hdr.Set("X-Content-Type-Options", "nosniff")
	hdr.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	hdr.Set("Referrer-Policy", "no-referrer")
	hdr.Set("Cache-Control", cacheControl)
	hdr.Set("Accept-Ranges", "bytes")
	m.streamBlob(w, r, a)
}

// redirectToStore answers with a direct link to an object, which NewMediaService
// made sure the store can give.
func (m *MediaService) redirectToStore(w http.ResponseWriter, r *http.Request, key, contentType, disposition string) {
	target, err := m.directUploader().Presign(r.Context(), key, m.ttlFor(contentType), contentType, disposition)
	if err != nil {
		log.Error("media: presign", "key", key, "err", err)
		http.Error(w, "media unavailable", http.StatusBadGateway)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Location", target)
	w.WriteHeader(http.StatusFound)
}

// streamBlob sends the file under the headers the caller has set.
func (m *MediaService) streamBlob(w http.ResponseWriter, r *http.Request, a *domain.Attachment) {
	// Prefer a seekable stream: net/http then handles Range and conditional
	// requests locally. Otherwise relay the store's own ranged read.
	switch s := m.cfg.Store.(type) {
	case media.SeekOpener:
		m.serveSeekable(w, r, s, a)
	case media.RangeGetter:
		m.serveRanged(w, r, s, a)
	default: // unreachable: NewMediaService checks the store is servable
		http.Error(w, "unsupported media backend", http.StatusInternalServerError)
	}
}

func (m *MediaService) serveSeekable(w http.ResponseWriter, r *http.Request, s media.SeekOpener, a *domain.Attachment) {
	f, err := s.Open(r.Context(), a.ObjectKey)
	if err != nil {
		log.Warn("media: open blob", "key", a.ObjectKey, "err", err)
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	w.Header().Set("ETag", `"`+a.SHA256+`"`)
	http.ServeContent(w, r, "", a.CreatedAt, f)
}

// serveRanged relays the store's ranged read. When the attachment has a
// content hash it answers with the same validators as serveSeekable (strong
// ETag of the SHA-256, Last-Modified of the upload time) and evaluates
// If-None-Match and If-Range (RFC 9110 §13.1.5) locally, so resumable
// downloads behave identically on every backend.
func (m *MediaService) serveRanged(w http.ResponseWriter, r *http.Request, s media.RangeGetter, a *domain.Attachment) {
	hdr := w.Header()
	rangeHdr := r.Header.Get("Range")
	inm := r.Header.Get("If-None-Match")
	etag := ""
	if a.SHA256 != "" {
		etag = `"` + a.SHA256 + `"`
		hdr.Set("ETag", etag)
		if !a.CreatedAt.IsZero() {
			hdr.Set("Last-Modified", a.CreatedAt.UTC().Format(http.TimeFormat))
		}
		if inm != "" && etagListMatches(inm, etag) {
			hdr.Del("Content-Type")
			hdr.Del("Content-Disposition")
			w.WriteHeader(http.StatusNotModified)
			return
		}
		inm = ""
		if rangeHdr != "" && !ifRangeMatches(r.Header.Get("If-Range"), etag, a.CreatedAt) {
			rangeHdr = ""
		}
	}
	obj, err := s.Get(r.Context(), a.ObjectKey, rangeHdr, inm)
	if err != nil {
		if errors.Is(err, media.ErrNotFound) {
			http.NotFound(w, r)
			return
		}
		log.Warn("media: get blob", "backend", m.cfg.Store.Backend(), "key", a.ObjectKey, "err", err)
		http.Error(w, "media unavailable", http.StatusBadGateway)
		return
	}
	if obj.Body != nil {
		defer obj.Body.Close()
	}
	if etag == "" && obj.ETag != "" {
		hdr.Set("ETag", obj.ETag)
	}
	if obj.ContentRange != "" {
		hdr.Set("Content-Range", obj.ContentRange)
	}
	switch obj.Status {
	case http.StatusNotModified, http.StatusRequestedRangeNotSatisfiable:
		hdr.Del("Content-Type")
		hdr.Del("Content-Disposition")
		w.WriteHeader(obj.Status)
		return
	}
	if obj.ContentLength >= 0 {
		hdr.Set("Content-Length", strconv.FormatInt(obj.ContentLength, 10))
	}
	status := obj.Status
	if status == 0 {
		status = http.StatusOK
	}
	w.WriteHeader(status)
	if r.Method == http.MethodHead || obj.Body == nil {
		return
	}
	if _, err := io.Copy(w, obj.Body); err != nil {
		log.Debug("media: stream interrupted", "backend", m.cfg.Store.Backend(), "key", a.ObjectKey, "err", err)
	}
}

// etagListMatches reports whether an If-None-Match list matches etag using
// the weak comparison RFC 9110 §13.1.2 prescribes.
func etagListMatches(list, etag string) bool {
	want := strings.TrimPrefix(etag, "W/")
	for _, tag := range strings.Split(list, ",") {
		tag = strings.TrimSpace(tag)
		if tag == "*" || strings.TrimPrefix(tag, "W/") == want {
			return true
		}
	}
	return false
}

// ifRangeMatches evaluates an If-Range precondition (RFC 9110 §13.1.5): the
// Range is honored only if the header is absent, equals the strong etag
// exactly, or is an HTTP-date equal to the Last-Modified time. Weak tags,
// stale validators and garbage all mean "send the full representation".
func ifRangeMatches(ifRange, etag string, modified time.Time) bool {
	if ifRange == "" {
		return true
	}
	if strings.HasPrefix(ifRange, `"`) {
		return ifRange == etag
	}
	if strings.HasPrefix(ifRange, "W/") || modified.IsZero() {
		return false
	}
	t, err := http.ParseTime(ifRange)
	return err == nil && t.Equal(modified.UTC().Truncate(time.Second))
}

// --- pending attachment sweeper ---

type mediaSweeper struct {
	cancel context.CancelFunc
	done   chan struct{}
}

func (s *mediaSweeper) Close() {
	s.cancel()
	<-s.done
}

func newMediaSweeper(m *MediaService, interval time.Duration) *mediaSweeper {
	ctx, cancel := context.WithCancel(context.Background())
	s := &mediaSweeper{cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(s.done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		m.sweep(ctx)
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				m.sweep(ctx)
			}
		}
	}()
	return s
}

func (m *MediaService) sweep(ctx context.Context) {
	m.sweepPending(ctx)
	m.sweepDirectUploads(ctx)
	m.sweepObjects(ctx)
	m.measureFiles(ctx)
	m.retain(ctx)
	m.pruneLinkPreviews(ctx)
	m.collectUnused(ctx)
	if err := m.store.ForgetPrunes(ctx, m.now().Add(-pruneKeptFor)); err != nil {
		log.Warn("storage: forget prunes", "err", err)
	}
}

// sweepPending deletes pending uploads older than PendingTTL, blob first so a
// failed blob delete is retried on the next sweep.
func (m *MediaService) sweepPending(ctx context.Context) int {
	cutoff := m.now().Add(-m.cfg.PendingTTL)
	removed := 0
	for ctx.Err() == nil {
		stale, err := m.store.ListStalePendingAttachments(cutoff, 100)
		if err != nil {
			log.Warn("media: list stale uploads", "err", err)
			return removed
		}
		if len(stale) == 0 {
			return removed
		}
		progressed := false
		for _, a := range stale {
			// Claim the row first: the conditional DELETE only succeeds while
			// the row is still pending, so a send that binds it concurrently
			// wins and its blob is never deleted out from under the message.
			if err := m.store.DeleteAttachmentRow(a.ID); err != nil {
				if errors.Is(err, domain.ErrAttachmentUnavailable) {
					progressed = true // bound or removed meanwhile; no longer stale
				} else {
					log.Warn("media: delete stale row", "id", a.ID, "err", err)
				}
				continue
			}
			removed++
			progressed = true
			m.discard(ctx, a)
		}
		if !progressed {
			return removed
		}
	}
	return removed
}

// --- per-identity upload rate limit ---

type uploadLimiter struct {
	mu     sync.Mutex
	limit  int
	window time.Duration
	hits   map[string][]time.Time
}

func newUploadLimiter(limit int, window time.Duration) *uploadLimiter {
	return &uploadLimiter{limit: limit, window: window, hits: make(map[string][]time.Time)}
}

func (l *uploadLimiter) allow(identityID string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	cutoff := now.Add(-l.window)
	kept := l.hits[identityID][:0]
	for _, t := range l.hits[identityID] {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	if len(kept) >= l.limit {
		l.hits[identityID] = kept
		return false
	}
	l.hits[identityID] = append(kept, now)
	if len(l.hits) > 10_000 {
		for k, v := range l.hits {
			if len(v) == 0 || !v[len(v)-1].After(cutoff) {
				delete(l.hits, k)
			}
		}
	}
	return true
}
