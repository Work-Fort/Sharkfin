// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/Work-Fort/Proto/wire"
	"github.com/charmbracelet/log"
	"google.golang.org/protobuf/proto"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/media"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

// Live designs, by the contract in workfort/sharkfin/v1/live_design.proto: an
// agent or a person shows a design in a channel while they work on it.

const (
	maxLiveDesignTitle        = 200
	maxLiveDesignErrorMessage = 2000
	maxLiveDesignList         = 100
)

var (
	// previewRefRe has no character that an address or a signed token needs.
	previewRefRe          = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
	liveDesignErrorCodeRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)

	// snapshotTypes are pictures that can't run anything.
	snapshotTypes = map[string]bool{"image/png": true, "image/jpeg": true, "image/webp": true, "image/gif": true}
)

// liveDesignReportLimiter limits the error reports of one viewer.
var liveDesignReportLimiter = newActionLimiter(60, time.Minute)

// liveDesignRefusal is an error for the caller, with its HTTP status.
type liveDesignRefusal struct {
	status  int
	message string
}

func (e *liveDesignRefusal) Error() string { return e.message }

func refuseLiveDesign(status int, message string) error {
	return &liveDesignRefusal{status, message}
}

// liveDesignFailure gives the refusals of the store their HTTP status.
func liveDesignFailure(err error) error {
	switch {
	case errors.Is(err, domain.ErrLiveDesignNotFound):
		return refuseLiveDesign(http.StatusNotFound, domain.ErrLiveDesignNotFound.Error())
	case errors.Is(err, domain.ErrLiveDesignEnded), errors.Is(err, domain.ErrLiveDesignStale),
		errors.Is(err, domain.ErrLiveDesignPreviewTaken), errors.Is(err, domain.ErrChannelArchived):
		return refuseLiveDesign(http.StatusConflict, err.Error())
	case errors.Is(err, domain.ErrAttachmentUnavailable):
		return refuseLiveDesign(http.StatusBadRequest, err.Error())
	}
	return err
}

// liveDesigns is what REST and MCP share.
type liveDesigns struct {
	store   domain.Store
	policy  *policy.Reloader
	hub     *Hub
	media   *MediaService
	handles *handleService
	// transport is counted for the message that announces a design.
	transport string
}

// liveDesignCaller is an authenticated caller.
type liveDesignCaller struct {
	auth.Identity
	stored *domain.Identity
}

func (l liveDesigns) require(who liveDesignCaller, permission string) error {
	ok, err := authorizer{l.store, l.policy}.Has(who.stored.Username, permission)
	if err != nil {
		return err
	}
	if !ok {
		return refuseLiveDesign(http.StatusForbidden, "permission denied: "+permission)
	}
	return nil
}

// find returns a design and its channel if the caller may read it. To everyone
// but its owner, one they can't read looks like one that doesn't exist.
func (l liveDesigns) find(who liveDesignCaller, id string) (*domain.LiveDesign, *domain.Channel, error) {
	d, err := l.store.GetLiveDesign(id)
	if err != nil {
		return nil, nil, liveDesignFailure(err)
	}
	ch, err := l.store.GetChannelByID(d.ChannelID)
	if err != nil {
		return nil, nil, err
	}
	if d.OwnerIdentityID == who.stored.ID {
		return d, ch, nil
	}
	ok, err := checkReadChannel(l.store, l.policy, who.Identity, ch, who.stored.ID)
	if err != nil {
		return nil, nil, err
	}
	if !ok {
		return nil, nil, liveDesignFailure(domain.ErrLiveDesignNotFound)
	}
	return d, ch, nil
}

