// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	commonv1 "github.com/Work-Fort/Proto/gen/go/workfort/common/v1"
	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/Work-Fort/Proto/wire"
	"github.com/charmbracelet/log"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
)

const (
	reactionWakePage        = 100
	maxReactionExcerptRunes = 80
)

// reactionCursorFrame tells a subscriber with ?include_reactions=1 which
// since_reaction_id to resume from. It replaces the subscriber's own value.
type reactionCursorFrame struct {
	Type       string `json:"type"`
	ReactionID int64  `json:"reaction_id"`
}

// reactionStream sends one /notifications/subscribe connection the reactions
// that wake its agent. Live events only say that there is something new: the
// reactions are always read from the store by ID, so that none is skipped when
// events arrive out of order or are dropped.
type reactionStream struct {
	h          *WSHandler
	caller     auth.Identity
	identityID string
	paused     func() bool
	write      func([]byte) error

	last     int64 // every reaction up to here was handled
	resumes  bool  // the subscriber gave a since_reaction_id
	announce bool  // the subscriber must be told last

	retry    <-chan time.Time // set while waiting to read again after a failure
	failures int
}

// reactionRetryDelays are the waits before reading again after a failed read.
var reactionRetryDelays = []time.Duration{100 * time.Millisecond, 500 * time.Millisecond, 2 * time.Second}

// start sets where the stream begins. Without a since_reaction_id that is the
// latest reaction, which the subscriber is told at once.
func (s *reactionStream) start(r *http.Request) error {
	latest, err := s.h.store.LatestReactionID()
	if err != nil {
		return err
	}
	s.last = latest
	s.announce = true
	since, err := strconv.ParseInt(r.URL.Query().Get("since_reaction_id"), 10, 64)
	if err != nil || since < 0 {
		return s.run()
	}
	s.resumes = true
	// An ID from the future comes from another database, such as before a restore.
	s.last = min(since, latest)
	return nil
}

// replay sends the reactions missed since since_reaction_id.
func (s *reactionStream) replay() error {
	if !s.resumes {
		return nil
	}
	return s.run()
}

// drain sends the new reactions, unless a retry is due that will send them.
func (s *reactionStream) drain() error {
	if s.retry != nil {
		return nil
	}
	return s.run()
}

// retryCh fires when run must be called again. A nil stream never retries.
func (s *reactionStream) retryCh() <-chan time.Time {
	if s == nil {
		return nil
	}
	return s.retry
}

// run sends every reaction after s.last. When the store fails it asks for a
// retry, and after the last one returns the error, so that the connection
// closes and the subscriber reconnects from its cursor.
func (s *reactionStream) run() error {
	s.retry = nil
	readErr, writeErr := s.advance()
	if writeErr != nil {
		return writeErr
	}
	if readErr == nil {
		s.failures = 0
		return nil
	}
	log.Warn("notifications: reactions", "user", s.caller.Username, "since", s.last, "failures", s.failures+1, "err", readErr)
	if s.failures == len(reactionRetryDelays) {
		return readErr
	}
	s.retry = time.After(reactionRetryDelays[s.failures])
	s.failures++
	return nil
}

