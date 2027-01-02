// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"errors"
	"fmt"
	"net/http"
	"slices"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

// resolveMessageRef turns either a global message id or a (channel, seq)
// pair into a global message id. Access checks happen afterwards on the
// resolved message (resolveReactionTarget), so an unreadable channel's seq
// lookup only reveals "not found" vs "forbidden" the same way ids do.
func resolveMessageRef(store domain.Store, messageID int64, channel string, seq int64) (int64, int, error) {
	if messageID > 0 {
		if channel != "" || seq != 0 {
			return 0, http.StatusBadRequest, errors.New("pass either message_id or channel+seq, not both")
		}
		return messageID, 0, nil
	}
	if channel == "" && seq == 0 {
		return 0, http.StatusBadRequest, errors.New("message_id must be a positive integer")
	}
	if channel == "" || seq <= 0 {
		return 0, http.StatusBadRequest, errors.New("channel and a positive seq are both required")
	}
	ch, err := store.GetChannelByRef(channel)
	if err != nil {
		return 0, http.StatusNotFound, domain.ErrChannelNotFound
	}
	msg, err := store.GetMessageBySeq(ch.ID, seq)
	if err != nil {
		if errors.Is(err, domain.ErrMessageNotFound) {
			return 0, http.StatusNotFound, domain.ErrMessageNotFound
		}
		return 0, http.StatusInternalServerError, fmt.Errorf("lookup message: %w", err)
	}
	return msg.ID, 0, nil
}

func resolveReactionTarget(
	store domain.Store,
	polRel *policy.Reloader,
	caller auth.Identity,
	identity *domain.Identity,
	messageID int64,
	action string,
) (*domain.Message, *domain.Channel, int, error) {
	if messageID <= 0 {
		return nil, nil, http.StatusBadRequest, errors.New("message_id must be a positive integer")
	}
	msg, err := store.GetMessageByID(messageID)
	if err != nil {
		if errors.Is(err, domain.ErrMessageNotFound) {
			return nil, nil, http.StatusNotFound, domain.ErrMessageNotFound
		}
		return nil, nil, http.StatusInternalServerError, fmt.Errorf("lookup message: %w", err)
	}
	ch, err := store.GetChannelByID(msg.ChannelID)
	if err != nil {
		return nil, nil, http.StatusNotFound, domain.ErrChannelNotFound
	}
	if !checkPolicyChannelAccess(polRel, caller, ch.UUID, ch.Name, ch.Access(), action) {
		return nil, nil, http.StatusForbidden, errors.New("forbidden by policy")
	}
	ok, err := memberOrOpen(store, polRel, caller, ch, identity.ID)
	if action != "read" && !ch.Access().Open() {
		// Reading a private channel without joining doesn't include taking part.
		ok, err = store.IsChannelMember(ch.ID, identity.ID)
	}
	if err != nil {
		return nil, nil, http.StatusInternalServerError, fmt.Errorf("check membership: %w", err)
	}
	if !ok {
		return nil, nil, http.StatusForbidden, errors.New("you are not a participant of this channel")
	}
	if action != "read" {
		if status, err := requireDMPeer(store, polRel, caller, ch, identity.ID); err != nil {
			return nil, nil, status, err
		}
	}
	return msg, ch, 0, nil
}

func executeReactionMutation(
	store domain.Store,
	hub *Hub,
	bus domain.EventBus,
	polRel *policy.Reloader,
	caller auth.Identity,
	identity *domain.Identity,
	messageID int64,
	rawEmoji string,
	mode string,
) (*sharkfinv1.AddReactionResponse, int, error) {
	return mutateReaction(store, hub, bus, polRel, caller, identity, messageID, reactionSelector{emoji: rawEmoji}, mode)
}

// reactionSelector names a reaction: a standard emoji or a custom one.
type reactionSelector struct{ emoji, customID string }

// newReactionSelector refuses anything but exactly one of the two.
func newReactionSelector(emoji, customID string) (reactionSelector, error) {
	if (emoji == "") == (customID == "") {
		return reactionSelector{}, refuse(domain.CustomMediaSelectorConflict, "pass either emoji or custom_emoji_id")
	}
	return reactionSelector{emoji: emoji, customID: customID}, nil
}

// customReaction returns the asset for a reaction and whether to add it. One's
// own reaction can always be removed.
func customReaction(auth authorizer, username, id, mode string, existing []domain.ReactionGroup) (*domain.CustomMedia, bool, error) {
	own := slices.ContainsFunc(existing, func(g domain.ReactionGroup) bool {
		return g.Custom != nil && g.Custom.ID == id && slices.Contains(g.Users, username)
	})
	add := mode == "add" || (mode == "toggle" && !own)
	if add || !own {
		if err := auth.requireCustom(username, policy.CapEmojiUse); err != nil {
			return nil, false, err
		}
	}
	m, err := auth.store.GetCustomMedia(id)
	if err != nil {
		return nil, false, err
	}
	if (add || !own) && !auth.viewer(username).sees(m) {
		return nil, false, domain.ErrCustomMediaNotFound
	}
	if m.Kind != domain.CustomMediaEmoji {
		return nil, false, domain.CheckCustomEmoji(m)
	}
	return m, add, nil
}

