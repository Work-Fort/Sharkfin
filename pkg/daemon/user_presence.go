// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"context"
	"time"

	"github.com/charmbracelet/log"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// What others see of a person's presence: whether they are away, and nothing
// while they appear offline.
//
// A person is away once none of their connections has reported input in the
// Sharkfin UI (ui_activity) for the timeout. Only the server decides: a client
// that is closed, hidden or frozen just stops reporting. Until a person's first
// ui_activity they have the state their client set with set_state, as clients
// from before ui_activity do. Agents and services always have the state they set.

const (
	awaySweepInterval   = time.Second
	statusSweepInterval = 5 * time.Second
)

// personPresence is what the hub knows about one person who has connected.
type personPresence struct {
	preference *uint32 // see domain.UserProfile.AutoAwayTimeout
	// lastInput is the last input on connections that are closed now; open ones
	// have their own. It stays, so that reconnecting neither restarts nor cuts
	// short the countdown.
	lastInput time.Time
	// told is the state others were last told.
	told PresenceState
}

// interactive reports whether a person can use Sharkfin's UI on the connection.
func (c *WSClient) interactive() bool {
	return c.identityType == domain.IdentityTypeUser && !c.notificationsOnly
}

// loadPreference reads the auto-away preference of a person who connects.
func (h *Hub) loadPreference(c *WSClient) *uint32 {
	h.mu.RLock()
	store := h.directory
	h.mu.RUnlock()
	if store == nil {
		return nil
	}
	p, err := store.GetUserProfile(c.identityID)
	if err != nil {
		log.Warn("presence: read auto-away preference", "user", c.username, "err", err)
	}
	return p.AutoAwayTimeout
}

// personConnected remembers that a person connected.
func (h *Hub) personConnected(c *WSClient) {
	if c.identityType != domain.IdentityTypeUser {
		return
	}
	h.awayMu.Lock()
	defer h.awayMu.Unlock()
	preference := h.loadPreference(c)
	h.mu.Lock()
	defer h.mu.Unlock()
	p := h.people[c.username]
	if p == nil {
		p = &personPresence{}
		h.people[c.username] = p
	}
	p.preference = preference
}

// personLeftLocked keeps the last input of a connection that closes.
func (h *Hub) personLeftLocked(c *WSClient) {
	if p := h.people[c.username]; p != nil && c.lastInput.After(p.lastInput) {
		p.lastInput = c.lastInput
	}
}

// setPerson starts or stops treating username as a person, after an admin
// changed the type of the identity.
func (h *Hub) setPerson(username, identityType string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.clients[username] {
		c.identityType = identityType
	}
	if identityType != domain.IdentityTypeUser {
		delete(h.people, username)
	} else if h.people[username] == nil {
		h.people[username] = &personPresence{}
	}
}

// shownLocked returns the state others see of an online user whose own state is
// set.
func (h *Hub) shownLocked(username string, set PresenceState) PresenceState {
	p := h.people[username]
	if p == nil {
		return set
	}
	last, open := p.lastInput, false
	for c := range h.clients[username] {
		if c.interactive() {
			open = true
			if c.lastInput.After(last) {
				last = c.lastInput
			}
		}
	}
	timeout := time.Duration(h.awayPolicy.Effective(p.preference)) * time.Second
	active := false
	switch {
	case timeout == 0 && open:
		active = true
	case last.IsZero():
		return set
	case timeout > 0:
		active = h.now().Sub(last) < timeout
	}
	switch {
	case !active:
		return PresenceState{State: PresenceStateIdle, UpdatedAt: set.UpdatedAt}
	case set.State == PresenceStateWorking:
		return set
	}
	return PresenceState{State: PresenceStateActive, UpdatedAt: set.UpdatedAt}
}

// UIActivity records input in the Sharkfin UI on a connection. It reports false,
// recording nothing, for one that has no UI.
func (h *Hub) UIActivity(c *WSClient) bool {
	h.mu.Lock()
	if !c.interactive() {
		h.mu.Unlock()
		return false
	}
	now := h.now()
	c.lastInput = now
	h.lastSeen[c.username] = now
	h.mu.Unlock()
	h.refreshPresence(c.username)
	return true
}

// refreshPresence tells the others when what they should see of an online person
// has changed.
func (h *Hub) refreshPresence(username string) {
	h.mu.RLock()
	stale := h.staleLocked(username)
	h.mu.RUnlock()
	if !stale {
		return
	}
	h.tellMu.Lock()
	defer h.tellMu.Unlock()
	h.mu.RLock()
	stale, st := h.staleLocked(username), h.states[username]
	h.mu.RUnlock()
	if stale {
		h.tellPresence(username, true, st.State, st.WorkItem)
	}
}

