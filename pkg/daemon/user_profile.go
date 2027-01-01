// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/charmbracelet/log"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/media"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

// Avatars, custom status, appearing offline and auto-away settings. The rules
// are in Proto's workfort/sharkfin/v1/profile_status.proto.

const eventUserProfileUpdated = "user_profile.updated"

// --- What others see ---

// statusViewer turns statuses into what one reader sees of them.
type statusViewer struct {
	store  domain.Store
	sees   mediaViewer
	now    time.Time
	assets map[string]*domain.CustomMedia // nil: unknown
}

func newStatusViewer(store domain.Store, polRel *policy.Reloader, username string, now time.Time) *statusViewer {
	return &statusViewer{store: store, sees: authorizer{store, polRel}.viewer(username), now: now, assets: map[string]*domain.CustomMedia{}}
}

// emoji returns the custom emoji if it can still be shown to anyone.
func (v *statusViewer) emoji(id string) *domain.CustomMedia {
	m, ok := v.assets[id]
	if !ok {
		var err error
		if m, err = v.store.GetCustomMedia(id); err == nil {
			err = domain.CheckCustomEmoji(m)
		}
		if err != nil {
			if _, _, refused := customMediaRefusal(err); !refused {
				log.Warn("status: read custom emoji", "id", id, "err", err)
			}
			m = nil
		}
		v.assets[id] = m
	}
	return m
}

// status returns nil when there is none or it has expired. A custom emoji that
// is retired, or that the reader may not see, is left out.
func (v *statusViewer) status(s domain.UserStatus) *sharkfinv1.UserStatus {
	s = s.At(v.now)
	if s.CustomEmojiID != "" && !v.sees.sees(v.emoji(s.CustomEmojiID)) {
		s.CustomEmojiID = ""
	}
	if s.Text == "" && s.Emoji == "" && s.CustomEmojiID == "" {
		return nil
	}
	out := &sharkfinv1.UserStatus{Text: s.Text, Emoji: s.Emoji, CustomEmojiId: s.CustomEmojiID}
	if s.ExpiresAt != nil {
		out.ExpiresAt = timestamppb.New(*s.ExpiresAt)
	}
	return out
}

// profiles adds what users have set about themselves to answers about their
// presence, for one reader.
type profiles struct {
	*statusViewer
	reader string // username
	byID   map[string]domain.UserProfile
}

func loadProfiles(store domain.Store, polRel *policy.Reloader, reader string, now time.Time) (*profiles, error) {
	list, err := store.ListUserProfiles()
	if err != nil {
		return nil, err
	}
	p := &profiles{newStatusViewer(store, polRel, reader, now), reader, make(map[string]domain.UserProfile, len(list))}
	for _, u := range list {
		p.byID[u.IdentityID] = u
	}
	return p, nil
}

// loadProfile is loadProfiles for answers about one user.
func loadProfile(store domain.Store, polRel *policy.Reloader, reader, identityID string, now time.Time) (*profiles, error) {
	u, err := store.GetUserProfile(identityID)
	if err != nil {
		return nil, err
	}
	return &profiles{newStatusViewer(store, polRel, reader, now), reader, map[string]domain.UserProfile{identityID: u}}, nil
}

// presence is presenceEntryFor as the reader may see it: a user who appears
// offline is offline to everyone else, with nothing that says otherwise.
func (p *profiles) presence(hub *Hub, presence listenChecker, ident domain.Identity) *sharkfinv1.UserPresence {
	u := p.byID[ident.ID]
	var e *sharkfinv1.UserPresence
	if u.AppearOffline && ident.Username != p.reader {
		e = &sharkfinv1.UserPresence{Username: ident.Username, Type: ident.Type, Connections: &sharkfinv1.PresenceConnections{}}
	} else {
		e = presenceEntryFor(hub, presence, ident)
	}
	e.AvatarRef = u.Avatar.Ref
	e.Status = p.status(u.Status)
	return e
}

