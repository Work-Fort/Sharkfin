// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/Work-Fort/Proto/wire"
	"github.com/charmbracelet/log"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/media"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

const (
	eventCustomMediaUpdated = "custom_media.updated"

	customMediaRoute = "/api/v1/custom-media/"

	// customMediaDecodeTimeout bounds the decoding of one upload.
	customMediaDecodeTimeout = 10 * time.Second
	maxCustomMediaTextPart   = 4 << 10
	customMediaPage          = 50
	maxCustomMediaPage       = 200
)

// customMediaDecoders limits how many uploads are decoded at a time.
var customMediaDecoders = make(chan struct{}, 2)

// --- Visibility ---

// mediaViewer reports whether one reader may see an asset. Every answer with
// custom media passes through one; nil sees nothing.
type mediaViewer func(*domain.CustomMedia) bool

func (v mediaViewer) sees(m *domain.CustomMedia) bool { return v != nil && m != nil && v(m) }

// viewer returns what username may see, with emoji:use: the assets of the whole
// fort and those of the Hive teams they are in now. Being in a channel or DM
// with an asset gives nothing. The permission is read on first use, the teams
// every time; while they can't be told, nobody is in one.
func (a authorizer) viewer(username string) mediaViewer {
	var who *domain.Identity // nil without emoji:use
	asked := false
	return func(m *domain.CustomMedia) bool {
		if !asked {
			asked = true
			ident, err := a.store.GetIdentityByUsername(username)
			ok := false
			if err == nil {
				ok, err = a.Has(username, policy.CapEmojiUse)
			}
			if err != nil {
				log.Warn("custom media: check permission", "username", username, "err", err)
			} else if ok {
				who = ident
			}
		}
		if who == nil {
			return false
		}
		switch m.Scope {
		case domain.CustomMediaScopeFort:
			return true
		case domain.CustomMediaScopeTeam:
			return a.policy.InTeamID(m.TeamID, targetPerson(*who))
		}
		return false
	}
}

// among decides about the assets once. Readers with the same key see the same
// ones, and the viewer returned never changes its answer, so that they can share
// an encoded event.
func (v mediaViewer) among(assets []*domain.CustomMedia) (key string, fixed mediaViewer) {
	seen := map[string]bool{}
	var b strings.Builder
	for _, m := range assets {
		if _, ok := seen[m.ID]; !ok {
			seen[m.ID] = v.sees(m)
		}
		if seen[m.ID] {
			b.WriteByte('1')
		} else {
			b.WriteByte('0')
		}
	}
	return b.String(), func(m *domain.CustomMedia) bool { return seen[m.ID] }
}

// --- Proto ---

func protoCustomKind(kind string) sharkfinv1.CustomMediaKind {
	if kind == domain.CustomMediaSticker {
		return sharkfinv1.CustomMediaKind_CUSTOM_MEDIA_KIND_STICKER
	}
	return sharkfinv1.CustomMediaKind_CUSTOM_MEDIA_KIND_EMOJI
}

func customMediaURLs(m *domain.CustomMedia) (content, still string) {
	if m.Retired() {
		return "", ""
	}
	content = customMediaRoute + url.PathEscape(m.ID) + "/content"
	if m.Animated {
		still = customMediaRoute + url.PathEscape(m.ID) + "/still"
	}
	return content, still
}

func protoCustomAsset(m *domain.CustomMedia) *sharkfinv1.CustomMediaAsset {
	out := &sharkfinv1.CustomMediaAsset{
		Id: m.ID, Kind: protoCustomKind(m.Kind), Scope: sharkfinv1.CustomMediaScope_CUSTOM_MEDIA_SCOPE_FORT, TeamId: m.TeamID,
		Name: m.Name, AltText: m.AltText, Animated: m.Animated, Width: uint32(m.Width), Height: uint32(m.Height),
		Bytes: uint64(m.Bytes), Retired: m.Retired(), CreatedAt: timestamppb.New(m.CreatedAt),
	}
	if m.Scope == domain.CustomMediaScopeTeam {
		out.Scope = sharkfinv1.CustomMediaScope_CUSTOM_MEDIA_SCOPE_TEAM
	}
	out.MediaUrl, out.StillUrl = customMediaURLs(m)
	return out
}

// managedAsset is an asset for someone who manages it, without links to images
// that they may not see.
func (v mediaViewer) managedAsset(m *domain.CustomMedia) *sharkfinv1.CustomMediaAsset {
	out := protoCustomAsset(m)
	if !v.sees(m) {
		out.MediaUrl, out.StillUrl = "", ""
	}
	return out
}

func redactedRef(kind string) *sharkfinv1.CustomMediaRef {
	return &sharkfinv1.CustomMediaRef{Kind: protoCustomKind(kind), Redacted: true}
}

