// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"errors"
	"net/http"

	"github.com/charmbracelet/log"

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
// open channels (see domain.ChannelAccess.Open), and for a super admin every
// channel. Never direct messages. Callers check checkPolicyChannelAccess as well.
func readableWithoutJoining(store domain.IdentityStore, polRel *policy.Reloader, caller auth.Identity, ch *domain.Channel, identityID string) bool {
	return ch.Type != "dm" && (ch.Access().Open() || readsEveryChannel(store, polRel, caller, identityID))
}

// memberOrOpen is the membership part of every read decision, for ones that
// check the policy's read rules themselves: identityID is a member of ch, or
// needn't be. No policy rule replaces it.
func memberOrOpen(store domain.Store, polRel *policy.Reloader, caller auth.Identity, ch *domain.Channel, identityID string) (bool, error) {
	if ch.Type != "dm" && ch.Access().Open() {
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
		if (ch.Access().Open() || ch.Member || (everything && ch.Type != "dm")) &&
			checkPolicyChannelAccess(polRel, caller, ch.UUID, ch.Name, ch.Access(), "read") {
			out = append(out, ch)
		}
	}
	return out
}

// requireWriteMembership refuses a post to a DM or private channel by a
// non-member, and to a DM whose other participant the policy doesn't let the
// caller message (see requireDMPeer). A policy's write rule comes on top of
// membership and never replaces it, also for a super admin, who can join by
// themselves first. On refusal it returns the HTTP status.
func requireWriteMembership(store domain.Store, polRel *policy.Reloader, caller auth.Identity, ch *domain.Channel, identityID string) (int, error) {
	if ch.Type != "dm" && ch.Access().Open() {
		return 0, nil
	}
	ok, err := store.IsChannelMember(ch.ID, identityID)
	if err != nil {
		log.Error("check membership", "channel", ch.UUID, "err", err)
		return http.StatusInternalServerError, errors.New("check membership failed")
	}
	if !ok {
		return http.StatusForbidden, errJoinNotParticipant
	}
	return requireDMPeer(store, polRel, caller, ch, identityID)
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