// BroadcastUserProfile sends user_profile.updated, with the avatar and status
// as they are now, to everyone who may see the user, and to the user.
func (h *Hub) BroadcastUserProfile(username string, store domain.Store) {
	h.tellMu.Lock()
	defer h.tellMu.Unlock()
	u, err := store.GetUserProfileByUsername(username)
	if err != nil {
		log.Error("hub: read profile", "user", username, "err", err)
		return
	}
	frame := func(s domain.UserStatus, sees mediaViewer) []byte {
		v := &statusViewer{store: store, sees: sees, now: h.now(), assets: map[string]*domain.CustomMedia{}}
		return marshalEvent(eventUserProfileUpdated, &sharkfinv1.UserProfileUpdated{Username: username, AvatarRef: u.Avatar.Ref, Status: v.status(s)})
	}
	plain := frame(u.Status, nil)
	if u.Status.CustomEmojiID == "" {
		h.broadcastAbout(plain, "", username)
		return
	}
	// Only some may see the custom emoji.
	h.mu.RLock()
	polRel := h.policy
	names := make([]string, 0, len(h.clients))
	for name := range h.clients {
		names = append(names, name)
	}
	h.mu.RUnlock()
	frames := make(map[string][]byte, len(names))
	if m, err := store.GetCustomMedia(u.Status.CustomEmojiID); err == nil {
		full := frame(u.Status, func(*domain.CustomMedia) bool { return true })
		for _, name := range names {
			if (authorizer{store, polRel}).viewer(name).sees(m) {
				frames[name] = full
			}
		}
	}
	h.broadcastAboutFor(func(name string) []byte {
		if f, ok := frames[name]; ok {
			return f
		}
		return plain
	}, "", username)
}

// --- Avatar ---

func (h *RESTHandler) handlePutMyAvatar(w http.ResponseWriter, r *http.Request) {
	_, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	svc := h.media
	if svc == nil {
		http.Error(w, "media uploads are disabled", http.StatusServiceUnavailable)
		return
	}
	if !svc.limiter.allow(identity.ID, svc.now()) {
		w.Header().Set("Retry-After", "60")
		http.Error(w, "upload rate limit exceeded", http.StatusTooManyRequests)
		return
	}
	rc := http.NewResponseController(w)
	deadline := time.Now().Add(media.TransferTimeout(media.AvatarMaxBytes) + customMediaDecodeTimeout)
	_ = rc.SetReadDeadline(deadline)
	_ = rc.SetWriteDeadline(deadline.Add(media.ResponseGrace))
	r.Body = http.MaxBytesReader(w, r.Body, media.AvatarMaxBytes+64<<10)
	file, status, err := readAvatarUpload(r)
	if err != nil {
		http.Error(w, err.Error(), status)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), customMediaDecodeTimeout)
	defer cancel()
	select {
	case customMediaDecoders <- struct{}{}:
	case <-ctx.Done():
		w.Header().Set("Retry-After", "10")
		http.Error(w, errCustomMediaBusy.Error(), http.StatusServiceUnavailable)
		return
	}
	data, contentType, err := media.ProcessAvatar(ctx, file)
	<-customMediaDecoders
	switch {
	case errors.Is(err, media.ErrAvatarFormat):
		http.Error(w, media.ErrAvatarFormat.Error(), http.StatusUnsupportedMediaType)
		return
	case errors.Is(err, media.ErrAvatarDimensions):
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	case err != nil:
		log.Error("rest: process avatar", "user", identity.Username, "err", err)
		http.Error(w, "process avatar failed", http.StatusInternalServerError)
		return
	}

	a := domain.Avatar{Ref: domain.NewAvatarRef(), ContentType: contentType, Bytes: int64(len(data))}
	err = svc.cfg.Store.Put(r.Context(), a.ObjectKey(), bytes.NewReader(data), a.Bytes, contentType)
	if err == nil {
		err = h.replaceAvatar(r.Context(), identity, a)
	}
	if err != nil {
		svc.dropAvatar(r.Context(), a)
		log.Error("rest: store avatar", "user", identity.Username, "err", err)
		http.Error(w, "store avatar failed", http.StatusInternalServerError)
		return
	}
	writeWire(w, http.StatusOK, &sharkfinv1.MyAvatarResponse{AvatarRef: a.Ref})
}

// readAvatarUpload returns the only part of the upload, "file", or the status
// and text of the refusal.
func readAvatarUpload(r *http.Request) ([]byte, int, error) {
	mr, err := r.MultipartReader()
	if err != nil {
		return nil, http.StatusBadRequest, errors.New("the body must be multipart/form-data")
	}
	part, err := mr.NextPart()
	if err != nil || part.FormName() != "file" {
		return nil, http.StatusBadRequest, errors.New("the upload must have one part: file")
	}
	// The content is checked too, but an SVG is refused by its name as well.
	if ct := part.Header.Get("Content-Type"); ct != "" {
		ct, _, err := mime.ParseMediaType(ct)
		if err != nil || (ct != "application/octet-stream" && (!strings.HasPrefix(ct, "image/") || strings.HasPrefix(ct, "image/svg"))) {
			return nil, http.StatusUnsupportedMediaType, media.ErrAvatarFormat
		}
	}
	file, err := io.ReadAll(io.LimitReader(part, media.AvatarMaxBytes+1))
	if len(file) > media.AvatarMaxBytes {
		return nil, http.StatusRequestEntityTooLarge, fmt.Errorf("the avatar has more than %d bytes", media.AvatarMaxBytes)
	}
	if err != nil {
		return nil, http.StatusBadRequest, errors.New("the file was cut off")
	}
	if _, err := mr.NextPart(); !errors.Is(err, io.EOF) {
		return nil, http.StatusBadRequest, errors.New("the upload must have one part: file")
	}
	return file, 0, nil
}

