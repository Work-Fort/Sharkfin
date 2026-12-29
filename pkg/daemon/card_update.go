// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/Work-Fort/sharkfin/pkg/a2uicard"
	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// cardUpdateRequest is an agent's update of a card it sent.
type cardUpdateRequest struct {
	MessageID int64
	Channel   string
	Seq       int64
	// A2UI holds updateComponents, updateDataModel and deleteSurface
	// messages (a JSON array, or a string holding it) for the card's surface.
	A2UI json.RawMessage
	// ExpectedRevision, when set, refuses the update with 409 unless it is
	// the card's latest revision (a lost update).
	ExpectedRevision int
}

// cardUpdateResult answers an update.
type cardUpdateResult struct {
	*sharkfinv1.UpdateCardResponse
	// rendererResponse answers a callRendererFunction (the update was that call
	// alone): the spec's message, with the error INVALID_FUNCTION_CALL. Nothing
	// was stored or sent to anyone.
	rendererResponse json.RawMessage
}

func (r cardUpdateResult) MarshalJSON() ([]byte, error) {
	c := clientJSON{msg: r.UpdateCardResponse}
	if len(r.rendererResponse) > 0 {
		c.raw = map[string]any{"renderer_function_response": r.rendererResponse}
	}
	return json.Marshal(c)
}

var cardUpdateLimiter = newActionLimiter(60, time.Minute)

// shiftErrorPaths rewrites the paths of errors found in [stored card,
// update...] so they point into the update the agent sent: "/1/..." becomes
// "/0/...", and an error about the stored card says so.
func shiftErrorPaths(errs a2uicard.Errors) a2uicard.Errors {
	out := make(a2uicard.Errors, len(errs))
	for i, e := range errs {
		out[i] = e
		rest := strings.TrimPrefix(e.Path, "/")
		head, tail, _ := strings.Cut(rest, "/")
		n, err := strconv.Atoi(head)
		switch {
		case e.Path == "":
		case err != nil:
		case n == 0:
			out[i].Path = ""
			out[i].Message = "the card as it would be after the update: " + e.Message
		default:
			out[i].Path = "/" + strconv.Itoa(n-1)
			if tail != "" {
				out[i].Path += "/" + tail
			}
		}
	}
	return out
}

