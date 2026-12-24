// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/log"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/media"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

const (
	permShareMedia = "share_media"
	// shareRedirectTTL bounds the store URL a public link redirects to, and so
	// how long a download can still start after the link was revoked.
	shareRedirectTTL = 5 * time.Minute
)

// NormalizePublicShareURL checks the base URL of public share links and returns
// it without a trailing slash; "" stays "".
func NormalizePublicShareURL(raw string) (string, error) {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	if trimmed == "" {
		return "", nil
	}
	u, err := url.Parse(trimmed)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" ||
		u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return "", fmt.Errorf("public_share_url must be an http(s) address such as https://chat.example.com (got %q)", raw)
	}
	return trimmed, nil
}

// shareURL is the public address of a link: under the public_share_url setting,
// else the --public-share-url flag, else the address the request came to.
func (m *MediaService) shareURL(r *http.Request, token string) string {
	base, err := m.store.GetSetting(domain.SettingPublicShareURL)
	if err != nil || base == "" {
		base = m.cfg.PublicShareURL
	}
	if base == "" {
		scheme := "http"
		if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
			scheme = "https"
		}
		base = scheme + "://" + r.Host
	}
	return strings.TrimRight(base, "/") + "/s/" + token
}

// canShareMedia reports whether the caller may make and revoke public links to
// the files of ch: with an active policy, a channel's "share" or "manage"
// grant; without one, the share_media role permission. It doesn't check that
// the caller can read the channel.
func canShareMedia(store domain.Store, polRel *policy.Reloader, caller auth.Identity, ch *domain.Channel, username string) (bool, error) {
	if polRel != nil && polRel.Current() != nil {
		return checkPolicyChannel(polRel, caller, ch.UUID, ch.Name, "share"), nil
	}
	return store.HasPermission(username, permShareMedia)
}

// mediaShareView is the wire shape of an active link.
type mediaShareView struct {
	Token     string `json:"token"`
	URL       string `json:"url"`
	ExpiresAt string `json:"expires_at"`
	CreatedAt string `json:"created_at"`
}

func (m *MediaService) shareView(r *http.Request, l *domain.MediaShareLink) *mediaShareView {
	return &mediaShareView{
		Token:     l.Token,
		URL:       m.shareURL(r, l.Token),
		ExpiresAt: l.ExpiresAt.UTC().Format(time.RFC3339),
		CreatedAt: l.CreatedAt.UTC().Format(time.RFC3339),
	}
}

// attachmentShareState is the wire shape of GET /api/v1/attachments/{id}/share.
type attachmentShareState struct {
	Active bool `json:"active"`
	*mediaShareView
	CanShare bool `json:"can_share"`
}

// shareTarget resolves the attachment of a share request for a caller who can
// read its channel, and whether they may share it. It answers the request and
// returns a nil attachment otherwise.
func (h *RESTHandler) shareTarget(w http.ResponseWriter, r *http.Request) (a *domain.Attachment, identity *domain.Identity, canShare bool) {
	if h.media == nil {
		http.Error(w, "media is disabled", http.StatusServiceUnavailable)
		return nil, nil, false
	}
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return nil, nil, false
	}
	if !h.requirePermission(w, identity, "history") {
		return nil, nil, false
	}
	id := r.PathValue("id")
	if !media.ValidAttachmentID(id) {
		http.Error(w, "invalid attachment id", http.StatusBadRequest)
		return nil, nil, false
	}
	fail := func(what string, err error) {
		log.Error("rest: attachment share: "+what, "attachment", id, "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
	}
	a, err := h.store.GetAttachment(id)
	if err != nil && !errors.Is(err, domain.ErrAttachmentUnavailable) {
		fail("get attachment", err)
		return nil, nil, false
	}
	if err != nil || a.Status != domain.AttachmentAttached {
		http.Error(w, "attachment not found", http.StatusNotFound)
		return nil, nil, false
	}
	ch, err := h.store.GetChannelByID(a.ChannelID)
	if err != nil {
		fail("get channel", err)
		return nil, nil, false
	}
	readable, err := checkReadChannel(h.store, h.policy, caller, ch, identity.ID)
	if err != nil {
		fail("check access", err)
		return nil, nil, false
	}
	if !readable {
		http.Error(w, "you can't read this attachment's channel", http.StatusForbidden)
		return nil, nil, false
	}
	canShare, err = canShareMedia(h.store, h.policy, caller, ch, identity.Username)
	if err != nil {
		fail("check permission", err)
		return nil, nil, false
	}
	return a, identity, canShare
}

// --- GET /api/v1/attachments/{id}/share ---

