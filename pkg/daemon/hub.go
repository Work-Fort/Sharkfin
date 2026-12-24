// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"context"
	"encoding/json"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/charmbracelet/log"
	"google.golang.org/protobuf/proto"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
	"github.com/Work-Fort/sharkfin/pkg/teams"
)

// Hub manages connected WebSocket clients and broadcasts events.
type Hub struct {
	mu      sync.RWMutex
	clients map[string]map[*WSClient]struct{} // username → set of active clients
	states  map[string]PresenceState          // username → structured presence state

	// lastSeen is the last time each username connected, disconnected, or
	// changed state on any surface (/ws, /notifications/subscribe, /presence).
	lastSeen map[string]time.Time
	// presenceConns counts open /presence connections per username (wired by
	// PresenceHandler.SetHub).
	presenceConns map[string]int

	// Notification watchers (sharkfin watch / agent runners) per username and
	// the last time each username had one connected; used to tell whether a
	// handle holder is actually listening.
	watchers    map[string]int
	lastWatcher map[string]time.Time
	startedAt   time.Time
	bus         domain.EventBus
	policy      *policy.Reloader
	directory   domain.Store // looks up who limited clients may see
	teams       *teams.Directory

	media *MediaService

	metrics *Metrics
	closed  atomic.Bool
}

// WSClient represents a connected WebSocket client.
type WSClient struct {
	username     string
	identityID   string
	authIdentity auth.Identity
	identityType string // user, agent or service; for metrics
	person       bool   // signed in as a person (see isPerson)
	send         chan []byte
	hub          *Hub

	// mates caches channelMates for clients with a limited directory.
	matesMu sync.Mutex
	mates   map[string]bool
	matesAt time.Time
	// grant caches whether the client may see everyone.
	grant atomic.Pointer[directoryGrant]
}

// NewHub creates a new hub.
func NewHub(bus domain.EventBus) *Hub {
	return &Hub{
		clients: make(map[string]map[*WSClient]struct{}),
		states:  make(map[string]PresenceState),
		bus:     bus,

		lastSeen:      make(map[string]time.Time),
		presenceConns: make(map[string]int),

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

// SetMetrics wires the server's metrics; nil disables them.
func (h *Hub) SetMetrics(m *Metrics) {
	h.mu.Lock()
	h.metrics = m
	h.mu.Unlock()
}

// recordMessage counts a posted message for transport.
func (h *Hub) recordMessage(transport string) {
	h.mu.RLock()
	m := h.metrics
	h.mu.RUnlock()
	m.RecordMessage(transport)
}

// Close marks the hub as shut down for health checks.
func (h *Hub) Close() { h.closed.Store(true) }

// Closed reports whether the hub was shut down.
func (h *Hub) Closed() bool { return h.closed.Load() }

// connectionCounts returns open /ws connections by identity type and the
// number of open /presence connections.
func (h *Hub) connectionCounts() (map[string]int, int) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	byType := map[string]int{}
	for _, conns := range h.clients {
		for c := range conns {
			t := c.identityType
			if t == "" {
				t = "user"
			}
			byType[t]++
		}
	}
	presence := 0
	for _, n := range h.presenceConns {
		presence += n
	}
	return byType, presence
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

// Register adds a client connection to the hub. When it brings the user
// online (or resets a pending "waking" state) a presence event is broadcast.
func (h *Hub) Register(client *WSClient) {
	h.mu.Lock()
	conns := h.clients[client.username]
	if conns == nil {
		conns = make(map[*WSClient]struct{})
		h.clients[client.username] = conns
	}
	conns[client] = struct{}{}
	changed, st := h.connectedLocked(client.username)
	h.mu.Unlock()
	if changed {
		h.BroadcastPresence(client.username, true, st.State, st.WorkItem)
	}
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
		h.disconnectedLocked(client.username)
		return true
	}
	h.lastSeen[client.username] = time.Now()
	return false
}

// SetState sets the presence state for a user, clearing any work item. Kept
// for backward compatibility; see SetPresenceState.
func (h *Hub) SetState(username, state string) {
	h.SetPresenceState(username, state, "")
}

// SetPresenceState records a user's structured presence state. Callers should
// validate the inputs with ValidatePresenceState first.
func (h *Hub) SetPresenceState(username, state, workItem string) {
	now := time.Now()
	h.mu.Lock()
	h.states[username] = PresenceState{State: state, WorkItem: workItem, UpdatedAt: now}
	h.lastSeen[username] = now
	h.mu.Unlock()
}

// GetState returns the presence state name for a user ("" when unset).
func (h *Hub) GetState(username string) string {
	return h.GetPresenceState(username).State
}

// GetPresenceState returns the structured presence state for a user.
func (h *Hub) GetPresenceState(username string) PresenceState {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.states[username]
}

// TouchLastSeen records activity for username now.
func (h *Hub) TouchLastSeen(username string) {
	h.mu.Lock()
	h.lastSeen[username] = time.Now()
	h.mu.Unlock()
}

// Connected reports whether username has any live /ws, watcher, or tracked
// /presence connection.
func (h *Hub) Connected(username string) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.connectionCountLocked(username) > 0
}

