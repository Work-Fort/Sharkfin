// SPDX-License-Identifier: Apache-2.0
package domain

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// WatchReactionsKey is the message metadata key that opts a message in to
// reaction wakes. Only the JSON value true counts.
const WatchReactionsKey = "watch_reactions"

// Reaction wake modes: which people's reactions wake the agent that wrote the
// message.
const (
	// ReactionWakesOptedIn wakes only for messages with WatchReactionsKey.
	ReactionWakesOptedIn = "opted_in"
	// ReactionWakesAll wakes for every message.
	ReactionWakesAll = "all"
	// ReactionWakesNone never wakes.
	ReactionWakesNone = "none"
)

// ErrInvalidReactionWakeMode is returned for an unknown reaction wake mode.
var ErrInvalidReactionWakeMode = errors.New("invalid reaction wake mode (want opted_in, all or none)")

// ErrInvalidMessageMetadata is returned for metadata that isn't a JSON object.
var ErrInvalidMessageMetadata = errors.New("metadata must be a JSON object")

// ValidReactionWakeMode reports whether mode is opted_in, all or none.
func ValidReactionWakeMode(mode string) bool {
	switch mode {
	case ReactionWakesOptedIn, ReactionWakesAll, ReactionWakesNone:
		return true
	}
	return false
}

// ReactionWakePreferences are an identity's reaction wake modes.
type ReactionWakePreferences struct {
	Mode string
	// Channels holds the modes that differ per channel, by channel ID.
	Channels map[int64]string
}

// ModeFor returns the mode that applies in a channel.
func (p ReactionWakePreferences) ModeFor(channelID int64) string {
	if m, ok := p.Channels[channelID]; ok {
		return m
	}
	return p.Mode
}

// ReactionWake is a person's reaction, with the message it is on.
type ReactionWake struct {
	// ReactionID grows with every reaction added. It is unrelated to message IDs.
	ReactionID int64
	Emoji      string
	From       string
	FromType   string
	CreatedAt  time.Time

	ChannelID  int64
	MessageID  int64
	MessageSeq int64
	AuthorID   string
	Body       string
	Metadata   *string

	// Custom is the custom emoji; nil for others.
	Custom *CustomMedia
	// CustomContent is that of the message.
	CustomContent
}

// ReactionWakeStore reads reactions in order and keeps reaction wake modes.
type ReactionWakeStore interface {
	// LatestReactionID returns the highest reaction ID, or 0 without reactions.
	LatestReactionID() (int64, error)
	// ListReactionWakes returns up to limit reactions after sinceReactionID,
	// oldest first, that people other than identityID left on its messages.
	// withReplyTo adds other agents' messages that carry a reply_to; the
	// caller checks whom it names.
	ListReactionWakes(identityID string, sinceReactionID int64, withReplyTo bool, limit int) ([]ReactionWake, error)
	// GetReactionWakePreferences returns mode opted_in when none is stored.
	GetReactionWakePreferences(identityID string) (ReactionWakePreferences, error)
	// SetReactionWakeMode stores the identity's general mode.
	SetReactionWakeMode(identityID, mode string) error
	// SetChannelReactionWakeMode stores the mode for one channel; "" removes it.
	SetChannelReactionWakeMode(identityID string, channelID int64, mode string) error
}

// WatchesReactions reports whether message metadata opts in to reaction wakes.
func WatchesReactions(metadata *string) bool {
	if metadata == nil {
		return false
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal([]byte(*metadata), &obj); err != nil {
		return false
	}
	return string(obj[WatchReactionsKey]) == "true"
}

// WithWatchReactions adds the reaction wake opt-in to message metadata.
func WithWatchReactions(metadata *string) (*string, error) {
	obj := map[string]json.RawMessage{}
	if metadata != nil && *metadata != "" {
		if err := json.Unmarshal([]byte(*metadata), &obj); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalidMessageMetadata, err)
		}
		if obj == nil { // JSON null
			obj = map[string]json.RawMessage{}
		}
	}
	obj[WatchReactionsKey] = json.RawMessage("true")
	s := encodeJSON(obj)
	return &s, nil
}
