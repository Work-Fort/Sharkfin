// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	commonv1 "github.com/Work-Fort/Proto/gen/go/workfort/common/v1"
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

	last    int64 // every reaction up to here was handled
	resumes bool
}

// start sets where the stream begins. Without a since_reaction_id that is the
// latest reaction, which the subscriber is told at once.
func (s *reactionStream) start(r *http.Request) error {
	latest, err := s.h.store.LatestReactionID()
	if err != nil {
		return err
	}
	s.last = latest
	since, err := strconv.ParseInt(r.URL.Query().Get("since_reaction_id"), 10, 64)
	if err != nil || since < 0 {
		return s.sendCursor()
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
	if done, err := s.advance(); err != nil || !done {
		return err
	}
	return s.sendCursor()
}

// drain sends the new reactions.
func (s *reactionStream) drain() error {
	_, err := s.advance()
	return err
}

// advance handles every reaction after s.last. It reports false when the store
// failed; the next reaction then tries again. The error is a write error.
func (s *reactionStream) advance() (bool, error) {
	store := s.h.store
	fail := func(err error) (bool, error) {
		log.Warn("notifications: reactions", "user", s.caller.Username, "since", s.last, "err", err)
		return false, nil
	}
	ident, err := store.GetIdentityByID(s.identityID)
	if err != nil {
		return fail(err)
	}
	if ident.Type != domain.IdentityTypeAgent {
		return true, nil
	}
	handles, err := store.ListHeldHandles(s.identityID)
	if err != nil {
		return fail(err)
	}
	prefs, err := store.GetReactionWakePreferences(s.identityID)
	if err != nil {
		return fail(err)
	}
	// Reaction IDs become visible in order, so the scan below covers all of them
	// up to latest, including those that aren't about this agent.
	latest, err := store.LatestReactionID()
	if err != nil {
		return fail(err)
	}
	skipped := false
	for {
		page, err := store.ListReactionWakes(s.identityID, s.last, len(handles) > 0, reactionWakePage)
		if err != nil {
			return fail(err)
		}
		for _, rw := range page {
			ch, err := s.channelToWake(rw, handles, prefs)
			if err != nil {
				return fail(err)
			}
			if ch != nil {
				data, err := wire.Marshal(reactionToProto(rw, ch))
				if err != nil {
					return fail(err)
				}
				if err := s.write(data); err != nil {
					return false, err
				}
			}
			skipped = ch == nil
			s.last = rw.ReactionID
		}
		if len(page) < reactionWakePage {
			break
		}
	}
	s.last = max(s.last, latest)
	if skipped {
		return true, s.sendCursor()
	}
	return true, nil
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
	if !canReadChannel(s.h.store, s.h.policy, s.caller, ch, s.identityID) {
		return nil, nil
	}
	return ch, nil
}

func (s *reactionStream) sendCursor() error {
	if ident, err := s.h.store.GetIdentityByID(s.identityID); err != nil || ident.Type != domain.IdentityTypeAgent {
		return nil
	}
	data, err := json.Marshal(reactionCursorFrame{Type: "reaction_cursor", ReactionID: s.last})
	if err != nil {
		return err
	}
	return s.write(data)
}

// reactionToProto builds the notification for a reaction.
func reactionToProto(rw domain.ReactionWake, ch *domain.Channel) *commonv1.Notification {
	excerpt := strings.Join(strings.Fields(rw.Body), " ")
	if short := truncate(excerpt, maxReactionExcerptRunes); short != excerpt {
		excerpt = short + "…"
	}
	title := "Reaction in #" + ch.Label()
	if ch.Type == "dm" {
		title = "Reaction from " + rw.From
	}
	return &commonv1.Notification{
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
}

// reactionWakesResult is the body of GET and PUT /api/v1/me/reaction-wakes.
type reactionWakesResult struct {
	Mode     string            `json:"mode"`
	Channels map[string]string `json:"channels"`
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
	res := reactionWakesResult{Mode: prefs.Mode, Channels: map[string]string{}}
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
	var req struct {
		Mode    string `json:"mode"`
		Channel string `json:"channel"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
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