func (l liveDesigns) get(who liveDesignCaller, id string) (*domain.LiveDesign, *domain.Channel, error) {
	if err := l.require(who, "history"); err != nil {
		return nil, nil, err
	}
	d, ch, err := l.find(who, id)
	if err != nil {
		return nil, nil, err
	}
	// Owners too read only what is in a channel they can still read.
	if ok, err := checkReadChannel(l.store, l.policy, who.Identity, ch, who.stored.ID); err != nil {
		return nil, nil, err
	} else if !ok {
		return nil, nil, liveDesignFailure(domain.ErrLiveDesignNotFound)
	}
	return d, ch, nil
}

// canWrite reports whether the caller may write to the channel of a live design.
// Doubt is a no.
func (l liveDesigns) canWrite(who liveDesignCaller, d *domain.LiveDesign, ch *domain.Channel) bool {
	if d.Status != domain.LiveDesignLive || ch.IsArchived() || l.require(who, "send_message") != nil {
		return false
	}
	_, err := canWriteChannel(l.store, l.policy, who.Identity, ch, who.stored.ID)
	return err == nil
}

func (l liveDesigns) list(ch *domain.Channel) (*sharkfinv1.ListLiveDesignsResponse, error) {
	designs, err := l.store.ListLiveDesigns(ch.ID, maxLiveDesignList)
	if err != nil {
		return nil, err
	}
	out := &sharkfinv1.ListLiveDesignsResponse{}
	for i := range designs {
		out.Sessions = append(out.Sessions, protoLiveDesign(&designs[i]))
	}
	return out, nil
}

func checkLiveDesignTitle(title string) error {
	switch {
	case strings.TrimSpace(title) == "":
		return refuseLiveDesign(http.StatusBadRequest, "title is required")
	case utf8.RuneCountInString(title) > maxLiveDesignTitle:
		return refuseLiveDesign(http.StatusBadRequest, "title is too long (at most 200 characters)")
	case strings.ContainsFunc(title, unicode.IsControl):
		return refuseLiveDesign(http.StatusBadRequest, "title has control characters")
	}
	return nil
}

func checkPreviewRef(ref string) error {
	if !previewRefRe.MatchString(ref) || strings.HasPrefix(ref, auth.KeyTokenPrefix) {
		return refuseLiveDesign(http.StatusBadRequest, "preview_ref must be an opaque reference of letters, digits, '-' and '_' (at most 128), never an address or a credential")
	}
	return nil
}

// checkSource refuses a source that doesn't match the kind. nil is a source that
// the request doesn't set.
func checkSource(kind string, attachmentID, previewRef *string) error {
	if attachmentID != nil && previewRef != nil {
		return refuseLiveDesign(http.StatusBadRequest, "set attachment_id or preview_ref, not both")
	}
	if kind == domain.LiveDesignArtifact && previewRef != nil {
		return refuseLiveDesign(http.StatusBadRequest, "kind artifact takes attachment_id, not preview_ref")
	}
	if kind != domain.LiveDesignArtifact && attachmentID != nil {
		return refuseLiveDesign(http.StatusBadRequest, "kind "+kind+" takes preview_ref, not attachment_id")
	}
	if previewRef != nil {
		return checkPreviewRef(*previewRef)
	}
	return nil
}

// attachment returns an attachment that the caller may show in ch: their own
// upload to it that isn't sent yet, or a file already sent there. One in another
// channel wouldn't be readable for everyone in this one.
func (l liveDesigns) attachment(who liveDesignCaller, ch *domain.Channel, id string) (*domain.Attachment, error) {
	if !media.ValidAttachmentID(id) {
		return nil, refuseLiveDesign(http.StatusBadRequest, "invalid attachment id")
	}
	if l.media == nil {
		return nil, refuseLiveDesign(http.StatusServiceUnavailable, "media uploads are disabled")
	}
	rows, err := l.store.GetAttachments([]string{id})
	if err != nil {
		return nil, err
	}
	unavailable := liveDesignFailure(domain.ErrAttachmentUnavailable)
	if len(rows) != 1 || rows[0].ID != id || rows[0].ChannelID != ch.ID {
		return nil, unavailable
	}
	switch a := &rows[0]; a.Status {
	case domain.AttachmentPending:
		if a.UploaderIdentityID == who.stored.ID {
			return a, nil
		}
	case domain.AttachmentAttached:
		ok, err := checkReadChannel(l.store, l.policy, who.Identity, ch, who.stored.ID)
		if err != nil {
			return nil, err
		}
		if ok {
			return a, nil
		}
	}
	return nil, unavailable
}

