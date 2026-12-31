// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/log"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

// defaultWakeKeepalive is how often an idle wake stream sends a comment.
const defaultWakeKeepalive = 25 * time.Second

// wakeStreams tracks the lifetime of GET /api/v1/wake/events streams so that
// server shutdown ends them instead of waiting for clients to hang up.
type wakeStreams struct {
	keepalive time.Duration
	done      chan struct{}
	once      sync.Once
}

func newWakeStreams() *wakeStreams {
	return &wakeStreams{keepalive: defaultWakeKeepalive, done: make(chan struct{})}
}

// Close ends every active wake stream and refuses new ones.
func (s *wakeStreams) Close() { s.once.Do(func() { close(s.done) }) }

func (s *wakeStreams) closed() bool {
	select {
	case <-s.done:
		return true
	default:
		return false
	}
}

// WakeEvent is one event of the stream. offline_mention: target was offline when
// a wake caller mentioned it directly (or wrote to it in a DM).
// offline_channel_message: target is an agent that was offline when a person
// posted in a channel it opted in for; it has no body.
type WakeEvent struct {
	Event          string `json:"event"`
	Target         string `json:"target"`
	TargetID       string `json:"target_id"`
	TargetType     string `json:"target_type"`
	ResolvedHandle string `json:"resolved_handle,omitempty"`
	From           string `json:"from"`
	FromType       string `json:"from_type"`
	Channel        string `json:"channel"`
	ChannelUUID    string `json:"channel_uuid"`
	ChannelType    string `json:"channel_type"`
	Seq            int64  `json:"seq"`
	MessageID      int64  `json:"message_id"`
	Body           string `json:"body"`
	SentAt         string `json:"sent_at"`
	// TargetProof is only for the subscriber that gets the event, and only in
	// offline_channel_message (see wake_target.go). Never log it.
	TargetProof string `json:"target_proof,omitempty"`
}

const wakeEventOfflineMention = "offline_mention"

// canSubscribeWake applies the wake.subscribers rule (admins and super
// admins always pass). Without a policy, stored super admins and manage_roles holders may
// subscribe.
func (h *RESTHandler) canSubscribeWake(caller auth.Identity, identity *domain.Identity) bool {
	if auth.IsStoredSuperAdmin(h.store, caller, identity.Username) {
		return true
	}
	if pol := h.policy.Current(); pol != nil {
		who := caller.Principal()
		who.Username = identity.Username
		return pol.CanSubscribeWake(who)
	}
	ok, err := authorizer{h.store, h.policy}.Has(identity.Username, "manage_roles")
	return err == nil && ok
}

// --- GET /api/v1/wake/events ---

func (h *RESTHandler) handleWakeEvents(w http.ResponseWriter, r *http.Request) {
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	if !h.canSubscribeWake(caller, identity) {
		http.Error(w, "forbidden: not a wake subscriber", http.StatusForbidden)
		return
	}
	if h.bus == nil || h.wake.closed() {
		http.Error(w, "wake events unavailable", http.StatusServiceUnavailable)
		return
	}

	live := h.hub.trackLive(r, h.store, "wake", identity.Username, identity.ID)
	defer live.release()
	if !live.admit(w) {
		return
	}

	// Subscribe before the headers go out so that no message sent after the
	// client saw ": connected" can be missed.
	sub := h.bus.Subscribe(domain.EventMessageNew)
	defer sub.Close()

	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Time{})
	_ = rc.SetWriteDeadline(time.Time{})
	live.onCut(func() { _ = rc.SetWriteDeadline(time.Unix(1, 0)) }) // ends a blocked write
	send := func(frames string) error {
		return live.send(func() error {
			if _, err := io.WriteString(w, frames); err != nil {
				return err
			}
			return rc.Flush()
		})
	}

	hdr := w.Header()
	hdr.Set("Content-Type", "text/event-stream")
	hdr.Set("Cache-Control", "no-cache")
	hdr.Set("Connection", "keep-alive")
	hdr.Set("X-Accel-Buffering", "no")
	if err := send(": connected\n\n"); err != nil {
		return
	}

	ticker := time.NewTicker(h.wake.keepalive)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-h.wake.done:
			return
		case <-live.done:
			return
		case <-ticker.C:
			if !h.canSubscribeWake(caller, identity) {
				return
			}
			if err := send(": keepalive\n\n"); err != nil {
				return
			}
		case ev, ok := <-sub.Events():
			if !ok {
				return
			}
			// Policy is re-read per event so that DB policy updates apply
			// immediately, including revoking this subscriber.
			if !h.canSubscribeWake(caller, identity) {
				return
			}
			msg, ok := ev.Payload.(domain.MessageEvent)
			if !ok {
				continue
			}
			events := h.wakeEventsForSubscriber(h.policy.Current(), msg, identity.ID)
			if len(events) == 0 {
				continue
			}
			var frames strings.Builder
			for _, we := range events {
				data, err := json.Marshal(we)
				if err != nil {
					log.Error("wake: marshal event", "err", err)
					continue
				}
				fmt.Fprintf(&frames, "id: %d:%s\nevent: %s\ndata: %s\n\n", we.MessageID, we.Target, we.Event, data)
			}
			if err := send(frames.String()); err != nil {
				return
			}
		}
	}
}

type wakeCandidate struct {
	ident          *domain.Identity
	resolvedHandle string
}

