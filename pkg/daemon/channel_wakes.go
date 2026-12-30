// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"cmp"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/Work-Fort/Proto/wire"
	"github.com/charmbracelet/log"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

const (
	wakeEventOfflineChannelMessage = "offline_channel_message"

	defaultWakeListPage = 50
	maxWakeListPage     = 200

	channelWakePruneInterval = time.Hour
	channelWakePruneBatch    = 500
	minChannelWakeReplay     = time.Minute
)

// storedCaller is ident as a caller, without the groups of a login token, which
// aren't known outside its own requests.
func storedCaller(ident *domain.Identity) auth.Identity {
	return auth.Identity{ID: ident.AuthID, Username: ident.Username, DisplayName: ident.DisplayName, Type: ident.Type, External: ident.External}
}

// callerReads reports whether the caller may read ch.
func callerReads(store domain.Store, polRel *policy.Reloader, caller auth.Identity, identityID string, ch *domain.Channel) (bool, error) {
	if ch.Type != "dm" && !checkPolicyChannelAccess(polRel, caller, ch.UUID, ch.Name, ch.Access(), "read") {
		return false, nil
	}
	return memberOrOpen(store, polRel, caller, ch, identityID)
}

// canChannelWake reports whether ident can be opted in for ch: an active,
// internal agent that can read it and doesn't run for one job only.
func canChannelWake(store domain.Store, polRel *policy.Reloader, ident *domain.Identity, ch *domain.Channel) (bool, error) {
	if !ident.IsInternalAgent() || ident.IsEphemeralWorker() {
		return false, nil
	}
	return callerReads(store, polRel, storedCaller(ident), ident.ID, ch)
}

// channelWakesFor decides which offline agents a post wakes because they opted
// in for its channel, and records that for each, so that the agent gets the post
// when it connects. fromType is the verified type of the sender, or "". Whatever
// doesn't hold or can't be determined means no wake.
func (h *RESTHandler) channelWakesFor(channelID int64, fromType string, msg domain.MessageEvent) []domain.ChannelWake {
	pol := h.policy.Current()
	if pol == nil || fromType != domain.IdentityTypeUser || msg.ChannelType != "channel" || msg.MessageID <= 0 || msg.MessageSeq <= 0 {
		return nil
	}
	fail := func(what string, err error) {
		log.Error("channel wake: "+what, "message", msg.MessageID, "err", err)
	}
	optIns, err := h.store.ListChannelWakesOfChannel(channelID)
	if err != nil {
		fail("list opt-ins", err)
		return nil
	}
	if len(optIns) == 0 {
		return nil
	}
	sender, err := h.store.GetIdentityByUsername(msg.From)
	if err != nil {
		fail("get sender", err)
		return nil
	}
	fromSubject := cmp.Or(msg.FromSubject, sender.AuthID)
	if sender.Type != domain.IdentityTypeUser || sender.External || sender.IsDeactivated() || h.actors.external.Has(fromSubject) ||
		!pol.CanTriggerWake(policy.Person{Subject: fromSubject, Username: sender.Username, Granted: msg.FromGranted}) {
		return nil
	}
	ch, err := h.store.GetChannelByID(channelID)
	if err != nil {
		fail("get channel", err)
		return nil
	}
	if ch.Type != "channel" || ch.IsArchived() {
		return nil
	}
	var wakes []domain.ChannelWake
	for _, o := range optIns {
		t, err := h.store.GetIdentityByID(o.IdentityID)
		if err != nil {
			fail("get agent", err)
			continue
		}
		if !pol.CanWakeTarget(targetPerson(*t), t.Type) || presenceEntryFor(h.hub, h.presence, *t).Online {
			continue
		}
		if ok, err := canChannelWake(h.store, h.policy, t, ch); err != nil {
			fail("check agent", err)
			continue
		} else if !ok {
			continue
		}
		wakes = append(wakes, domain.ChannelWake{IdentityID: t.ID, Username: t.Username, Generation: o.Generation})
	}
	if len(wakes) == 0 {
		return nil
	}
	// Without the record the agent would start and find nothing.
	recorded, err := h.store.RecordChannelWakes(msg.MessageID, wakes, time.Now())
	if err != nil {
		fail("record", err)
		return nil
	}
	return recorded
}

