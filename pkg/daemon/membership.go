// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"errors"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

var (
	errJoinNotParticipant = errors.New("you are not a participant of this channel")
	errJoinPrivate        = errors.New("channel is private, requires an invite")
	errInviteDM           = errors.New("cannot invite to a direct message")
)

// readsEveryChannel reports whether caller is a super admin: every channel is
// like a public one to them, so they find, read and join it without an invite.
// Direct messages are never included (see readableWithoutJoining). An active
// policy says who is a super admin, otherwise the stored role does. The admin
// role and rules for channel "*" don't count.
func readsEveryChannel(store domain.IdentityStore, polRel *policy.Reloader, caller auth.Identity, identityID string) bool {
	if pol := polRel.Current(); pol != nil {
		return pol.IsSuperAdmin(caller.Principal())
	}
	return storedSuperAdmin(store, identityID)
}

// storedSuperAdmin is readsEveryChannel by the stored role alone, which
// provisionCaller keeps in line with the policy. The store's own queries use
// the same role.
func storedSuperAdmin(store domain.IdentityStore, identityID string) bool {
	ident, err := store.GetIdentityByID(identityID)
	return err == nil && ident.Role == domain.RoleSuperAdmin
}

// readableWithoutJoining reports whether caller may read ch as a non-member:
// public channels, and for a super admin every channel. Never direct messages.
func readableWithoutJoining(store domain.IdentityStore, polRel *policy.Reloader, caller auth.Identity, ch *domain.Channel, identityID string) bool {
	return ch.Type != "dm" && (ch.Public || readsEveryChannel(store, polRel, caller, identityID))
}

// memberOrOpen is the membership part of every read decision, for ones that
// check the policy's read rules themselves: identityID is a member of ch, or
// needn't be. No policy rule replaces it.
func memberOrOpen(store domain.Store, polRel *policy.Reloader, caller auth.Identity, ch *domain.Channel, identityID string) (bool, error) {
	if ch.Type != "dm" && ch.Public {
		return true, nil
	}
	isMember, err := store.IsChannelMember(ch.ID, identityID)
	if err != nil || isMember {
		return isMember, err
	}
	return readableWithoutJoining(store, polRel, caller, ch, identityID), nil
}

// readableChannels returns the channels of all that caller may read. all comes
// from ListAllChannelsWithMembership for identityID.
func readableChannels(store domain.IdentityStore, polRel *policy.Reloader, caller auth.Identity, identityID string, all []domain.ChannelWithMembership) []domain.ChannelWithMembership {
	everything := readsEveryChannel(store, polRel, caller, identityID)
	var out []domain.ChannelWithMembership
	for _, ch := range all {
		if (ch.Public || ch.Member || (everything && ch.Type != "dm")) &&
			checkPolicyChannelAccess(polRel, caller, ch.UUID, ch.Name, ch.Public, "read") {
			out = append(out, ch)
		}
	}
	return out
}

// selfJoinError reports why a non-member may not add themselves to ch: only
// channels they may read without joining are open to self-join.
func selfJoinError(store domain.IdentityStore, polRel *policy.Reloader, caller auth.Identity, ch *domain.Channel, identityID string) error {
	switch {
	case ch.Type == "dm":
		return errJoinNotParticipant
	case !readableWithoutJoining(store, polRel, caller, ch, identityID):
		return errJoinPrivate
	}
	return nil
}
