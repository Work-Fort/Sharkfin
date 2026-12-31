// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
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
	named  map[string]bool // see allowing
}

func callerPerson(caller auth.Identity) policy.Person {
	return caller.Principal()
}

func targetPerson(i domain.Identity) policy.Person {
	return policy.Person{Subject: i.AuthID, Username: i.Username, Type: i.Type, External: i.External}
}

// dmPeer is targetPerson for the other person in a direct message, whose own
// rights count when an agent writes to them. A stored super admin has the
// super_admin group, as when they sign in. Their login-token groups aren't
// known, and must not be taken from an old session.
func dmPeer(i domain.Identity) policy.Person {
	who := targetPerson(i)
	if i.Role == domain.RoleSuperAdmin && !i.External {
		who.Granted = []string{domain.RoleSuperAdmin}
	}
	return who
}

// mayMessage reports whether the policy lets the caller, stored as self,
// message peer now. The stored types count: a connection may be older than a
// change to one.
func mayMessage(pol *policy.Policy, caller auth.Identity, self, peer domain.Identity) bool {
	from := callerPerson(caller)
	from.Type = self.Type
	if pol.DeniesAll() && !pol.IsSuperAdmin(from) {
		return false
	}
	return pol.CanMessage(from, dmPeer(peer))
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
		if !ch.Member || !checkPolicyChannelAccess(polRel, caller, ch.UUID, ch.Name, ch.Access(), "read") {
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

// limited reports whether v hides anyone. A nil view, used for Sharkfin's own
// messages, hides nobody.
func (v *directoryView) limited() bool { return v != nil && !v.full }

// allowing returns v for one message that may also mention names, because
// Sharkfin puts them there itself: whoever asked the question being answered.
func (v *directoryView) allowing(names ...string) *directoryView {
	if !v.limited() {
		return v
	}
	out := *v
	out.named = make(map[string]bool, len(names))
	for _, n := range names {
		out.named[n] = true
	}
	return &out
}

// find returns the user called name, or nil when there is none or the caller
// may not see it.
func (v *directoryView) find(store domain.Store, name string) *domain.Identity {
	i, err := store.GetIdentityByUsername(name)
	if err != nil || i == nil || (v.limited() && !v.named[name] && !v.sees(*i)) {
		return nil
	}
	return i
}

// expandGroups returns the member IDs of the mention groups among slugs,
// without the members the caller may not see and the groups that leaves empty.
func (v *directoryView) expandGroups(store domain.Store, slugs []string) (map[string][]string, error) {
	expanded, err := store.ExpandMentionGroups(slugs)
	if err != nil || !v.limited() {
		return expanded, err
	}
	for slug, ids := range expanded {
		if v.named[slug] {
			continue
		}
		ids = slices.DeleteFunc(ids, func(id string) bool {
			i, err := store.GetIdentityByID(id)
			return err != nil || !v.sees(*i)
		})
		if len(ids) == 0 {
			delete(expanded, slug)
			continue
		}
		expanded[slug] = ids
	}
	return expanded, nil
}

// limitReplyTo drops the reply_to targets the caller may not mention, so that
// a reply to its message doesn't mention them either.
func (s *handleService) limitReplyTo(v *directoryView, metadata *string) (*string, error) {
	names := domain.ParseReplyToPtr(metadata)
	if !v.limited() || len(names) == 0 {
		return metadata, nil
	}
	kept := slices.DeleteFunc(slices.Clone(names), func(n string) bool { return !s.mentionable(v, n) })
	if len(kept) == len(names) {
		return metadata, nil
	}
	obj := map[string]json.RawMessage{}
	if err := json.Unmarshal([]byte(*metadata), &obj); err != nil {
		return nil, err
	}
	delete(obj, domain.ReplyToKey)
	b, err := json.Marshal(obj)
	if err != nil {
		return nil, err
	}
	out, err := domain.MergeReplyToMetadata(string(b), kept)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// mentionable reports whether name is a user, group or handle the caller sees.
func (s *handleService) mentionable(v *directoryView, name string) bool {
	if v.find(s.store, name) != nil {
		return true
	}
	g, err := s.store.GetMentionGroup(name)
	return err == nil && s.sees(v, *g)
}

// sees reports whether the caller may see g.
func (s *handleService) sees(v *directoryView, g domain.MentionGroup) bool {
	if !v.limited() {
		return true
	}
	_, ok := s.visible(v, g)
	return ok
}

// findGroup returns the group or handle called slug. One the caller may not see
// gets the same error as one that doesn't exist.
func (s *handleService) findGroup(v *directoryView, slug string) (*domain.MentionGroup, error) {
	g, err := s.store.GetMentionGroup(slug)
	if err != nil {
		return nil, err
	}
	if !s.sees(v, *g) {
		return nil, fmt.Errorf("mention group not found: %s", slug)
	}
	return g, nil
}

// errGroupCreateDenied doesn't depend on the slug, so it doesn't tell a limited
// caller which names are taken.
var errGroupCreateDenied = errors.New("permission denied by policy: create mention groups")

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

// resolveDMTarget returns the identity the caller, stored as identityID, wants
// to message. Callers whose DMs are limited get the same refusal for people
// they may not message and people who do not exist. Every agent's are limited,
// but one that sees the whole directory knows the names anyway.
func resolveDMTarget(store domain.Store, polRel *policy.Reloader, caller auth.Identity, identityID, username string) (*domain.Identity, error) {
	self, err := store.GetIdentityByID(identityID)
	if err != nil {
		return nil, fmt.Errorf("get identity: %w", err)
	}
	pol := polRel.Current()
	other, err := store.GetIdentityByUsername(username)
	if err != nil {
		tell := mayMessage(pol, caller, *self, domain.Identity{Username: username})
		if self.Type == domain.IdentityTypeAgent {
			tell = pol.CanReadDirectory(callerPerson(caller))
		}
		if username != caller.Username && !tell {
			return nil, errDMDenied{username}
		}
		return nil, fmt.Errorf("user not found: %s", username)
	}
	if username != caller.Username && !mayMessage(pol, caller, *self, *other) {
		return nil, errDMDenied{username}
	}
	return other, nil
}

type errDMDenied struct{ username string }

func (e errDMDenied) Error() string {
	return "permission denied by policy: message " + e.username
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
	h.broadcastAboutFor(func(string) []byte { return data }, skipUser, names...)
}

// broadcastAboutFor is broadcastAbout with the event that encode returns for each
// receiving user. encode is called with the hub locked.
func (h *Hub) broadcastAboutFor(encode func(username string) []byte, skipUser string, names ...string) {
	send := func(client *WSClient) {
		select {
		case client.send <- encode(client.username):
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
			if !ok || (!boot.MatchesIdentity(caller, nil) && !auth.IsStoredSuperAdmin(store, caller, caller.Username)) {
				http.Error(w, errForbidden.Error(), http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
