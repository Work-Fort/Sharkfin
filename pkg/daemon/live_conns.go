// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/charmbracelet/log"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
)

const (
	// defaultLiveSweep is how often idle connections are checked, and so how
	// long one can outlive a revocation made by another instance.
	defaultLiveSweep = 5 * time.Second
	// credentialCheckTimeout limits one look at the store.
	credentialCheckTimeout = 5 * time.Second
)

var errConnCut = errors.New("connection cut off: its login is no longer valid")

// liveConns are the open long-lived connections of all surfaces: /ws,
// /notifications/subscribe, /presence and /api/v1/wake/events. A connection is
// only authenticated when it opens, so this is what ends it when its login ends.
type liveConns struct {
	checker credentialChecker

	mu       sync.Mutex
	conns    map[*liveConn]struct{}
	interval time.Duration
	stop     chan struct{} // nil until the sweep runs
	stopped  chan struct{}
	closed   bool
}

// liveConn is one connection. Everything it sends must go through send.
type liveConn struct {
	reg        *liveConns
	store      domain.Store // nil in tests without one: never checked
	surface    string
	username   string
	authID     string // the caller's auth.Identity.ID
	authMethod string
	tokenHash  string // of the session or API key, if it was opened with one
	// identityID is empty while the caller has no stored identity yet, which
	// only /presence allows.
	identityID atomic.Pointer[string]
	expiresAt  atomic.Pointer[time.Time] // of the session or key, once known

	done     chan struct{} // closed when the connection is cut
	doneOnce sync.Once

	closeMu sync.Mutex
	closer  func() // ends the connection; must unblock a running write

	writeMu sync.Mutex
}

// SetLiveSweep changes how often idle connections are checked. It must be
// called before the first connection.
func (h *Hub) SetLiveSweep(interval time.Duration) {
	h.live.mu.Lock()
	h.live.interval = interval
	h.live.mu.Unlock()
}

// trackLive registers a connection about to be opened for r's caller.
// identityID may be empty if the caller has no stored identity. The caller must
// then admit it, set how to end it with onCut, and release it when it closes.
//
// Registering comes first: a revocation after that finds the connection here,
// and admit sees an earlier one in the store.
func (h *Hub) trackLive(r *http.Request, store domain.Store, surface, username, identityID string) *liveConn {
	caller, _ := auth.IdentityFromContext(r.Context())
	c := &liveConn{store: store, surface: surface, username: username, authID: caller.ID, authMethod: caller.AuthMethod, done: make(chan struct{})}
	c.identityID.Store(&identityID)
	if tok, ok := auth.SessionTokenFromContext(r.Context()); ok {
		c.tokenHash = auth.HashToken(tok)
	}
	if h == nil {
		c.reg = &liveConns{}
		return c
	}
	l := &h.live
	c.reg = l
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.conns == nil {
		l.conns = make(map[*liveConn]struct{})
	}
	l.conns[c] = struct{}{}
	if l.stop == nil && !l.closed {
		if l.interval <= 0 {
			l.interval = defaultLiveSweep
		}
		l.stop, l.stopped = make(chan struct{}), make(chan struct{})
		go l.sweepEvery(l.interval, l.stop, l.stopped)
	}
	return c
}

// admit checks the login of a newly registered connection. If it is no longer
// valid, admit answers the request and returns false.
func (c *liveConn) admit(w http.ResponseWriter) bool {
	reason, err := c.refusal()
	switch {
	case err != nil:
		log.Error("live: check login", "surface", c.surface, "user", c.username, "err", err)
		http.Error(w, "login check unavailable", http.StatusServiceUnavailable)
	case reason == domain.CredentialDeactivated:
		http.Error(w, "Forbidden", http.StatusForbidden)
	case reason != "" || c.isCut():
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
	default:
		return true
	}
	return false
}

// onCut sets how to end the connection. If it was cut already, that is now.
func (c *liveConn) onCut(closer func()) {
	c.closeMu.Lock()
	defer c.closeMu.Unlock()
	if c.isCut() {
		closer()
		return
	}
	c.closer = closer
}