// channelWakeNotification is the ordinary notification for a post that woke
// identityID while it was offline, whatever its notification levels say, or nil.
// Everything but that it was offline is checked again.
func (h *WSHandler) channelWakeNotification(msg domain.MessageEvent, caller auth.Identity, identityID string, wantFull bool) *notificationPayload {
	n, err := h.checkChannelWake(msg, caller, identityID, wantFull)
	if err != nil {
		log.Warn("notifications: channel wake", "user", caller.Username, "message", msg.MessageID, "err", err)
	}
	return n
}

func (h *WSHandler) checkChannelWake(msg domain.MessageEvent, caller auth.Identity, identityID string, wantFull bool) (*notificationPayload, error) {
	pol := h.policy.Current()
	if pol == nil {
		return nil, nil
	}
	if ok, err := h.store.HasChannelWakeDelivery(msg.MessageID, identityID); err != nil || !ok {
		return nil, err
	}
	ident, err := h.store.GetIdentityByID(identityID)
	if err != nil {
		return nil, err
	}
	if !ident.IsInternalAgent() || ident.IsEphemeralWorker() || !pol.CanWakeTarget(targetPerson(*ident), ident.Type) {
		return nil, nil
	}
	ch, err := h.store.GetChannelByRef(cmp.Or(msg.ChannelUUID, msg.ChannelName))
	if err != nil {
		return nil, err
	}
	if ch.Type != "channel" || ch.IsArchived() {
		return nil, nil
	}
	if ok, err := callerReads(h.store, h.policy, caller, identityID, ch); err != nil || !ok {
		return nil, err
	}
	settings, err := h.store.GetChannelNotify(ch.ID, identityID)
	if err != nil {
		return nil, err
	}
	msg.Body, msg.CustomContent = msg.Redact(msg.Body, authorizer{h.store, h.policy}.viewer(ident.Username).sees)
	title, urgency := "New message in #"+msg.ChannelName, domain.UrgencyPassive
	if isTargetMentioned(ident.Username, identityID, msg.Mentions, msg.MentionIdentityIDs) {
		title, urgency = "Mention in #"+ch.Label(), domain.UrgencyActive
	}
	n := newNotification(ch, msg, title, urgency, settings.Critical, wantFull)
	n.Sound = notificationSoundFor(n.Urgency)
	n.CardAction = cardActionFromMetadata(msg.Metadata)
	return n, nil
}

// --- Opt-ins ---

var (
	errWakeChannelNotFound = &channelRenameError{status: http.StatusNotFound, message: "channel not found"}
	errWakeNotAgent        = &channelRenameError{status: http.StatusForbidden, message: "only agents of this server can be woken by channel messages"}
	errWakeChannelKind     = &channelRenameError{status: http.StatusBadRequest, message: "direct messages and archived channels can't wake agents"}
	errWakeOperator        = &channelRenameError{status: http.StatusForbidden, message: "permission denied: " + policy.CapPolicyDelegate}
	errWakeUserNotFound    = &channelRenameError{status: http.StatusNotFound, message: "user not found"}
	errWakeIneligible      = &channelRenameError{status: http.StatusBadRequest, message: "the user must be an active agent that can read the channel"}
	errWakeCursor          = &channelRenameError{status: http.StatusBadRequest, message: "invalid cursor"}
	errWakeLimit           = &channelRenameError{status: http.StatusBadRequest, message: fmt.Sprintf("limit must be between 0 and %d", maxWakeListPage)}
)

// wakeCall is one request about opt-ins.
type wakeCall struct {
	h        *RESTHandler
	r        *http.Request
	caller   auth.Identity
	identity *domain.Identity
}

// serveWakes answers a request about opt-ins; see servePrivate.
func (h *RESTHandler) serveWakes(w http.ResponseWriter, r *http.Request, do func(c *wakeCall) (proto.Message, error)) {
	h.servePrivate(w, r, "channel wakes", func(caller auth.Identity, identity *domain.Identity) (proto.Message, error) {
		return do(&wakeCall{h: h, r: r, caller: caller, identity: identity})
	})
}

