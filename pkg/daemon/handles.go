// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"errors"
	"fmt"
	"strings"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"

	"github.com/charmbracelet/log"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
	"github.com/Work-Fort/sharkfin/pkg/teams"
)

// Claimable role handles (#sharkfin#3076, #sharkfin#3109, #adjutant#3149).
//
// A handle is an exclusive mention group: @sharkfin notifies whichever agent
// currently holds it, so callers need not know whether the Claude or the
// Antigravity runtime is primary. Message authorship stays with the concrete
// identity. Handoffs to a different holder are announced in the handle's
// project channel (the public channel named like the handle, when it exists);
// releases and same-holder re-claims are silent. Mentions of
// an unheld handle get an immediate notice instead of failing silently.
// Handles that belong to a Hive team follow the rules in
// team_handles.go instead of the policy's.

const (
	handlesBotIdentityID  = domain.HandlesBotAuthID
	handlesBotUsername    = domain.HandlesBotUsername
	handlesBotDisplayName = "Sharkfin"

	// handleListenGrace is how long after its last watcher disconnected a
	// holder still counts as listening (agents re-arm one-shot watches
	// between tasks).
	handleListenGrace = 15 * time.Minute
)

var (
	errHandleClaimDenied   = errors.New("not allowed to claim this handle")
	errHandleReleaseDenied = errors.New("only the current holder or an admin can release this handle")
	errHandleNotHeld       = errors.New("handle is not held")
	errHandleDeleteDenied  = errors.New("only an admin can delete a handle")
	errHandleReserved      = errors.New("only super_admin can delete this handle: a handles rule of the policy reserves it")
	errHandleOwnedByTeam   = errors.New("the handle belongs to a Hive team or project: remove it there first")
)

// listenChecker reports whether a username is currently reachable.
type listenChecker interface {
	IsOnline(username string) bool
}

type handleService struct {
	store    domain.Store
	hub      *Hub
	presence listenChecker
	policy   *policy.Reloader
	teams    *teams.Directory // nil when Hive teams are not configured
}

// HandleChange is the result of a claim or release.
type HandleChange struct {
	Slug           string
	Holder         string
	PreviousHolder string
	Changed        bool
}

func (c HandleChange) proto() *sharkfinv1.HandleHolderChange {
	return &sharkfinv1.HandleHolderChange{Slug: c.Slug, Holder: c.Holder, PreviousHolder: c.PreviousHolder, Changed: c.Changed}
}

func (s *handleService) currentPolicy() *policy.Policy {
	if s.policy == nil {
		return nil
	}
	return s.policy.Current()
}

func (s *handleService) isSuperAdmin(caller auth.Identity, username string) bool {
	return s.currentPolicy().IsSuperAdmin(caller.Principal()) || auth.IsStoredSuperAdmin(s.store, caller, username)
}

func (s *handleService) isAdmin(caller auth.Identity, username string) bool {
	if s.isSuperAdmin(caller, username) {
		return true
	}
	ok, err := authorizer{s.store, s.policy}.Has(username, "manage_roles")
	return err == nil && ok
}

func (s *handleService) listening(username string) bool {
	if s.presence != nil && s.presence.IsOnline(username) {
		return true
	}
	return s.hub != nil && s.hub.IsListening(username, handleListenGrace)
}

func validateHandleSlug(slug string) error {
	if !slugRe.MatchString(slug) {
		return fmt.Errorf("invalid handle: must match [a-zA-Z0-9_-]+")
	}
	if strings.EqualFold(slug, "all") {
		return fmt.Errorf("reserved mention name: all")
	}
	return nil
}