// release forgets a connection that closed.
func (c *liveConn) release() {
	c.reg.mu.Lock()
	delete(c.reg.conns, c)
	c.reg.mu.Unlock()
	c.closeMu.Lock()
	c.closer = nil
	c.closeMu.Unlock()
}

func (c *liveConn) isCut() bool {
	select {
	case <-c.done:
		return true
	default:
		return false
	}
}

// cut ends the connection. Once it returns, nothing more is sent. It must not
// be called from within send's write.
func (c *liveConn) cut(reason string) {
	c.doneOnce.Do(func() {
		close(c.done)
		log.Info("live: cut off", "surface", c.surface, "user", c.username, "auth", c.authMethod, "reason", reason)
	})
	c.closeMu.Lock()
	if c.closer != nil {
		c.closer()
		c.closer = nil
	}
	c.closeMu.Unlock()
	// Wait for a write that began before done was closed.
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
}

// valid checks the login against the store, and cuts the connection when it has
// ended or can't be checked.
func (c *liveConn) valid() bool {
	if c.isCut() {
		return false
	}
	reason, err := c.refusal()
	if err != nil {
		log.Error("live: check login", "surface", c.surface, "user", c.username, "err", err)
		reason = "login check failed"
	}
	if reason != "" {
		c.cut(reason)
	}
	return !c.isCut()
}

// send runs write if the login is still valid.
func (c *liveConn) send(write func() error) error {
	if !c.valid() {
		return errConnCut
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if c.isCut() {
		return errConnCut
	}
	return write()
}

// ref returns what to look up, and false when there is nothing yet.
func (c *liveConn) ref() (domain.CredentialRef, bool) {
	if c.store == nil {
		return domain.CredentialRef{}, false
	}
	id := *c.identityID.Load()
	if id == "" {
		ident, err := c.store.GetIdentityByUsername(c.username)
		if err != nil {
			return domain.CredentialRef{}, false
		}
		id = ident.ID
		c.identityID.Store(&id)
	}
	return domain.CredentialRef{IdentityID: id, TokenHash: c.tokenHash}, true
}

func (c *liveConn) refusal() (string, error) {
	ref, ok := c.ref()
	if !ok {
		return "", nil
	}
	if c.expired(time.Now()) {
		return domain.CredentialExpired, nil
	}
	st, err := c.reg.checker.check(c.store, ref)
	if err != nil {
		return "", err
	}
	return c.judge(ref, st), nil
}

func (c *liveConn) judge(ref domain.CredentialRef, st domain.CredentialState) string {
	if ref.TokenHash != "" && st.TokenActive {
		c.expiresAt.Store(&st.ExpiresAt)
	}
	return st.Refusal(ref, time.Now())
}

func (c *liveConn) expired(now time.Time) bool {
	t := c.expiresAt.Load()
	return t != nil && !now.Before(*t)
}

// cutWhere cuts every connection that match selects.
func (l *liveConns) cutWhere(reason string, match func(*liveConn) bool) {
	var hit []*liveConn
	for _, c := range l.snapshot() {
		if match(c) {
			hit = append(hit, c)
		}
	}
	// A slow peer must not delay the others.
	var wg sync.WaitGroup
	for _, c := range hit {
		wg.Go(func() { c.cut(reason) })
	}
	wg.Wait()
}

func (l *liveConns) snapshot() []*liveConn {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]*liveConn, 0, len(l.conns))
	for c := range l.conns {
		out = append(out, c)
	}
	return out
}

// cutIdentity ends every connection of a deactivated identity.
func (h *Hub) cutIdentity(ident *domain.Identity) {
	if h == nil {
		return
	}
	h.live.cutWhere(domain.CredentialDeactivated, func(c *liveConn) bool { return c.belongsTo(ident) })
}

// cutSessions ends the identity's connections opened with a session or API key.
func (h *Hub) cutSessions(ident *domain.Identity) {
	if h == nil {
		return
	}
	h.live.cutWhere("sessions revoked", func(c *liveConn) bool { return c.authMethod == "session" && c.belongsTo(ident) })
}

