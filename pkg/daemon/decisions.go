// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/Work-Fort/Proto/wire"
	"github.com/charmbracelet/log"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
)

const (
	defaultDecisionsPage = 50
	maxDecisionsPage     = 200
)

// decisionsCursor is where a page ended. It only continues the list of the same
// caller, scope and order.
type decisionsCursor struct {
	Caller string               `json:"c"`
	Scope  domain.DecisionScope `json:"s"`
	// Order is missing in cursors from before there was one: those are oldest first.
	Order  domain.DecisionOrder `json:"o"`
	SentAt string               `json:"t"`
	ID     int64                `json:"i"`
}

// parseDecisionsRequest checks a request of the identity and fills in defaults.
// The query it returns has no Readable yet.
func parseDecisionsRequest(rawQuery, identityID string) (domain.DecisionQuery, error) {
	var req sharkfinv1.ListMyDecisionsRequest
	if err := decodeStorageQuery(rawQuery, &req); err != nil {
		return domain.DecisionQuery{}, err
	}
	q := domain.DecisionQuery{
		IdentityID: identityID,
		Scope:      domain.DecisionScope(req.Scope),
		Order:      domain.DecisionOrder(req.Order),
		Limit:      int(req.Limit),
	}
	switch q.Scope {
	case "":
		q.Scope = domain.DecisionsForMe
	case domain.DecisionsForMe, domain.DecisionsUntargeted, domain.DecisionsSent:
	default:
		return domain.DecisionQuery{}, fmt.Errorf("scope must be %s, %s or %s", domain.DecisionsForMe, domain.DecisionsUntargeted, domain.DecisionsSent)
	}
	switch q.Order {
	case "":
		q.Order = domain.DecisionsOldestFirst
	case domain.DecisionsOldestFirst, domain.DecisionsNewestFirst:
	default:
		return domain.DecisionQuery{}, fmt.Errorf("order must be %s or %s", domain.DecisionsOldestFirst, domain.DecisionsNewestFirst)
	}
	switch {
	case q.Limit < 0 || q.Limit > maxDecisionsPage:
		return domain.DecisionQuery{}, fmt.Errorf("limit must be 1 to %d", maxDecisionsPage)
	case q.Limit == 0:
		q.Limit = defaultDecisionsPage
	}
	if req.Cursor == "" {
		return q, nil
	}
	c := decisionsCursor{Order: domain.DecisionsOldestFirst}
	raw, err := base64.RawURLEncoding.DecodeString(req.Cursor)
	if err != nil || json.Unmarshal(raw, &c) != nil || c.Caller != identityID || c.Scope != q.Scope || c.Order != q.Order || c.SentAt == "" || c.ID <= 0 {
		return domain.DecisionQuery{}, domain.ErrInvalidDecisionCursor
	}
	q.After = &domain.DecisionCursor{SentAt: c.SentAt, ID: c.ID}
	return q, nil
}

// --- GET /api/v1/me/decisions ---

