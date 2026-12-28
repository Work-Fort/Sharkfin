// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"context"
	"errors"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/charmbracelet/log"
	"github.com/google/uuid"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

// pushTiming is separate so that tests needn't wait.
type pushTiming struct {
	coalesce time.Duration // from the first message to its wake
	interval time.Duration // between two wakes of one device
	backoff  time.Duration // after the first failure; doubles
	attempts int
	timeout  time.Duration // of one attempt
	sweep    time.Duration // between removals of expired registrations
}

var defaultPushTiming = pushTiming{
	coalesce: 500 * time.Millisecond, interval: 3 * time.Second,
	backoff: time.Second, attempts: 5, timeout: 15 * time.Second, sweep: time.Hour,
}

const (
	pushQueue    = 1024 // messages waiting to be looked at
	pushParallel = 16   // attempts at the same time
)

// pushNotifier wakes the registered devices of everyone whom a message
// notifies on the mobile surface. A wake only says that there may be something
// new, so all messages that come while one is pending share it. Wakes are best
// effort and don't survive a restart.
type pushNotifier struct {
	store   domain.Store
	policy  *policy.Reloader
	push    *PushConfig
	metrics *Metrics
	timing  pushTiming

	sub    domain.Subscription
	queue  chan domain.MessageEvent
	slots  chan struct{}
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu   sync.Mutex
	jobs map[pushKey]*pushJob
}

type pushKey struct{ identityID, registrationID string }

// pushJob is a device with a wake that is pending or was just sent.
type pushJob struct{ due, high bool }

func newPushNotifier(bus domain.EventBus, store domain.Store, polRel *policy.Reloader, push *PushConfig, metrics *Metrics, timing pushTiming) *pushNotifier {
	ctx, cancel := context.WithCancel(context.Background())
	p := &pushNotifier{
		store: store, policy: polRel, push: push, metrics: metrics, timing: timing,
		sub:   bus.Subscribe(domain.EventMessageNew),
		queue: make(chan domain.MessageEvent, pushQueue),
		slots: make(chan struct{}, pushParallel),
		ctx:   ctx, cancel: cancel,
		jobs: map[pushKey]*pushJob{},
	}
	p.wg.Add(3)
	go p.receive()
	go p.dispatch()
	go p.sweep()
	return p
}

// Close stops pending wakes and waits until none is being sent.
func (p *pushNotifier) Close() {
	p.sub.Close()
	p.cancel()
	p.wg.Wait()
}

// receive empties the bus, which drops events for slow subscribers.
func (p *pushNotifier) receive() {
	defer p.wg.Done()
	defer close(p.queue)
	for evt := range p.sub.Events() {
		msg, ok := evt.Payload.(domain.MessageEvent)
		if !ok {
			continue
		}
		select {
		case p.queue <- msg:
		default:
			p.metrics.RecordNotificationError(sinkPush)
			log.Warn("push: too many messages at once, skipping one", "message_id", msg.MessageID)
		}
	}
}

func (p *pushNotifier) dispatch() {
	defer p.wg.Done()
	for msg := range p.queue {
		if p.ctx.Err() == nil {
			p.handleMessage(msg)
		}
	}
}

func (p *pushNotifier) sweep() {
	defer p.wg.Done()
	for {
		if err := p.store.PruneExpiredPushRegistrations(time.Now()); err != nil {
			log.Warn("push: remove expired registrations", "err", err)
		}
		if !p.sleep(p.timing.sweep) {
			return
		}
	}
}

// handleMessage wakes the devices that msg notifies, by the rules of
// /notifications/subscribe?surface=mobile.
func (p *pushNotifier) handleMessage(msg domain.MessageEvent) {
	ref := msg.ChannelUUID
	if ref == "" {
		ref = msg.ChannelName
	}
	ch, err := p.store.GetChannelByRef(ref)
	if err != nil {
		return
	}
	targets, err := p.store.ListPushTargets(ch.ID, msg.MessageID, time.Now())
	if err != nil {
		p.metrics.RecordNotificationError(sinkPush)
		log.Warn("push: list devices", "message_id", msg.MessageID, "err", err)
		return
	}
	// Targets are ordered by identity.
	var ident *domain.Identity
	var n *notificationPayload
	for _, reg := range targets {
		if ident == nil || ident.ID != reg.IdentityID {
			n = nil
			if ident, err = p.store.GetIdentityByID(reg.IdentityID); err != nil {
				ident = nil
				continue
			}
			if ident.Username != msg.From && !ident.IsDeactivated() {
				mode := storedNotifyMode(p.store, ident.Username, ident.ID, domain.NotifySurfaceMobile)
				n, _ = classifyNotificationForMode(p.store, msg, ident.Username, ident.ID, mode, false)
			}
		}
		if n == nil || p.push.sender(reg.Transport) == nil {
			continue
		}
		if !checkPolicyChannelAccess(p.policy, pushPrincipal(ident, reg), ch.UUID, ch.Name, ch.Access(), "read") {
			continue
		}
		p.wake(pushKey{reg.IdentityID, reg.ID}, n.Urgency != domain.UrgencyPassive)
	}
}