// PresenceSnapshot returns the live presence view for username. presenceOnline
// is the caller's /presence status (PresenceHandler.IsOnline).
func (h *Hub) PresenceSnapshot(username string, presenceOnline bool) PresenceSnapshot {
	h.mu.RLock()
	defer h.mu.RUnlock()
	conns := PresenceConnections{
		WS:       len(h.clients[username]),
		Watch:    h.watchers[username],
		Presence: presenceOnline || h.presenceConns[username] > 0,
	}
	snap := PresenceSnapshot{
		Online:      conns.Presence || conns.WS > 0 || conns.Watch > 0,
		Connections: conns,
	}
	st := h.states[username]
	// "waking" is meaningful while offline (a wake is in flight); every
	// other state is only reported for online users.
	if snap.Online || st.State == PresenceStateWaking {
		snap.State = st.State
		snap.WorkItem = st.WorkItem
	}
	if ts, ok := h.lastSeen[username]; ok {
		t := ts.UTC()
		snap.LastSeen = &t
	}
	return snap
}

func (h *Hub) connectionCountLocked(username string) int {
	return len(h.clients[username]) + h.watchers[username] + h.presenceConns[username]
}

// connectedLocked updates state after a new connection was counted for
// username. It reports whether presence changed (the user just came online or
// a "waking" state was reset to "idle") and the resulting state.
func (h *Hub) connectedLocked(username string) (bool, PresenceState) {
	now := time.Now()
	h.lastSeen[username] = now
	st := h.states[username]
	changed := h.connectionCountLocked(username) == 1
	if st.State == "" || st.State == PresenceStateWaking {
		st = PresenceState{State: PresenceStateIdle, UpdatedAt: now}
		h.states[username] = st
		changed = true
	}
	return changed, st
}

// disconnectedLocked updates state after a connection for username closed and
// reports whether the user went offline. Non-"waking" states are cleared once
// the last connection closes.
func (h *Hub) disconnectedLocked(username string) bool {
	h.lastSeen[username] = time.Now()
	if h.connectionCountLocked(username) > 0 {
		return false
	}
	if h.states[username].State != PresenceStateWaking {
		delete(h.states, username)
	}
	return true
}

// TrackPresence records an open /presence connection for username and returns
// a func that must be called when it closes.
func (h *Hub) TrackPresence(username string) func() {
	h.mu.Lock()
	h.presenceConns[username]++
	changed, st := h.connectedLocked(username)
	h.mu.Unlock()
	if changed {
		h.BroadcastPresence(username, true, st.State, st.WorkItem)
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			h.mu.Lock()
			if h.presenceConns[username] <= 1 {
				delete(h.presenceConns, username)
			} else {
				h.presenceConns[username]--
			}
			offline := h.disconnectedLocked(username)
			st := h.states[username]
			h.mu.Unlock()
			if offline {
				h.BroadcastPresence(username, false, st.State, st.WorkItem)
			}
		})
	}
}

// ClearState removes the state entry for a user.
func (h *Hub) ClearState(username string) {
	h.mu.Lock()
	delete(h.states, username)
	h.mu.Unlock()
}

// SetTeams enables Hive teams.
func (h *Hub) SetTeams(dir *teams.Directory) {
	h.mu.Lock()
	h.teams = dir
	h.mu.Unlock()
}

// SetDirectory configures the store used to decide which users' events reach
// clients that may not see everyone. Without it they get none.
func (h *Hub) SetDirectory(store domain.Store) {
	h.mu.Lock()
	h.directory = store
	h.mu.Unlock()
}