// Claim makes the caller the holder of slug (creating the exclusive handle on
// first claim). Re-claiming a held handle is a silent no-op. External callers
// may not claim any.
func (s *handleService) Claim(caller auth.Identity, ident *domain.Identity, slug string) (*HandleChange, error) {
	if caller.External || ident.External {
		return nil, errHandleClaimDenied
	}
	slug = strings.TrimPrefix(strings.TrimSpace(slug), "@")
	if err := validateHandleSlug(slug); err != nil {
		return nil, err
	}
	v, err := newDirectoryView(s.store, s.policy, caller, ident.ID)
	if err != nil {
		return nil, err
	}
	if v.limited() {
		if err := s.checkLimitedClaim(v, caller, ident, slug); err != nil {
			return nil, err
		}
	}
	if other, err := s.store.GetIdentityByUsername(slug); err == nil && other != nil {
		return nil, fmt.Errorf("handle conflicts with existing username: %s", slug)
	}
	g, err := s.store.GetMentionGroup(slug)
	if err == nil && g.Mode != domain.MentionGroupModeExclusive {
		return nil, domain.ErrMentionGroupNotExclusive
	}
	if err := s.checkClaim(caller, ident, slug, g); err != nil {
		return nil, err
	}
	prev, changed, err := s.store.ClaimHandle(slug, ident.ID)
	if err != nil {
		return nil, err
	}
	res := &HandleChange{Slug: slug, Holder: ident.Username, Changed: changed}
	if changed {
		res.PreviousHolder = prev
		s.broadcastChange(*res, "claim", ident)
	}
	// Announce real handoffs only: a runner that released on shutdown and
	// re-claims on boot (prev == itself) stays quiet.
	if changed && prev != ident.Username {
		if prev != "" {
			s.announce(slug, fmt.Sprintf("**%s** claimed `@%s` (previously %s).", ident.Username, slug, prev))
		} else {
			s.announce(slug, fmt.Sprintf("**%s** claimed `@%s`.", ident.Username, slug))
		}
	}
	if !v.seesName(res.PreviousHolder) {
		res.PreviousHolder = ""
	}
	return res, nil
}

// checkLimitedClaim refuses a claim by a caller whose directory is limited
// without telling it whether the name is in use: a handle it may not claim, and
// a user or broadcast group it may not see, all get the same answer.
func (s *handleService) checkLimitedClaim(v *directoryView, caller auth.Identity, ident *domain.Identity, slug string) error {
	g, err := s.store.GetMentionGroup(slug)
	if err != nil {
		g = nil
	}
	if s.checkClaim(caller, ident, slug, g) != nil {
		return errHandleClaimDenied
	}
	if g != nil && g.Mode != domain.MentionGroupModeExclusive && !s.sees(v, *g) {
		return errHandleClaimDenied
	}
	if _, err := s.store.GetIdentityByUsername(slug); err == nil && v.find(s.store, slug) == nil {
		return errHandleClaimDenied
	}
	return nil
}

// Release clears the holder of slug. Only the holder or an admin may release.
func (s *handleService) Release(caller auth.Identity, ident *domain.Identity, slug string) (*HandleChange, error) {
	slug = strings.TrimPrefix(strings.TrimSpace(slug), "@")
	v, err := newDirectoryView(s.store, s.policy, caller, ident.ID)
	if err != nil {
		return nil, err
	}
	g, err := s.findGroup(v, slug)
	if err != nil {
		return nil, err
	}
	if g.Mode != domain.MentionGroupModeExclusive {
		return nil, domain.ErrMentionGroupNotExclusive
	}
	if len(g.Members) == 0 {
		return &HandleChange{Slug: slug, Changed: false}, nil
	}
	if g.Members[0] != ident.Username && !s.isAdmin(caller, ident.Username) {
		return nil, errHandleReleaseDenied
	}
	prev, err := s.store.ReleaseHandle(slug)
	if err != nil {
		return nil, err
	}
	// Releases are silent: runners release on every shutdown. If the handle
	// stays unheld, mentions of it get a WarnUnattended notice, and the next
	// claim by someone else is announced as a handoff from prev.
	res := &HandleChange{Slug: slug, PreviousHolder: prev, Changed: prev != ""}
	if res.Changed {
		s.broadcastChange(*res, "release", ident)
	}
	return res, nil
}

