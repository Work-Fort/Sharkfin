// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"fmt"
	"strings"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// unreadableMentions returns which of names (mentionCandidates of the body, or
// the sender's explicit list) can't read ch, so the mention reached nobody. A
// handle or group is listed when it has members and none of them can read ch.
// Unknown and deactivated names, unheld handles and the sender are left out.
// So are names and group members outside the sender's view v: they would
// reveal that they exist.
func (s *handleService) unreadableMentions(v *directoryView, sender *domain.Identity, ch *domain.Channel, names []string) []string {
	var out []string
	for _, name := range names {
		if targets := s.mentionTargets(v, name); len(targets) > 0 && !s.anyCanRead(ch, sender, targets) {
			out = append(out, name)
		}
	}
	return out
}

// mentionTargets returns the active identities @name notifies, as far as v
// sees them.
func (s *handleService) mentionTargets(v *directoryView, name string) []*domain.Identity {
	members := []string{name}
	if v.find(s.store, name) == nil {
		g, err := s.store.GetMentionGroup(name)
		if err != nil {
			return nil
		}
		members = g.Members
	}
	var out []*domain.Identity
	for _, m := range members {
		if ident := v.find(s.store, m); ident != nil && !ident.IsDeactivated() {
			out = append(out, ident)
		}
	}
	return out
}

func (s *handleService) anyCanRead(ch *domain.Channel, sender *domain.Identity, targets []*domain.Identity) bool {
	for _, t := range targets {
		if t.ID == sender.ID || s.mentionReaches(ch, t) {
			return true
		}
	}
	return false
}

// mentionReaches reports whether target can read ch, by the rules
// Hub.BroadcastMessage delivers by: policy read access, and membership unless
// target may read ch without joining. Groups that only a login token grants are known just while the
// target is connected, so an offline member is taken to be a reader. Lookup
// errors count as readable: a missing warning is better than a wrong one.
func (s *handleService) mentionReaches(ch *domain.Channel, target *domain.Identity) bool {
	member, err := s.store.IsChannelMember(ch.ID, target.ID)
	if err != nil {
		return true
	}
	ident, connected := s.hub.connectedIdentity(target.Username)
	if !connected {
		if member {
			return true
		}
		ident = auth.Identity{ID: target.AuthID, Username: target.Username, Type: target.Type}
		if target.Role == domain.RoleSuperAdmin {
			ident = ensureSuperAdminGroups(ident)
		}
	}
	if !member && !readableWithoutJoining(s.store, s.policy, ident, ch, target.ID) {
		return false
	}
	return checkPolicyChannelAccess(s.policy, ident, ch.UUID, ch.Name, ch.Access(), "read")
}

// connectedIdentity returns the login identity, with its token's groups, of
// one of username's WebSocket connections.
func (h *Hub) connectedIdentity(username string) (auth.Identity, bool) {
	if h == nil {
		return auth.Identity{}, false
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	for client := range h.clients[username] {
		return client.authIdentity, true
	}
	return auth.Identity{}, false
}

// unreadableMentionsText is the line MCP send_message adds for names, or "".
func unreadableMentionsText(ch *domain.Channel, names []string) string {
	if len(names) == 0 {
		return ""
	}
	return fmt.Sprintf("\nunreadable_mentions: %s (can't read #%s, not notified)", strings.Join(names, ", "), ch.Name)
}