// UpdateCard folds an agent's update into the latest revision of its card,
// checks the result like a new card, stores it as the next revision and tells
// everyone who may read the channel. It notifies, wakes and marks nobody
// unread, and leaves the message text alone.
func (p *promptService) UpdateCard(caller auth.Identity, identity *domain.Identity, req cardUpdateRequest) (*cardUpdateResult, error) {
	messageID, status, err := resolveMessageRef(p.store, req.MessageID, req.Channel, req.Seq)
	if err != nil {
		return nil, cardFail(status, "%s", err.Error())
	}
	msg, ch, status, err := resolveReactionTarget(p.store, p.policy, caller, identity, messageID, "write")
	if err != nil {
		return nil, cardFail(status, "%s", err.Error())
	}
	if status, err := p.canSend(identity); err != nil {
		return nil, cardFail(status, "%s", err.Error())
	}
	if ch.IsArchived() {
		return nil, cardFail(http.StatusConflict, "%s", domain.ErrChannelArchived.Error())
	}
	cardJSON, ok := metadataCard(msg.Metadata)
	if !ok {
		return nil, cardFail(http.StatusBadRequest, "%s", domain.ErrCardNotFound.Error())
	}
	if msg.IdentityID != identity.ID {
		return nil, cardFail(http.StatusForbidden, "only the identity that sent the card may update it")
	}
	// The policy may have changed since the card was sent.
	if err := checkCardTargets(p.store, p.policy.Current(), callerPerson(caller), cardFor(msg.Metadata)); err != nil {
		return nil, cardFail(http.StatusForbidden, "%s", err.Error())
	}
	if !cardUpdateLimiter.allow(identity.ID) {
		return nil, cardFail(http.StatusTooManyRequests, "too many card updates: wait a moment")
	}
	bad := func(path, m string) error {
		return &cardError{msg: "a2ui update invalid", errs: a2uicard.Errors{{Code: a2uicard.CodeValidationFailed, Path: path, Message: m}}}
	}

	raw := json.RawMessage(strings.TrimSpace(string(req.A2UI)))
	if len(raw) == 0 || string(raw) == "null" {
		return nil, bad("", "a2ui is empty: send updateComponents, updateDataModel or deleteSurface messages")
	}
	if raw[0] == '"' {
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return nil, bad("", "a2ui is not valid JSON")
		}
		raw = json.RawMessage(s)
	}
	updates, err := a2uicard.ParseMessages(raw)
	if err != nil {
		return nil, bad("", err.Error())
	}
	if len(updates) == 0 {
		return nil, bad("", "a2ui holds no messages")
	}

	latest, err := p.store.GetCardRevision(msg.ID, 0)
	if errors.Is(err, domain.ErrCardRevisionNotFound) {
		// A card sent before revisions were stored: its card is revision 1.
		if err := p.store.EnsureCardRevision(msg.ID, cardJSON, nil); err != nil {
			return nil, cardFail(http.StatusInternalServerError, "store card revision: %v", err)
		}
		latest, err = p.store.GetCardRevision(msg.ID, 0)
	}
	if err != nil {
		return nil, cardFail(http.StatusInternalServerError, "load card revision: %v", err)
	}
	if latest.Closed {
		return nil, staleError(latest)
	}
	if req.ExpectedRevision > 0 && req.ExpectedRevision != latest.Revision {
		return nil, staleError(latest)
	}

	var stored a2uicard.Card
	if err := json.Unmarshal([]byte(latest.Card), &stored); err != nil || len(stored.Messages) != 1 {
		return nil, cardFail(http.StatusInternalServerError, "read stored card")
	}

	// A callRendererFunction is answered here, by the server: no function of
	// the basic catalog may be called by an agent, so no viewer is asked.
	// It stores no revision and tells no viewer.
	if ans, errs := a2uicard.AnswerRendererCall(updates, stored.SurfaceID); ans != nil || len(errs) > 0 {
		if len(errs) > 0 {
			return nil, &cardError{msg: "a2ui update invalid", errs: errs}
		}
		return &cardUpdateResult{
			UpdateCardResponse: &sharkfinv1.UpdateCardResponse{MessageId: msg.ID, Seq: msg.Seq, Channel: ch.Name, Revision: int32(latest.Revision)},
			rendererResponse:   ans.Response,
		}, nil
	}

	// deleteSurface closes the card; it stands alone.
	closed := false
	for i, m := range updates {
		var obj map[string]json.RawMessage
		if json.Unmarshal(m, &obj) == nil {
			if _, ok := obj["deleteSurface"]; ok {
				closed = true
				if len(updates) != 1 {
					return nil, bad("/"+strconv.Itoa(i)+"/deleteSurface", "deleteSurface closes the card and stands alone: send it by itself")
				}
				var d struct {
					Version       string `json:"version"`
					DeleteSurface struct {
						SurfaceID string `json:"surfaceId"`
					} `json:"deleteSurface"`
				}
				if json.Unmarshal(m, &d) != nil || d.Version != "1.0" {
					return nil, bad("/0/version", `deleteSurface needs "version": "1.0"`)
				}
				if d.DeleteSurface.SurfaceID != stored.SurfaceID {
					return nil, bad("/0/deleteSurface/surfaceId", fmt.Sprintf("deleteSurface is for surface %q, but the card's surface is %q", d.DeleteSurface.SurfaceID, stored.SurfaceID))
				}
			}
		}
	}

	var next json.RawMessage
	if closed {
		// A closed card keeps its last revision as it was.
		next = json.RawMessage(latest.Card)
	} else {
		names := map[string]string{}
		for _, a := range msg.Attachments {
			if a.Removal != nil {
				// The card may still show its tombstone, but not get it again.
				if slices.ContainsFunc(updates, func(u json.RawMessage) bool { return bytes.Contains(u, []byte(a.ID)) }) {
					return nil, cardFail(http.StatusUnprocessableEntity, "attachment %s was removed", a.ID)
				}
				continue
			}
			if _, dup := names[a.Filename]; dup {
				names[a.Filename] = "" // ambiguous: refused when the card names it
			} else {
				names[a.Filename] = a.ID
			}
		}
		// The stored card names its media by attachment ID.
		for _, a := range msg.Attachments {
			if _, taken := names[a.ID]; !taken {
				names[a.ID] = a.ID
			}
		}
		all := append([]json.RawMessage{stored.Messages[0]}, updates...)
		card, errs := a2uicard.Validate(all, a2uicard.Options{Attachments: names, PruneStored: true})
		if len(errs) > 0 {
			return nil, &cardError{msg: "a2ui update invalid", errs: shiftErrorPaths(errs)}
		}
		b, _ := json.Marshal(card)
		next = b
	}

	expected := latest.Revision // the fold above is of this revision: no lost update
	revision, err := p.store.AppendCardRevision(msg.ID, expected, string(next), closed)
	var stale *domain.StaleCardError
	switch {
	case errors.As(err, &stale):
		return nil, staleError(&stale.Latest)
	case errors.Is(err, domain.ErrCardClosed):
		l, _ := p.store.GetCardRevision(msg.ID, 0)
		return nil, staleError(l)
	case errors.Is(err, domain.ErrCardRevisionLimit):
		return nil, cardFail(http.StatusConflict, "%s: close it with deleteSurface", err.Error())
	case err != nil:
		return nil, cardFail(http.StatusInternalServerError, "save card revision: %v", err)
	}
	rev, err := p.store.GetCardRevision(msg.ID, revision)
	if err != nil {
		return nil, cardFail(http.StatusInternalServerError, "load card revision: %v", err)
	}
	updatedAt := rev.CreatedAt.UTC()
	if p.hub != nil {
		p.hub.BroadcastCardUpdated(CardUpdatedEvent{
			ChannelID: ch.ID, ChannelUUID: ch.UUID, ChannelName: ch.Name, ChannelType: ch.Type, ChannelAccess: ch.Access(),
			MessageID: msg.ID, Seq: msg.Seq, Revision: revision, Closed: closed, UpdatedAt: updatedAt, Card: json.RawMessage(rev.Card),
		}, p.store)
	}
	return &cardUpdateResult{UpdateCardResponse: &sharkfinv1.UpdateCardResponse{
		MessageId: msg.ID, Seq: msg.Seq, Channel: ch.Name, Revision: int32(revision), Closed: closed, UpdatedAt: timestamppb.New(updatedAt),
	}}, nil
}