// servePrivate answers a request about something of the caller, which nobody may
// cache: 200 with what do returns, or 204 when that is nil. what names it in
// errors.
func (h *RESTHandler) servePrivate(w http.ResponseWriter, r *http.Request, what string, do func(caller auth.Identity, identity *domain.Identity) (proto.Message, error)) {
	w.Header().Set("Cache-Control", "private, no-store")
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	res, err := do(caller, identity)
	var refused *channelRenameError
	switch {
	case errors.As(err, &refused):
		http.Error(w, refused.message, refused.status)
	case err != nil:
		log.Error("rest: "+what, "user", identity.Username, "err", err)
		http.Error(w, what+" failed", http.StatusInternalServerError)
	case res == nil:
		w.WriteHeader(http.StatusNoContent)
	default:
		body, err := wire.Marshal(res)
		if err != nil {
			log.Error("rest: encode "+what, "err", err)
			http.Error(w, what+" failed", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(body)
	}
}

// channel returns the channel the path names. One the caller can't read is not
// found.
func (c *wakeCall) channel() (*domain.Channel, error) {
	ch, err := c.h.store.GetChannelByRef(c.r.PathValue("channel"))
	if errors.Is(err, domain.ErrChannelNotFound) {
		return nil, errWakeChannelNotFound
	}
	if err != nil {
		return nil, err
	}
	if ok, err := callerReads(c.h.store, c.h.policy, c.caller, c.identity.ID, ch); err != nil {
		return nil, err
	} else if !ok {
		return nil, errWakeChannelNotFound
	}
	return ch, nil
}

// operated is channel for an operator.
func (c *wakeCall) operated() (*domain.Channel, error) {
	ch, err := c.channel()
	if err != nil {
		return nil, err
	}
	ok, err := authorizer{c.h.store, c.h.policy}.Has(c.identity.Username, "manage_roles")
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errWakeOperator
	}
	return ch, nil
}

func (c *wakeCall) turnOn(ch *domain.Channel, identityID string) (domain.ChannelWakeOptIn, error) {
	o, changed, err := c.h.store.SetChannelWake(ch.ID, identityID, time.Now())
	if err == nil && changed {
		c.audit(ch, identityID, true)
	}
	return o, err
}

func (c *wakeCall) turnOff(ch *domain.Channel, identityID string) error {
	changed, err := c.h.store.RemoveChannelWake(ch.ID, identityID)
	if err == nil && changed {
		c.audit(ch, identityID, false)
	}
	return err
}

func (c *wakeCall) audit(ch *domain.Channel, identityID string, on bool) {
	log.Info("audit: channel wake", "actor", c.identity.ID, "actor_name", c.identity.Username,
		"channel", ch.UUID, "identity", identityID, "on", on)
}

// wakeListCursor is where a page ended. It only continues the same list for the
// same caller.
type wakeListCursor struct {
	Caller  string    `json:"c"`
	Channel string    `json:"ch,omitempty"`
	At      time.Time `json:"t"`
	ID      string    `json:"i"`
}

// wakeRow is a row of a list, with the ID that orders opt-ins of the same time.
type wakeRow[T any] struct {
	at    time.Time
	id    string
	value T
}

func (r wakeRow[T]) compare(at time.Time, id string) int {
	return cmp.Or(r.at.Compare(at), cmp.Compare(r.id, id))
}

// wakePage sorts rows and returns the page asked for. scope is what a cursor is
// bound to.
func wakePage[T any](rows []wakeRow[T], limit int32, cursor string, scope wakeListCursor) (page []T, next string, err error) {
	if cursor != "" {
		var c wakeListCursor
		raw, err := base64.RawURLEncoding.DecodeString(cursor)
		if err != nil || json.Unmarshal(raw, &c) != nil || c.Caller != scope.Caller || c.Channel != scope.Channel || c.ID == "" {
			return nil, "", errWakeCursor
		}
		rows = slices.DeleteFunc(rows, func(r wakeRow[T]) bool { return r.compare(c.At, c.ID) <= 0 })
	}
	slices.SortFunc(rows, func(a, b wakeRow[T]) int { return a.compare(b.at, b.id) })
	if size := int(cmp.Or(limit, defaultWakeListPage)); len(rows) > size {
		rows = rows[:size]
		scope.At, scope.ID = rows[size-1].at, rows[size-1].id
		raw, err := json.Marshal(scope)
		if err != nil {
			return nil, "", err
		}
		next = base64.RawURLEncoding.EncodeToString(raw)
	}
	for _, r := range rows {
		page = append(page, r.value)
	}
	return page, next, nil
}

func checkWakeLimit(limit int32) error {
	if limit < 0 || limit > maxWakeListPage {
		return errWakeLimit
	}
	return nil
}

func wakeQueryError(err error) error {
	return &channelRenameError{status: http.StatusBadRequest, message: err.Error()}
}

func wakeChannelToProto(ch *domain.Channel, o domain.ChannelWakeOptIn) *sharkfinv1.WakeChannel {
	return &sharkfinv1.WakeChannel{ChannelUuid: ch.UUID, Channel: ch.Name, Archived: ch.IsArchived(), CreatedAt: timestamppb.New(o.CreatedAt)}
}

// --- GET /api/v1/me/wake-channels ---

func (h *RESTHandler) handleListWakeChannels(w http.ResponseWriter, r *http.Request) {
	h.serveWakes(w, r, func(c *wakeCall) (proto.Message, error) {
		if !c.identity.IsInternalAgent() {
			return nil, errWakeNotAgent
		}
		var q sharkfinv1.ListWakeChannelsRequest
		if err := decodeStorageQuery(r.URL.RawQuery, &q); err != nil {
			return nil, wakeQueryError(err)
		}
		if err := checkWakeLimit(q.GetLimit()); err != nil {
			return nil, err
		}
		optIns, err := h.store.ListChannelWakesOfIdentity(c.identity.ID)
		if err != nil {
			return nil, err
		}
		var rows []wakeRow[*sharkfinv1.WakeChannel]
		for _, o := range optIns {
			ch, err := h.store.GetChannelByID(o.ChannelID)
			if errors.Is(err, domain.ErrChannelNotFound) {
				continue
			}
			if err != nil {
				return nil, err
			}
			if ok, err := callerReads(h.store, h.policy, c.caller, c.identity.ID, ch); err != nil {
				return nil, err
			} else if ok {
				rows = append(rows, wakeRow[*sharkfinv1.WakeChannel]{o.CreatedAt, ch.UUID, wakeChannelToProto(ch, o)})
			}
		}
		page, next, err := wakePage(rows, q.GetLimit(), q.GetCursor(), wakeListCursor{Caller: c.identity.ID})
		if err != nil {
			return nil, err
		}
		return &sharkfinv1.ListWakeChannelsResponse{Channels: page, NextCursor: next}, nil
	})
}

// --- PUT /api/v1/me/wake-channels/{channel} ---

func (h *RESTHandler) handleSetWakeChannel(w http.ResponseWriter, r *http.Request) {
	h.serveWakes(w, r, func(c *wakeCall) (proto.Message, error) {
		if !c.identity.IsInternalAgent() || c.identity.IsEphemeralWorker() {
			return nil, errWakeNotAgent
		}
		ch, err := c.channel()
		if err != nil {
			return nil, err
		}
		if ch.Type != "channel" || ch.IsArchived() {
			return nil, errWakeChannelKind
		}
		o, err := c.turnOn(ch, c.identity.ID)
		if err != nil {
			return nil, err
		}
		return wakeChannelToProto(ch, o), nil
	})
}

// --- DELETE /api/v1/me/wake-channels/{channel} ---

// handleRemoveWakeChannel lets a caller that names the channel by UUID opt out
// in any case, and doesn't tell it whether there is such a channel.
func (h *RESTHandler) handleRemoveWakeChannel(w http.ResponseWriter, r *http.Request) {
	h.serveWakes(w, r, func(c *wakeCall) (proto.Message, error) {
		ref := r.PathValue("channel")
		if !policy.IsUUID(ref) {
			ch, err := c.channel()
			if err != nil {
				return nil, err
			}
			return nil, c.turnOff(ch, c.identity.ID)
		}
		ch, err := h.store.GetChannelByRef(ref)
		if errors.Is(err, domain.ErrChannelNotFound) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		return nil, c.turnOff(ch, c.identity.ID)
	})
}

// --- GET /api/v1/channels/{channel}/wake-agents ---

func (h *RESTHandler) handleListWakeAgents(w http.ResponseWriter, r *http.Request) {
	h.serveWakes(w, r, func(c *wakeCall) (proto.Message, error) {
		ch, err := c.operated()
		if err != nil {
			return nil, err
		}
		var q sharkfinv1.ListWakeAgentsRequest
		if err := decodeStorageQuery(r.URL.RawQuery, &q); err != nil {
			return nil, wakeQueryError(err)
		}
		if err := checkWakeLimit(q.GetLimit()); err != nil {
			return nil, err
		}
		view, err := newDirectoryView(h.store, h.policy, c.caller, c.identity.ID)
		if err != nil {
			return nil, err
		}
		optIns, err := h.store.ListChannelWakesOfChannel(ch.ID)
		if err != nil {
			return nil, err
		}
		var rows []wakeRow[*sharkfinv1.WakeAgent]
		for _, o := range optIns {
			ident, err := h.store.GetIdentityByID(o.IdentityID)
			if err != nil {
				return nil, err
			}
			if !view.sees(*ident) {
				continue
			}
			agent, err := h.wakeAgentToProto(ident, ch, o)
			if err != nil {
				return nil, err
			}
			rows = append(rows, wakeRow[*sharkfinv1.WakeAgent]{o.CreatedAt, ident.ID, agent})
		}
		page, next, err := wakePage(rows, q.GetLimit(), q.GetCursor(), wakeListCursor{Caller: c.identity.ID, Channel: ch.UUID})
		if err != nil {
			return nil, err
		}
		return &sharkfinv1.ListWakeAgentsResponse{Agents: page, NextCursor: next}, nil
	})
}

func (h *RESTHandler) wakeAgentToProto(ident *domain.Identity, ch *domain.Channel, o domain.ChannelWakeOptIn) (*sharkfinv1.WakeAgent, error) {
	ok, err := canChannelWake(h.store, h.policy, ident, ch)
	if err != nil {
		return nil, err
	}
	return &sharkfinv1.WakeAgent{
		IdentityId: ident.ID, Username: ident.Username,
		Eligible: ok, CreatedAt: timestamppb.New(o.CreatedAt),
	}, nil
}

// --- PUT /api/v1/channels/{channel}/wake-agents/{username} ---

func (h *RESTHandler) handleSetWakeAgent(w http.ResponseWriter, r *http.Request) {
	h.serveWakes(w, r, func(c *wakeCall) (proto.Message, error) {
		ch, err := c.operated()
		if err != nil {
			return nil, err
		}
		if ch.Type != "channel" || ch.IsArchived() {
			return nil, errWakeChannelKind
		}
		view, err := newDirectoryView(h.store, h.policy, c.caller, c.identity.ID)
		if err != nil {
			return nil, err
		}
		ident := view.find(h.store, strings.TrimPrefix(r.PathValue("username"), "@"))
		if ident == nil {
			return nil, errWakeUserNotFound
		}
		if ok, err := canChannelWake(h.store, h.policy, ident, ch); err != nil {
			return nil, err
		} else if !ok {
			return nil, errWakeIneligible
		}
		o, err := c.turnOn(ch, ident.ID)
		if err != nil {
			return nil, err
		}
		return h.wakeAgentToProto(ident, ch, o)
	})
}

// --- DELETE /api/v1/channels/{channel}/wake-agents/{username} ---

// handleRemoveWakeAgent checks nothing about the user, so that an operator can
// clean up after agents that lost access.
func (h *RESTHandler) handleRemoveWakeAgent(w http.ResponseWriter, r *http.Request) {
	h.serveWakes(w, r, func(c *wakeCall) (proto.Message, error) {
		ch, err := c.operated()
		if err != nil {
			return nil, err
		}
		ident, err := h.store.GetIdentityByUsername(strings.TrimPrefix(r.PathValue("username"), "@"))
		if err != nil {
			if strings.HasPrefix(err.Error(), "identity not found") {
				return nil, nil
			}
			return nil, err
		}
		return nil, c.turnOff(ch, ident.ID)
	})
}

// --- Records of posts that woke an agent ---

// channelWakeSweeper removes the records of posts whose agent didn't connect
// within SettingChannelWakeReplay.
type channelWakeSweeper struct {
	stop chan struct{}
	done chan struct{}
	once sync.Once
}

func newChannelWakeSweeper(store domain.Store, interval time.Duration) *channelWakeSweeper {
	s := &channelWakeSweeper{stop: make(chan struct{}), done: make(chan struct{})}
	go func() {
		defer close(s.done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			pruneChannelWakes(store, time.Now(), s.stop)
			select {
			case <-s.stop:
				return
			case <-ticker.C:
			}
		}
	}()
	return s
}

// pruneChannelWakes works in small batches, so that it never blocks other
// writes for long.
func pruneChannelWakes(store domain.Store, now time.Time, stop <-chan struct{}) {
	before := now.Add(-resolveDurationSetting(store, domain.SettingChannelWakeReplay, domain.DefaultChannelWakeReplay, minChannelWakeReplay))
	for {
		n, err := store.PruneChannelWakeDeliveries(before, channelWakePruneBatch)
		if err != nil {
			log.Warn("channel wake: prune", "err", err)
			return
		}
		if n < channelWakePruneBatch {
			return
		}
		select {
		case <-stop:
			return
		default:
		}
	}
}

// Close stops the sweeper and waits for a sweep in progress.
func (s *channelWakeSweeper) Close() {
	s.once.Do(func() { close(s.stop) })
	<-s.done
}