// replaceAvatar makes a the avatar of identity, or removes it when a is empty,
// and deletes the file of the one before.
func (h *RESTHandler) replaceAvatar(ctx context.Context, identity *domain.Identity, a domain.Avatar) error {
	old, err := h.store.SetAvatar(identity.ID, a)
	if err != nil {
		return err
	}
	if old.Ref != "" {
		h.media.dropAvatar(ctx, old)
	}
	if old.Ref != a.Ref && h.hub != nil {
		h.hub.BroadcastUserProfile(identity.Username, h.store)
	}
	return nil
}

// dropAvatar deletes the file of an avatar nobody has, or queues it when that
// fails.
func (m *MediaService) dropAvatar(ctx context.Context, a domain.Avatar) {
	ctx = context.WithoutCancel(ctx)
	err := m.cfg.Store.Delete(ctx, a.ObjectKey())
	if err == nil {
		return
	}
	log.Warn("avatar: delete file", "key", a.ObjectKey(), "err", err)
	if err := m.store.QueueUnusedFile(ctx, domain.UnusedFile{Backend: m.cfg.Store.Backend(), ObjectKey: a.ObjectKey(), Bytes: a.Bytes}, m.now()); err != nil {
		log.Warn("avatar: queue file", "key", a.ObjectKey(), "err", err)
	}
}

