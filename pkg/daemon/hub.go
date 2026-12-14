// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/charmbracelet/log"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

// Hub manages connected WebSocket clients and broadcasts events.
type Hub struct {
	mu      sync.RWMutex
	clients map[string]map[*WSClient]struct{} // username → set of active clients
	states  map[string]string                 // username → "active" or "idle"

	// Notification watchers (sharkfin watch / agent runners) per username and
	// the last time each username had one connected; used to tell whether a
	// handle holder is actually listening.
	watchers    map[string]int
	lastWatcher map[string]time.Time
	startedAt   time.Time
	bus         domain.EventBus
	policy      *policy.Reloader

	media *MediaService
}

// WSClient represents a connected WebSocket client.
type WSClient struct {
	username     string
	identityID   string
	authIdentity auth.Identity
	send         chan []byte
	hub          *Hub
}

// NewHub creates a new hub.
func NewHub(bus domain.EventBus) *Hub {
	return &Hub{
		clients: make(map[string]map[*WSClient]struct{}),
		states:  make(map[string]string),
		bus:     bus,

		watchers:    make(map[string]int),
		lastWatcher: make(map[string]time.Time),
		startedAt:   time.Now(),
	}
}

// SetPolicy configures an optional hot-reloaded policy for broadcast filtering.
func (h *Hub) SetPolicy(pol *policy.Reloader) {
	h.mu.Lock()
	h.policy = pol
	h.mu.Unlock()
}

// ClientCount returns the number of connected WebSocket clients across all users.
func (h *Hub) ClientCount() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	total := 0
	for _, conns := range h.clients {
		total += len(conns)
	}
	return total
}

// Register adds a client connection to the hub.
func (h *Hub) Register(client *WSClient) {
	h.mu.Lock()
	defer h.mu.Unlock()
	conns := h.clients[client.username]
	if conns == nil {
		conns = make(map[*WSClient]struct{})
		h.clients[client.username] = conns
	}
	conns[client] = struct{}{}
}

// Unregister removes a client connection from the hub and reports whether that
// was the last remaining connection for the client's username.
func (h *Hub) Unregister(client *WSClient) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	conns := h.clients[client.username]
	if conns == nil {
		return true
	}
	if _, ok := conns[client]; ok {
		delete(conns, client)
		close(client.send)
	}
	if len(conns) == 0 {
		delete(h.clients, client.username)
		return true
	}
	return false
}

// SetState sets the active/idle state for a user.
func (h *Hub) SetState(username, state string) {
	h.mu.Lock()
	h.states[username] = state
	h.mu.Unlock()
}

// GetState returns the active/idle state for a user.
func (h *Hub) GetState(username string) string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.states[username]
}

// ClearState removes the state entry for a user.
func (h *Hub) ClearState(username string) {
	h.mu.Lock()
	delete(h.states, username)
	h.mu.Unlock()
}

// BroadcastMessage sends a message.new event to all connected members of a channel
// and to non-member users explicitly @mentioned in a public channel.
// SetMedia enables attachment URL issuance on message.new payloads.
func (h *Hub) SetMedia(m *MediaService) {
	h.mu.Lock()
	h.media = m
	h.mu.Unlock()
}