func (v mediaViewer) ref(m *domain.CustomMedia) *sharkfinv1.CustomMediaRef {
	if !v.sees(m) {
		return redactedRef(m.Kind)
	}
	out := &sharkfinv1.CustomMediaRef{
		Id: m.ID, Kind: protoCustomKind(m.Kind), Name: m.Name, AltText: m.AltText, Animated: m.Animated,
		Width: uint32(m.Width), Height: uint32(m.Height), Retired: m.Retired(),
	}
	out.MediaUrl, out.StillUrl = customMediaURLs(m)
	return out
}

// reaction returns the text, asset ID and reference of a reaction.
func (v mediaViewer) reaction(emoji string, m *domain.CustomMedia) (string, string, *sharkfinv1.CustomMediaRef) {
	switch {
	case m == nil:
		return emoji, "", nil
	case !v.sees(m):
		return domain.RedactedEmojiText, "", redactedRef(m.Kind)
	}
	return emoji, m.ID, v.ref(m)
}

// customFields are a message's fields about custom media, for one reader.
type customFields struct {
	body    string
	spans   []*sharkfinv1.CustomEmojiSpan
	emojis  []*sharkfinv1.CustomMediaRef
	sticker *sharkfinv1.CustomMediaRef
}

func (v mediaViewer) fields(body string, c domain.CustomContent) customFields {
	if !c.HasCustomMedia() {
		return customFields{body: body}
	}
	body, c = c.Redact(body, v.sees)
	out := customFields{body: body}
	listed := map[string]bool{}
	for _, s := range c.EmojiSpans {
		out.spans = append(out.spans, &sharkfinv1.CustomEmojiSpan{Start: uint32(s.Start), End: uint32(s.End), AssetId: s.AssetID, FallbackName: s.FallbackName})
		if listed[s.AssetID] {
			continue
		}
		listed[s.AssetID] = true
		if s.Media == nil {
			out.emojis = append(out.emojis, redactedRef(domain.CustomMediaEmoji))
		} else {
			out.emojis = append(out.emojis, v.ref(s.Media))
		}
	}
	if c.StickerRedacted {
		out.sticker = redactedRef(domain.CustomMediaSticker)
	} else if c.Sticker != nil {
		out.sticker = v.ref(c.Sticker)
	}
	return out
}

// --- Refusals ---

var customMediaStatus = map[string]int{
	domain.CustomMediaFileTooLarge:     http.StatusRequestEntityTooLarge,
	domain.CustomMediaQuotaExceeded:    http.StatusConflict,
	domain.CustomMediaNameTaken:        http.StatusConflict,
	domain.CustomMediaNotFound:         http.StatusNotFound,
	domain.CustomMediaAssetRetired:     http.StatusGone,
	domain.CustomMediaPermissionDenied: http.StatusForbidden,
}

// customMediaRefusal returns err's status and body when it is a refusal of
// custom media.
func customMediaRefusal(err error) (int, *sharkfinv1.CustomMediaError, bool) {
	var refused *domain.CustomMediaError
	if !errors.As(err, &refused) {
		return 0, nil, false
	}
	status, ok := customMediaStatus[refused.Code]
	if !ok {
		status = http.StatusBadRequest
	}
	code := sharkfinv1.CustomMediaErrorCode_value["CUSTOM_MEDIA_ERROR_CODE_"+refused.Code]
	return status, &sharkfinv1.CustomMediaError{Code: sharkfinv1.CustomMediaErrorCode(code), Message: refused.Msg}, true
}

// writeCustomMediaRefusal answers a refusal of custom media, and reports false
// for other errors.
func writeCustomMediaRefusal(w http.ResponseWriter, err error) bool {
	status, body, ok := customMediaRefusal(err)
	if ok {
		writeWire(w, status, body)
	}
	return ok
}

func writeCustomMediaError(w http.ResponseWriter, what string, err error) {
	if !writeCustomMediaRefusal(w, err) {
		log.Error("rest: "+what, "err", err)
		http.Error(w, what+" failed", http.StatusInternalServerError)
	}
}

func refuse(code, msg string) error { return domain.NewCustomMediaError(code, msg) }

// requireCustom refuses username without all of the permissions.
func (a authorizer) requireCustom(username string, permissions ...string) error {
	for _, p := range permissions {
		ok, err := a.Has(username, p)
		if err != nil {
			return err
		}
		if !ok {
			return refuse(domain.CustomMediaPermissionDenied, "permission denied: "+p)
		}
	}
	return nil
}

// --- Messages ---