// SetMedia enables attachment URL issuance on message.new payloads.
func (h *Hub) SetMedia(m *MediaService) {
	h.mu.Lock()
	h.media = m
	h.mu.Unlock()
}

// BroadcastMessage sends a message.new event to all connected members of a channel
// and to non-member users explicitly @mentioned in a public channel. Each
// recipient's notify value says whether their desktop should alert them.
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
	if msg.MentionsExplicit {
		d["mentions_explicit"] = true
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

	msgEvent := domain.MessageEvent{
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
		MentionsExplicit:   msg.MentionsExplicit,
		FromSubject:        msg.FromSubject,
		FromGroups:         msg.FromGroups,
		ThreadID:           threadID,
		Metadata:           msg.Metadata,
		Attachments:        msg.Attachments,
	}

	// Phase 2: check membership (and public non-member @mentions) outside the
	// lock, and classify the message for each recipient's desktop.
	t0 := time.Now()
	notify := make(map[string]string, len(targets)) // eligible username → notify value
	for _, t := range targets {
		if !checkPolicyChannelAccess(polRel, t.authIdentity, channelUUID, channelName, isPublic, "read") {
			continue
		}
		isMember, err := store.IsChannelMember(channelID, t.identityID)
		if (err == nil && isMember) ||
			(isPublic && isTargetMentioned(t.username, t.identityID, mentions, resolvedMentionIDs)) {
			notify[t.username] = desktopNotify(store, msgEvent, t.username, t.identityID)
		}
	}

	// Recipients differ only in notify, so marshal once per value in use.
	frames := make(map[string][]byte, 3)
	for _, v := range notify {
		if _, ok := frames[v]; !ok {
			d["notify"] = v
			frames[v], _ = json.Marshal(wsEnvelope{Type: "message.new", D: d})
		}
	}

	// Publish event for subscribers (webhooks, presence notifications, etc.).
	if h.bus != nil {
		h.bus.Publish(domain.Event{Type: domain.EventMessageNew, Payload: msgEvent})
	}

	// Phase 3: send under RLock so we never race with Unregister closing
	// the send channel. Deliver to all active connections for each eligible user.
	sent := 0
	h.mu.RLock()
	for username, conns := range h.clients {
		v, ok := notify[username]
		if !ok {
			continue
		}
		data := frames[v]
		for client := range conns {
			select {
			case client.send <- data:
				sent++
			default:
				h.metrics.RecordWSDrop()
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
	h.broadcastChannelEventFor(channelID, channelUUID, isPublic, oldName, newName, func(auth.Identity) []byte { return data }, store)
}

// broadcastChannelEventFor sends each user who can read the channel the event
// encode returns for them.
func (h *Hub) broadcastChannelEventFor(channelID int64, channelUUID string, isPublic bool, oldName, newName string, encode func(to auth.Identity) []byte, store domain.Store) {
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

	events := make(map[string][]byte, len(targets))
	for _, t := range targets {
		if !checkPolicyChannelAccess(polRel, t.authIdentity, channelUUID, newName, isPublic, "read") &&
			!checkPolicyChannelAccess(polRel, t.authIdentity, channelUUID, oldName, isPublic, "read") {
			continue
		}
		if isPublic {
			events[t.username] = encode(t.authIdentity)
			continue
		}
		if isMember, err := store.IsChannelMember(channelID, t.identityID); err == nil && isMember {
			events[t.username] = encode(t.authIdentity)
		}
	}

	h.mu.RLock()
	for username, conns := range h.clients {
		data, ok := events[username]
		if !ok {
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
			"aliases":  channelAliasList(store, channelID),
		},
	}
	data, _ := json.Marshal(event)
	h.broadcastChannelEvent(channelID, channelUUID, isPublic, oldName, newName, data, store)
}

// BroadcastChannelUpdated tells clients a channel's visibility, display name, team, default flag or parent changed.
// ch is the channel after the change. With toPublic it reaches everyone who can
// read the channel while it is public, so that non-members also learn when it
// goes away. Each receiver only gets a team it may see.
func (h *Hub) BroadcastChannelUpdated(ch *domain.Channel, toPublic bool, store domain.Store) {
	h.mu.RLock()
	polRel, dir := h.policy, h.teams
	h.mu.RUnlock()
	h.broadcastChannelEventFor(ch.ID, ch.UUID, toPublic, ch.Name, ch.Name, func(to auth.Identity) []byte {
		data, _ := json.Marshal(wsEnvelope{
			Type: domain.EventChannelUpdated,
			D: channelUpdatedEvent{
				ID: ch.ID,
				ChannelUpdated: &sharkfinv1.ChannelUpdated{
					Uuid:    ch.UUID,
					Name:    ch.Name,
					Public:  &ch.Public,
					Team:    newTeamView(dir, polRel, to).team(ch.TeamID),
					Default: proto.Bool(ch.DefaultLevel != ""),
				},
				DisplayName: ch.DisplayName,
				ParentID:    ch.ParentID,
				ParentUUID:  ch.ParentUUID,
				ParentName:  ch.ParentName,
			},
		})
		return data
	}, store)
}

// BroadcastChannelAliases tells readers of a channel its alias list changed.
func (h *Hub) BroadcastChannelAliases(ch *domain.Channel, store domain.Store) {
	event := wsEnvelope{
		Type: domain.EventChannelAliases,
		D: map[string]interface{}{
			"id":      ch.ID,
			"uuid":    ch.UUID,
			"name":    ch.Name,
			"aliases": channelAliasList(store, ch.ID),
		},
	}
	data, _ := json.Marshal(event)
	h.broadcastChannelEvent(ch.ID, ch.UUID, ch.Public, ch.Name, ch.Name, data, store)
}

// channelAliasList returns a channel's current aliases, never nil.
func channelAliasList(store domain.Store, channelID int64) []string {
	if store == nil {
		return []string{}
	}
	ch, err := store.GetChannelByID(channelID)
	if err != nil || ch.Aliases == nil {
		return []string{}
	}
	return ch.Aliases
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
				h.metrics.RecordWSDrop()
			}
		}
	}
}

