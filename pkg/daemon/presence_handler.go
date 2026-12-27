// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	auth "github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

type PresenceHandler struct {
	pongTimeout  time.Duration
	pingInterval time.Duration
	store        domain.Store
	hub          *Hub
	policy       *policy.Reloader
	bootstrap    *auth.BootstrapSuperAdmins

	mu    sync.RWMutex
	conns map[string]*presenceConn // username → connection
}

type presenceConn struct {
	conn *websocket.Conn
	mu   sync.Mutex // serializes writes
}

func NewPresenceHandler(pongTimeout time.Duration) *PresenceHandler {
	return &PresenceHandler{
		pongTimeout:  pongTimeout,
		pingInterval: pongTimeout / 2,
		conns:        make(map[string]*presenceConn),
	}
}

// SetStore configures optional dynamic DB settings lookup for presence_timeout.
func (h *PresenceHandler) SetStore(store domain.Store) {
	h.store = store
}

// SetReservedNames configures who may tell that a username is not for external
// callers. Both may be nil.
func (h *PresenceHandler) SetReservedNames(pol *policy.Reloader, boot *auth.BootstrapSuperAdmins) {
	h.policy, h.bootstrap = pol, boot
}

// SetHub wires the hub so /presence connections count toward unified online
// status and last-seen tracking. Optional (nil-safe for unit tests).
func (h *PresenceHandler) SetHub(hub *Hub) {
	h.hub = hub
}

// presenceIsOnline is a nil-safe listenChecker.IsOnline.
func presenceIsOnline(p listenChecker, username string) bool {
	return p != nil && p.IsOnline(username)
}

func (h *PresenceHandler) effectivePongTimeout() time.Duration {
	return resolveDurationSetting(h.store, domain.SettingPresenceTimeout, h.pongTimeout, 5*time.Second)
}

func (h *PresenceHandler) SendNotification(username string, data []byte) error {
	h.mu.RLock()
	pc, ok := h.conns[username]
	h.mu.RUnlock()
	if !ok {
		return nil
	}
	pc.mu.Lock()
	defer pc.mu.Unlock()
	pc.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return pc.conn.WriteMessage(websocket.TextMessage, data)
}

func (h *PresenceHandler) IsOnline(username string) bool {
	if h == nil {
		return false
	}
	h.mu.RLock()
	_, ok := h.conns[username]
	h.mu.RUnlock()
	return ok
}

func (h *PresenceHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	identity, ok := auth.IdentityFromContext(r.Context())
	if !ok {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	if h.store != nil {
		if err := auth.CheckSignIn(h.store, identity, h.policy, h.bootstrap); err != nil {
			http.Error(w, domain.ErrIdentityConflict.Error(), http.StatusConflict)
			return
		}
	}

	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Time{})
	_ = rc.SetWriteDeadline(time.Time{})

	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()

	username := identity.Username
	pc := &presenceConn{conn: conn}

	h.mu.Lock()
	h.conns[username] = pc
	h.mu.Unlock()
	var untrack func()
	if h.hub != nil {
		untrack = h.hub.TrackPresence(username)
	}
	defer func() {
		h.mu.Lock()
		if h.conns[username] == pc {
			delete(h.conns, username)
		}
		h.mu.Unlock()
		if untrack != nil {
			untrack()
		}
	}()

	pongTimeout := h.effectivePongTimeout()
	pingInterval := pongTimeout / 2

	conn.SetReadDeadline(time.Now().Add(pongTimeout))
	conn.SetPongHandler(func(string) error {
		conn.SetReadDeadline(time.Now().Add(pongTimeout))
		return nil
	})

	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}()

	ticker := time.NewTicker(pingInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			pc.mu.Lock()
			pc.conn.SetWriteDeadline(time.Now().Add(pingInterval))
			err := pc.conn.WriteMessage(websocket.PingMessage, nil)
			pc.mu.Unlock()
			if err != nil {
				return
			}
		case <-readDone:
			return
		}
	}
}