// Delete removes a handle that nobody holds. Only admins may, and only super
// admins if a handles rule of the policy reserves it. The handle of a Hive team
// or project stays, since the next poll would create it again.
func (s *handleService) Delete(caller auth.Identity, ident *domain.Identity, slug string) error {
	if caller.External || ident.External || !s.isAdmin(caller, ident.Username) {
		return errHandleDeleteDenied
	}
	slug = strings.TrimPrefix(strings.TrimSpace(slug), "@")
	if s.currentPolicy().ReservesHandle(slug) && !s.isSuperAdmin(caller, ident.Username) {
		return errHandleReserved
	}
	if s.teams.HandleTeam(slug) != nil {
		return errHandleOwnedByTeam
	}
	last, err := s.store.DeleteUnheldHandle(slug)
	if err != nil {
		return err
	}
	log.Info("handles: deleted", "handle", slug, "by", ident.Username, "last_holder", last)
	s.broadcastChange(HandleChange{Slug: slug, PreviousHolder: last, Changed: true}, "delete", ident)
	return nil
}

// broadcastChange tells clients and webhooks about a change. actor is who made
// it, or nil when Sharkfin did.
func (s *handleService) broadcastChange(change HandleChange, action string, actor *domain.Identity) {
	if s.hub == nil {
		return
	}
	in := handleChangedInput{
		Change: change, Mode: domain.MentionGroupModeExclusive, Action: action, OccurredAt: time.Now().UTC(),
	}
	if actor != nil {
		in.Actor = protoActor(actor)
	}
	s.hub.BroadcastHandleChanged(in)
}

// hidden reports whether holder is a person who appears offline. Agents count as
// listening whenever they are.
func (s *handleService) hidden(holder string) bool {
	if s.hub == nil || !s.hub.appearsOffline(holder) {
		return false
	}
	i, err := s.store.GetIdentityByUsername(holder)
	return err != nil || i.Type == domain.IdentityTypeUser
}

func (s *handleService) view(g domain.MentionGroup) *sharkfinv1.Handle {
	v := &sharkfinv1.Handle{Slug: g.Slug, Mode: g.Mode, CreatedBy: g.CreatedBy}
	if v.Mode == "" {
		v.Mode = domain.MentionGroupModeBroadcast
	}
	if v.Mode == domain.MentionGroupModeExclusive {
		if len(g.Members) > 0 {
			v.Holder = g.Members[0]
			v.HolderOnline = s.listening(v.Holder) && !s.hidden(v.Holder)
		}
	} else {
		v.Members = g.Members
	}
	return v
}

// visible returns the part of g the viewer may see, and whether there is any.
// A free team handle is visible to the team.
func (s *handleService) visible(v *directoryView, g domain.MentionGroup) (domain.MentionGroup, bool) {
	out, ok := v.group(g)
	if !ok && len(g.Members) == 0 {
		ok = s.teams.HandleVisibleTo(g.Slug, v.caller.Subject, v.caller.GrantName())
	}
	return out, ok
}

// GetFor returns one handle as the viewer may see it.
func (s *handleService) GetFor(v *directoryView, slug string) (*sharkfinv1.Handle, error) {
	slug = strings.TrimPrefix(strings.TrimSpace(slug), "@")
	g, err := s.store.GetMentionGroup(slug)
	if err != nil {
		return nil, err
	}
	seen, ok := s.visible(v, *g)
	if !ok {
		return nil, fmt.Errorf("mention group not found: %s", slug)
	}
	return s.view(seen), nil
}

// Get returns one handle.
func (s *handleService) Get(slug string) (*sharkfinv1.Handle, error) {
	g, err := s.store.GetMentionGroup(strings.TrimPrefix(strings.TrimSpace(slug), "@"))
	if err != nil {
		return nil, err
	}
	return s.view(*g), nil
}

// List returns the handles the viewer may see (nil: all of them);
// exclusiveOnly filters out broadcast groups.
func (s *handleService) List(v *directoryView, exclusiveOnly bool) ([]*sharkfinv1.Handle, error) {
	groups, err := s.store.ListMentionGroups()
	if err != nil {
		return nil, err
	}
	out := make([]*sharkfinv1.Handle, 0, len(groups))
	for _, g := range groups {
		if exclusiveOnly && g.Mode != domain.MentionGroupModeExclusive {
			continue
		}
		if v != nil {
			var ok bool
			if g, ok = s.visible(v, g); !ok {
				continue
			}
		}
		out = append(out, s.view(g))
	}
	return out, nil
}