func newLiveDesignID() string {
	var b [16]byte
	_, _ = rand.Read(b[:]) // never fails
	return "ld_" + hex.EncodeToString(b[:])
}

func optionalField(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}

func (l liveDesigns) start(who liveDesignCaller, req *sharkfinv1.StartLiveDesignRequest) (*domain.LiveDesign, error) {
	if err := l.require(who, "send_message"); err != nil {
		return nil, err
	}
	ref := strings.TrimPrefix(req.GetChannel(), "#")
	if ref == "" {
		return nil, refuseLiveDesign(http.StatusBadRequest, "channel is required")
	}
	if err := checkLiveDesignTitle(req.GetTitle()); err != nil {
		return nil, err
	}
	attachmentID, previewRef := optionalField(req.GetAttachmentId()), optionalField(req.GetPreviewRef())
	switch req.GetKind() {
	case domain.LiveDesignArtifact, domain.LiveDesignWebPreview, domain.LiveDesignCAD:
	default:
		return nil, refuseLiveDesign(http.StatusBadRequest, "kind must be artifact, web_preview or cad_live")
	}
	if err := checkSource(req.GetKind(), attachmentID, previewRef); err != nil {
		return nil, err
	}
	if attachmentID == nil && previewRef == nil {
		if req.GetKind() == domain.LiveDesignArtifact {
			return nil, refuseLiveDesign(http.StatusBadRequest, "attachment_id is required")
		}
		return nil, refuseLiveDesign(http.StatusBadRequest, "preview_ref is required")
	}

	ch, err := l.store.GetChannelByRef(ref)
	if errors.Is(err, domain.ErrChannelNotFound) {
		return nil, refuseLiveDesign(http.StatusNotFound, "channel not found")
	}
	if err != nil {
		return nil, err
	}
	if status, err := canWriteChannel(l.store, l.policy, who.Identity, ch, who.stored.ID); err != nil {
		return nil, refuseLiveDesign(status, err.Error())
	}
	if attachmentID != nil {
		if _, err := l.attachment(who, ch, *attachmentID); err != nil {
			return nil, err
		}
	}

	design := domain.LiveDesign{
		ID: newLiveDesignID(), Title: req.GetTitle(), Kind: req.GetKind(),
		AttachmentID: req.GetAttachmentId(), PreviewRef: req.GetPreviewRef(), StartedAt: time.Now().UTC(),
	}
	return l.announce(who, ch, design, req.GetMessageBody())
}

