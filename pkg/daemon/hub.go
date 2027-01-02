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

	previews *linkPreviewer // nil when they are off
	// previewsMu keeps the events about previews in the order of the changes. Lock
	// it before mu.
	previewsMu sync.Mutex

	metrics *Metrics
	closed  atomic.Bool

	// tellMu keeps the events about a user in the order of the changes they
	// tell of. Lock it before mu.
	tellMu sync.Mutex
	// hidden are the users whom others were told are offline because they appear
	// so; guarded by tellMu.
	hidden map[string]bool
	// awayMu keeps the auto-away settings here as they are stored. Lock it before
	// tellMu.
	awayMu     sync.Mutex
	people     map[string]*personPresence // see user_presence.go
	awayPolicy domain.AutoAwayPolicy
	now        func() time.Time

	// preferencesMu keeps the events about preferences in the order of the changes.
	// Lock it before mu.
	preferencesMu sync.Mutex

	live liveConns

	cardFunctions cardFunctions

	decisions decisionsNotice
	// channelWakes returns the offline agents a new post wakes because they opted
	// in for its channel, with the sender's verified type.
	channelWakes func(channelID int64, fromType string, msg domain.MessageEvent) []domain.ChannelWake
}

// WSClient represents a connected WebSocket client.
type WSClient struct {
	username     string
	identityID   string
	authIdentity auth.Identity
	identityType string // user, agent or service
	person       bool   // signed in as a person (see isPerson)
	send         chan []byte
	hub          *Hub
	disconnect   func() // closes the connection; nil in tests
	tokenHash    string // of the session or API key it was opened with, if any
	session      string // names this connection

	notificationsOnly bool
	lastInput         time.Time // last ui_activity; guarded by hub.mu

	functionCalls atomic.Int32 // card function calls it waits for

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

		hidden:     make(map[string]bool),
		people:     make(map[string]*personPresence),
		awayPolicy: domain.AutoAwayPolicy{DefaultTimeout: domain.DefaultAutoAwayTimeout},
		now:        time.Now,

		decisions: decisionsNotice{delay: decisionsNotifyDelay},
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

// Close marks the hub as shut down for health checks and stops checking idle
// connections.
func (h *Hub) Close() {
	h.closed.Store(true)
	h.live.close()
}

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
	h.personConnected(client)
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
	h.cardFunctions.register(client, false)
	h.mu.Lock()
	defer h.mu.Unlock()
	conns := h.clients[client.username]
	if conns == nil {
		return true
	}
	if _, ok := conns[client]; ok {
		delete(conns, client)
		h.personLeftLocked(client)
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

// detach stops delivery to a client whose connection was cut. Its handler may
// still be answering a request, so send stays open; Unregister does the rest.
func (h *Hub) detach(client *WSClient) {
	h.cardFunctions.register(client, false)
	h.mu.Lock()
	defer h.mu.Unlock()
	conns := h.clients[client.username]
	if _, ok := conns[client]; !ok {
		return
	}
	delete(conns, client)
	h.personLeftLocked(client)
	if len(conns) == 0 {
		delete(h.clients, client.username)
		h.disconnectedLocked(client.username)
	}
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
	if snap.Online {
		st = h.shownLocked(username, st)
	}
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

// SetChannelWakes sets what decides which offline agents a new post wakes.
func (h *Hub) SetChannelWakes(f func(channelID int64, fromType string, msg domain.MessageEvent) []domain.ChannelWake) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.channelWakes = f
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
	hasCustom := msg.HasCustomMedia()
	d := &sharkfinv1.NewMessage{
		Id:               msg.ID,
		Seq:              msg.Seq,
		Channel:          channelName,
		ChannelUuid:      channelUUID,
		ChannelType:      channelType,
		From:             msg.From,
		FromType:         fromType,
		Body:             msg.Body,
		SentAt:           msg.CreatedAt.UTC().Format(time.RFC3339),
		ThreadId:         threadID,
		Mentions:         mentions,
		MentionsExplicit: msg.MentionsExplicit,
		Metadata:         msg.Metadata,
		ServiceCard:      metadataServiceCard(msg.Metadata),
	}
	h.mu.RLock()
	m, previews := h.media, h.previews
	h.mu.RUnlock()
	if len(msg.Attachments) > 0 {
		d.Attachments = m.attachmentViews(context.Background(), msg.Attachments)
	}
	if previews != nil {
		msg.LinkPreviews = previews.begin(msg)
		d.LinkPreviews = protoLinkPreviews(m, msg.ID, msg.LinkPreviews)
		d.LinkPreviewsPending, d.LinkPreviewsRemoved = msg.LinkPreviews.Pending, msg.LinkPreviews.Removed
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

	ch := &domain.Channel{ID: channelID, Type: channelType}
	if channelType == "channel" {
		if stored, chErr := store.GetChannelByID(channelID); chErr == nil {
			ch.SetAccess(stored.Access())
		}
	}
	access := ch.Access()

	msgEvent := domain.MessageEvent{
		ChannelUUID:        channelUUID,
		ChannelName:        channelName,
		ChannelType:        channelType,
		ChannelAccess:      access,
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
		FromGranted:        msg.FromGranted,
		ThreadID:           threadID,
		Metadata:           msg.Metadata,
		Attachments:        msg.Attachments,
		CustomContent:      msg.CustomContent,
	}

	// Phase 2: check membership (and @mentions of non-members who may read the channel) outside the
	// lock, and classify the message for each recipient's desktop.
	t0 := time.Now()
	// frameKey is what recipients differ in: the notify value, and which of the
	// custom media they see.
	type frameKey struct{ notify, sees string }
	var assets []*domain.CustomMedia
	if hasCustom {
		assets = msg.Assets()
	}
	views := map[string]mediaViewer{}
	notify := make(map[string]frameKey, len(targets)) // by eligible username
	for _, t := range targets {
		if !checkPolicyChannelAccess(polRel, t.authIdentity, channelUUID, channelName, access, "read") {
			continue
		}
		isMember, err := store.IsChannelMember(channelID, t.identityID)
		if (err == nil && isMember) ||
			(isTargetMentioned(t.username, t.identityID, mentions, resolvedMentionIDs) &&
				readableWithoutJoining(store, polRel, t.authIdentity, ch, t.identityID)) {
			key := frameKey{notify: desktopNotify(store, msgEvent, t.username, t.identityID)}
			if hasCustom {
				var v mediaViewer
				key.sees, v = authorizer{store, polRel}.viewer(t.username).among(assets)
				views[key.sees] = v
			}
			notify[t.username] = key
		}
	}

	// Marshal once per value in use.
	frames := make(map[frameKey][]byte, 3)
	for _, v := range notify {
		if _, ok := frames[v]; !ok {
			d.Notify = v.notify
			custom := views[v.sees].fields(msg.Body, msg.CustomContent)
			d.Body, d.CustomEmojiSpans, d.CustomEmojis, d.Sticker = custom.body, custom.spans, custom.emojis, custom.sticker
			frames[v] = marshalEvent("message.new", d)
		}
	}

	// Decided and recorded before anyone can see the event, so that no
	// subscriber's cursor passes a post that woke it.
	h.mu.RLock()
	wakes := h.channelWakes
	h.mu.RUnlock()
	if wakes != nil && h.bus != nil {
		msgEvent.ChannelWakes = wakes(channelID, msg.FromType, msgEvent)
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
	if previews != nil {
		previews.start(msg.ID, msg.LinkPreviews)
	}

	if _, ok := domain.ParsePrompt(msg.Metadata); ok {
		h.DecisionsChangedForCard(msg.ID, channelID, store)
	}

	elapsed := time.Since(t0)
	if elapsed > 50*time.Millisecond {
		log.Warn("hub: slow broadcast", "channel", channelName, "targets", len(targets), "sent", sent, "elapsed", elapsed)
	} else {
		log.Debug("hub: broadcast", "channel", channelName, "targets", len(targets), "sent", sent, "elapsed", elapsed)
	}
}

// BroadcastChannelArchived notifies eligible connected clients when a channel is archived or unarchived.
func (h *Hub) BroadcastChannelArchived(channelID int64, channelUUID string, access domain.ChannelAccess, name string, archived bool, archivedAt *time.Time, archivedBy string, store domain.Store) {
	d := &sharkfinv1.ChannelArchived{Id: channelID, Uuid: channelUUID, Name: name, Archived: &archived, ArchivedBy: archivedBy}
	if archivedAt != nil {
		d.ArchivedAt = archivedAt.UTC().Format(time.RFC3339)
	}
	data := marshalEvent(domain.EventChannelArchived, d)
	h.broadcastChannelEvent(channelID, channelUUID, access, name, name, data, store)
	h.DecisionsChangedForAll()
}

func (h *Hub) broadcastChannelEvent(channelID int64, channelUUID string, access domain.ChannelAccess, oldName, newName string, data []byte, store domain.Store) {
	h.broadcastChannelEventFor(channelID, channelUUID, access, oldName, newName, func(auth.Identity) []byte { return data }, store)
}

// broadcastChannelEventFor sends each user who can read the channel the event
// encode returns for them.
func (h *Hub) broadcastChannelEventFor(channelID int64, channelUUID string, access domain.ChannelAccess, oldName, newName string, encode func(to auth.Identity) []byte, store domain.Store) {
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

	// These events are only about channels, never direct messages.
	ch := &domain.Channel{ID: channelID, Type: "channel"}
	ch.SetAccess(access)
	events := make(map[string][]byte, len(targets))
	for _, t := range targets {
		if !checkPolicyChannelAccess(polRel, t.authIdentity, channelUUID, newName, access, "read") &&
			!checkPolicyChannelAccess(polRel, t.authIdentity, channelUUID, oldName, access, "read") {
			continue
		}
		if ok, err := memberOrOpen(store, polRel, t.authIdentity, ch, t.identityID); err == nil && ok {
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
func (h *Hub) BroadcastChannelRenamed(channelID int64, channelUUID string, access domain.ChannelAccess, oldName, newName string, store domain.Store) {
	data := marshalEvent(domain.EventChannelRenamed, &sharkfinv1.ChannelRenamed{
		Id: channelID, Uuid: channelUUID, OldName: oldName, NewName: newName, Aliases: channelAliasList(store, channelID),
	})
	h.broadcastChannelEvent(channelID, channelUUID, access, oldName, newName, data, store)
	h.DecisionsChangedForAll() // policy rules can name channels
}

// BroadcastChannelUpdated tells clients a channel was created, or its visibility, display name, team, default flag or parent changed.
// ch is the channel after the change. It reaches everyone who can read the channel
// under reach: the access before the change when that takes the channel away from
// non-members, so that they learn of it, and otherwise ch's own. Each receiver only gets a team it may see.
func (h *Hub) BroadcastChannelUpdated(ch *domain.Channel, reach domain.ChannelAccess, store domain.Store) {
	h.mu.RLock()
	polRel, dir := h.policy, h.teams
	h.mu.RUnlock()
	h.broadcastChannelEventFor(ch.ID, ch.UUID, reach, ch.Name, ch.Name, func(to auth.Identity) []byte {
		return channelUpdatedEvent(ch, dir, polRel, to)
	}, store)
	h.DecisionsChangedForAll()
}

// BroadcastChannelUpdatedToIdentity sends channel.updated to the identity's own
// connections after it became a member of ch, so that each of its devices
// fetches the channel. Connections whose policy denies reading ch get nothing.
func (h *Hub) BroadcastChannelUpdatedToIdentity(identityID string, ch *domain.Channel, store domain.Store) {
	defer h.DecisionsChangedFor(identityID)
	h.mu.RLock()
	polRel, dir := h.policy, h.teams
	var targets []*WSClient
	for _, conns := range h.clients {
		for client := range conns {
			if client.identityID == identityID {
				targets = append(targets, client)
			}
		}
	}
	h.mu.RUnlock()
	if len(targets) == 0 {
		return
	}
	// The membership may already be gone again.
	if !ch.Access().Open() {
		if isMember, err := store.IsChannelMember(ch.ID, identityID); err != nil || !isMember {
			return
		}
	}

	events := make(map[*WSClient][]byte, len(targets))
	for _, client := range targets {
		if checkPolicyChannelAccess(polRel, client.authIdentity, ch.UUID, ch.Name, ch.Access(), "read") {
			events[client] = channelUpdatedEvent(ch, dir, polRel, client.authIdentity)
		}
	}

	h.mu.RLock()
	defer h.mu.RUnlock()
	for client, data := range events {
		// Unregister closes send, so skip clients that left meanwhile.
		if _, ok := h.clients[client.username][client]; !ok {
			continue
		}
		select {
		case client.send <- data:
		default:
			h.metrics.RecordWSDrop()
		}
	}
}

// channelUpdatedEvent encodes channel.updated for one receiver.
func channelUpdatedEvent(ch *domain.Channel, dir *teams.Directory, polRel *policy.Reloader, to auth.Identity) []byte {
	return marshalEvent(domain.EventChannelUpdated, &sharkfinv1.ChannelUpdated{
		Id:          ch.ID,
		Uuid:        ch.UUID,
		Name:        ch.Name,
		Public:      &ch.Public,
		Team:        newTeamView(dir, polRel, to).team(ch.TeamID),
		Default:     proto.Bool(ch.DefaultLevel != ""),
		DisplayName: ch.DisplayName,
		ParentId:    ch.ParentID,
		ParentUuid:  ch.ParentUUID,
		ParentName:  ch.ParentName,
	})
}

// BroadcastChannelAliases tells readers of a channel its alias list changed.
func (h *Hub) BroadcastChannelAliases(ch *domain.Channel, store domain.Store) {
	data := marshalEvent(domain.EventChannelAliases, &sharkfinv1.ChannelAliasesChanged{
		Id: ch.ID, Uuid: ch.UUID, Name: ch.Name, Aliases: channelAliasList(store, ch.ID),
	})
	h.broadcastChannelEvent(ch.ID, ch.UUID, ch.Access(), ch.Name, ch.Name, data, store)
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

// clientsWithRole returns the connected clients whose identity has the given role.
func (h *Hub) clientsWithRole(role string, store domain.Store) []*WSClient {
	h.mu.RLock()
	defer h.mu.RUnlock()
	var out []*WSClient
	for username, conns := range h.clients {
		identity, err := store.GetIdentityByUsername(username)
		if err != nil || identity.Role != role {
			continue
		}
		for client := range conns {
			out = append(out, client)
		}
	}
	return out
}

// BroadcastPresence sends a presence event to all connected clients. An
// optional work item is included when non-empty. Offline events carry no
// state, except "waking" (a wake is in flight for an offline user). Nothing is
// sent about a user who appears offline, and a person may be away instead.
func (h *Hub) BroadcastPresence(username string, online bool, state string, workItem ...string) {
	wi := ""
	if len(workItem) > 0 {
		wi = workItem[0]
	}
	h.tellMu.Lock()
	defer h.tellMu.Unlock()
	h.tellPresence(username, online, state, wi)
}

// BroadcastIdentityType announces an admin's identity type change as a presence
// event with the user's unchanged presence plus the new type.
func (h *Hub) BroadcastIdentityType(e *sharkfinv1.UserPresence) {
	h.tellMu.Lock()
	defer h.tellMu.Unlock()
	d := presencePayload(e.Username, e.Online, e.State, e.WorkItem)
	if h.appearsOffline(e.Username) {
		d = presencePayload(e.Username, false, "", "")
	}
	d.msg.Type = e.Type
	h.sendPresence(e.Username, d)
}

// presenceEvent is a presence event to send.
type presenceEvent struct {
	msg *sharkfinv1.PresenceChanged
	// always names the state where clients get it also when it is unknown.
	always []string
}

func presencePayload(username string, online bool, state, workItem string) presenceEvent {
	e := presenceEvent{msg: &sharkfinv1.PresenceChanged{Username: username, Status: "offline"}}
	if online {
		e.msg.Status = "online"
	}
	if online || state == PresenceStateWaking {
		e.msg.State, e.msg.WorkItem = state, workItem
		e.always = []string{"state"}
	}
	return e
}

func (h *Hub) sendPresence(username string, e presenceEvent) {
	data := marshalEvent("presence", clientJSON{msg: e.msg, always: e.always})
	h.broadcastAbout(data, username, username) // don't notify self
}

// BroadcastHandleChanged tells every connected client that may see them that a role handle's
// holder changed (claim, handoff, or release) so web clients can refresh
// mention highlighting and autocomplete without a reload (#sharkfin#3210).
// Then it publishes the change on the bus.
func (h *Hub) BroadcastHandleChanged(in handleChangedInput) {
	change := in.Change
	data := marshalEvent(domain.EventHandleChanged, change.proto())
	names := slices.DeleteFunc([]string{change.Holder, change.PreviousHolder}, func(n string) bool { return n == "" })
	if actor := in.Actor.GetUsername(); len(names) == 0 && actor != "" {
		names = []string{actor} // deleted without ever having had a holder
	}
	h.broadcastAbout(data, "", names...)
	if h.bus != nil {
		h.bus.Publish(domain.Event{Type: domain.EventHandleChanged, Payload: in})
	}
}

// BroadcastUserUpdated tells every connected client, including the user's own
// connections, that a user's metadata changed. nil (cleared) is sent as null.
func (h *Hub) BroadcastUserUpdated(username string, metadata *string) {
	raw := map[string]any{"metadata": nil}
	if metadata != nil {
		raw["metadata"] = json.RawMessage(*metadata)
	}
	data := marshalEvent("user.updated", clientJSON{msg: &sharkfinv1.UserUpdated{Username: username}, raw: raw})
	h.broadcastAbout(data, "", username)
}

// BroadcastChannelStarred tells the identity's own connections that it starred
// or unstarred a channel. Stars are private: nobody else receives the event.
func (h *Hub) BroadcastChannelStarred(identityID string, star *sharkfinv1.ChannelStar) {
	h.sendToIdentity(identityID, marshalEvent("channel.starred", star))
}

// sendToIdentity sends a frame to the identity's own connections.
func (h *Hub) sendToIdentity(identityID string, data []byte) {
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
	d := &sharkfinv1.ReadCursorMoved{
		Channel: channelName, ChannelUuid: channelUUID, Username: username, Type: userType, LastReadMessageId: lastReadMessageID,
	}
	if !updatedAt.IsZero() {
		d.UpdatedAt = updatedAt.UTC().Format(time.RFC3339)
	}
	data := marshalEvent(domain.EventReadCursorUpdated, d)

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

	var access domain.ChannelAccess
	if ch, chErr := store.GetChannelByID(channelID); chErr == nil && ch.Type == "channel" {
		access = ch.Access()
	}

	eligible := make(map[string]bool, len(targets))
	for _, t := range targets {
		if !checkPolicyChannelAccess(polRel, t.authIdentity, channelUUID, channelName, access, "read") {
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
	frames := map[string][]byte{} // by which of the custom media the recipient sees
	frame := func(sees string, v mediaViewer) []byte {
		if frames[sees] == nil {
			d := &sharkfinv1.ReactionChanged{
				Channel:     ev.ChannelName,
				ChannelUuid: ev.ChannelUUID,
				ChannelType: ev.ChannelType,
				MessageId:   ev.MessageID,
				Seq:         ev.MessageSeq,
				Username:    ev.Username,
				Reactions:   protoReactions(ev.Reactions, v),
			}
			d.Emoji, d.CustomEmojiId, d.CustomEmoji = v.reaction(ev.Emoji, ev.Custom)
			frames[sees] = marshalEvent(evType, d)
		}
		return frames[sees]
	}
	var assets []*domain.CustomMedia
	if ev.Custom != nil {
		assets = append(assets, ev.Custom)
	}
	for _, g := range ev.Reactions {
		if g.Custom != nil {
			assets = append(assets, g.Custom)
		}
	}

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

	channel := &domain.Channel{ID: ev.ChannelID, Type: ev.ChannelType}
	if ch, chErr := store.GetChannelByID(ev.ChannelID); chErr == nil && ch.Type == "channel" {
		channel.SetAccess(ch.Access())
	}
	access := channel.Access()

	eligible := make(map[string][]byte, len(targets))
	for _, t := range targets {
		if !checkPolicyChannelAccess(polRel, t.authIdentity, ev.ChannelUUID, ev.ChannelName, access, "read") {
			continue
		}
		if ok, err := memberOrOpen(store, polRel, t.authIdentity, channel, t.identityID); err == nil && ok {
			eligible[t.username] = frame(authorizer{store, polRel}.viewer(t.username).among(assets))
		}
	}

	h.mu.RLock()
	for uname, conns := range h.clients {
		data := eligible[uname]
		if data == nil {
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

// wsEnvelope is workfort.sharkfin.v1.SocketFrame with its data still typed:
// SocketFrame holds it as an open document, which would lose the types.
type wsEnvelope struct {
	Type string      `json:"type"`
	D    interface{} `json:"d,omitempty"`
	Ref  string      `json:"ref,omitempty"`
	OK   *bool       `json:"ok,omitempty"`
}

// marshalEvent encodes an event frame with d, a generated message or clientJSON.
func marshalEvent(eventType string, d any) []byte {
	data, err := json.Marshal(wsEnvelope{Type: eventType, D: clientValue(d)})
	if err != nil {
		log.Error("ws: encode event", "type", eventType, "err", err)
	}
	return data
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
	data := marshalEvent(event, &sharkfinv1.QuestionClosed{
		Channel:     ev.ChannelName,
		ChannelUuid: ev.ChannelUUID,
		ChannelType: ev.ChannelType,
		MessageId:   ev.MessageID,
		Seq:         ev.MessageSeq,
		Response:    protoAnswer(ev.Response),
		Source:      ev.Source,
	})
	h.sendToChannelReaders(data, ev.ChannelID, ev.ChannelUUID, ev.ChannelName, ev.ChannelType, ev.ChannelAccess, store)
	h.DecisionsChangedForCard(ev.MessageID, ev.ChannelID, store)

	if h.bus != nil {
		h.bus.Publish(domain.Event{Type: event, Payload: payload})
	}
}

// BroadcastPromptOutcome sends a2ui.outcome_updated to every connected client
// that may read the question's channel. Nothing goes to the bus: an outcome is
// no answer, so webhooks and other subscribers don't hear of it.
func (h *Hub) BroadcastPromptOutcome(ev domain.PromptOutcomeEvent, store domain.Store) {
	data := marshalEvent(domain.EventPromptOutcome, &sharkfinv1.PromptOutcomeUpdated{
		Channel:     ev.ChannelName,
		ChannelUuid: ev.ChannelUUID,
		ChannelType: ev.ChannelType,
		MessageId:   ev.MessageID,
		Seq:         ev.MessageSeq,
		Response:    protoAnswer(ev.Response),
	})
	h.sendToChannelReaders(data, ev.ChannelID, ev.ChannelUUID, ev.ChannelName, ev.ChannelType, ev.ChannelAccess, store)
}

// sendToChannelReaders sends data to every connected client that may read
// the channel.
func (h *Hub) sendToChannelReaders(data []byte, channelID int64, channelUUID, channelName, channelType string, access domain.ChannelAccess, store domain.Store) {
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

	if channelType != "channel" {
		access = domain.ChannelAccess{}
	}
	ch := &domain.Channel{ID: channelID, Type: channelType}
	ch.SetAccess(access)
	eligible := make(map[string]bool, len(targets))
	for _, t := range targets {
		if !checkPolicyChannelAccess(polRel, t.authIdentity, channelUUID, channelName, access, "read") {
			continue
		}
		if ok, err := memberOrOpen(store, polRel, t.authIdentity, ch, t.identityID); err == nil && ok {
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
	data := marshalEvent(domain.EventChecklistUpdated, &sharkfinv1.ChecklistUpdated{
		Channel:        ev.ChannelName,
		ChannelUuid:    ev.ChannelUUID,
		ChannelType:    ev.ChannelType,
		MessageId:      ev.MessageID,
		Seq:            ev.MessageSeq,
		ItemId:         ev.ItemID,
		Checked:        ev.Checked,
		By:             ev.By,
		Done:           int32(ev.Done),
		Total:          int32(ev.Total),
		Completed:      ev.Completed,
		ChecklistState: protoChecklistState(ev.State),
	})
	h.sendToChannelReaders(data, ev.ChannelID, ev.ChannelUUID, ev.ChannelName, ev.ChannelType, ev.ChannelAccess, store)
	if h.bus != nil {
		h.bus.Publish(domain.Event{Type: domain.EventChecklistUpdated, Payload: ev})
	}
}