// BroadcastPresence sends a presence event to all connected clients. An
// optional work item is included when non-empty. Offline events carry no
// state, except "waking" (a wake is in flight for an offline user).
func (h *Hub) BroadcastPresence(username string, online bool, state string, workItem ...string) {
	wi := ""
	if len(workItem) > 0 {
		wi = workItem[0]
	}
	h.sendPresence(username, presencePayload(username, online, state, wi))
}

// BroadcastIdentityType announces an admin's identity type change as a presence
// event with the user's unchanged presence plus the new type.
func (h *Hub) BroadcastIdentityType(e PresenceEntry) {
	d := presencePayload(e.Username, e.Online, e.State, e.WorkItem)
	d["type"] = e.Type
	h.sendPresence(e.Username, d)
}

func presencePayload(username string, online bool, state, workItem string) map[string]interface{} {
	d := map[string]interface{}{
		"username": username,
		"status":   "offline",
	}
	if online {
		d["status"] = "online"
	}
	if online || state == PresenceStateWaking {
		d["state"] = state
		if workItem != "" {
			d["work_item"] = workItem
		}
	}
	return d
}

func (h *Hub) sendPresence(username string, d map[string]interface{}) {
	data, _ := json.Marshal(wsEnvelope{Type: "presence", D: d})
	h.broadcastAbout(data, username, username) // don't notify self
}

// BroadcastHandleChanged tells every connected client that may see them that a role handle's
// holder changed (claim, handoff, or release) so web clients can refresh
// mention highlighting and autocomplete without a reload (#sharkfin#3210).
// Then it publishes the change on the bus.
func (h *Hub) BroadcastHandleChanged(in handleChangedInput) {
	change := in.Change
	data, _ := json.Marshal(wsEnvelope{Type: domain.EventHandleChanged, D: change})
	names := slices.DeleteFunc([]string{change.Holder, change.PreviousHolder}, func(n string) bool { return n == "" })
	h.broadcastAbout(data, "", names...)
	if h.bus != nil {
		h.bus.Publish(domain.Event{Type: domain.EventHandleChanged, Payload: in})
	}
}