// announce stores the design with the message that announces it, and tells the
// channel about both.
func (l liveDesigns) announce(who liveDesignCaller, ch *domain.Channel, design domain.LiveDesign, body string) (*domain.LiveDesign, error) {
	if strings.TrimSpace(body) == "" {
		body = design.Title
	}
	view, err := newDirectoryView(l.store, l.policy, who.Identity, who.stored.ID)
	if err != nil {
		return nil, err
	}
	metadata, err := domain.StampSenderMetadata(nil, who.stored.Metadata)
	if err != nil {
		return nil, err
	}
	if metadata, err = domain.ApplyReplyToForSender(l.store, metadata, nil, who.stored, ch, func(e error) { log.Error("reply_to handle lookup", "err", e) }); err != nil {
		return nil, err
	}
	if metadata, err = l.handles.limitReplyTo(view, metadata); err != nil {
		return nil, err
	}
	if metadata, err = domain.LiveDesignMetadata(metadata, design.ID); err != nil {
		return nil, err
	}
	mentionIDs, mentions := resolveMentionsFor(l.store, view, ch.ID, who.stored.ID, body)
	d, sent, err := l.store.StartLiveDesign(design, domain.NewMessage{
		ChannelID: ch.ID, IdentityID: who.stored.ID, Body: body, MentionIdentityIDs: mentionIDs, Metadata: metadata,
	})
	if err != nil {
		return nil, liveDesignFailure(err)
	}
	if l.hub == nil {
		return d, nil
	}
	msg := domain.Message{
		ID: sent.ID, Seq: sent.Seq, ChannelID: ch.ID, IdentityID: who.stored.ID, Body: body, CreatedAt: d.StartedAt,
		From: who.stored.Username, FromType: who.stored.Type, FromSubject: who.ID, FromGranted: who.Granted, Metadata: metadata,
	}
	if d.AttachmentID != "" {
		// A file that was sent before stays with its own message.
		for _, a := range orderedAttachments(l.store, []string{d.AttachmentID}) {
			if a.MessageID != nil && *a.MessageID == sent.ID {
				msg.Attachments = append(msg.Attachments, a)
			}
		}
	}
	l.hub.recordMessage(l.transport)
	l.hub.BroadcastMessage(ch.ID, ch.UUID, ch.Name, ch.Type, msg, mentions, nil, l.store, mentionIDs)
	l.handles.WarnUnattended(ch, view, who.stored.Username, mentionCandidates(body))
	l.hub.BroadcastLiveDesign(d, l.store)
	return d, nil
}

func (l liveDesigns) publish(who liveDesignCaller, id string, req *sharkfinv1.PublishLiveDesignRevisionRequest) (*domain.LiveDesign, error) {
	if err := l.require(who, "send_message"); err != nil {
		return nil, err
	}
	d, ch, err := l.find(who, id)
	if err != nil {
		return nil, err
	}
	if d.OwnerIdentityID != who.stored.ID {
		return nil, refuseLiveDesign(http.StatusForbidden, "only the owner of a live design may publish revisions")
	}
	// An owner who may no longer post in the channel can't through a design either.
	if status, err := canWriteChannel(l.store, l.policy, who.Identity, ch, who.stored.ID); err != nil {
		return nil, refuseLiveDesign(status, err.Error())
	}
	if d.Status != domain.LiveDesignLive {
		return nil, liveDesignFailure(domain.ErrLiveDesignEnded)
	}
	if req.Title != nil {
		if err := checkLiveDesignTitle(req.GetTitle()); err != nil {
			return nil, err
		}
	}
	if err := checkSource(d.Kind, req.AttachmentId, req.PreviewRef); err != nil {
		return nil, err
	}
	if req.AttachmentId != nil {
		if _, err := l.attachment(who, ch, req.GetAttachmentId()); err != nil {
			return nil, err
		}
	}
	d, err = l.store.PublishLiveDesignRevision(domain.LiveDesignRevision{
		ID: d.ID, Revision: req.Revision, Title: req.Title, AttachmentID: req.AttachmentId, PreviewRef: req.PreviewRef,
		ByIdentityID: who.stored.ID, At: time.Now().UTC(),
	})
	if err != nil {
		return nil, liveDesignFailure(err)
	}
	l.changed(d)
	return d, nil
}

// mayEnd reports whether someone other than the owner may end designs in ch: an
// admin of the Fort, or whoever manages the channel.
func (l liveDesigns) mayEnd(who liveDesignCaller, ch *domain.Channel) (bool, error) {
	a := authorizer{l.store, l.policy}
	if ok, err := a.Administers(who.stored.Username); err != nil || ok {
		return ok, err
	}
	if ch.Type == "dm" {
		return false, nil
	}
	if l.policy != nil && l.policy.Current() != nil {
		return checkPolicyChannel(l.policy, who.Identity, ch.UUID, ch.Name, "manage"), nil
	}
	return a.Has(who.stored.Username, "rename_channel")
}

