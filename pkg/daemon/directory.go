// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/charmbracelet/log"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

// directoryView is what one caller may see of the other identities. Callers
// with the policy's directory grant see everyone. The others see themselves,
// their teammates, and the members of channels and DMs they are in.
type directoryView struct {
	store  domain.Store
	pol    *policy.Policy
	caller policy.Person
	full   bool
	shared map[string]bool // usernames in the caller's channels; unset when full
}

func callerPerson(caller auth.Identity) policy.Person {
	return policy.Person{Subject: caller.ID, Username: caller.Username, Groups: caller.Groups}
}

func targetPerson(i domain.Identity) policy.Person {
	return policy.Person{Subject: i.AuthID, Username: i.Username}
}

func newDirectoryView(store domain.Store, polRel *policy.Reloader, caller auth.Identity, identityID string) (*directoryView, error) {
	pol := polRel.Current()
	v := &directoryView{store: store, pol: pol, caller: callerPerson(caller)}
	if pol.CanReadDirectory(v.caller) {
		v.full = true
		return v, nil
	}
	shared, err := channelMates(store, polRel, caller, identityID)
	if err != nil {
		return nil, err
	}
	v.shared = shared
	return v, nil
}

// channelMates returns the usernames in the channels the caller belongs to and
// may read, and in its DMs, including the caller's own.
func channelMates(store domain.Store, polRel *policy.Reloader, caller auth.Identity, identityID string) (map[string]bool, error) {
	names := map[string]bool{caller.Username: true}
	channels, err := store.ListChannelsForUser(identityID)
	if err != nil {
		return nil, fmt.Errorf("list channels: %w", err)
	}
	for _, ch := range channels {
		if !ch.Member || !checkPolicyChannelAccess(polRel, caller, ch.UUID, ch.Name, ch.Public, "read") {
			continue
		}
		members, err := store.ChannelMemberUsernames(ch.ID)
		if err != nil {
			return nil, fmt.Errorf("list members: %w", err)
		}
		for _, m := range members {
			names[m] = true
		}
	}
	dms, err := store.ListDMsForUser(identityID)
	if err != nil {
		return nil, fmt.Errorf("list dms: %w", err)
	}
	for _, dm := range dms {
		names[dm.OtherUsername] = true
	}
	return names, nil
}

func (v *directoryView) sees(i domain.Identity) bool {
	return v.full || v.shared[i.Username] || v.pol.ShareTeam(v.caller, targetPerson(i))
}

func (v *directoryView) seesName(username string) bool {
	if v.full || v.shared[username] {
		return true
	}
	i, err := v.store.GetIdentityByUsername(username)
	return err == nil && i != nil && v.sees(*i)
}

func (v *directoryView) identities(list []domain.Identity) []domain.Identity {
	if v.full {
		return list
	}
	return slices.DeleteFunc(slices.Clone(list), func(i domain.Identity) bool { return !v.sees(i) })
}

// group returns g without the members the caller may not see, and false when
// that hides the group: it has no visible member and the caller did not make
// it.
func (v *directoryView) group(g domain.MentionGroup) (domain.MentionGroup, bool) {
	if v.full {
		return g, true
	}
	g.Members = slices.DeleteFunc(slices.Clone(g.Members), func(m string) bool { return !v.seesName(m) })
	mine := g.CreatedBy == v.caller.Username
	if !v.seesName(g.CreatedBy) {
		g.CreatedBy = ""
	}
	return g, mine || len(g.Members) > 0
}

func (v *directoryView) groups(list []domain.MentionGroup) []domain.MentionGroup {
	out := make([]domain.MentionGroup, 0, len(list))
	for _, g := range list {
		if g, ok := v.group(g); ok {
			out = append(out, g)
		}
	}
	return out
}