// advance handles every reaction after s.last. After a failed read, calling it
// again continues where it stopped.
func (s *reactionStream) advance() (readErr, writeErr error) {
	store := s.h.store
	ident, err := store.GetIdentityByID(s.identityID)
	if err != nil {
		return err, nil
	}
	if ident.Type != domain.IdentityTypeAgent {
		return nil, nil
	}
	handles, err := store.ListHeldHandles(s.identityID)
	if err != nil {
		return err, nil
	}
	prefs, err := store.GetReactionWakePreferences(s.identityID)
	if err != nil {
		return err, nil
	}
	// Reaction IDs become visible in order, so the scan below covers all of them
	// up to latest, including those that aren't about this agent.
	latest, err := store.LatestReactionID()
	if err != nil {
		return err, nil
	}
	for {
		page, err := store.ListReactionWakes(s.identityID, s.last, len(handles) > 0, reactionWakePage)
		if err != nil {
			return err, nil
		}
		for _, rw := range page {
			ch, err := s.channelToWake(rw, handles, prefs)
			if err != nil {
				return err, nil
			}
			if ch == nil {
				s.announce = true
			} else if data, err := wire.Marshal(reactionToProto(rw, ch, authorizer{store, s.h.policy}.viewer(s.caller.Username))); err != nil {
				// It would fail every time, so don't let it block later reactions.
				log.Error("notifications: marshal reaction failed", "user", s.caller.Username, "reaction_id", rw.ReactionID, "err", err)
				s.announce = true
			} else if err := s.write(data); err != nil {
				return nil, err
			}
			s.last = rw.ReactionID
		}
		if len(page) < reactionWakePage {
			break
		}
	}
	s.last = max(s.last, latest)
	if !s.announce {
		return nil, nil
	}
	data, err := json.Marshal(reactionCursorFrame{Type: "reaction_cursor", ReactionID: s.last})
	if err != nil {
		return nil, err
	}
	if err := s.write(data); err != nil {
		return nil, err
	}
	s.announce = false
	return nil, nil
}

// channelToWake returns the reaction's channel when it wakes the agent, else nil.
func (s *reactionStream) channelToWake(rw domain.ReactionWake, handles []string, prefs domain.ReactionWakePreferences) (*domain.Channel, error) {
	if rw.AuthorID != s.identityID && !slices.ContainsFunc(domain.ParseReplyToPtr(rw.Metadata), func(to string) bool {
		return slices.ContainsFunc(handles, func(h string) bool { return strings.EqualFold(h, to) })
	}) {
		return nil, nil
	}
	switch prefs.ModeFor(rw.ChannelID) {
	case domain.ReactionWakesAll:
	case domain.ReactionWakesOptedIn:
		if !domain.WatchesReactions(rw.Metadata) {
			return nil, nil
		}
	default:
		return nil, nil
	}
	if s.paused() {
		return nil, nil
	}
	ch, err := s.h.store.GetChannelByID(rw.ChannelID)
	if err != nil {
		return nil, err
	}
	isMember, level, err := s.h.store.GetChannelNotifyLevel(ch.ID, s.identityID)
	if err != nil {
		return nil, err
	}
	if isMember && level == domain.NotifyNone {
		return nil, nil
	}
	if ok, err := checkReadChannel(s.h.store, s.h.policy, s.caller, ch, s.identityID); err != nil || !ok {
		return nil, err
	}
	return ch, nil
}

// reactionToProto builds the notification for a reaction.
// Redaction comes before the excerpt, which could otherwise show a hidden name.
func reactionToProto(rw domain.ReactionWake, ch *domain.Channel, v mediaViewer) *commonv1.Notification {
	rw.Body, rw.CustomContent = rw.Redact(rw.Body, v.sees)
	emoji, customID, ref := v.reaction(rw.Emoji, rw.Custom)
	rw.Emoji = emoji
	excerpt := strings.Join(strings.Fields(rw.Body), " ")
	if short := truncate(excerpt, maxReactionExcerptRunes); short != excerpt {
		excerpt = short + "…"
	}
	title := "Reaction in #" + ch.Label()
	if ch.Type == "dm" {
		title = "Reaction from " + rw.From
	}
	n := &commonv1.Notification{
		Id:          fmt.Sprintf("rxn:%d", rw.ReactionID),
		Channel:     ch.Name,
		ChannelUuid: ch.UUID,
		ChannelType: ch.Type,
		From:        rw.From,
		FromType:    rw.FromType,
		Title:       title,
		Body:        fmt.Sprintf("reacted %s to your message: %q", rw.Emoji, excerpt),
		Urgency:     "active",
		Route:       notifRoute(ch, domain.MessageEvent{MessageID: rw.MessageID, MessageSeq: rw.MessageSeq}),
		SentAt:      timestamppb.New(rw.CreatedAt),
		Metadata: &structpb.Struct{Fields: map[string]*structpb.Value{
			"kind":           structpb.NewStringValue("reaction"),
			"reaction_id":    structpb.NewNumberValue(float64(rw.ReactionID)),
			"emoji":          structpb.NewStringValue(rw.Emoji),
			"target_id":      structpb.NewNumberValue(float64(rw.MessageID)),
			"target_seq":     structpb.NewNumberValue(float64(rw.MessageSeq)),
			"target_excerpt": structpb.NewStringValue(excerpt),
		}},
	}
	if ref != nil {
		if customID != "" {
			n.Metadata.Fields["custom_emoji_id"] = structpb.NewStringValue(customID)
		}
		if doc, err := structOf(ref); err != nil {
			log.Error("notifications: encode custom emoji", "reaction_id", rw.ReactionID, "err", err)
		} else {
			n.Metadata.Fields["custom_emoji"] = doc
		}
	}
	return n
}

