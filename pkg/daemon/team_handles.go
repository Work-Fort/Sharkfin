// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"fmt"
	"slices"
	"strings"

	"github.com/charmbracelet/log"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
	"github.com/Work-Fort/sharkfin/pkg/teams"
)

// checkTeamRefs decides whether a policy that is about to be saved may
// reference the teams it does. Unknown teams are rejected; when teams cannot
// be checked, only references already present in one of the base policies are
// accepted. Policies that are merely loaded never go through this.
func checkTeamRefs(dir *teams.Directory, next *policy.Policy, bases ...*policy.Policy) error {
	refs := next.TeamRefs()
	if len(refs) == 0 {
		return nil
	}
	if unusable := dir.Usable(); unusable != nil {
		var known []string
		for _, base := range bases {
			known = append(known, base.TeamRefs()...)
		}
		added := slices.DeleteFunc(refs, func(slug string) bool { return slices.Contains(known, slug) })
		if len(added) > 0 {
			return fmt.Errorf("cannot add team references (%s): %w", teamList(added), unusable)
		}
		return nil
	}
	unknown := slices.DeleteFunc(refs, dir.Exists)
	if len(unknown) > 0 {
		return fmt.Errorf("unknown teams: %s", teamList(unknown))
	}
	return nil
}

func teamList(slugs []string) string {
	return "team:" + strings.Join(slugs, ", team:")
}

// teamHandles keeps the handles of Hive teams and projects in line with the team directory:
// it creates them, releases them from holders who lost eligibility, and moves
// them to a connected member when the holder stops listening. run is called
// after every directory poll, from one goroutine.
type teamHandles struct {
	svc    *handleService
	warned map[string]string // handle → conflict already logged
}

func newTeamHandles(svc *handleService) *teamHandles {
	return &teamHandles{svc: svc, warned: make(map[string]string)}
}

func (r *teamHandles) run() {
	owned := r.svc.teams.HandleTeams()
	if len(owned) == 0 {
		return
	}
	idents, err := r.svc.store.ListIdentities()
	if err != nil {
		log.Warn("handles: list identities", "err", err)
		return
	}
	if len(idents) == 0 {
		// The first identity ever stored becomes admin; that must not be the
		// bot that creates handles.
		return
	}
	for _, team := range owned {
		if err := r.reconcile(team, idents); err != nil {
			log.Warn("handles: reconcile team handle", "handle", team.SharkfinHandle, "team", team.Slug, "err", err)
		}
	}
}

// conflict returns why the team's handle cannot exist, or "".
func (r *teamHandles) conflict(slug string, idents []domain.Identity, g *domain.MentionGroup) string {
	if err := validateHandleSlug(slug); err != nil {
		return err.Error()
	}
	if slices.ContainsFunc(idents, func(i domain.Identity) bool { return i.Username == slug }) {
		return "the name is already a username"
	}
	if g != nil && g.Mode != domain.MentionGroupModeExclusive {
		return "the name is already a broadcast group"
	}
	return ""
}

func (r *teamHandles) reconcile(team *domain.Team, idents []domain.Identity) error {
	svc, slug := r.svc, team.SharkfinHandle

	// The group (and its ClaimSeq) must be read before anyone's listening
	// state, so that a claim made after that state was read wins.
	g, err := svc.store.GetMentionGroup(slug)
	if err != nil && !strings.Contains(err.Error(), "not found") {
		return err
	}
	if why := r.conflict(slug, idents, g); why != "" {
		if r.warned[slug] != why {
			log.Warn("handles: cannot use the handle of a team or project", "handle", slug, "owner", team.Slug, "reason", why)
			r.warned[slug] = why
		}
		return nil
	}
	delete(r.warned, slug)
	if g == nil {
		bot, err := svc.botIdentity()
		if err != nil {
			return err
		}
		_, err = svc.store.CreateMentionGroupWithMode(slug, bot.ID, domain.MentionGroupModeExclusive)
		return err
	}

	// A released handle is still its last holder's for the listening grace, so
	// a runner that releases on shutdown can re-claim on boot.
	held := len(g.Members) > 0
	holder := g.LastHolder
	if held {
		holder = g.Members[0]
	}
	if holder == "" {
		return nil // never claimed
	}
	ident, err := svc.store.GetIdentityByUsername(holder)
	if err != nil {
		return err
	}
	eligible := svc.mayKeep(team, ident)
	if eligible && svc.listening(holder) {
		return nil
	}

	// idents is sorted by username, which makes the choice deterministic.
	next := slices.IndexFunc(idents, func(i domain.Identity) bool {
		return i.Username != holder && !i.IsDeactivated() &&
			!i.External && team.CanHoldHandle(i.AuthID, i.Username) && svc.connected(i.Username)
	})
	if next < 0 {
		if eligible || !held {
			return nil
		}
		released, err := svc.store.ReassignHandle(g.ID, g.ClaimSeq, "")
		if err == nil && released {
			log.Info("handles: released team handle; holder is no longer eligible", "handle", slug, "holder", holder)
			svc.broadcastChange(HandleChange{Slug: slug, PreviousHolder: holder, Changed: true}, "release", nil)
		}
		return err
	}

	moved, err := svc.store.ReassignHandle(g.ID, g.ClaimSeq, idents[next].ID)
	if err != nil || !moved {
		return err
	}
	to, why := idents[next].Username, "no longer eligible"
	if eligible {
		why = "not listening"
	}
	log.Info("handles: team handle failed over", "handle", slug, "from", holder, "to", to, "reason", why)
	svc.broadcastChange(HandleChange{Slug: slug, Holder: to, PreviousHolder: holder, Changed: true}, "failover", nil)
	svc.announce(slug, fmt.Sprintf("**%s** took over `@%s` (previously %s, %s).", to, slug, holder, why))
	return nil
}

// mayKeep reports whether ident may go on holding the team's handle: eligible
// members, and admins, who may claim any handle.
func (s *handleService) mayKeep(team *domain.Team, ident *domain.Identity) bool {
	if ident.IsDeactivated() || ident.External {
		return false
	}
	return team.CanHoldHandle(ident.AuthID, ident.Username) ||
		s.isAdmin(auth.Identity{ID: ident.AuthID, Username: ident.Username}, ident.Username)
}

// connected reports whether username is reachable right now, without the grace
// that listening allows.
func (s *handleService) connected(username string) bool {
	return presenceIsOnline(s.presence, username) || (s.hub != nil && s.hub.IsListening(username, 0))
}

// checkClaim returns nil when the caller may claim the handle.
func (s *handleService) checkClaim(caller auth.Identity, ident *domain.Identity, slug string, g *domain.MentionGroup) error {
	team := s.teams.HandleTeam(slug)
	if team == nil {
		who := caller.Principal()
		who.Username = ident.Username
		if s.currentPolicy().CanClaimHandle(who, slug) || s.isAdmin(caller, ident.Username) {
			return nil
		}
		return errHandleClaimDenied
	}
	if s.isAdmin(caller, ident.Username) {
		return nil
	}
	if unusable := s.teams.Usable(); unusable != nil {
		if g != nil && len(g.Members) > 0 && g.Members[0] == ident.Username {
			return nil // re-claiming what it already holds
		}
		return fmt.Errorf("%w: %w", errHandleClaimDenied, unusable)
	}
	if !team.CanHoldHandle(caller.ID, ident.Username) {
		return errHandleClaimDenied
	}
	return nil
}