// resolveDMTarget returns the identity the caller wants to message. Callers
// whose DMs are limited get the same refusal for people they may not message
// and people who do not exist.
func resolveDMTarget(store domain.Store, polRel *policy.Reloader, caller auth.Identity, username string) (*domain.Identity, error) {
	target := policy.Person{Username: username}
	other, err := store.GetIdentityByUsername(username)
	if err == nil {
		target = targetPerson(*other)
	}
	if username != caller.Username && !polRel.Current().CanMessage(callerPerson(caller), target) {
		return nil, errDMDenied{username}
	}
	if err != nil {
		return nil, fmt.Errorf("user not found: %s", username)
	}
	return other, nil
}

type errDMDenied struct{ username string }

func (e errDMDenied) Error() string {
	return "permission denied by policy: message " + e.username
}

func isDMDenied(err error) bool {
	var denied errDMDenied
	return errors.As(err, &denied)
}

// channelMatesTTL bounds how often a limited client's live events re-read its
// channel memberships.
const channelMatesTTL = 10 * time.Second

// directoryGrant is a cached policy.CanReadDirectory answer.
type directoryGrant struct {
	pol  *policy.Policy
	full bool
	at   time.Time
}

// seesEveryone reports whether the client may see every identity. Live events
// ask this for every connected client, so the answer is kept until the policy
// changes or, since team membership can change too, until it is a little old.
func (c *WSClient) seesEveryone(pol *policy.Policy) bool {
	if pol == nil {
		return true
	}
	if g := c.grant.Load(); g != nil && g.pol == pol && time.Since(g.at) < channelMatesTTL {
		return g.full
	}
	full := pol.CanReadDirectory(callerPerson(c.authIdentity))
	c.grant.Store(&directoryGrant{pol: pol, full: full, at: time.Now()})
	return full
}

// clientSees reports whether a client whose directory is limited may see all
// of the names. It runs queries, so call it without holding h.mu.
func (h *Hub) clientSees(client *WSClient, polRel *policy.Reloader, store domain.Store, names []string) bool {
	if store == nil {
		return false
	}
	client.matesMu.Lock()
	defer client.matesMu.Unlock()
	if client.mates == nil || time.Since(client.matesAt) > channelMatesTTL {
		mates, err := channelMates(store, polRel, client.authIdentity, client.identityID)
		if err != nil {
			log.Warn("hub: channel mates", "user", client.username, "err", err)
			return false
		}
		client.mates, client.matesAt = mates, time.Now()
	}
	v := &directoryView{store: store, pol: polRel.Current(), caller: callerPerson(client.authIdentity), shared: client.mates}
	return !slices.ContainsFunc(names, func(n string) bool { return !v.seesName(n) })
}

// broadcastAbout sends data, which reveals the named users, to every connected
// client that may see all of them, except the clients of skipUser.
func (h *Hub) broadcastAbout(data []byte, skipUser string, names ...string) {
	send := func(client *WSClient) {
		select {
		case client.send <- data:
		default:
			h.metrics.RecordWSDrop()
		}
	}
	var limited []*WSClient
	h.mu.RLock()
	polRel, store := h.policy, h.directory
	pol := polRel.Current()
	for username, conns := range h.clients {
		if skipUser != "" && username == skipUser {
			continue
		}
		for client := range conns {
			if client.seesEveryone(pol) {
				send(client)
			} else {
				limited = append(limited, client)
			}
		}
	}
	h.mu.RUnlock()

	limited = slices.DeleteFunc(limited, func(c *WSClient) bool { return !h.clientSees(c, polRel, store, names) })
	if len(limited) == 0 {
		return
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	for _, client := range limited {
		// Unregister closes send, so skip clients that left meanwhile.
		if _, ok := h.clients[client.username][client]; ok {
			send(client)
		}
	}
}

// refuseWithoutPolicy answers 403 while a required policy is missing, except to
// bootstrap and stored super admins. It guards handlers that do not provision
// their caller.
func refuseWithoutPolicy(store domain.Store, polRel *policy.Reloader, boot *auth.BootstrapSuperAdmins, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if polRel.Current().DeniesAll() {
			caller, ok := auth.IdentityFromContext(r.Context())
			if !ok || (!boot.Matches(caller.ID, caller.Username) && !auth.IsStoredSuperAdmin(store, caller.ID, caller.Username)) {
				http.Error(w, errForbidden.Error(), http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