// CardUpdatedEvent is what the WebSocket event card.updated carries.
type CardUpdatedEvent struct {
	ChannelID     int64
	ChannelUUID   string
	ChannelName   string
	ChannelType   string
	ChannelAccess domain.ChannelAccess
	MessageID     int64
	Seq           int64
	Revision      int
	Closed        bool
	UpdatedAt     time.Time
	Card          json.RawMessage
}

// BroadcastCardUpdated sends card.updated to every connected client that may
// read the card's channel. It is not published on the bus (no webhook, no
// notification, no wake) and posts no message.
func (h *Hub) BroadcastCardUpdated(ev CardUpdatedEvent, store domain.Store) {
	d := clientJSON{
		msg: &sharkfinv1.CardUpdated{
			Channel: ev.ChannelName, ChannelType: ev.ChannelType, ChannelUuid: ev.ChannelUUID, Closed: ev.Closed,
			MessageId: ev.MessageID, Revision: uint32(ev.Revision), Seq: ev.Seq, UpdatedAt: ev.UpdatedAt.UTC().Format(time.RFC3339),
		},
		raw: map[string]any{"card": ev.Card},
	}
	data, _ := json.Marshal(wsEnvelope{Type: domain.EventCardUpdated, D: d})
	h.sendToChannelReaders(data, ev.ChannelID, ev.ChannelUUID, ev.ChannelName, ev.ChannelType, ev.ChannelAccess, store)
}

// --- POST .../messages/{seq}/card-updates ---

func (h *RESTHandler) handleCardUpdate(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	msgID, ok := h.parseReactionMessageID(w, r)
	if !ok {
		return
	}
	var body sharkfinv1.UpdateCardRequest
	members, err := decodeRequest(r.Body, &body)
	if err != nil {
		http.Error(w, "invalid JSON body", http.StatusBadRequest)
		return
	}
	req := cardUpdateRequestFromProto(&body, members)
	req.MessageID, req.Channel, req.Seq = msgID, "", 0
	res, err := h.prompts().UpdateCard(caller, identity, req)
	if err != nil {
		if isCardError(err) {
			writeCardError(w, err)
			return
		}
		writeCardActionError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// --- WebSocket a2ui_card_update ---

func (h *WSHandler) handleWSCardUpdate(sendCh chan<- []byte, ref string, rawD json.RawMessage, caller auth.Identity, username string) {
	var d sharkfinv1.UpdateCardRequest
	members, err := decodeSocketRequest(rawD, &d)
	if err != nil {
		sendError(sendCh, ref, "invalid arguments")
		return
	}
	identity, err := h.store.GetIdentityByUsername(username)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	res, err := h.prompts().UpdateCard(caller, identity, cardUpdateRequestFromProto(&d, members))
	if err != nil {
		var ce *cardActionError
		if errors.As(err, &ce) && ce.Body != nil {
			sendReply(sendCh, ref, false, ce.Body)
			return
		}
		sendError(sendCh, ref, err.Error())
		return
	}
	sendReply(sendCh, ref, true, res)
}