func (h *RESTHandler) handleDeleteMyAvatar(w http.ResponseWriter, r *http.Request) {
	_, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	if h.media == nil {
		http.Error(w, "media is disabled", http.StatusServiceUnavailable)
		return
	}
	if err := h.replaceAvatar(r.Context(), identity, domain.Avatar{}); err != nil {
		log.Error("rest: remove avatar", "user", identity.Username, "err", err)
		http.Error(w, "remove avatar failed", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleGetAvatar redirects to the object storage, also when attachments go
// through sharkfind (S3Proxy). Only storage without direct URLs is read here.
func (h *RESTHandler) handleGetAvatar(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	view := h.directoryViewFor(w, caller, identity)
	if view == nil {
		return
	}
	u, err := h.store.GetUserProfileByAvatar(r.PathValue("avatar_ref"))
	if err != nil && !errors.Is(err, domain.ErrAvatarNotFound) {
		log.Error("rest: get avatar", "err", err)
		http.Error(w, "get avatar failed", http.StatusInternalServerError)
		return
	}
	if err != nil || (u.IdentityID != identity.ID && !view.seesName(u.Username)) {
		http.Error(w, domain.ErrAvatarNotFound.Error(), http.StatusNotFound)
		return
	}
	if h.media == nil {
		http.Error(w, "media is disabled", http.StatusServiceUnavailable)
		return
	}
	a, name := u.Avatar, "avatar"+strings.Replace(u.Avatar.ContentType, "image/", ".", 1)
	if p, ok := h.media.cfg.Store.(media.Presigner); ok {
		target, err := p.Presign(r.Context(), a.ObjectKey(), h.media.cfg.ImageTTL, a.ContentType, media.ContentDisposition("inline", name))
		if err != nil {
			log.Error("rest: presign avatar", "err", err)
			http.Error(w, "get avatar failed", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Location", target)
		w.WriteHeader(http.StatusFound)
		return
	}
	// The ref names these bytes, so it does for a hash. Browsers still ask every
	// time, so that a removed avatar is gone at once.
	h.media.serveBlob(w, r, &domain.Attachment{ObjectKey: a.ObjectKey(), SHA256: a.Ref, Filename: name, ContentType: a.ContentType, SizeBytes: a.Bytes},
		"inline", "private, no-cache")
}

// --- Status ---

// writeMyStatus answers with the caller's own status as it is now.
func (h *RESTHandler) writeMyStatus(w http.ResponseWriter, identity *domain.Identity) {
	u, err := h.store.GetUserProfile(identity.ID)
	if err != nil {
		log.Error("rest: get status", "user", identity.Username, "err", err)
		http.Error(w, "get status failed", http.StatusInternalServerError)
		return
	}
	v := newStatusViewer(h.store, h.policy, identity.Username, time.Now())
	writeWire(w, http.StatusOK, &sharkfinv1.MyStatus{Status: v.status(u.Status), AppearOffline: u.AppearOffline})
}

func (h *RESTHandler) handleGetMyStatus(w http.ResponseWriter, r *http.Request) {
	if _, identity := h.callerIdentity(w, r); identity != nil {
		h.writeMyStatus(w, identity)
	}
}

func (h *RESTHandler) handleSetMyStatus(w http.ResponseWriter, r *http.Request) {
	_, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	var req sharkfinv1.SetMyStatusRequest
	if _, err := decodeRequest(http.MaxBytesReader(w, r.Body, 16<<10), &req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	st, err := h.checkStatus(identity, &req)
	if err != nil {
		var invalid statusError
		if errors.As(err, &invalid) {
			http.Error(w, err.Error(), http.StatusBadRequest)
		} else {
			writeCustomMediaError(w, "set status", err)
		}
		return
	}
	h.setMyStatus(w, identity, st, req.AppearOffline)
}

// handleDeleteMyStatus clears the status. The caller keeps appearing offline.
func (h *RESTHandler) handleDeleteMyStatus(w http.ResponseWriter, r *http.Request) {
	if _, identity := h.callerIdentity(w, r); identity != nil {
		h.setMyStatus(w, identity, domain.UserStatus{}, nil)
	}
}

func (h *RESTHandler) setMyStatus(w http.ResponseWriter, identity *domain.Identity, st domain.UserStatus, appearOffline *bool) {
	old, err := h.store.GetUserProfile(identity.ID)
	if err == nil {
		err = h.store.SetUserStatus(identity.ID, st, appearOffline)
	}
	if err != nil {
		log.Error("rest: set status", "user", identity.Username, "err", err)
		http.Error(w, "set status failed", http.StatusInternalServerError)
		return
	}
	if h.hub != nil {
		// An event without a change would tell that the user did something, such as
		// beginning to appear offline.
		if !sameStatus(old.Status, st) {
			h.hub.BroadcastUserProfile(identity.Username, h.store)
		}
		if appearOffline != nil {
			h.hub.AppearOfflineChanged(identity.Username, presenceEntryFor(h.hub, h.presence, *identity).Online)
		}
	}
	h.writeMyStatus(w, identity)
}

func sameStatus(a, b domain.UserStatus) bool {
	if (a.ExpiresAt == nil) != (b.ExpiresAt == nil) || (a.ExpiresAt != nil && !a.ExpiresAt.Equal(*b.ExpiresAt)) {
		return false
	}
	a.ExpiresAt, b.ExpiresAt = nil, nil
	return a == b
}

// statusError is what is wrong with a status.
type statusError string

func (e statusError) Error() string { return string(e) }

func (h *RESTHandler) checkStatus(identity *domain.Identity, req *sharkfinv1.SetMyStatusRequest) (domain.UserStatus, error) {
	st := domain.UserStatus{Text: strings.TrimSpace(req.Text), Emoji: strings.TrimSpace(req.Emoji), CustomEmojiID: req.CustomEmojiId}
	if !utf8.ValidString(st.Text) || utf8.RuneCountInString(st.Text) > domain.MaxStatusTextRunes || strings.ContainsFunc(st.Text, unicode.IsControl) {
		return st, statusError(fmt.Sprintf("text must be at most %d characters on one line", domain.MaxStatusTextRunes))
	}
	if st.Emoji != "" && st.CustomEmojiID != "" {
		return st, statusError("emoji and custom_emoji_id can't be used together")
	}
	if st.Emoji != "" {
		emoji, err := domain.NormalizeReactionEmoji(st.Emoji)
		if err != nil || !strings.ContainsFunc(emoji, func(r rune) bool { return r > unicode.MaxASCII }) {
			return st, statusError("emoji must be one Unicode emoji")
		}
		st.Emoji = emoji
	}
	if st.CustomEmojiID != "" {
		auth := authorizer{h.store, h.policy}
		if err := auth.requireCustom(identity.Username, policy.CapEmojiUse); err != nil {
			return st, err
		}
		m, err := h.store.GetCustomMedia(st.CustomEmojiID)
		if err != nil {
			return st, err
		}
		// Another team's looks like one that doesn't exist.
		if !auth.viewer(identity.Username).sees(m) {
			return st, domain.ErrCustomMediaNotFound
		}
		if err := domain.CheckCustomEmoji(m); err != nil {
			return st, err
		}
	}
	if req.ExpiresAt != nil {
		at := req.ExpiresAt.AsTime().Truncate(time.Millisecond)
		if req.ExpiresAt.CheckValid() != nil || !at.After(time.Now()) {
			return st, statusError("expires_at must be in the future")
		}
		if st != (domain.UserStatus{}) {
			st.ExpiresAt = &at
		}
	}
	return st, nil
}

// --- Auto-away ---

func protoAutoAwayPolicy(p domain.AutoAwayPolicy) *sharkfinv1.AutoAwayPolicy {
	out := &sharkfinv1.AutoAwayPolicy{DefaultTimeoutSeconds: p.DefaultTimeout, Locked: p.Locked}
	if p.UpdatedAt != nil {
		out.UpdatedAt = timestamppb.New(*p.UpdatedAt)
	}
	return out
}

func (h *RESTHandler) handleGetAutoAwayPolicy(w http.ResponseWriter, r *http.Request) {
	if _, identity := h.callerIdentity(w, r); identity == nil {
		return
	}
	p, err := h.store.GetAutoAwayPolicy()
	if err != nil {
		log.Error("rest: get auto-away policy", "err", err)
		http.Error(w, "get auto-away policy failed", http.StatusInternalServerError)
		return
	}
	writeWire(w, http.StatusOK, protoAutoAwayPolicy(p))
}

func (h *RESTHandler) handleSetAutoAwayPolicy(w http.ResponseWriter, r *http.Request) {
	_, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	if ok, err := (authorizer{h.store, h.policy}).Administers(identity.Username); err != nil {
		log.Error("rest: check permission", "err", err)
		http.Error(w, "check permission failed", http.StatusInternalServerError)
		return
	} else if !ok {
		http.Error(w, "forbidden: only admin and super_admin can change the auto-away policy", http.StatusForbidden)
		return
	}
	var req sharkfinv1.SetAutoAwayPolicyRequest
	if _, err := decodeRequest(http.MaxBytesReader(w, r.Body, 16<<10), &req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	p := domain.AutoAwayPolicy{DefaultTimeout: req.DefaultTimeoutSeconds, Locked: req.Locked, UpdatedAt: &now}
	if err := h.hub.StoreAutoAwayPolicy(h.store, p, identity.ID); err != nil {
		log.Error("rest: set auto-away policy", "err", err)
		http.Error(w, "set auto-away policy failed", http.StatusInternalServerError)
		return
	}
	log.Info("auto-away policy changed", "by", identity.Username, "default_timeout_seconds", p.DefaultTimeout, "locked", p.Locked)
	writeWire(w, http.StatusOK, protoAutoAwayPolicy(p))
}

func (h *RESTHandler) writeMyAutoAway(w http.ResponseWriter, identity *domain.Identity) {
	u, err := h.store.GetUserProfile(identity.ID)
	var p domain.AutoAwayPolicy
	if err == nil {
		p, err = h.store.GetAutoAwayPolicy()
	}
	if err != nil {
		log.Error("rest: get auto-away", "user", identity.Username, "err", err)
		http.Error(w, "get auto-away failed", http.StatusInternalServerError)
		return
	}
	writeWire(w, http.StatusOK, &sharkfinv1.MyAutoAwayResponse{
		Preference: &sharkfinv1.AutoAwayPreference{TimeoutSeconds: u.AutoAwayTimeout}, Policy: protoAutoAwayPolicy(p),
		EffectiveTimeoutSeconds: p.Effective(u.AutoAwayTimeout),
	})
}

func (h *RESTHandler) handleGetMyAutoAway(w http.ResponseWriter, r *http.Request) {
	if _, identity := h.callerIdentity(w, r); identity != nil {
		h.writeMyAutoAway(w, identity)
	}
}

func (h *RESTHandler) handleSetMyAutoAway(w http.ResponseWriter, r *http.Request) {
	_, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	var req sharkfinv1.SetMyAutoAwayRequest
	if _, err := decodeRequest(http.MaxBytesReader(w, r.Body, 16<<10), &req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	ok, err := h.hub.StoreAutoAwayPreference(h.store, identity, req.TimeoutSeconds)
	if err != nil {
		log.Error("rest: set auto-away", "user", identity.Username, "err", err)
		http.Error(w, "set auto-away failed", http.StatusInternalServerError)
		return
	}
	if !ok {
		http.Error(w, "the auto-away timeout is locked by an admin", http.StatusForbidden)
		return
	}
	h.writeMyAutoAway(w, identity)
}