// customSend checks the custom media that username puts in a message. The store
// checks the assets themselves when it stores the message.
func (a authorizer) customSend(username, body string, in []*sharkfinv1.CustomEmojiSpan, sticker *string) ([]domain.CustomEmojiSpan, string, error) {
	if len(in) == 0 && sticker == nil {
		return nil, "", nil
	}
	if err := a.requireCustom(username, policy.CapEmojiUse); err != nil {
		return nil, "", err
	}
	if sticker != nil && len(in) > 0 {
		return nil, "", refuse(domain.CustomMediaInvalidFallback, "a sticker message can't have custom_emoji_spans")
	}
	ids := map[string]bool{}
	spans := make([]domain.CustomEmojiSpan, len(in))
	for i, s := range in {
		spans[i] = domain.CustomEmojiSpan{Start: int(s.GetStart()), End: int(s.GetEnd()), AssetID: s.GetAssetId()}
		ids[s.GetAssetId()] = true
	}
	if err := validateEmojiSpans(body, spans); err != nil {
		return nil, "", err
	}
	stickerID := ""
	if sticker != nil {
		stickerID = *sticker
		ids[stickerID] = true
	}
	sees := a.viewer(username)
	for id := range ids {
		m, err := a.store.GetCustomMedia(id)
		if err != nil {
			return nil, "", err
		}
		if !sees(m) {
			return nil, "", domain.ErrCustomMediaNotFound
		}
	}
	return spans, stickerID, nil
}

// sentCustomContent is the custom media of a message that was just stored. When
// it can't be read, the assets are unknown, which hides them from everyone.
func sentCustomContent(store domain.Store, msgID int64, spans []domain.CustomEmojiSpan, stickerID string) domain.CustomContent {
	if len(spans) == 0 && stickerID == "" {
		return domain.CustomContent{}
	}
	m, err := store.GetMessageByID(msgID)
	if err != nil {
		log.Error("custom media: load sent message", "message_id", msgID, "err", err)
		return domain.CustomContent{EmojiSpans: spans, StickerRedacted: stickerID != ""}
	}
	return m.CustomContent
}

// --- Events ---

