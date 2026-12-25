// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	flowv1 "github.com/Work-Fort/Proto/gen/go/workfort/flow/v1"
	"github.com/Work-Fort/Proto/wire"
	"github.com/charmbracelet/log"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

const (
	webhookSecretPrefix     = "whsec_"
	minWebhookKeyBytes      = 16
	webhookTimeTolerance    = 5 * time.Minute
	maxFlowWebhookBody      = 1 << 20
	flowWebhookRememberFor  = 25 * time.Hour // Flow retries an event for 24 hours
	maxRememberedWebhookIDs = 10000
)

// flowWebhookHandler receives Flow's hold events (Standard Webhooks) and passes
// them on to the connected people who may see them (see BroadcastHold).
type flowWebhookHandler struct {
	key   []byte
	store domain.Store
	hub   *Hub

	mu   sync.Mutex
	seen map[string]time.Time // webhook-id -> when it was handled
}

// newFlowWebhookHandler decodes the signing secret ("whsec_" and base64).
func newFlowWebhookHandler(secret string, store domain.Store, hub *Hub) (*flowWebhookHandler, error) {
	key, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(strings.TrimSpace(secret), webhookSecretPrefix))
	if err != nil || len(key) < minWebhookKeyBytes {
		return nil, errors.New("the Flow webhook secret must be whsec_ followed by at least 16 bytes in base64")
	}
	return &flowWebhookHandler{key: key, store: store, hub: hub, seen: map[string]time.Time{}}, nil
}

func (h *flowWebhookHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxFlowWebhookBody))
	if err != nil {
		http.Error(w, "request body could not be read", http.StatusBadRequest)
		return
	}
	now := time.Now()
	if !h.verify(r.Header, body, now) {
		http.Error(w, "webhook signature does not verify", http.StatusUnauthorized)
		return
	}
	eventType, _, err := wire.PeekStandardWebhook(body)
	if err != nil {
		http.Error(w, "invalid webhook body", http.StatusBadRequest)
		return
	}
	if !strings.HasPrefix(eventType, "hold.") {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	var event flowv1.HoldEvent
	if _, _, err := wire.UnmarshalStandardWebhook(body, &event); err != nil ||
		event.GetHold().GetHoldId() == "" || event.GetHold().GetTarget().GetId() == "" {
		http.Error(w, "invalid hold event", http.StatusBadRequest)
		return
	}
	if h.firstDelivery(r.Header.Get(wire.HeaderWebhookID), now) {
		h.hub.BroadcastHold(event.GetHold(), h.store)
	}
	w.WriteHeader(http.StatusNoContent)
}

// verify checks the v1 HMAC-SHA256 signature and that the timestamp is recent.
func (h *flowWebhookHandler) verify(header http.Header, body []byte, now time.Time) bool {
	id, ts := header.Get(wire.HeaderWebhookID), header.Get(wire.HeaderWebhookTimestamp)
	sec, err := strconv.ParseInt(ts, 10, 64)
	if id == "" || err != nil {
		return false
	}
	if age := now.Sub(time.Unix(sec, 0)); age > webhookTimeTolerance || age < -webhookTimeTolerance {
		return false
	}
	mac := hmac.New(sha256.New, h.key)
	mac.Write([]byte(id + "." + ts + "."))
	mac.Write(body)
	want := mac.Sum(nil)
	for _, sig := range strings.Fields(header.Get(wire.HeaderWebhookSignature)) {
		encoded, ok := strings.CutPrefix(sig, "v1,")
		if !ok {
			continue
		}
		if got, err := base64.StdEncoding.DecodeString(encoded); err == nil && hmac.Equal(got, want) {
			return true
		}
	}
	return false
}

// firstDelivery reports whether id is new, and remembers it.
func (h *flowWebhookHandler) firstDelivery(id string, now time.Time) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.seen[id]; ok {
		return false
	}
	if len(h.seen) >= maxRememberedWebhookIDs {
		oldestID, oldest := "", now
		for k, at := range h.seen {
			if now.Sub(at) > flowWebhookRememberFor {
				delete(h.seen, k)
			} else if !at.After(oldest) {
				oldestID, oldest = k, at
			}
		}
		if len(h.seen) >= maxRememberedWebhookIDs {
			delete(h.seen, oldestID)
		}
	}
	h.seen[id] = now
	return true
}

// BroadcastHold sends a hold to connected people who may hold or release agents
// and can read a channel where the held agent posted. It names who asked for the
// hold and why, so nobody else gets it.
func (h *Hub) BroadcastHold(hold *flowv1.Hold, store domain.Store) {
	raw, err := wire.Marshal(hold)
	if err != nil {
		log.Warn("hold event: encode failed", "err", err)
		return
	}
	data, _ := json.Marshal(wsEnvelope{Type: "hold.changed", D: json.RawMessage(raw)})

	people, pol := h.connectedPeople()
	if len(people) == 0 {
		return
	}
	// Look up who may see it without the lock, so a slow query can't stall the hub.
	channels, err := store.ListChannelsByHoldTarget(hold.GetTarget().GetKind() + ":" + hold.GetTarget().GetId())
	if err != nil {
		log.Warn("hold event: channel lookup failed", "err", err)
		return
	}
	allowed := slices.DeleteFunc(people, func(c *WSClient) bool {
		return !mayFollowHolds(store, pol, c.username) || !slices.ContainsFunc(channels, func(ch domain.Channel) bool {
			return canReadChannel(store, pol, c.authIdentity, &ch, c.identityID)
		})
	})

	h.mu.RLock()
	defer h.mu.RUnlock()
	for _, client := range allowed {
		if _, ok := h.clients[client.username][client]; !ok {
			continue // disconnected meanwhile, so its channel is closed
		}
		select {
		case client.send <- data:
		default:
			h.metrics.RecordWSDrop()
		}
	}
}

// mayFollowHolds reports whether username may read messages and hold or release
// agents, as GET /api/v1/agent-holds requires.
func mayFollowHolds(store domain.Store, polRel *policy.Reloader, username string) bool {
	has := func(permission string) bool {
		ok, err := authorizer{store, polRel}.Has(username, permission)
		return err == nil && ok
	}
	return has("history") && (has(permAgentHold) || has(permAgentRelease))
}

// connectedPeople returns the connections signed in as a person, and the policy
// that says what they can read.
func (h *Hub) connectedPeople() ([]*WSClient, *policy.Reloader) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	var people []*WSClient
	for _, conns := range h.clients {
		for client := range conns {
			if client.person {
				people = append(people, client)
			}
		}
	}
	return people, h.policy
}