func (h *RESTHandler) handleGetAttachmentShare(w http.ResponseWriter, r *http.Request) {
	a, _, canShare := h.shareTarget(w, r)
	if a == nil {
		return
	}
	out := attachmentShareState{CanShare: canShare}
	link, err := h.store.ActiveMediaShareLink(a.ID, h.media.now())
	switch {
	case err == nil:
		out.Active, out.mediaShareView = true, h.media.shareView(r, link)
	case !errors.Is(err, domain.ErrMediaShareNotFound):
		log.Error("rest: get share link", "attachment", a.ID, "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, out)
}

// --- POST /api/v1/attachments/{id}/share ---

func (h *RESTHandler) handleCreateAttachmentShare(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	a, identity, canShare := h.shareTarget(w, r)
	if a == nil {
		return
	}
	if !canShare {
		http.Error(w, "permission denied: "+permShareMedia, http.StatusForbidden)
		return
	}
	var req struct {
		TTLSeconds int64 `json:"ttl_seconds"`
		Replace    bool  `json:"replace"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid JSON body", http.StatusBadRequest)
		return
	}
	const minTTL, maxTTL = int64(domain.MinMediaShareTTL / time.Second), int64(domain.MaxMediaShareTTL / time.Second)
	if req.TTLSeconds < minTTL || req.TTLSeconds > maxTTL {
		http.Error(w, fmt.Sprintf("ttl_seconds must be between %d (5 minutes) and %d (90 days)", minTTL, maxTTL), http.StatusBadRequest)
		return
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	now := h.media.now().UTC().Truncate(time.Second)
	link := domain.MediaShareLink{
		Token:        base64.RawURLEncoding.EncodeToString(raw[:]),
		AttachmentID: a.ID,
		ChannelID:    a.ChannelID,
		CreatedBy:    identity.ID,
		CreatedAt:    now,
		ExpiresAt:    now.Add(time.Duration(req.TTLSeconds) * time.Second),
	}
	existing, err := h.store.CreateMediaShareLink(link, req.Replace)
	switch {
	case err == nil:
		writeJSON(w, http.StatusCreated, h.media.shareView(r, &link))
	case errors.Is(err, domain.ErrMediaShareExists):
		writeJSON(w, http.StatusConflict, struct {
			Error  string `json:"error"`
			Active bool   `json:"active"`
			*mediaShareView
		}{err.Error(), true, h.media.shareView(r, existing)})
	case errors.Is(err, domain.ErrAttachmentUnavailable):
		http.Error(w, "attachment not found", http.StatusNotFound)
	default:
		log.Error("rest: create share link", "attachment", a.ID, "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
	}
}

// --- DELETE /api/v1/attachments/{id}/share ---

func (h *RESTHandler) handleRevokeAttachmentShare(w http.ResponseWriter, r *http.Request) {
	a, identity, canShare := h.shareTarget(w, r)
	if a == nil {
		return
	}
	if !canShare {
		http.Error(w, "permission denied: "+permShareMedia, http.StatusForbidden)
		return
	}
	err := h.store.RevokeMediaShareLink(a.ID, identity.ID, h.media.now().UTC().Truncate(time.Second))
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, domain.ErrMediaShareNotFound):
		http.Error(w, "no active public link", http.StatusNotFound)
	default:
		log.Error("rest: revoke share link", "attachment", a.ID, "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
	}
}

// --- GET /s/{token} (public; no session) ---
//
// Query: download (true|1 downloads files a browser would otherwise show).
// Unknown, expired and revoked links all answer the same 404.

func (h *RESTHandler) handlePublicShare(w http.ResponseWriter, r *http.Request) {
	const cacheControl = "private, no-store"
	hdr := w.Header()
	hdr.Set("Cache-Control", cacheControl)
	hdr.Set("X-Robots-Tag", "noindex, nofollow")
	hdr.Set("Referrer-Policy", "no-referrer")
	m := h.media
	if m == nil {
		http.NotFound(w, r)
		return
	}
	a, remaining, err := m.sharedAttachment(r.PathValue("token"))
	if err != nil {
		if !errors.Is(err, domain.ErrMediaShareNotFound) {
			log.Error("media: open share link", "err", err)
		}
		http.NotFound(w, r)
		return
	}
	requested := media.DispInline
	if download, _ := strconv.ParseBool(r.URL.Query().Get("download")); download {
		requested = media.DispAttachment
	}
	disp := normalizeDisposition(a.ContentType, requested)
	if p, ok := m.cfg.Store.(media.Presigner); ok && !m.cfg.S3Proxy {
		target, err := m.presignShared(r.Context(), p, a, disp, remaining)
		if err != nil {
			log.Error("media: presign shared file", "attachment", a.ID, "err", err)
			http.Error(w, "file unavailable", http.StatusBadGateway)
			return
		}
		http.Redirect(w, r, target, http.StatusFound)
		return
	}
	m.serveBlob(w, r, a, disp, cacheControl)
}

// sharedAttachment returns the file of a link that works now, and how long the
// link still does.
func (m *MediaService) sharedAttachment(token string) (*domain.Attachment, time.Duration, error) {
	link, err := m.store.GetMediaShareLink(token)
	if err != nil {
		return nil, 0, err
	}
	now := m.now()
	if !link.ActiveAt(now) {
		return nil, 0, domain.ErrMediaShareNotFound
	}
	a, err := m.store.GetAttachment(link.AttachmentID)
	if err != nil {
		return nil, 0, err
	}
	return a, link.ExpiresAt.Sub(now), nil
}

func (m *MediaService) presignShared(ctx context.Context, p media.Presigner, a *domain.Attachment, disp string, remaining time.Duration) (string, error) {
	// Presigned URLs count whole seconds.
	ttl := max(min(shareRedirectTTL, remaining).Truncate(time.Second), time.Second)
	return p.Presign(ctx, a.ObjectKey, ttl, a.ContentType, media.ContentDisposition(disp, a.Filename))
}