func (h *Hub) staleLocked(username string) bool {
	p := h.people[username]
	if p == nil || h.connectionCountLocked(username) == 0 {
		return false
	}
	shown := h.shownLocked(username, h.states[username])
	return shown.State != p.told.State || shown.WorkItem != p.told.WorkItem
}

// refreshAll is refreshPresence for everyone.
func (h *Hub) refreshAll() {
	h.mu.RLock()
	var names []string
	for name := range h.people {
		if h.staleLocked(name) {
			names = append(names, name)
		}
	}
	h.mu.RUnlock()
	for _, name := range names {
		h.refreshPresence(name)
	}
}

// SetAutoAwayPolicy applies a policy to everyone now.
func (h *Hub) SetAutoAwayPolicy(p domain.AutoAwayPolicy) {
	h.mu.Lock()
	h.awayPolicy = p
	h.mu.Unlock()
	h.refreshAll()
}

// StoreAutoAwayPolicy stores a policy and applies it to everyone now.
func (h *Hub) StoreAutoAwayPolicy(store domain.Store, p domain.AutoAwayPolicy, byID string) error {
	h.awayMu.Lock()
	defer h.awayMu.Unlock()
	if err := store.SetAutoAwayPolicy(p, byID); err != nil {
		return err
	}
	h.SetAutoAwayPolicy(p)
	return nil
}

// StoreAutoAwayPreference stores a person's preference and applies it now. It
// returns false, changing nothing, while the policy is locked.
func (h *Hub) StoreAutoAwayPreference(store domain.Store, identity *domain.Identity, seconds *uint32) (bool, error) {
	h.awayMu.Lock()
	defer h.awayMu.Unlock()
	ok, err := store.SetAutoAwayPreference(identity.ID, seconds)
	if err != nil || !ok {
		return false, err
	}
	h.mu.Lock()
	if p := h.people[identity.Username]; p != nil {
		p.preference = seconds
	}
	h.mu.Unlock()
	h.refreshPresence(identity.Username)
	return true, nil
}

// tellPresence tells the others about a user's presence, unless the user appears
// offline. The caller holds tellMu.
func (h *Hub) tellPresence(username string, online bool, state, workItem string) {
	h.mu.Lock()
	if online {
		st := h.shownLocked(username, PresenceState{State: state, WorkItem: workItem})
		state, workItem = st.State, st.WorkItem
	}
	if p := h.people[username]; p != nil {
		p.told = PresenceState{}
		if online {
			p.told = PresenceState{State: state, WorkItem: workItem}
		}
	}
	h.mu.Unlock()
	if !h.appearsOffline(username) {
		delete(h.hidden, username)
		h.sendPresence(username, presencePayload(username, online, state, workItem))
	}
}

// appearsOffline reports whether others may not see that username is online.
// While that can't be told, they may not.
func (h *Hub) appearsOffline(username string) bool {
	h.mu.RLock()
	store := h.directory
	h.mu.RUnlock()
	if store == nil {
		return false
	}
	p, err := store.GetUserProfileByUsername(username)
	if err != nil {
		log.Error("presence: read profile", "user", username, "err", err)
		return true
	}
	return p.AppearOffline
}

// AppearOfflineChanged tells the others that a user who is online has begun or
// stopped appearing offline. Call it after storing that.
func (h *Hub) AppearOfflineChanged(username string, online bool) {
	if !online {
		return
	}
	h.tellMu.Lock()
	defer h.tellMu.Unlock()
	if h.appearsOffline(username) {
		if !h.hidden[username] {
			h.hidden[username] = true
			h.sendPresence(username, presencePayload(username, false, "", ""))
		}
		return
	}
	st := h.GetPresenceState(username)
	h.tellPresence(username, true, st.State, st.WorkItem)
}

// profileSweeper marks people away and clears expired statuses on time.
type profileSweeper struct {
	cancel context.CancelFunc
	done   chan struct{}
}

func (s *profileSweeper) Close() {
	s.cancel()
	<-s.done
}

func newProfileSweeper(h *Hub, store domain.Store) *profileSweeper {
	ctx, cancel := context.WithCancel(context.Background())
	s := &profileSweeper{cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(s.done)
		away, status := time.NewTicker(awaySweepInterval), time.NewTicker(statusSweepInterval)
		defer away.Stop()
		defer status.Stop()
		h.expireStatuses(store)
		for {
			select {
			case <-ctx.Done():
				return
			case <-away.C:
				h.refreshAll()
			case <-status.C:
				h.expireStatuses(store)
			}
		}
	}()
	return s
}

// expireStatuses clears the statuses that have expired and tells the clients.
// Reads never return an expired status, even before this runs.
func (h *Hub) expireStatuses(store domain.Store) {
	names, err := store.ClearExpiredStatuses(h.now())
	if err != nil {
		log.Warn("status: clear expired", "err", err)
	}
	for _, name := range names {
		h.BroadcastUserProfile(name, store)
	}
}