func (h *Hub) BroadcastMessage(channelID int64, channelUUID string, channelName string, channelType string, msg domain.Message, mentions []string, threadID *int64, store domain.Store, mentionIDs ...[]string) {
	var resolvedMentionIDs []string
	if len(mentionIDs) > 0 {
		resolvedMentionIDs = mentionIDs[0]
	}
	fromType := msg.FromType
	if fromType == "" {
		fromType = "user"
	}
	d := map[string]interface{}{
		"id":           msg.ID,
		"seq":          msg.Seq,
		"channel":      channelName,
		"channel_type": channelType,
		"from":         msg.From,
		"from_type":    fromType,
		"body":         msg.Body,
		"sent_at":      msg.CreatedAt.UTC().Format(time.RFC3339),
	}
	if channelUUID != "" {
		d["channel_uuid"] = channelUUID
	}
	if threadID != nil {
		d["thread_id"] = *threadID
	}
	if len(mentions) > 0 {
		d["mentions"] = mentions
	}
	if msg.Metadata != nil {
		d["metadata"] = *msg.Metadata
	}
	if len(msg.Attachments) > 0 {
		h.mu.RLock()
		m := h.media
		h.mu.RUnlock()
		d["attachments"] = m.attachmentViews(context.Background(), msg.Attachments)
	}
	event := wsEnvelope{
		Type: "message.new",
		D:    d,
	}
	data, _ := json.Marshal(event)

	// Phase 1: snapshot unique connected identities under lock (fast, no DB calls).
	type target struct {
		username     string
		identityID   string
		authIdentity auth.Identity
	}
	h.mu.RLock()
	polRel := h.policy
	targets := make([]target, 0, len(h.clients))
	for _, conns := range h.clients {
		for client := range conns {
			targets = append(targets, target{
				username:     client.username,
				identityID:   client.identityID,
				authIdentity: client.authIdentity,
			})
			break
		}
	}
	h.mu.RUnlock()

	isPublic := false
	if channelType == "channel" {
		if ch, chErr := store.GetChannelByID(channelID); chErr == nil {
			isPublic = ch.Public
		}
	}

	// Phase 2: check membership (and public non-member @mentions) outside the lock.
	t0 := time.Now()
	eligible := make(map[string]bool, len(targets))
	for _, t := range targets {
		if !checkPolicyChannelAccess(polRel, t.authIdentity, channelUUID, channelName, isPublic, "read") {
			continue
		}
		isMember, err := store.IsChannelMember(channelID, t.identityID)
		if err == nil && isMember {
			eligible[t.username] = true
			continue
		}
		if isPublic && isTargetMentioned(t.username, t.identityID, mentions, resolvedMentionIDs) {
			eligible[t.username] = true
		}
	}

	// Publish event for subscribers (webhooks, presence notifications, etc.).
	if h.bus != nil {
		h.bus.Publish(domain.Event{
			Type: domain.EventMessageNew,
			Payload: domain.MessageEvent{
				ChannelUUID:        channelUUID,
				ChannelName:        channelName,
				ChannelType:        channelType,
				ChannelPublic:      isPublic,
				From:               msg.From,
				FromType:           fromType,
				Body:               msg.Body,
				MessageID:          msg.ID,
				MessageSeq:         msg.Seq,
				SentAt:             msg.CreatedAt,
				Mentions:           mentions,
				MentionIdentityIDs: resolvedMentionIDs,
				ThreadID:           threadID,
				Metadata:           msg.Metadata,
				Attachments:        msg.Attachments,
			},
		})
	}

	// Phase 3: send under RLock so we never race with Unregister closing
	// the send channel. Deliver to all active connections for each eligible user.
	sent := 0
	h.mu.RLock()
	for username, conns := range h.clients {
		if !eligible[username] {
			continue
		}
		for client := range conns {
			select {
			case client.send <- data:
				sent++
			default:
				// client send buffer full, skip
			}
		}
	}
	h.mu.RUnlock()

	elapsed := time.Since(t0)
	if elapsed > 50*time.Millisecond {
		log.Warn("hub: slow broadcast", "channel", channelName, "targets", len(targets), "sent", sent, "elapsed", elapsed)
	} else {
		log.Debug("hub: broadcast", "channel", channelName, "targets", len(targets), "sent", sent, "elapsed", elapsed)
	}
}

// BroadcastChannelArchived notifies eligible connected clients when a channel is archived or unarchived.
func (h *Hub) BroadcastChannelArchived(channelID int64, channelUUID string, isPublic bool, name string, archived bool, archivedAt *time.Time, archivedBy string, store domain.Store) {
	payload := map[string]interface{}{
		"id":          channelID,
		"uuid":        channelUUID,
		"name":        name,
		"archived":    archived,
		"archived_by": archivedBy,
	}
	if archivedAt != nil {
		payload["archived_at"] = archivedAt.UTC().Format(time.RFC3339)
	}
	data, _ := json.Marshal(wsEnvelope{
		Type: domain.EventChannelArchived,
		D:    payload,
	})
	h.broadcastChannelEvent(channelID, channelUUID, isPublic, name, name, data, store)
}

func (h *Hub) broadcastChannelEvent(channelID int64, channelUUID string, isPublic bool, oldName, newName string, data []byte, store domain.Store) {
	type target struct {
		username     string
		identityID   string
		authIdentity auth.Identity
	}
	h.mu.RLock()
	polRel := h.policy
	targets := make([]target, 0, len(h.clients))
	for _, conns := range h.clients {
		for client := range conns {
			targets = append(targets, target{
				username:     client.username,
				identityID:   client.identityID,
				authIdentity: client.authIdentity,
			})
			break
		}
	}
	h.mu.RUnlock()

	eligible := make(map[string]bool, len(targets))
	for _, t := range targets {
		if !checkPolicyChannelAccess(polRel, t.authIdentity, channelUUID, newName, isPublic, "read") &&
			!checkPolicyChannelAccess(polRel, t.authIdentity, channelUUID, oldName, isPublic, "read") {
			continue
		}
		if isPublic {
			eligible[t.username] = true
			continue
		}
		if isMember, err := store.IsChannelMember(channelID, t.identityID); err == nil && isMember {
			eligible[t.username] = true
		}
	}

	h.mu.RLock()
	for username, conns := range h.clients {
		if !eligible[username] {
			continue
		}
		for client := range conns {
			select {
			case client.send <- data:
			default:
			}
		}
	}
	h.mu.RUnlock()
}