func (h *RESTHandler) writeReactionWakes(w http.ResponseWriter, caller auth.Identity, identity *domain.Identity) {
	fail := func(err error) {
		log.Error("rest: get reaction wakes", "username", identity.Username, "err", err)
		http.Error(w, "get reaction wakes failed", http.StatusInternalServerError)
	}
	prefs, err := h.store.GetReactionWakePreferences(identity.ID)
	if err != nil {
		fail(err)
		return
	}
	res := &sharkfinv1.ReactionWakeModes{Mode: prefs.Mode, Channels: map[string]string{}}
	for id, mode := range prefs.Channels {
		ch, err := h.store.GetChannelByID(id)
		if err != nil {
			fail(err)
			return
		}
		if canReadChannel(h.store, h.policy, caller, ch, identity.ID) {
			res.Channels[ch.Name] = mode
		}
	}
	writeJSON(w, http.StatusOK, res)
}

// --- GET /api/v1/me/reaction-wakes ---

func (h *RESTHandler) handleGetMyReactionWakes(w http.ResponseWriter, r *http.Request) {
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	h.writeReactionWakes(w, caller, identity)
}

// --- PUT /api/v1/me/reaction-wakes ---

// handlePutMyReactionWakes sets the caller's reaction wake mode, or with
// "channel" the mode for that channel, where "default" goes back to the
// general one.
func (h *RESTHandler) handlePutMyReactionWakes(w http.ResponseWriter, r *http.Request) {
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	var req sharkfinv1.SetReactionWakeModeRequest
	if _, err := decodeRequest(http.MaxBytesReader(w, r.Body, 4<<10), &req); err != nil {
		http.Error(w, "reaction wakes: body must be a JSON object", http.StatusBadRequest)
		return
	}
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	if mode == "default" && req.Channel != "" {
		mode = ""
	} else if !domain.ValidReactionWakeMode(mode) {
		http.Error(w, domain.ErrInvalidReactionWakeMode.Error(), http.StatusBadRequest)
		return
	}
	var err error
	if req.Channel == "" {
		err = h.store.SetReactionWakeMode(identity.ID, mode)
	} else {
		ch, chErr := h.store.GetChannelByRef(req.Channel)
		if chErr != nil {
			http.Error(w, domain.ErrChannelNotFound.Error(), http.StatusNotFound)
			return
		}
		if !canReadChannel(h.store, h.policy, caller, ch, identity.ID) {
			http.Error(w, "forbidden: you can't read this channel", http.StatusForbidden)
			return
		}
		err = h.store.SetChannelReactionWakeMode(identity.ID, ch.ID, mode)
	}
	if err != nil {
		log.Error("rest: set reaction wakes", "username", identity.Username, "err", err)
		http.Error(w, "set reaction wakes failed", http.StatusInternalServerError)
		return
	}
	h.writeReactionWakes(w, caller, identity)
}