func mutateReaction(
	store domain.Store,
	hub *Hub,
	bus domain.EventBus,
	polRel *policy.Reloader,
	caller auth.Identity,
	identity *domain.Identity,
	messageID int64,
	sel reactionSelector,
	mode string,
) (*sharkfinv1.AddReactionResponse, int, error) {
	var emoji string
	var err error
	if sel.customID == "" {
		if emoji, err = domain.NormalizeReactionEmoji(sel.emoji); err != nil {
			return nil, http.StatusBadRequest, err
		}
	}

	msg, ch, status, err := resolveReactionTarget(store, polRel, caller, identity, messageID, "write")
	if err != nil {
		return nil, status, err
	}
	if ch.IsArchived() {
		return nil, http.StatusConflict, domain.ErrChannelArchived
	}

	var custom *domain.CustomMedia
	add := mode == "add"
	if sel.customID != "" {
		if custom, add, err = customReaction(authorizer{store, polRel}, identity.Username, sel.customID, mode, msg.Reactions); err != nil {
			return nil, refusalStatus(err), err
		}
		emoji = ":" + custom.Name + ":"
	} else if mode == "toggle" {
		existing, err := store.ListReactions(messageID)
		if err != nil {
			return nil, http.StatusInternalServerError, fmt.Errorf("list reactions: %w", err)
		}
		add = !hasUserReacted(existing, emoji, identity.Username)
	}

	var changed bool
	switch {
	case add && custom != nil:
		changed, err = store.AddCustomReaction(messageID, identity.ID, custom.ID)
	case add:
		changed, err = store.AddReaction(messageID, identity.ID, emoji)
	case custom != nil:
		changed, err = store.RemoveReaction(messageID, identity.ID, custom.ID)
	default:
		changed, err = store.RemoveReaction(messageID, identity.ID, emoji)
	}
	if status, _, refused := customMediaRefusal(err); refused {
		return nil, status, err
	}
	if err != nil {
		return nil, http.StatusInternalServerError, fmt.Errorf("update reaction: %w", err)
	}

	reactions, err := store.ListReactions(messageID)
	if err != nil {
		return nil, http.StatusInternalServerError, fmt.Errorf("list reactions: %w", err)
	}
	if reactions == nil {
		reactions = []domain.ReactionGroup{}
	}

	if changed {
		ev := domain.ReactionEvent{
			ChannelID:   ch.ID,
			ChannelUUID: ch.UUID,
			ChannelName: ch.Name,
			ChannelType: ch.Type,
			MessageID:   messageID,
			MessageSeq:  msg.Seq,
			Emoji:       emoji,
			Username:    identity.Username,
			IdentityID:  identity.ID,
			Added:       add,
			Reactions:   reactions,
			Custom:      custom,
		}
		if hub != nil {
			hub.BroadcastReaction(ev, store)
		} else if bus != nil {
			evType := domain.EventReactionAdded
			if !add {
				evType = domain.EventReactionRemoved
			}
			bus.Publish(domain.Event{Type: evType, Payload: ev})
		}
	}

	viewer := authorizer{store, polRel}.viewer(identity.Username)
	res := &sharkfinv1.AddReactionResponse{
		MessageId:   messageID,
		Seq:         msg.Seq,
		Channel:     ch.Name,
		ChannelUuid: ch.UUID,
		Added:       add,
		Changed:     changed,
		Reactions:   protoReactions(reactions, viewer),
	}
	res.Emoji, res.CustomEmojiId, res.CustomEmoji = viewer.reaction(emoji, custom)
	return res, 0, nil
}

func refusalStatus(err error) int {
	if status, _, ok := customMediaRefusal(err); ok {
		return status
	}
	return http.StatusInternalServerError
}

func executeReactionList(
	store domain.Store,
	polRel *policy.Reloader,
	caller auth.Identity,
	identity *domain.Identity,
	messageID int64,
) (*sharkfinv1.ListReactionsResponse, int, error) {
	msg, ch, status, err := resolveReactionTarget(store, polRel, caller, identity, messageID, "read")
	if err != nil {
		return nil, status, err
	}
	reactions, err := store.ListReactions(messageID)
	if err != nil {
		return nil, http.StatusInternalServerError, fmt.Errorf("list reactions: %w", err)
	}
	if reactions == nil {
		reactions = []domain.ReactionGroup{}
	}
	return &sharkfinv1.ListReactionsResponse{
		MessageId:   messageID,
		Seq:         msg.Seq,
		Channel:     ch.Name,
		ChannelUuid: ch.UUID,
		Reactions:   protoReactions(reactions, authorizer{store, polRel}.viewer(identity.Username)),
	}, 0, nil
}

// maxBatchReactionMessages is how many message IDs a batch may have as sent,
// duplicates included.
const maxBatchReactionMessages = 100

// executeBatchReactionList is executeReactionList for each message, once. It
// leaves out those that are missing or that the caller can't read, without
// saying so: the answer must not tell the two apart.
func executeBatchReactionList(
	store domain.Store,
	polRel *policy.Reloader,
	caller auth.Identity,
	identity *domain.Identity,
	messageIDs []int64,
) (*sharkfinv1.BatchListReactionsResponse, int, error) {
	if len(messageIDs) > maxBatchReactionMessages {
		return nil, http.StatusBadRequest, fmt.Errorf("message_ids: at most %d", maxBatchReactionMessages)
	}
	if slices.ContainsFunc(messageIDs, func(id int64) bool { return id <= 0 }) {
		return nil, http.StatusBadRequest, errors.New("message_ids must be positive integers")
	}
	out := &sharkfinv1.BatchListReactionsResponse{}
	seen := make(map[int64]bool, len(messageIDs))
	for _, id := range messageIDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		res, status, err := executeReactionList(store, polRel, caller, identity, id)
		if status == http.StatusNotFound || status == http.StatusForbidden {
			continue
		}
		if err != nil {
			return nil, status, err
		}
		out.Messages = append(out.Messages, res)
	}
	return out, 0, nil
}

func hasUserReacted(groups []domain.ReactionGroup, emoji, username string) bool {
	for _, g := range groups {
		if g.Emoji != emoji || g.Custom != nil {
			continue
		}
		for _, u := range g.Users {
			if u == username {
				return true
			}
		}
	}
	return false
}