// pushPrincipal is the login that made a registration, as the policy sees it.
func pushPrincipal(ident *domain.Identity, reg domain.PushRegistration) auth.Identity {
	who := auth.Identity{ID: ident.AuthID, Username: ident.Username, Type: ident.Type, External: ident.External, Groups: reg.Groups}
	if ident.Role == domain.RoleSuperAdmin && !ident.External {
		who = ensureSuperAdminGroups(who)
	}
	return who
}

// wake makes sure that a wake is sent after now.
func (p *pushNotifier) wake(key pushKey, high bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	job, running := p.jobs[key]
	if !running {
		job = &pushJob{}
		p.jobs[key] = job
		p.wg.Add(1) // only dispatch calls this, so Close still waits
		go p.run(key, job)
	}
	job.due, job.high = true, job.high || high
}

// run sends the wakes of one device, one after the other, until none is due.
func (p *pushNotifier) run(key pushKey, job *pushJob) {
	defer p.wg.Done()
	for p.sleep(p.timing.coalesce) {
		p.mu.Lock()
		high := job.high
		// What comes from here on needs another wake: the device may already
		// be reading.
		job.due, job.high = false, false
		p.mu.Unlock()

		p.deliver(key, high)
		if !p.sleep(p.timing.interval) {
			return
		}
		p.mu.Lock()
		if !job.due {
			delete(p.jobs, key)
			p.mu.Unlock()
			return
		}
		p.mu.Unlock()
	}
}

// deliver tries one wake until it is accepted or there is no use in trying. It
// returns only after the wait that a failure asks for.
func (p *pushNotifier) deliver(key pushKey, high bool) {
	wake := domain.PushWake{High: high, IdempotencyKey: uuid.NewString()}
	for attempt := range p.timing.attempts {
		// Read again every time: the user may have signed out, or the device
		// may have a new grant.
		reg, err := p.store.GetPushTarget(key.identityID, key.registrationID, time.Now())
		if errors.Is(err, domain.ErrPushRegistrationNotFound) {
			return
		}
		if err == nil {
			var ident *domain.Identity
			if ident, err = p.store.GetIdentityByID(key.identityID); err == nil && ident.IsDeactivated() {
				return
			}
		}
		if err == nil {
			err = p.send(*reg, wake)
		}
		switch {
		case err == nil, p.ctx.Err() != nil:
			return
		case errors.Is(err, domain.ErrPushGone):
			removed, err := p.store.DeletePushGrant(*reg)
			log.Info("push: device is gone", "registration_id", reg.ID, "generation", reg.Generation, "removed", removed, "err", err)
			return
		case errors.Is(err, domain.ErrPushGrantRefused):
			p.metrics.RecordNotificationError(sinkPush)
			log.Warn("push: grant refused, not using it any more", "registration_id", reg.ID, "generation", reg.Generation)
			if err := p.store.SuspendPushGrant(*reg, time.Now()); err != nil {
				log.Error("push: suspend grant", "registration_id", reg.ID, "err", err)
			}
			return
		}
		p.metrics.RecordNotificationError(sinkPush)
		log.Warn("push: wake failed", "registration_id", key.registrationID, "attempt", attempt+1, "err", err)
		if errors.Is(err, domain.ErrPushRejected) {
			return
		}
		wait := p.timing.backoff << attempt
		wait += rand.N(wait/2 + 1)
		if later := (*domain.PushRetryLaterError)(nil); errors.As(err, &later) {
			wait = max(wait, later.After)
		}
		if !p.sleep(wait) {
			return
		}
	}
}

func (p *pushNotifier) send(reg domain.PushRegistration, w domain.PushWake) error {
	sender := p.push.sender(reg.Transport)
	if sender == nil {
		return domain.ErrPushRejected
	}
	select {
	case p.slots <- struct{}{}:
		defer func() { <-p.slots }()
	case <-p.ctx.Done():
		return p.ctx.Err()
	}
	ctx, cancel := context.WithTimeout(p.ctx, p.timing.timeout)
	defer cancel()
	return sender.Wake(ctx, reg, w)
}

// sleep waits for d; false when the notifier is closed.
func (p *pushNotifier) sleep(d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return p.ctx.Err() == nil
	case <-p.ctx.Done():
		return false
	}
}