func (l liveDesigns) end(who liveDesignCaller, id string, req *sharkfinv1.EndLiveDesignRequest) (*domain.LiveDesign, error) {
	d, ch, err := l.find(who, id)
	if err != nil {
		return nil, err
	}
	if d.OwnerIdentityID != who.stored.ID {
		if ok, err := l.mayEnd(who, ch); err != nil {
			return nil, err
		} else if !ok {
			return nil, refuseLiveDesign(http.StatusForbidden, "only the owner of a live design or an admin may end it")
		}
	}
	if d.Status != domain.LiveDesignLive {
		return nil, liveDesignFailure(domain.ErrLiveDesignEnded)
	}
	if req.EndedSnapshotAttachmentId != nil {
		if d.Kind != domain.LiveDesignWebPreview && d.Kind != domain.LiveDesignCAD {
			return nil, refuseLiveDesign(http.StatusBadRequest, "only a web_preview or cad_live takes ended_snapshot_attachment_id")
		}
		// It adds a picture to the channel, so it needs what a post needs.
		if err := l.require(who, "send_message"); err != nil {
			return nil, err
		}
		if status, err := canWriteChannel(l.store, l.policy, who.Identity, ch, who.stored.ID); err != nil {
			return nil, refuseLiveDesign(status, err.Error())
		}
		a, err := l.attachment(who, ch, req.GetEndedSnapshotAttachmentId())
		if err != nil {
			return nil, err
		}
		if !snapshotTypes[a.ContentType] {
			return nil, refuseLiveDesign(http.StatusBadRequest, "ended_snapshot_attachment_id must be a PNG, JPEG, WebP or GIF picture")
		}
	}
	d, err = l.store.EndLiveDesign(domain.LiveDesignEnd{
		ID: d.ID, SnapshotAttachmentID: req.GetEndedSnapshotAttachmentId(), ByIdentityID: who.stored.ID, At: time.Now().UTC(),
	})
	if err != nil {
		return nil, liveDesignFailure(err)
	}
	l.changed(d)
	return d, nil
}

func (l liveDesigns) changed(d *domain.LiveDesign) {
	if l.hub != nil {
		l.hub.BroadcastLiveDesign(d, l.store)
	}
}

// report passes a viewer's error on to the owner, and says whether one of the
// owner's connections took it. Nothing is stored or logged.
func (l liveDesigns) report(who liveDesignCaller, id string, req *sharkfinv1.ReportLiveDesignErrorRequest) (bool, error) {
	d, ch, err := l.get(who, id)
	if err != nil {
		return false, err
	}
	switch {
	case d.Status != domain.LiveDesignLive:
		return false, liveDesignFailure(domain.ErrLiveDesignEnded)
	case req.GetRevision() < 1 || req.GetRevision() > d.Revision:
		return false, refuseLiveDesign(http.StatusBadRequest, "revision must be one that was published")
	case !liveDesignErrorCodeRe.MatchString(req.GetCode()):
		return false, refuseLiveDesign(http.StatusBadRequest, "code must be 1 to 64 letters, digits, '_', '-' or '.'")
	case utf8.RuneCountInString(req.GetMessage()) > maxLiveDesignErrorMessage:
		return false, refuseLiveDesign(http.StatusBadRequest, "message is too long (at most 2000 characters)")
	}
	if !liveDesignReportLimiter.allow(who.stored.ID) {
		return false, refuseLiveDesign(http.StatusTooManyRequests, "too many error reports, try again later")
	}
	if l.hub == nil {
		return false, nil
	}
	return l.hub.sendLiveDesignError(d.OwnerIdentityID, ch, &sharkfinv1.LiveDesignError{
		SessionId: d.ID, Revision: req.GetRevision(), Code: req.GetCode(), Message: req.GetMessage(),
	}, l.store), nil
}

