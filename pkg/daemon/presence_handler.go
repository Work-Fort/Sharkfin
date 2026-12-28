// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"net/http"
	"sync"
	"time"

	"github.com/charmbracelet/log"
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
	live *liveConn
}

// write sends one frame, unless the connection's login has ended.
func (pc *presenceConn) write(msgType int, data []byte, timeout time.Duration) error {
	return pc.live.send(func() error {
		pc.conn.SetWriteDeadline(time.Now().Add(timeout))
		return pc.conn.WriteMessage(msgType, data)
	})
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
	return pc.write(websocket.TextMessage, data, 10*time.Second)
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

// storedIdentity returns the identity that caller signs in as, or nil if it has
// none yet. The provider may have renamed it since.
func storedIdentity(store domain.Store, caller auth.Identity) (*domain.Identity, error) {
	if ident, err := store.GetIdentityByUsername(caller.Username); err == nil {
		return ident, nil
	}
	all, err := store.ListIdentities()
	if err != nil {
		return nil, err
	}
	for i := range all {
		if all[i].AuthID == caller.ID {
			return &all[i], nil
		}
	}
	return nil, nil
}

func (h *PresenceHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	identity, ok := auth.IdentityFromContext(r.Context())
	if !ok {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	identityID := ""
	if h.store != nil {
		if err := auth.CheckSignIn(h.store, identity, h.policy, h.bootstrap); err != nil {
			auth.WriteSignInError(w, err)
			return
		}
		stored, err := storedIdentity(h.store, identity)
		if err != nil {
			log.Error("presence: look up identity", "user", identity.Username, "err", err)
			http.Error(w, "identity lookup failed", http.StatusInternalServerError)
			return
		}
		if stored != nil {
			identityID = stored.ID
		}
	}

	live := h.hub.trackLive(r, h.store, "presence", identity.Username, identityID)
	defer live.release()
	if !live.admit(w) {
		return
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
	pc := &presenceConn{conn: conn, live: live}

	h.mu.Lock()
	h.conns[username] = pc
	h.mu.Unlock()
	var untrack func()
	if h.hub != nil {
		untrack = h.hub.TrackPresence(username)
	}
	leave := func() {
		h.mu.Lock()
		if h.conns[username] == pc {
			delete(h.conns, username)
		}
		h.mu.Unlock()
		if untrack != nil {
			untrack()
		}
	}
	defer leave()
	live.onCut(func() {
		_ = conn.Close()
		leave()
	})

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
			if err := pc.write(websocket.PingMessage, nil, pingInterval); err != nil {
				return
			}
		case <-readDone:
			return
		}
	}
}