// BroadcastChannelRenamed notifies eligible connected clients that a channel was renamed.
func (h *Hub) BroadcastChannelRenamed(channelID int64, channelUUID string, isPublic bool, oldName, newName string, store domain.Store) {
	event := wsEnvelope{
		Type: domain.EventChannelRenamed,
		D: map[string]interface{}{
			"id":       channelID,
			"uuid":     channelUUID,
			"old_name": oldName,
			"new_name": newName,
		},
	}
	data, _ := json.Marshal(event)
	h.broadcastChannelEvent(channelID, channelUUID, isPublic, oldName, newName, data, store)
}

// BroadcastToRole sends a pre-encoded event to all connected clients whose identity has the given role.
func (h *Hub) BroadcastToRole(role string, data []byte, store domain.Store) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for username, conns := range h.clients {
		identity, err := store.GetIdentityByUsername(username)
		if err != nil || identity.Role != role {
			continue
		}
		for client := range conns {
			select {
			case client.send <- data:
			default:
			}
		}
	}
}

// BroadcastPresence sends a presence event to all connected clients.
func (h *Hub) BroadcastPresence(username string, online bool, state string) {
	d := map[string]interface{}{
		"username": username,
	}
	if online {
		d["status"] = "online"
		d["state"] = state
	} else {
		d["status"] = "offline"
	}
	event := wsEnvelope{Type: "presence", D: d}
	data, _ := json.Marshal(event)

	h.mu.RLock()
	defer h.mu.RUnlock()

	for uname, conns := range h.clients {
		if uname == username {
			continue // don't notify self
		}
		for client := range conns {
			select {
			case client.send <- data:
			default:
			}
		}
	}
}

// BroadcastHandleChanged tells every connected client that a role handle's
// holder changed (claim, handoff, or release) so web clients can refresh
// mention highlighting and autocomplete without a reload (#sharkfin#3210).
func (h *Hub) BroadcastHandleChanged(change HandleChange) {
	data, _ := json.Marshal(wsEnvelope{Type: "handle.changed", D: change})

	h.mu.RLock()
	defer h.mu.RUnlock()
	for _, conns := range h.clients {
		for client := range conns {
			select {
			case client.send <- data:
			default:
			}
		}
	}
}

// BroadcastChannelStarred tells the identity's own connections that it starred
// or unstarred a channel. Stars are private: nobody else receives the event.
func (h *Hub) BroadcastChannelStarred(identityID string, star channelStar) {
	data, _ := json.Marshal(wsEnvelope{Type: "channel.starred", D: star})

	h.mu.RLock()
	defer h.mu.RUnlock()
	for _, conns := range h.clients {
		for client := range conns {
			if client.identityID != identityID {
				continue
			}
			select {
			case client.send <- data:
			default:
			}
		}
	}
}

// BroadcastReadCursor sends a read_cursor.updated event to eligible members of a channel.
func (h *Hub) BroadcastReadCursor(
	channelID int64,
	channelUUID string,
	channelName string,
	username string,
	userType string,
	lastReadMessageID int64,
	updatedAt time.Time,
	store domain.Store,
) {
	d := map[string]interface{}{
		"channel":              channelName,
		"username":             username,
		"last_read_message_id": lastReadMessageID,
	}
	if channelUUID != "" {
		d["channel_uuid"] = channelUUID
	}
	if userType != "" {
		d["type"] = userType
	}
	if !updatedAt.IsZero() {
		d["updated_at"] = updatedAt.UTC().Format(time.RFC3339)
	}
	event := wsEnvelope{
		Type: domain.EventReadCursorUpdated,
		D:    d,
	}
	data, _ := json.Marshal(event)

	type target struct {
		username     string
		identityID   string
		authIdentity auth.Identity
	}
	h.mu.RLock()
	polRel := h.policy
	targets := make([]target, 0, len(h.clients))
	for _, conns := range h.clients {
		for client := range conns {
			targets = append(targets, target{
				username:     client.username,
				identityID:   client.identityID,
				authIdentity: client.authIdentity,
			})
			break
		}
	}
	h.mu.RUnlock()

	isPublic := false
	if ch, chErr := store.GetChannelByID(channelID); chErr == nil && ch.Type == "channel" {
		isPublic = ch.Public
	}

	eligible := make(map[string]bool, len(targets))
	for _, t := range targets {
		if !checkPolicyChannelAccess(polRel, t.authIdentity, channelUUID, channelName, isPublic, "read") {
			continue
		}
		if isMember, err := store.IsChannelMember(channelID, t.identityID); err == nil && isMember {
			eligible[t.username] = true
		}
	}

	h.mu.RLock()
	for uname, conns := range h.clients {
		if !eligible[uname] {
			continue
		}
		for client := range conns {
			select {
			case client.send <- data:
			default:
			}
		}
	}
	h.mu.RUnlock()
}