// BroadcastCustomMedia tells the connections whose user may see an asset that
// it changed.
func (h *Hub) BroadcastCustomMedia(action string, m *domain.CustomMedia, store domain.Store) {
	raw, err := wire.Marshal(&sharkfinv1.CustomMediaUpdated{Action: action, Asset: protoCustomAsset(m)})
	if err != nil {
		log.Error("hub: encode custom media", "err", err)
		return
	}
	data := marshalEvent(eventCustomMediaUpdated, json.RawMessage(raw))
	h.mu.RLock()
	polRel := h.policy
	names := make([]string, 0, len(h.clients))
	for name := range h.clients {
		names = append(names, name)
	}
	h.mu.RUnlock()
	allowed := map[string]bool{}
	for _, name := range names {
		allowed[name] = authorizer{store, polRel}.viewer(name).sees(m)
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	for name, conns := range h.clients {
		if !allowed[name] {
			continue
		}
		for client := range conns {
			select {
			case client.send <- data:
			default:
				h.metrics.RecordWSDrop()
			}
		}
	}
}

func (h *RESTHandler) customMediaChanged(action string, m *domain.CustomMedia) {
	if h.hub != nil {
		h.hub.BroadcastCustomMedia(action, m, h.store)
	}
}

// structOf is a message as an open document.
func structOf(m proto.Message) (*structpb.Value, error) {
	raw, err := wire.Marshal(m)
	if err != nil {
		return nil, err
	}
	out := &structpb.Value{}
	return out, out.UnmarshalJSON(raw)
}

// --- REST ---

// customMediaCaller returns the caller when it has the permissions; otherwise it
// writes the error.
func (h *RESTHandler) customMediaCaller(w http.ResponseWriter, r *http.Request, permissions ...string) *domain.Identity {
	_, identity := h.callerIdentity(w, r)
	if identity == nil {
		return nil
	}
	if err := (authorizer{h.store, h.policy}).requireCustom(identity.Username, permissions...); err != nil {
		writeCustomMediaError(w, "check permission", err)
		return nil
	}
	return identity
}

func checkCustomMediaText(name, altText *string) error {
	if name != nil && !domain.ValidCustomMediaName(*name) {
		return refuse(domain.CustomMediaInvalidMetadata, "name must be 2 to 32 of a-z, 0-9, _ and -")
	}
	if altText == nil {
		return nil
	}
	if t := *altText; strings.TrimSpace(t) == "" || !utf8.ValidString(t) || utf8.RuneCountInString(t) > domain.MaxCustomMediaAltTextRunes ||
		strings.ContainsFunc(t, unicode.IsControl) {
		return refuse(domain.CustomMediaInvalidMetadata, "alt_text must be 1 to "+strconv.Itoa(domain.MaxCustomMediaAltTextRunes)+" characters on one line")
	}
	return nil
}

// customMediaScope reads a scope with its team_id, which only a team has.
func customMediaScope(scope, teamID string) (string, error) {
	switch {
	case scope == sharkfinv1.CustomMediaScope_CUSTOM_MEDIA_SCOPE_FORT.String() && teamID == "":
		return domain.CustomMediaScopeFort, nil
	case scope == sharkfinv1.CustomMediaScope_CUSTOM_MEDIA_SCOPE_TEAM.String() && teamID != "":
		return domain.CustomMediaScopeTeam, nil
	}
	return "", refuse(domain.CustomMediaInvalidScope, "scope must be CUSTOM_MEDIA_SCOPE_FORT without a team_id, or CUSTOM_MEDIA_SCOPE_TEAM with one")
}

// customMediaUpload is the text part of an upload.
type customMediaUpload map[string]string

func (u customMediaUpload) asset(byID string) (*domain.CustomMedia, error) {
	m := &domain.CustomMedia{ID: domain.NewCustomMediaID(), TeamID: u["team_id"], Name: u["name"], AltText: u["alt_text"], CreatedByID: byID}
	var err error
	if m.Scope, err = customMediaScope(u["scope"], m.TeamID); err != nil {
		return nil, err
	}
	switch u["kind"] {
	case sharkfinv1.CustomMediaKind_CUSTOM_MEDIA_KIND_EMOJI.String():
		m.Kind = domain.CustomMediaEmoji
	case sharkfinv1.CustomMediaKind_CUSTOM_MEDIA_KIND_STICKER.String():
		m.Kind = domain.CustomMediaSticker
	default:
		return nil, refuse(domain.CustomMediaInvalidKind, "kind must be CUSTOM_MEDIA_KIND_EMOJI or CUSTOM_MEDIA_KIND_STICKER")
	}
	return m, checkCustomMediaText(&m.Name, &m.AltText)
}

// readCustomMediaUpload reads the text parts and then the file, which must come
// last. It stops reading at the kind's byte limit, and doesn't read a file that
// authorize refuses.
func readCustomMediaUpload(mr *multipart.Reader, limits domain.CustomMediaLimits, byID string, authorize func(*domain.CustomMedia) error) (*domain.CustomMedia, []byte, error) {
	malformed := func(msg string) error { return refuse(domain.CustomMediaInvalidMetadata, msg) }
	fields := customMediaUpload{}
	asset := func() (*domain.CustomMedia, error) {
		m, err := fields.asset(byID)
		if err != nil {
			return nil, err
		}
		return m, authorize(m)
	}
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			if _, err := asset(); err != nil {
				return nil, nil, err
			}
			return nil, nil, refuse(domain.CustomMediaInvalidMedia, "the part file is missing")
		}
		if err != nil {
			return nil, nil, malformed("the multipart body is not readable")
		}
		name := part.FormName()
		if name != "file" {
			switch name {
			case "kind", "name", "alt_text", "scope", "team_id":
			default:
				return nil, nil, malformed("unexpected part")
			}
			if _, twice := fields[name]; twice || part.FileName() != "" {
				return nil, nil, malformed("the part " + name + " must be one text field")
			}
			value, err := io.ReadAll(io.LimitReader(part, maxCustomMediaTextPart+1))
			if err != nil || len(value) > maxCustomMediaTextPart {
				return nil, nil, malformed("the part " + name + " is too long or not readable")
			}
			fields[name] = string(value)
			continue
		}
		m, err := asset()
		if err != nil {
			return nil, nil, err
		}
		if ct, _, err := mime.ParseMediaType(part.Header.Get("Content-Type")); err != nil || ct != "image/webp" {
			return nil, nil, refuse(domain.CustomMediaInvalidMedia, "file must be image/webp")
		}
		limit := limits.EmojiMaxBytes
		if m.Kind == domain.CustomMediaSticker {
			limit = limits.StickerMaxBytes
		}
		file, err := io.ReadAll(io.LimitReader(part, limit+1))
		if int64(len(file)) > limit {
			return nil, nil, refuse(domain.CustomMediaFileTooLarge, "the file has more than "+strconv.FormatInt(limit, 10)+" bytes")
		}
		if err != nil {
			return nil, nil, refuse(domain.CustomMediaInvalidMedia, "the file was cut off")
		}
		if _, err := mr.NextPart(); !errors.Is(err, io.EOF) {
			return nil, nil, malformed("file must be the last part")
		}
		return m, file, nil
	}
}

var errCustomMediaBusy = errors.New("too many uploads at a time")