// cutToken ends the connections opened with one session or API key.
func (h *Hub) cutToken(tokenHash string) {
	if h == nil || tokenHash == "" {
		return
	}
	h.live.cutWhere(domain.CredentialRevoked, func(c *liveConn) bool { return c.tokenHash == tokenHash })
}

func (c *liveConn) belongsTo(ident *domain.Identity) bool {
	id := *c.identityID.Load()
	if id != "" {
		return id == ident.ID
	}
	return c.username == ident.Username || (c.authID != "" && c.authID == ident.AuthID)
}

// sweepEvery finds what no handler of this instance knows of: expiry, and
// revocations by another instance or the command line.
func (l *liveConns) sweepEvery(interval time.Duration, stop <-chan struct{}, stopped chan<- struct{}) {
	defer close(stopped)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			l.sweep()
		}
	}
}

func (l *liveConns) sweep() {
	type batch struct {
		conns []*liveConn
		refs  []domain.CredentialRef
	}
	batches := map[domain.Store]*batch{} // one, except in tests
	ended := map[*liveConn]string{}
	now := time.Now()
	for _, c := range l.snapshot() {
		if c.expired(now) {
			ended[c] = domain.CredentialExpired
			continue
		}
		ref, ok := c.ref()
		if !ok {
			continue
		}
		b := batches[c.store]
		if b == nil {
			b = &batch{}
			batches[c.store] = b
		}
		b.conns, b.refs = append(b.conns, c), append(b.refs, ref)
	}
	for store, b := range batches {
		ctx, cancel := context.WithTimeout(context.Background(), credentialCheckTimeout)
		states, err := store.CredentialStates(ctx, b.refs)
		cancel()
		if err != nil {
			// They stay open but get nothing: send checks again.
			log.Error("live: check logins", "count", len(b.refs), "err", err)
			continue
		}
		for i, c := range b.conns {
			if reason := c.judge(b.refs[i], states[i]); reason != "" {
				ended[c] = reason
			}
		}
	}
	var wg sync.WaitGroup
	for c, reason := range ended {
		wg.Go(func() { c.cut(reason) })
	}
	wg.Wait()
}

// close stops the sweep and waits for a running one.
func (l *liveConns) close() {
	l.mu.Lock()
	stop, stopped := l.stop, l.stopped
	if stop != nil && !l.closed {
		close(stop)
	}
	l.closed = true
	l.mu.Unlock()
	if stopped != nil {
		<-stopped
	}
}

// cutAll ends every open connection.
func (l *liveConns) cutAll(reason string) {
	l.mu.Lock()
	conns := make([]*liveConn, 0, len(l.conns))
	for c := range l.conns {
		conns = append(conns, c)
	}
	l.mu.Unlock()
	var wg sync.WaitGroup
	for _, c := range conns {
		wg.Go(func() { c.cut(reason) })
	}
	wg.Wait()
}

// credentialChecker looks up credentials. Checks that arrive while a query runs
// share the next one, so a broadcast to many connections takes a few queries
// rather than one each. A check never uses a query that began before it.
type credentialChecker struct {
	mu   sync.Mutex
	next map[domain.Store]*credentialBatch // not started yet
	run  sync.Mutex                        // held during a query
}

type credentialBatch struct {
	refs   []domain.CredentialRef
	states []domain.CredentialState
	err    error
	done   chan struct{}
}

func (k *credentialChecker) check(store domain.Store, ref domain.CredentialRef) (domain.CredentialState, error) {
	k.mu.Lock()
	b := k.next[store]
	first := b == nil
	if first {
		b = &credentialBatch{done: make(chan struct{})}
		if k.next == nil {
			k.next = map[domain.Store]*credentialBatch{}
		}
		k.next[store] = b
	}
	i := len(b.refs)
	b.refs = append(b.refs, ref)
	k.mu.Unlock()

	if first {
		k.run.Lock()
		k.mu.Lock()
		delete(k.next, store)
		k.mu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), credentialCheckTimeout)
		b.states, b.err = store.CredentialStates(ctx, b.refs)
		cancel()
		k.run.Unlock()
		close(b.done)
	}
	<-b.done
	if b.err != nil {
		return domain.CredentialState{}, b.err
	}
	return b.states[i], nil
}