// ---- events ----------------------------------------------------------------

func protoLiveDesign(d *domain.LiveDesign) *sharkfinv1.LiveDesignSession {
	s := &sharkfinv1.LiveDesignSession{
		Id: d.ID, ChannelId: d.ChannelUUID, Channel: d.Channel, OwnerIdentityId: d.OwnerIdentityID, Owner: d.Owner, OwnerType: d.OwnerType,
		Title: d.Title, Kind: d.Kind, Status: d.Status, Revision: d.Revision, MessageId: d.MessageID,
		StartedAt: d.StartedAt.UTC().Format(time.RFC3339), UpdatedAt: d.UpdatedAt.UTC().Format(time.RFC3339),
		EndedSnapshotAttachmentId: d.EndedSnapshotAttachmentID,
	}
	if d.EndedAt != nil {
		s.EndedAt = d.EndedAt.UTC().Format(time.RFC3339)
	}
	if d.Kind == domain.LiveDesignArtifact {
		s.Source = &sharkfinv1.LiveDesignSession_AttachmentId{AttachmentId: d.AttachmentID}
	} else {
		s.Source = &sharkfinv1.LiveDesignSession_PreviewRef{PreviewRef: d.PreviewRef}
	}
	return s
}

// liveDesignEvent encodes an event as ProtoJSON, as the contract has it.
func liveDesignEvent(eventType string, m proto.Message) []byte {
	raw, err := wire.Marshal(m)
	if err != nil {
		log.Error("ws: encode event", "type", eventType, "err", err)
		return nil
	}
	return marshalEvent(eventType, json.RawMessage(raw))
}

// connections returns the open connections that match.
func (h *Hub) connections(match func(*WSClient) bool) []*WSClient {
	h.mu.RLock()
	defer h.mu.RUnlock()
	var out []*WSClient
	for _, conns := range h.clients {
		for c := range conns {
			if match(c) {
				out = append(out, c)
			}
		}
	}
	return out
}

// BroadcastLiveDesign sends live_design.changed to the connections of everyone
// who may read the design's channel now.
func (h *Hub) BroadcastLiveDesign(d *domain.LiveDesign, store domain.Store) {
	ch, err := store.GetChannelByID(d.ChannelID)
	if err != nil {
		log.Error("hub: live design channel", "live_design", d.ID, "err", err)
		return
	}
	data := liveDesignEvent(domain.EventLiveDesignChanged, &sharkfinv1.LiveDesignChanged{Session: protoLiveDesign(d)})
	if data == nil {
		return
	}
	h.mu.RLock()
	polRel := h.policy
	h.mu.RUnlock()
	for _, c := range h.connections(func(*WSClient) bool { return true }) {
		if ok, err := checkReadChannel(store, polRel, c.authIdentity, ch, c.identityID); err != nil || !ok {
			continue
		}
		if ok, err := (authorizer{store, polRel}).Has(c.username, "history"); err != nil || !ok {
			continue
		}
		h.trySend(c, data)
	}
}

// sendLiveDesignError sends live_design.error to the owner's own connections and
// to no one else, and reports whether one of them took it.
func (h *Hub) sendLiveDesignError(ownerID string, ch *domain.Channel, e *sharkfinv1.LiveDesignError, store domain.Store) bool {
	data := liveDesignEvent(domain.EventLiveDesignError, e)
	if data == nil || ownerID == "" {
		return false
	}
	h.mu.RLock()
	polRel := h.policy
	h.mu.RUnlock()
	sent := false
	for _, c := range h.connections(func(c *WSClient) bool { return c.identityID == ownerID }) {
		// The text comes from a reader of the channel; an owner who lost access to it gets nothing.
		if ok, err := checkReadChannel(store, polRel, c.authIdentity, ch, c.identityID); err == nil && ok && h.trySend(c, data) {
			sent = true
		}
	}
	return sent
}