func processCustomMedia(ctx context.Context, file []byte, kind string, limits domain.CustomMediaLimits) (*media.WebP, error) {
	ctx, cancel := context.WithTimeout(ctx, customMediaDecodeTimeout)
	defer cancel()
	select {
	case customMediaDecoders <- struct{}{}:
		defer func() { <-customMediaDecoders }()
	case <-ctx.Done():
		return nil, errCustomMediaBusy
	}
	bounds := media.WebPLimits{MaxDimension: limits.EmojiMaxDimension, MaxFrames: limits.MaxFrames, MaxTotalPixels: limits.MaxTotalPixels}
	if kind == domain.CustomMediaSticker {
		bounds.MaxDimension = limits.StickerMaxDimension
	}
	img, err := media.ProcessWebP(ctx, file, bounds)
	switch {
	case errors.Is(err, media.ErrWebPDimensions):
		return nil, refuse(domain.CustomMediaDimensions, "the image is wider or higher than "+strconv.Itoa(bounds.MaxDimension)+" pixels")
	case errors.Is(err, media.ErrWebPAnimation):
		return nil, refuse(domain.CustomMediaAnimationLimit, "the animation has too many frames or pixels")
	case errors.Is(err, context.DeadlineExceeded):
		return nil, refuse(domain.CustomMediaAnimationLimit, "the animation takes too long to decode")
	case errors.Is(err, media.ErrInvalidWebP):
		return nil, refuse(domain.CustomMediaInvalidMedia, "the file is not a valid WebP image")
	}
	return img, err
}

// --- POST /api/v1/custom-media ---

// customMediaUploader returns who may upload what: with emoji:manage, for the
// fort and any team, and with emoji:upload, for the teams the caller is in now.
// It refuses callers with neither.
func (h *RESTHandler) customMediaUploader(identity *domain.Identity) (func(*domain.CustomMedia) error, error) {
	auth := authorizer{h.store, h.policy}
	manages, err := auth.Has(identity.Username, policy.CapEmojiManage)
	if err != nil {
		return nil, err
	}
	if !manages {
		if err := auth.requireCustom(identity.Username, policy.CapEmojiUpload); err != nil {
			return nil, err
		}
	}
	return func(m *domain.CustomMedia) error {
		if !manages {
			switch {
			case m.Scope != domain.CustomMediaScopeTeam:
				return refuse(domain.CustomMediaPermissionDenied, "permission denied: "+policy.CapEmojiManage)
			case !h.policy.InTeamID(m.TeamID, targetPerson(*identity)):
				// The same for a team that doesn't exist, so that nobody can find out.
				return refuse(domain.CustomMediaPermissionDenied, "You can only upload to your own teams.")
			}
			return nil
		}
		if m.Scope == domain.CustomMediaScopeTeam {
			if team, err := h.teams.CurrentTeam(m.TeamID); err != nil {
				return refuse(domain.CustomMediaInvalidScope, "teams can't be checked now: "+err.Error())
			} else if team == nil {
				return refuse(domain.CustomMediaInvalidScope, "no such team")
			}
		}
		return nil
	}, nil
}