// BroadcastReaction sends a reaction.added or reaction.removed event to eligible
// WebSocket clients and publishes the domain event to the EventBus.
func (h *Hub) BroadcastReaction(ev domain.ReactionEvent, store domain.Store) {
	evType := domain.EventReactionAdded
	if !ev.Added {
		evType = domain.EventReactionRemoved
	}
	d := map[string]interface{}{
		"channel":      ev.ChannelName,
		"channel_type": ev.ChannelType,
		"message_id":   ev.MessageID,
		"seq":          ev.MessageSeq,
		"emoji":        ev.Emoji,
		"username":     ev.Username,
		"reactions":    ev.Reactions,
	}
	if ev.ChannelUUID != "" {
		d["channel_uuid"] = ev.ChannelUUID
	}
	data, _ := json.Marshal(wsEnvelope{
		Type: evType,
		D:    d,
	})

	type target struct {
		username     string
		identityID   string
		authIdentity auth.Identity
	}
	h.mu.RLock()
	polRel := h.policy
	targets := make([]target, 0, len(h.clients))
	for _, conns := range h.clients {
		for client := range conns {
			targets = append(targets, target{
				username:     client.username,
				identityID:   client.identityID,
				authIdentity: client.authIdentity,
			})
			break
		}
	}
	h.mu.RUnlock()

	isPublic := false
	if ch, chErr := store.GetChannelByID(ev.ChannelID); chErr == nil && ch.Type == "channel" {
		isPublic = ch.Public
	}

	eligible := make(map[string]bool, len(targets))
	for _, t := range targets {
		if !checkPolicyChannelAccess(polRel, t.authIdentity, ev.ChannelUUID, ev.ChannelName, isPublic, "read") {
			continue
		}
		if isPublic {
			eligible[t.username] = true
			continue
		}
		if isMember, err := store.IsChannelMember(ev.ChannelID, t.identityID); err == nil && isMember {
			eligible[t.username] = true
		}
	}

	h.mu.RLock()
	for uname, conns := range h.clients {
		if !eligible[uname] {
			continue
		}
		for client := range conns {
			select {
			case client.send <- data:
			default:
			}
		}
	}
	h.mu.RUnlock()

	if h.bus != nil {
		h.bus.Publish(domain.Event{
			Type:    evType,
			Payload: ev,
		})
	}
}

// wsEnvelope is the JSON envelope for WebSocket messages.
type wsEnvelope struct {
	Type string      `json:"type"`
	D    interface{} `json:"d,omitempty"`
	Ref  string      `json:"ref,omitempty"`
	OK   *bool       `json:"ok,omitempty"`
}

// TrackWatcher records an open notification watcher for username and returns
// a func that must be called when it disconnects.
func (h *Hub) TrackWatcher(username string) func() {
	h.mu.Lock()
	h.watchers[username]++
	h.lastWatcher[username] = time.Now()
	h.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.lastWatcher[username] = time.Now()
			if h.watchers[username] <= 1 {
				delete(h.watchers, username)
			} else {
				h.watchers[username]--
			}
		})
	}
}

// IsListening reports whether username has a live WebSocket client or
// notification watcher, or had a watcher within grace (agents that re-arm a
// one-shot watch between tasks briefly disconnect). During the first grace
// period after daemon start the answer is optimistic, since watchers may not
// have reconnected yet.
func (h *Hub) IsListening(username string, grace time.Duration) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	if len(h.clients[username]) > 0 || h.watchers[username] > 0 {
		return true
	}
	now := time.Now()
	if now.Sub(h.startedAt) < grace {
		return true
	}
	last, ok := h.lastWatcher[username]
	return ok && now.Sub(last) < grace
}