// BroadcastUserUpdated tells every connected client, including the user's own
// connections, that a user's metadata changed. nil (cleared) is sent as null.
func (h *Hub) BroadcastUserUpdated(username string, metadata *string) {
	d := map[string]any{"username": username, "metadata": nil}
	if metadata != nil {
		d["metadata"] = json.RawMessage(*metadata)
	}
	data, _ := json.Marshal(wsEnvelope{Type: "user.updated", D: d})
	h.broadcastAbout(data, "", username)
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
				h.metrics.RecordWSDrop()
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
				h.metrics.RecordWSDrop()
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
				h.metrics.RecordWSDrop()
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
	changed, st := h.connectedLocked(username)
	h.mu.Unlock()
	if changed {
		h.BroadcastPresence(username, true, st.State, st.WorkItem)
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			h.mu.Lock()
			h.lastWatcher[username] = time.Now()
			if h.watchers[username] <= 1 {
				delete(h.watchers, username)
			} else {
				h.watchers[username]--
			}
			offline := h.disconnectedLocked(username)
			st := h.states[username]
			h.mu.Unlock()
			if offline {
				h.BroadcastPresence(username, false, st.State, st.WorkItem)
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

// BroadcastPromptResponse sends a2ui.responded to every connected client that
// may read the question's channel, then publishes it on the bus.
func (h *Hub) BroadcastPromptResponse(ev domain.PromptRespondedEvent, store domain.Store) {
	h.broadcastPrompt(domain.EventPromptResponded, ev, ev, store)
}

// BroadcastPromptWithdrawn is BroadcastPromptResponse for a withdrawn
// question: it sends and publishes a2ui.withdrawn instead.
func (h *Hub) BroadcastPromptWithdrawn(ev domain.PromptWithdrawnEvent, store domain.Store) {
	h.broadcastPrompt(domain.EventPromptWithdrawn, domain.PromptRespondedEvent(ev), ev, store)
}

func (h *Hub) broadcastPrompt(event string, ev domain.PromptRespondedEvent, payload any, store domain.Store) {
	d := map[string]interface{}{
		"channel":      ev.ChannelName,
		"channel_type": ev.ChannelType,
		"message_id":   ev.MessageID,
		"seq":          ev.MessageSeq,
		"response":     ev.Response,
	}
	if ev.ChannelUUID != "" {
		d["channel_uuid"] = ev.ChannelUUID
	}
	if ev.Source != "" {
		d["source"] = ev.Source
	}
	data, _ := json.Marshal(wsEnvelope{Type: event, D: d})
	h.sendToChannelReaders(data, ev.ChannelID, ev.ChannelUUID, ev.ChannelName, ev.ChannelType, ev.ChannelPublic, store)

	if h.bus != nil {
		h.bus.Publish(domain.Event{Type: event, Payload: payload})
	}
}

// sendToChannelReaders sends data to every connected client that may read
// the channel.
func (h *Hub) sendToChannelReaders(data []byte, channelID int64, channelUUID, channelName, channelType string, channelPublic bool, store domain.Store) {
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
			targets = append(targets, target{client.username, client.identityID, client.authIdentity})
			break
		}
	}
	h.mu.RUnlock()

	isPublic := channelType == "channel" && channelPublic
	eligible := make(map[string]bool, len(targets))
	for _, t := range targets {
		if !checkPolicyChannelAccess(polRel, t.authIdentity, channelUUID, channelName, isPublic, "read") {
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
	for uname, conns := range h.clients {
		if !eligible[uname] {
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
	h.mu.RUnlock()
}

// BroadcastChecklistUpdate sends a2ui.checklist_updated to every connected
// client that may read the checklist's channel, then publishes it on the
// bus.
func (h *Hub) BroadcastChecklistUpdate(ev domain.ChecklistUpdatedEvent, store domain.Store) {
	d := map[string]interface{}{
		"channel":         ev.ChannelName,
		"channel_type":    ev.ChannelType,
		"message_id":      ev.MessageID,
		"seq":             ev.MessageSeq,
		"item_id":         ev.ItemID,
		"checked":         ev.Checked,
		"by":              ev.By,
		"done":            ev.Done,
		"total":           ev.Total,
		"completed":       ev.Completed,
		"checklist_state": ev.State,
	}
	if ev.ChannelUUID != "" {
		d["channel_uuid"] = ev.ChannelUUID
	}
	data, _ := json.Marshal(wsEnvelope{Type: domain.EventChecklistUpdated, D: d})
	h.sendToChannelReaders(data, ev.ChannelID, ev.ChannelUUID, ev.ChannelName, ev.ChannelType, ev.ChannelPublic, store)
	if h.bus != nil {
		h.bus.Publish(domain.Event{Type: domain.EventChecklistUpdated, Payload: ev})
	}
}