// handleListMyDecisions lists the open question and checklist cards that wait
// for the caller, or that the caller sent. It marks nothing as read. A card in the
// list may still not be the caller's to answer or withdraw: those check again.
func (h *RESTHandler) handleListMyDecisions(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	if !h.requirePermission(w, identity, "history") {
		return
	}
	q, err := parseDecisionsRequest(r.URL.RawQuery, identity.ID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	everything := readsEveryChannel(h.store, h.policy, caller, identity.ID)
	none := q.Scope == domain.DecisionsUntargeted && identity.Type != domain.IdentityTypeUser
	q.Readable = func(ch *domain.Channel, member bool) bool {
		return (member || (ch.Type != "dm" && (ch.Access().Open() || everything))) &&
			checkPolicyChannelAccess(h.policy, caller, ch.UUID, ch.Name, ch.Access(), "read")
	}
	page, err := h.store.ListDecisions(q)
	if errors.Is(err, domain.ErrInvalidDecisionCursor) {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err != nil {
		log.Error("rest: list decisions", "username", identity.Username, "err", err)
		http.Error(w, "list decisions failed", http.StatusInternalServerError)
		return
	}
	out := &sharkfinv1.ListMyDecisionsResponse{OpenCount: int32(page.OpenCount)}
	if none {
		// Only people can answer a card that names nobody.
		page.Decisions, page.Next = nil, nil
	}
	viewer := authorizer{h.store, h.policy}.viewer(identity.Username)
	for i := range page.Decisions {
		d := &page.Decisions[i]
		out.Decisions = append(out.Decisions, &sharkfinv1.DecisionItem{
			Message:            h.restMessage(r.Context(), &d.Channel, d.Message, viewer),
			ChannelUuid:        d.Channel.UUID,
			ChannelDisplayName: d.Channel.DisplayName,
		})
	}
	if page.Next != nil {
		raw, err := json.Marshal(decisionsCursor{Caller: identity.ID, Scope: q.Scope, Order: q.Order, SentAt: page.Next.SentAt, ID: page.Next.ID})
		if err != nil {
			log.Error("rest: encode decisions cursor", "err", err)
			http.Error(w, "list decisions failed", http.StatusInternalServerError)
			return
		}
		out.NextCursor = base64.RawURLEncoding.EncodeToString(raw)
	}
	body, err := wire.Marshal(out)
	if err != nil {
		log.Error("rest: encode decisions", "err", err)
		http.Error(w, "list decisions failed", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

// --- decisions.changed ---

// decisionsNotifyDelay is how long changes that can concern everyone are
// collected into one event.
const decisionsNotifyDelay = 200 * time.Millisecond

// decisionsNotice collects events for everyone.
type decisionsNotice struct {
	delay   time.Duration
	mu      sync.Mutex
	pending bool
}

func decisionsChangedFrame() []byte {
	return marshalEvent(domain.EventDecisionsChanged, &sharkfinv1.DecisionsChangedEvent{})
}

// DecisionsChangedForCard tells its sender and the people a card is for that their
// open cards changed: whoever it names, member of the channel or not, or the people
// in the channel when it names nobody. A card in a direct message that names nobody
// is only in its sender's list. The event says nothing about the card. Those who
// can't read the channel get none, as nothing changes for them.
func (h *Hub) DecisionsChangedForCard(messageID, channelID int64, store domain.Store) {
	targets, err := store.ListPromptTargets(messageID)
	if err != nil {
		log.Error("hub: read whom a card is for", "message", messageID, "err", err)
		return
	}
	ch, err := store.GetChannelByID(channelID)
	if err != nil {
		log.Error("hub: read the channel of a card", "message", messageID, "err", err)
		return
	}
	// Everyone in the channel may answer a card that names nobody.
	anyone := len(targets) == 0 && ch.Type == "channel"
	// Whom the card names, and its sender.
	named := make(map[string]bool, len(targets)+1)
	if msg, err := store.GetMessageByID(messageID); err != nil {
		log.Error("hub: read who sent a card", "message", messageID, "err", err)
	} else {
		named[msg.IdentityID] = true
	}
	for _, t := range targets {
		if t.IdentityID != "" {
			named[t.IdentityID] = true
		}
	}
	h.mu.RLock()
	polRel := h.policy
	reached := map[string]auth.Identity{}
	for _, conns := range h.clients {
		for client := range conns {
			if named[client.identityID] || (anyone && client.identityType == domain.IdentityTypeUser) {
				reached[client.identityID] = client.authIdentity
			}
		}
	}
	h.mu.RUnlock()
	for id, who := range reached {
		if !checkPolicyChannelAccess(polRel, who, ch.UUID, ch.Name, ch.Access(), "read") {
			delete(reached, id)
			continue
		}
		var ok bool
		if named[id] {
			ok, err = memberOrOpen(store, polRel, who, ch, id)
		} else {
			ok, err = store.IsChannelMember(ch.ID, id)
		}
		if err != nil || !ok {
			delete(reached, id)
		}
	}
	h.sendDecisionsChanged(func(id string) bool { _, ok := reached[id]; return ok })
}

// DecisionsChangedFor tells one identity that its open cards may have changed.
func (h *Hub) DecisionsChangedFor(identityID string) {
	h.sendDecisionsChanged(func(id string) bool { return id == identityID })
}

// DecisionsChangedForAll tells everyone, shortly, that their open cards may have
// changed, because who may read what did. Changes that follow each other quickly
// are one event.
func (h *Hub) DecisionsChangedForAll() {
	h.decisions.mu.Lock()
	defer h.decisions.mu.Unlock()
	if h.decisions.pending || h.Closed() {
		return
	}
	h.decisions.pending = true
	time.AfterFunc(h.decisions.delay, func() {
		// Before sending: a change from now on needs an event of its own.
		h.decisions.mu.Lock()
		h.decisions.pending = false
		h.decisions.mu.Unlock()
		if !h.Closed() {
			h.sendDecisionsChanged(func(string) bool { return true })
		}
	})
}

func (h *Hub) sendDecisionsChanged(to func(identityID string) bool) {
	data := decisionsChangedFrame()
	h.mu.RLock()
	defer h.mu.RUnlock()
	for _, conns := range h.clients {
		for client := range conns {
			if !to(client.identityID) {
				continue
			}
			select {
			case client.send <- data:
			default:
				h.metrics.RecordWSDrop()
			}
		}
	}
}
