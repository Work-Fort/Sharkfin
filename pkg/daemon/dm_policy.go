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

var errDMWriteDenied = errors.New("permission denied by policy: write in this direct message")

// requireDMPeer refuses a write to a direct message unless the policy lets the
// caller message the other participant now, whoever opened it. It comes on top
// of the channel's write rules and membership, and does nothing for other
// channels. In a direct message with oneself there is no peer to check. One
// whose participants can't be told is refused. On refusal it returns the HTTP
// status.
func requireDMPeer(store domain.Store, polRel *policy.Reloader, caller auth.Identity, ch *domain.Channel, identityID string) (int, error) {
	if ch.Type != "dm" {
		return 0, nil
	}
	members, err := store.ChannelMemberIdentities(ch.ID)
	if err != nil {
		log.Error("check direct message", "channel", ch.UUID, "err", err)
		return http.StatusInternalServerError, errors.New("check direct message failed")
	}
	var self, peer *domain.Identity
	for i := range members {
		if members[i].ID == identityID {
			self = &members[i]
		} else {
			peer = &members[i]
		}
	}
	if self == nil || len(members) > 2 {
		return http.StatusForbidden, errDMWriteDenied
	}
	pol, from := polRel.Current(), callerPerson(caller)
	if pol.DeniesAll() && !pol.IsSuperAdmin(from) {
		return http.StatusForbidden, errDMWriteDenied
	}
	if peer != nil && !pol.CanMessage(from, targetPerson(*peer)) {
		return http.StatusForbidden, errDMWriteDenied
	}
	return 0, nil
}

// errAskDenied refuses a card because of a person it names in "for", or, with
// no username, because it names nobody.
type errAskDenied struct{ username string }

func (e errAskDenied) Error() string {
	if e.username == "" {
		return "permission denied by policy: send a card without for"
	}
	return "permission denied by policy: ask " + e.username
}

func isAskDenied(err error) bool {
	var denied errAskDenied
	return errors.As(err, &denied)
}

// mayAsk reports whether the caller may name target in a card's "for". Naming
// oneself needs no permission, except for strict senders: everyone in the
// channel sees such a card.
func mayAsk(pol *policy.Policy, caller, target policy.Person) bool {
	if target.Username == caller.Username && !pol.IsStrictSender(caller) {
		return true
	}
	return pol.CanAsk(caller, target)
}

// checkCardTargets decides whether the caller may send, or update, a card for
// these usernames; none means that anyone may act on it. One refused name
// refuses the card.
func checkCardTargets(store domain.IdentityStore, pol *policy.Policy, caller policy.Person, names []string) error {
	if len(names) == 0 {
		if !pol.CanAskUntargeted(caller) {
			return errAskDenied{}
		}
		return nil
	}
	for _, name := range names {
		target := policy.Person{Username: name}
		i, err := store.GetIdentityByUsername(name)
		if err == nil {
			target = targetPerson(*i)
		}
		if (err != nil && pol.IsStrictSender(caller)) || !mayAsk(pol, caller, target) {
			return errAskDenied{name}
		}
	}
	return nil
}
