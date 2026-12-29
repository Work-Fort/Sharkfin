// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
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

	errShareNotConfigured = "public links are not configured: set public_share_url in server settings or --public-share-url"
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

// publicShareBaseURL is where public links start: the public_share_url setting,
// else the --public-share-url flag, else "", which means that there are none.
// The address of a request is no substitute: it is often a private one.
func (m *MediaService) publicShareBaseURL() string {
	base, err := m.store.GetSetting(domain.SettingPublicShareURL)
	if err != nil || base == "" {
		base = m.cfg.PublicShareURL
	}
	return strings.TrimRight(base, "/")
}

// shareURL is the public address of a link, "" while none is configured.
func (m *MediaService) shareURL(token string) string {
	base := m.publicShareBaseURL()
	if base == "" {
		return ""
	}
	return base + "/s/" + token
}

// canShareMedia reports whether the caller may make and revoke public links to
// the files of ch: with an active policy, a channel's "share" grant
// ("manage" doesn't include it); without one, the share_media role permission. It doesn't check that
// the caller can read the channel.
func canShareMedia(store domain.Store, polRel *policy.Reloader, caller auth.Identity, ch *domain.Channel, username string) (bool, error) {
	if polRel != nil && polRel.Current() != nil {
		return checkPolicyChannel(polRel, caller, ch.UUID, ch.Name, "share"), nil
	}
	return authorizer{store, polRel}.Has(username, permShareMedia)
}

func (m *MediaService) shareView(l *domain.MediaShareLink) *sharkfinv1.AttachmentShareLink {
	return &sharkfinv1.AttachmentShareLink{
		Token:     l.Token,
		Url:       m.shareURL(l.Token),
		ExpiresAt: l.ExpiresAt.UTC().Format(time.RFC3339),
		CreatedAt: l.CreatedAt.UTC().Format(time.RFC3339),
	}
}

const errAttachmentRemoved = "the attachment was removed"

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
	if err != nil || a.Status == domain.AttachmentPending {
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
	return a, identity, canShare && a.Removal == nil
}

// --- GET /api/v1/media/share-config ---
//
// Whether public links have an address, so that they can be made, and whether
// the caller may set it.

func (h *RESTHandler) handleShareConfig(w http.ResponseWriter, r *http.Request) {
	_, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	canConfigure, err := authorizer{h.store, h.policy}.Has(identity.Username, policy.CapSettingsAdmin)
	if err != nil {
		log.Error("rest: share config: check permission", "user", identity.Username, "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"configured":    h.media != nil && h.media.publicShareBaseURL() != "",
		"can_configure": h.media != nil && canConfigure,
	})
}

// --- GET /api/v1/attachments/{id}/share ---
//
// An active link has no url while no public address is configured.

func (h *RESTHandler) handleGetAttachmentShare(w http.ResponseWriter, r *http.Request) {
	a, _, canShare := h.shareTarget(w, r)
	if a == nil {
		return
	}
	out := &sharkfinv1.GetAttachmentShareResponse{CanShare: canShare}
	link, err := h.store.ActiveMediaShareLink(a.ID, h.media.now())
	switch {
	case err == nil:
		view := h.media.shareView(link)
		out.Active = true
		out.Token, out.Url, out.ExpiresAt, out.CreatedAt = view.Token, view.Url, view.ExpiresAt, view.CreatedAt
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
	if a.Removal != nil {
		http.Error(w, errAttachmentRemoved, http.StatusGone)
		return
	}
	if !canShare {
		http.Error(w, "permission denied: "+permShareMedia, http.StatusForbidden)
		return
	}
	if h.media.publicShareBaseURL() == "" {
		http.Error(w, errShareNotConfigured, http.StatusServiceUnavailable)
		return
	}
	var req sharkfinv1.CreateAttachmentShareRequest
	if _, err := decodeRequest(r.Body, &req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	const minTTL, maxTTL = int32(domain.MinMediaShareTTL / time.Second), int32(domain.MaxMediaShareTTL / time.Second)
	if req.GetTtlSeconds() < minTTL || req.GetTtlSeconds() > maxTTL {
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
		ExpiresAt:    now.Add(time.Duration(req.GetTtlSeconds()) * time.Second),
	}
	existing, err := h.store.CreateMediaShareLink(link, req.GetReplace())
	switch {
	case err == nil:
		writeJSON(w, http.StatusCreated, h.media.shareView(&link))
	case errors.Is(err, domain.ErrMediaShareExists):
		view := h.media.shareView(existing)
		writeJSON(w, http.StatusConflict, &sharkfinv1.AttachmentShareExistsError{
			Error: err.Error(), Active: true,
			Token: view.Token, Url: view.Url, ExpiresAt: view.ExpiresAt, CreatedAt: view.CreatedAt,
		})
	case errors.Is(err, domain.ErrAttachmentUnavailable):
		// Sent attachments are never deleted, only removed: here, since the check.
		http.Error(w, errAttachmentRemoved, http.StatusGone)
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
	// S3Proxy only covers the signed /media route: public downloads always go
	// straight to a store that can presign.
	if p, ok := m.cfg.Store.(media.Presigner); ok {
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
	if a.Removal != nil {
		return nil, 0, domain.ErrMediaShareNotFound
	}
	return a, link.ExpiresAt.Sub(now), nil
}

func (m *MediaService) presignShared(ctx context.Context, p media.Presigner, a *domain.Attachment, disp string, remaining time.Duration) (string, error) {
	// Presigned URLs count whole seconds.
	ttl := max(min(shareRedirectTTL, remaining).Truncate(time.Second), time.Second)
	return p.Presign(ctx, a.ObjectKey, ttl, a.ContentType, media.ContentDisposition(disp, a.Filename))
}
