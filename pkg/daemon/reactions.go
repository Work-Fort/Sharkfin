// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

type reactionResult struct {
	MessageID   int64                  `json:"message_id"`
	Seq         int64                  `json:"seq"`
	Channel     string                 `json:"channel"`
	ChannelUUID string                 `json:"channel_uuid,omitempty"`
	Emoji       string                 `json:"emoji"`
	Added       bool                   `json:"added"`
	Changed     bool                   `json:"changed"`
	Reactions   []domain.ReactionGroup `json:"reactions"`
}

type reactionListResult struct {
	MessageID   int64                  `json:"message_id"`
	Seq         int64                  `json:"seq"`
	Channel     string                 `json:"channel"`
	ChannelUUID string                 `json:"channel_uuid,omitempty"`
	Reactions   []domain.ReactionGroup `json:"reactions"`
}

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
	if !checkPolicyChannelAccess(polRel, caller, ch.UUID, ch.Name, ch.Public, action) {
		return nil, nil, http.StatusForbidden, errors.New("forbidden by policy")
	}
	if !ch.Public {
		isMember, err := store.IsChannelMember(ch.ID, identity.ID)
		if err != nil {
			return nil, nil, http.StatusInternalServerError, fmt.Errorf("check membership: %w", err)
		}
		if !isMember {
			return nil, nil, http.StatusForbidden, errors.New("you are not a participant of this channel")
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
) (*reactionResult, int, error) {
	emoji, err := domain.NormalizeReactionEmoji(rawEmoji)
	if err != nil {
		return nil, http.StatusBadRequest, err
	}

	msg, ch, status, err := resolveReactionTarget(store, polRel, caller, identity, messageID, "write")
	if err != nil {
		return nil, status, err
	}
	if ch.IsArchived() {
		return nil, http.StatusConflict, domain.ErrChannelArchived
	}

	add := mode == "add"
	if mode == "toggle" {
		existing, err := store.ListReactions(messageID)
		if err != nil {
			return nil, http.StatusInternalServerError, fmt.Errorf("list reactions: %w", err)
		}
		add = !hasUserReacted(existing, emoji, identity.Username)
	}

	var changed bool
	if add {
		changed, err = store.AddReaction(messageID, identity.ID, emoji)
	} else {
		changed, err = store.RemoveReaction(messageID, identity.ID, emoji)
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

	return &reactionResult{
		MessageID:   messageID,
		Seq:         msg.Seq,
		Channel:     ch.Name,
		ChannelUUID: ch.UUID,
		Emoji:       emoji,
		Added:       add,
		Changed:     changed,
		Reactions:   reactions,
	}, 0, nil
}

func executeReactionList(
	store domain.Store,
	polRel *policy.Reloader,
	caller auth.Identity,
	identity *domain.Identity,
	messageID int64,
) (*reactionListResult, int, error) {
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
	return &reactionListResult{
		MessageID:   messageID,
		Seq:         msg.Seq,
		Channel:     ch.Name,
		ChannelUUID: ch.UUID,
		Reactions:   reactions,
	}, 0, nil
}

func hasUserReacted(groups []domain.ReactionGroup, emoji, username string) bool {
	for _, g := range groups {
		if g.Emoji != emoji {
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