func (h *RESTHandler) handleUploadCustomMedia(w http.ResponseWriter, r *http.Request) {
	identity := h.customMediaCaller(w, r)
	if identity == nil {
		return
	}
	authorize, err := h.customMediaUploader(identity)
	if err != nil {
		writeCustomMediaError(w, "upload", err)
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
	limits, err := h.store.GetCustomMediaLimits()
	if err != nil {
		writeCustomMediaError(w, "upload", err)
		return
	}
	most := max(limits.EmojiMaxBytes, limits.StickerMaxBytes)
	rc := http.NewResponseController(w)
	deadline := time.Now().Add(media.TransferTimeout(most) + customMediaDecodeTimeout)
	_ = rc.SetReadDeadline(deadline)
	_ = rc.SetWriteDeadline(deadline.Add(media.ResponseGrace))
	r.Body = http.MaxBytesReader(w, r.Body, most+64<<10)

	mr, err := r.MultipartReader()
	if err != nil {
		writeCustomMediaError(w, "upload", refuse(domain.CustomMediaInvalidMetadata, "the body must be multipart/form-data"))
		return
	}
	m, file, err := readCustomMediaUpload(mr, limits, identity.ID, authorize)
	if err != nil {
		writeCustomMediaError(w, "upload", err)
		return
	}
	img, err := processCustomMedia(r.Context(), file, m.Kind, limits)
	if errors.Is(err, errCustomMediaBusy) {
		w.Header().Set("Retry-After", "10")
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	if err != nil {
		writeCustomMediaError(w, "upload", err)
		return
	}
	// Reading and decoding takes time, in which the caller may have left the team.
	if err := authorize(m); err != nil {
		writeCustomMediaError(w, "upload", err)
		return
	}
	if err := svc.storeCustomMedia(r.Context(), m, img); err != nil {
		writeCustomMediaError(w, "upload", err)
		return
	}
	h.customMediaChanged("created", m)
	writeWire(w, http.StatusCreated, authorizer{h.store, h.policy}.viewer(identity.Username).managedAsset(m))
}

// storeCustomMedia stores the files and then publishes the asset. Without the
// row nothing refers to the files, so they are deleted again.
func (m *MediaService) storeCustomMedia(ctx context.Context, a *domain.CustomMedia, img *media.WebP) (err error) {
	sum := sha256.Sum256(img.Data)
	a.Width, a.Height, a.Animated = img.Width, img.Height, img.Animated
	a.Bytes, a.SHA256 = int64(len(img.Data)), hex.EncodeToString(sum[:])
	a.ObjectKey = "custom-media/" + a.ID + ".webp"
	files := map[string][]byte{a.ObjectKey: img.Data}
	if img.Animated {
		a.StillKey = "custom-media/" + a.ID + "-still.webp"
		files[a.StillKey] = img.Still
	}
	defer func() {
		if err == nil {
			return
		}
		for key := range files {
			if derr := m.cfg.Store.Delete(context.WithoutCancel(ctx), key); derr != nil {
				log.Warn("custom media: delete unused file", "key", key, "err", derr)
			}
		}
	}()
	for key, data := range files {
		if err := m.cfg.Store.Put(ctx, key, bytes.NewReader(data), int64(len(data)), "image/webp"); err != nil {
			return err
		}
	}
	return m.store.CreateCustomMedia(a)
}

// customMediaPageOf reads cursor and limit.
func customMediaPageOf(q url.Values) (domain.CustomMediaFilter, error) {
	f := domain.CustomMediaFilter{Limit: customMediaPage}
	var err error
	if v := q.Get("limit"); v != "" {
		if f.Limit, err = strconv.Atoi(v); err != nil || f.Limit < 0 {
			return f, refuse(domain.CustomMediaInvalidMetadata, "invalid limit")
		}
		if f.Limit == 0 {
			f.Limit = customMediaPage
		}
		f.Limit = min(f.Limit, maxCustomMediaPage)
	}
	if v := q.Get("cursor"); v != "" {
		if f.BeforeNum, err = strconv.ParseInt(v, 10, 64); err != nil || f.BeforeNum <= 0 {
			return f, refuse(domain.CustomMediaInvalidMetadata, "invalid cursor")
		}
	}
	return f, nil
}

// listCustomMedia returns one page and the cursor of the next.
func (h *RESTHandler) listCustomMedia(f domain.CustomMediaFilter) ([]domain.CustomMedia, string, error) {
	limit := f.Limit
	f.Limit++
	list, err := h.store.ListCustomMedia(f)
	if err != nil || len(list) <= limit {
		return list, "", err
	}
	list = list[:limit]
	return list, strconv.FormatInt(list[limit-1].Num, 10), nil
}

// customMediaAudience returns what of the catalog identity may list: the fort's
// assets and those of the teams they are in now, narrowed by scope and team_id.
// A team they aren't in looks like one without assets.
func (h *RESTHandler) customMediaAudience(identity *domain.Identity, q url.Values) (*domain.CustomMediaAudience, error) {
	scope, teamID := q.Get("scope"), q.Get("team_id")
	switch scope {
	case "", sharkfinv1.CustomMediaScope_CUSTOM_MEDIA_SCOPE_UNSPECIFIED.String():
		scope = ""
	case sharkfinv1.CustomMediaScope_CUSTOM_MEDIA_SCOPE_TEAM.String():
	case sharkfinv1.CustomMediaScope_CUSTOM_MEDIA_SCOPE_FORT.String():
		if teamID == "" {
			return &domain.CustomMediaAudience{Fort: true}, nil
		}
		fallthrough
	default:
		return nil, refuse(domain.CustomMediaInvalidScope, "invalid scope")
	}
	out := &domain.CustomMediaAudience{Fort: scope == "" && teamID == ""}
	teams, _ := h.teams.Teams() // none while they can't be told
	for i := range teams {
		if t := &teams[i]; (teamID == "" || t.ID == teamID) && t.HasMember(identity.AuthID, identity.GrantName()) {
			out.TeamIDs = append(out.TeamIDs, t.ID)
		}
	}
	return out, nil
}

// --- GET /api/v1/custom-media ---

func (h *RESTHandler) handleListCustomMedia(w http.ResponseWriter, r *http.Request) {
	identity := h.customMediaCaller(w, r, policy.CapEmojiUse)
	if identity == nil {
		return
	}
	q := r.URL.Query()
	f, err := customMediaPageOf(q)
	if err == nil {
		f.Audience, err = h.customMediaAudience(identity, q)
	}
	if v := q.Get("mine"); v != "" && err == nil {
		mine, perr := strconv.ParseBool(v)
		if perr != nil {
			err = refuse(domain.CustomMediaInvalidMetadata, "invalid mine")
		} else if mine {
			f.CreatedByID = identity.ID
		}
	}
	if err == nil {
		f.Query = strings.Trim(q.Get("q"), ": ")
		switch q.Get("kind") {
		case "", sharkfinv1.CustomMediaKind_CUSTOM_MEDIA_KIND_UNSPECIFIED.String():
		case sharkfinv1.CustomMediaKind_CUSTOM_MEDIA_KIND_EMOJI.String():
			f.Kind = domain.CustomMediaEmoji
		case sharkfinv1.CustomMediaKind_CUSTOM_MEDIA_KIND_STICKER.String():
			f.Kind = domain.CustomMediaSticker
		default:
			err = refuse(domain.CustomMediaInvalidKind, "invalid kind")
		}
	}
	if v := q.Get("include_retired"); v != "" && err == nil {
		if f.IncludeRetired, err = strconv.ParseBool(v); err != nil {
			err = refuse(domain.CustomMediaInvalidMetadata, "invalid include_retired")
		}
	}
	var list []domain.CustomMedia
	res := &sharkfinv1.ListCustomMediaResponse{}
	if err == nil {
		list, res.NextCursor, err = h.listCustomMedia(f)
	}
	if err != nil {
		writeCustomMediaError(w, "list custom media", err)
		return
	}
	for i := range list {
		res.Assets = append(res.Assets, protoCustomAsset(&list[i]))
	}
	writeWire(w, http.StatusOK, res)
}

// managedCustomMedia returns the asset of {id} for someone who may change it:
// with emoji:manage any, otherwise one that identity uploaded for a team they
// are still in. Everything else is refused alike, whether it exists or not.
func (h *RESTHandler) managedCustomMedia(identity *domain.Identity, id string) (*domain.CustomMedia, error) {
	auth := authorizer{h.store, h.policy}
	denied := auth.requireCustom(identity.Username, policy.CapEmojiManage)
	var refused *domain.CustomMediaError
	if denied != nil && !errors.As(denied, &refused) {
		return nil, denied
	}
	m, err := h.store.GetCustomMedia(id)
	if denied == nil {
		return m, err
	}
	if err != nil && !errors.As(err, &refused) {
		return nil, err
	}
	if err != nil || m.Scope != domain.CustomMediaScopeTeam || m.CreatedByID != identity.ID || !auth.viewer(identity.Username).sees(m) {
		return nil, denied
	}
	return m, nil
}

// --- PATCH /api/v1/custom-media/{id} ---

func (h *RESTHandler) handleUpdateCustomMedia(w http.ResponseWriter, r *http.Request) {
	identity := h.customMediaCaller(w, r)
	if identity == nil {
		return
	}
	m, err := h.managedCustomMedia(identity, r.PathValue("id"))
	if err != nil {
		writeCustomMediaError(w, "update custom media", err)
		return
	}
	var req sharkfinv1.UpdateCustomMediaRequest
	_, err = decodeRequest(http.MaxBytesReader(w, r.Body, 16<<10), &req)
	switch {
	case err != nil:
		err = refuse(domain.CustomMediaInvalidMetadata, err.Error())
	case req.Name == nil && req.AltText == nil:
		err = refuse(domain.CustomMediaInvalidMetadata, "name or alt_text is required")
	default:
		err = checkCustomMediaText(req.Name, req.AltText)
	}
	changed := false
	if err == nil {
		m, changed, err = h.store.UpdateCustomMedia(m.ID, req.Name, req.AltText)
	}
	if err != nil {
		writeCustomMediaError(w, "update custom media", err)
		return
	}
	if changed {
		h.customMediaChanged("updated", m)
	}
	writeWire(w, http.StatusOK, authorizer{h.store, h.policy}.viewer(identity.Username).managedAsset(m))
}

// --- DELETE /api/v1/custom-media/{id} ---

func (h *RESTHandler) handleRetireCustomMedia(w http.ResponseWriter, r *http.Request) {
	identity := h.customMediaCaller(w, r)
	if identity == nil {
		return
	}
	m, err := h.managedCustomMedia(identity, r.PathValue("id"))
	changed := false
	if err == nil {
		m, changed, err = h.store.RetireCustomMedia(m.ID, identity.ID)
	}
	if err != nil {
		writeCustomMediaError(w, "retire custom media", err)
		return
	}
	if changed {
		h.customMediaChanged("retired", m)
	}
	writeWire(w, http.StatusOK, &sharkfinv1.RetireCustomMediaResponse{Id: m.ID, Retired: true})
}

// --- GET /api/v1/custom-media/{id}/content and /still ---

func (h *RESTHandler) handleCustomMediaContent(w http.ResponseWriter, r *http.Request) {
	h.serveCustomMedia(w, r, false)
}

func (h *RESTHandler) handleCustomMediaStill(w http.ResponseWriter, r *http.Request) {
	h.serveCustomMedia(w, r, true)
}

// serveCustomMedia checks everything before it looks at If-None-Match, and has
// browsers ask every time, so that a lost permission or a retired asset takes
// effect at once.
func (h *RESTHandler) serveCustomMedia(w http.ResponseWriter, r *http.Request, still bool) {
	w.Header().Set("Cache-Control", "private, no-cache")
	identity := h.customMediaCaller(w, r, policy.CapEmojiUse)
	if identity == nil {
		return
	}
	m, err := h.store.GetCustomMedia(r.PathValue("id"))
	switch {
	case err != nil:
	case !(authorizer{h.store, h.policy}).viewer(identity.Username).sees(m):
		err = domain.ErrCustomMediaNotFound
	case m.Retired():
		err = domain.ErrCustomMediaRetired
	case still && !m.Animated:
		err = domain.ErrCustomMediaNotFound
	}
	if err != nil {
		writeCustomMediaError(w, "get custom media", err)
		return
	}
	if h.media == nil {
		http.Error(w, "media is disabled", http.StatusServiceUnavailable)
		return
	}
	file := &domain.Attachment{ObjectKey: m.ObjectKey, SHA256: m.SHA256, Filename: m.Name + ".webp", ContentType: "image/webp", SizeBytes: m.Bytes, CreatedAt: m.CreatedAt}
	if still {
		file.ObjectKey, file.SHA256 = m.StillKey, m.SHA256+"-still"
	}
	h.media.serveBlob(w, r, file, "inline", "private, no-cache")
}

// --- GET /api/v1/admin/custom-media/audit ---

func (h *RESTHandler) handleCustomMediaAudit(w http.ResponseWriter, r *http.Request) {
	identity := h.customMediaCaller(w, r, policy.CapEmojiManage)
	if identity == nil {
		return
	}
	viewer := authorizer{h.store, h.policy}.viewer(identity.Username)
	f, err := customMediaPageOf(r.URL.Query())
	f.IncludeRetired = true
	var list []domain.CustomMedia
	res := &sharkfinv1.ListCustomMediaAuditResponse{}
	if err == nil {
		list, res.NextCursor, err = h.listCustomMedia(f)
	}
	if err != nil {
		writeCustomMediaError(w, "list custom media", err)
		return
	}
	for i := range list {
		rec := &sharkfinv1.CustomMediaAuditRecord{Asset: viewer.managedAsset(&list[i]), CreatedBy: list[i].CreatedBy, RetiredBy: list[i].RetiredBy}
		if list[i].RetiredAt != nil {
			rec.RetiredAt = timestamppb.New(*list[i].RetiredAt)
		}
		res.Records = append(res.Records, rec)
	}
	writeWire(w, http.StatusOK, res)
}

func protoCustomLimits(l domain.CustomMediaLimits) *sharkfinv1.CustomMediaLimits {
	return &sharkfinv1.CustomMediaLimits{
		EmojiMaxBytes: uint64(l.EmojiMaxBytes), EmojiMaxDimension: uint32(l.EmojiMaxDimension),
		StickerMaxBytes: uint64(l.StickerMaxBytes), StickerMaxDimension: uint32(l.StickerMaxDimension),
		MaxFrames: uint32(l.MaxFrames), MaxTotalPixels: uint64(l.MaxTotalPixels), MaxAssets: uint32(l.MaxAssets),
	}
}

// --- GET /api/v1/admin/custom-media/limits ---

func (h *RESTHandler) handleGetCustomMediaLimits(w http.ResponseWriter, r *http.Request) {
	if h.customMediaCaller(w, r, policy.CapEmojiManage) == nil {
		return
	}
	l, err := h.store.GetCustomMediaLimits()
	if err != nil {
		writeCustomMediaError(w, "get custom media limits", err)
		return
	}
	writeWire(w, http.StatusOK, protoCustomLimits(l))
}

// --- PUT /api/v1/admin/custom-media/limits ---

func (h *RESTHandler) handlePutCustomMediaLimits(w http.ResponseWriter, r *http.Request) {
	if h.customMediaCaller(w, r, policy.CapEmojiManage, policy.CapSettingsAdmin) == nil {
		return
	}
	var req sharkfinv1.CustomMediaLimits
	if _, err := decodeRequest(http.MaxBytesReader(w, r.Body, 16<<10), &req); err != nil {
		writeCustomMediaError(w, "set custom media limits", refuse(domain.CustomMediaInvalidLimits, err.Error()))
		return
	}
	l := domain.CustomMediaLimits{
		EmojiMaxBytes: int64(req.EmojiMaxBytes), EmojiMaxDimension: int(req.EmojiMaxDimension),
		StickerMaxBytes: int64(req.StickerMaxBytes), StickerMaxDimension: int(req.StickerMaxDimension),
		MaxFrames: int(req.MaxFrames), MaxTotalPixels: int64(req.MaxTotalPixels), MaxAssets: int(req.MaxAssets),
	}
	if err := h.store.SetCustomMediaLimits(l); err != nil {
		writeCustomMediaError(w, "set custom media limits", err)
		return
	}
	writeWire(w, http.StatusOK, protoCustomLimits(l))
}