// mentionCandidates returns the distinct @tokens in body (outside code), in order.
func mentionCandidates(body string) []string {
	cleaned := stripCodeForMentions(body)
	seen := make(map[string]bool)
	var out []string
	for _, match := range mentionRe.FindAllStringSubmatchIndex(cleaned, -1) {
		if match[0] > 0 && !isMentionBoundary(cleaned[match[0]-1]) {
			continue
		}
		if !isMentionEnd(cleaned, match[1]) {
			continue
		}
		u := cleaned[match[2]:match[3]]
		if strings.EqualFold(u, "all") || seen[u] {
			continue
		}
		seen[u] = true
		out = append(out, u)
	}
	return out
}

// WarnUnattended posts a notice in ch when names (mentionCandidates of the
// body, or the sender's explicit list) include an exclusive handle that has no
// holder. A holder that isn't listening gets none: agents sleep between tasks
// and are woken by mentions. Only public channels get notices (the bot is not
// added to private channels or DMs). Handles hidden from the sender's directory
// view v get none.
func (s *handleService) WarnUnattended(ch *domain.Channel, v *directoryView, senderUsername string, names []string) {
	if s == nil || ch == nil || !ch.Public || ch.Type == "dm" || senderUsername == handlesBotUsername || senderUsername == alertmanagerUsername {
		return
	}
	var notes []string
	for _, tok := range names {
		if _, err := s.store.GetIdentityByUsername(tok); err == nil {
			continue
		}
		g, err := s.store.GetMentionGroup(tok)
		if err != nil || g.Mode != domain.MentionGroupModeExclusive || !s.sees(v, *g) {
			continue
		}
		if len(g.Members) == 0 {
			notes = append(notes, fmt.Sprintf("`@%s` has no holder, so nobody was notified. An agent can take it with `sharkfin handle claim %s`.", g.Slug, g.Slug))
		}
	}
	if len(notes) == 0 {
		return
	}
	s.post(ch, fmt.Sprintf("@%s %s", senderUsername, strings.Join(notes, " ")))
}

// announce posts a holder-change notice in the handle's project channel: the
// existing public channel named like the handle. No channel, no notice.
func (s *handleService) announce(slug, text string) {
	ch, err := s.store.GetChannelByRef(slug)
	if err != nil || ch == nil || !ch.Public || ch.IsArchived() {
		return
	}
	s.post(ch, text)
}

func (s *handleService) botIdentity() (*domain.Identity, error) {
	return s.store.UpsertIdentity(handlesBotIdentityID, handlesBotUsername, handlesBotDisplayName, "service", "service")
}

func (s *handleService) post(ch *domain.Channel, body string) {
	bot, err := s.botIdentity()
	if err != nil {
		log.Warn("handles: upsert bot identity", "err", err)
		return
	}
	if ok, err := s.store.IsChannelMember(ch.ID, bot.ID); err == nil && !ok {
		if err := s.store.AddChannelMember(ch.ID, bot.ID); err != nil {
			log.Warn("handles: join channel", "channel", ch.Name, "err", err)
			return
		}
	}
	mentionIDs, mentionUsernames := resolveMentions(s.store, ch.ID, bot.ID, body)
	sentAt := time.Now()
	msgID, msgSeq, err := s.store.SendMessage(ch.ID, bot.ID, body, nil, mentionIDs, nil)
	if err != nil {
		log.Warn("handles: post notice", "channel", ch.Name, "err", err)
		return
	}
	if s.hub != nil {
		s.hub.BroadcastMessage(ch.ID, ch.UUID, ch.Name, ch.Type, domain.Message{
			ID:         msgID,
			Seq:        msgSeq,
			ChannelID:  ch.ID,
			IdentityID: bot.ID,
			Body:       body,
			CreatedAt:  sentAt,
			From:       bot.Username,
			FromType:   bot.Type,
		}, mentionUsernames, nil, s.store, mentionIDs)
	}
}