// wakeEventsFor returns the events msg produces under pol, at most one per
// identity: offline_mention for each offline identity that a wake caller
// mentioned directly (or wrote to in a DM) and that can read the message, and
// offline_channel_message for the other agents in msg.ChannelWakes. It fails
// closed without a policy.
func (h *RESTHandler) wakeEventsFor(pol *policy.Policy, msg domain.MessageEvent) []WakeEvent {
	if pol == nil {
		return nil
	}
	sender, err := h.store.GetIdentityByUsername(msg.From)
	if err != nil {
		sender = nil
	}
	fromSubject := msg.FromSubject
	if fromSubject == "" && sender != nil {
		fromSubject = sender.AuthID
	}
	external := (sender != nil && sender.External) || h.actors.external.Has(fromSubject)
	if !pol.CanTriggerWake(policy.Person{Subject: fromSubject, Username: msg.From, External: external, Granted: msg.FromGranted}) {
		return nil
	}

	ref := msg.ChannelUUID
	if ref == "" {
		ref = msg.ChannelName
	}
	ch, err := h.store.GetChannelByRef(ref)
	if err != nil || ch == nil || ch.IsArchived() {
		return nil
	}

	var candidates []wakeCandidate
	seen := make(map[string]bool)
	add := func(ident *domain.Identity, handle string) {
		if ident == nil || ident.IsDeactivated() || seen[ident.ID] {
			return
		}
		seen[ident.ID] = true
		candidates = append(candidates, wakeCandidate{ident: ident, resolvedHandle: handle})
	}

	// The names are read from the message again here, so leave out those that
	// were not mentions, such as people hidden from the sender.
	addMentioned := func(ident *domain.Identity, handle string) {
		if slices.Contains(msg.MentionIdentityIDs, ident.ID) {
			add(ident, handle)
		}
	}
	tokens := msg.Mentions
	if !msg.MentionsExplicit {
		// Mentions holds @all and broadcast group expansions; only direct
		// mentions in the text (outside code) count here.
		tokens = mentionCandidates(msg.Body)
	}
	for _, tok := range tokens {
		if ident, err := h.store.GetIdentityByUsername(tok); err == nil {
			addMentioned(ident, "")
			continue
		}
		g, err := h.store.GetMentionGroup(tok)
		if err != nil || g.Mode != domain.MentionGroupModeExclusive || len(g.Members) == 0 {
			continue
		}
		if holder, err := h.store.GetIdentityByUsername(g.Members[0]); err == nil {
			addMentioned(holder, g.Slug)
		}
	}
	if ch.Type == "dm" {
		if members, err := h.store.ChannelMemberIdentities(ch.ID); err == nil {
			for i := range members {
				if members[i].Username != msg.From {
					add(&members[i], "")
				}
			}
		}
	}

	sentAt := msg.SentAt.UTC().Format(time.RFC3339)
	var out []WakeEvent
	for _, c := range candidates {
		t := c.ident
		if t.Username == msg.From || (sender != nil && t.ID == sender.ID) {
			continue
		}
		if presenceEntryFor(h.hub, h.presence, *t).Online {
			continue
		}
		if !pol.CanWakeTarget(targetPerson(*t), t.Type) {
			continue
		}
		if !h.wakeTargetCanRead(pol, ch, t) {
			continue
		}
		body, _ := msg.Redact(msg.Body, authorizer{h.store, h.policy}.viewer(t.Username).sees)
		out = append(out, WakeEvent{
			Event:          wakeEventOfflineMention,
			Target:         t.Username,
			TargetID:       t.ID,
			TargetType:     t.Type,
			ResolvedHandle: c.resolvedHandle,
			From:           msg.From,
			FromType:       msg.FromType,
			Channel:        ch.Name,
			ChannelUUID:    ch.UUID,
			ChannelType:    ch.Type,
			Seq:            msg.MessageSeq,
			MessageID:      msg.MessageID,
			Body:           body,
			SentAt:         sentAt,
		})
	}
	for _, w := range msg.ChannelWakes {
		// A direct mention wins, also when that made no event because the agent
		// is online by now.
		if seen[w.IdentityID] {
			continue
		}
		out = append(out, WakeEvent{
			Event:       wakeEventOfflineChannelMessage,
			Target:      w.Username,
			TargetID:    w.IdentityID,
			TargetType:  domain.IdentityTypeAgent,
			From:        msg.From,
			FromType:    domain.IdentityTypeUser,
			Channel:     ch.Name,
			ChannelUUID: ch.UUID,
			ChannelType: ch.Type,
			Seq:         msg.MessageSeq,
			MessageID:   msg.MessageID,
			SentAt:      sentAt,
		})
	}
	return out
}

// wakeTargetCanRead reports whether target may read messages in ch, so a wake
// never points at a message the target cannot see.
func (h *RESTHandler) wakeTargetCanRead(pol *policy.Policy, ch *domain.Channel, target *domain.Identity) bool {
	if ch.Type == "dm" {
		return true // candidates are channel members
	}
	who := targetPerson(*target)
	if pol.IsSuperAdmin(subjectOf(target).Person) || pol.HoldsEverything(who) {
		return true
	}
	if ch.Audience == domain.AudienceTeam {
		return h.policy.InTeamID(ch.AudienceTeamID, who)
	}
	if !ch.Public {
		ok, err := h.store.IsChannelMember(ch.ID, target.ID)
		return err == nil && ok
	}
	if pol.HasExplicitChannelRule(ch.UUID, ch.Name) {
		if pol.CanChannelAccess(who, ch.UUID, ch.Name, ch.Public, "read") {
			return true
		}
		ok, err := h.store.IsChannelMember(ch.ID, target.ID)
		return err == nil && ok
	}
	return true
}
