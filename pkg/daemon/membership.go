// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"errors"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

var (
	errJoinNotParticipant = errors.New("you are not a participant of this channel")
	errJoinPrivate        = errors.New("channel is private, requires an invite")
	errInviteDM           = errors.New("cannot invite to a direct message")
)

// canReadUnread reports whether identityID may read ch's unread messages.
// Private channels and DMs are for members only, matching the history handlers.
func canReadUnread(store domain.Store, ch *domain.Channel, identityID string) (bool, error) {
	if ch.Type != "dm" && ch.Public {
		return true, nil
	}
	return store.IsChannelMember(ch.ID, identityID)
}

// selfJoinError reports why a non-member may not add themselves to ch: only
// public channels are open to self-join, regardless of policy.
func selfJoinError(ch *domain.Channel) error {
	switch {
	case ch.Type == "dm":
		return errJoinNotParticipant
	case !ch.Public:
		return errJoinPrivate
	}
	return nil
}
