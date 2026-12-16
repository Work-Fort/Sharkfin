// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"slices"
	"strings"

	"github.com/charmbracelet/log"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// teamGroups keeps one broadcast mention group per Hive team, @<team>-team,
// whose members are exactly the team's members in the latest usable snapshot.
// The groups are ordinary mention groups owned by the handles bot, so
// mentions, autocomplete and notifications resolve them from the store without
// asking Hive; nobody else can edit their members. run is called after every
// directory poll, from one goroutine.
type teamGroups struct {
	svc    *handleService
	warned map[string]string // group slug → conflict already logged
}

func newTeamGroups(svc *handleService) *teamGroups {
	return &teamGroups{svc: svc, warned: make(map[string]string)}
}

func (r *teamGroups) run() {
	list, usable := r.svc.teams.Teams()
	if !usable {
		return // keep the groups as they are until Hive answers again
	}
	idents, err := r.svc.store.ListIdentities()
	if err != nil {
		log.Warn("team groups: list identities", "err", err)
		return
	}
	if len(idents) == 0 {
		// The first identity ever stored becomes admin; that must not be the
		// bot that owns the groups.
		return
	}
	bot, err := r.svc.botIdentity()
	if err != nil {
		log.Warn("team groups: bot identity", "err", err)
		return
	}
	wanted := make(map[string]bool, len(list))
	for i := range list {
		team := &list[i]
		slug := domain.TeamGroupSlug(team.Slug)
		if err := r.reconcile(team, slug, list, idents, bot); err != nil {
			log.Warn("team groups: reconcile", "group", slug, "team", team.Slug, "err", err)
		}
		wanted[slug] = true
	}
	r.removeStale(wanted, bot)
}

// owned reports whether g is a team group this reconciler manages.
func (r *teamGroups) owned(g *domain.MentionGroup, bot *domain.Identity) bool {
	return g.Mode == domain.MentionGroupModeBroadcast && g.CreatedBy == bot.Username &&
		strings.HasSuffix(g.Slug, domain.TeamGroupSuffix)
}

// conflict returns why the group cannot exist, or "".
func (r *teamGroups) conflict(slug string, list []domain.Team, idents []domain.Identity, g *domain.MentionGroup, bot *domain.Identity) string {
	if err := validateHandleSlug(slug); err != nil {
		return err.Error()
	}
	if slices.ContainsFunc(idents, func(i domain.Identity) bool { return i.Username == slug }) {
		return "the name is already a username"
	}
	if slices.ContainsFunc(list, func(t domain.Team) bool { return t.SharkfinHandle == slug }) {
		return "the name is already a team handle"
	}
	if g != nil && !r.owned(g, bot) {
		return "the name is already a handle or mention group"
	}
	return ""
}

func (r *teamGroups) reconcile(team *domain.Team, slug string, list []domain.Team, idents []domain.Identity, bot *domain.Identity) error {
	store := r.svc.store
	g, err := store.GetMentionGroup(slug)
	if err != nil && !strings.Contains(err.Error(), "not found") {
		return err
	}
	if why := r.conflict(slug, list, idents, g, bot); why != "" {
		if r.warned[slug] != why {
			log.Warn("team groups: skipping team group", "group", slug, "team", team.Slug, "reason", why)
			r.warned[slug] = why
		}
		return nil
	}
	delete(r.warned, slug)

	var id int64
	var have []string
	if g == nil {
		if id, err = store.CreateMentionGroupWithMode(slug, bot.ID, domain.MentionGroupModeBroadcast); err != nil {
			return err
		}
		log.Info("team groups: created", "group", slug, "team", team.Slug)
	} else {
		id, have = g.ID, g.Members
	}

	want := team.MemberUsernames(idents)
	byName := make(map[string]string, len(idents))
	for _, i := range idents {
		byName[i.Username] = i.ID
	}
	for _, name := range want {
		if !slices.Contains(have, name) {
			if err := store.AddMentionGroupMember(id, byName[name]); err != nil {
				return err
			}
		}
	}
	for _, name := range have {
		if slices.Contains(want, name) {
			continue
		}
		memberID, ok := byName[name]
		if !ok {
			// Not in the identity list read for this poll: look the member up
			// directly so it can still be removed; skip it if it is gone.
			ident, err := store.GetIdentityByUsername(name)
			if err != nil || ident == nil {
				log.Debug("team groups: member has no identity, skipping", "group", slug, "member", name)
				continue
			}
			memberID = ident.ID
		}
		if err := store.RemoveMentionGroupMember(id, memberID); err != nil {
			return err
		}
	}
	return nil
}

// removeStale deletes the groups of teams that are no longer in Hive.
func (r *teamGroups) removeStale(wanted map[string]bool, bot *domain.Identity) {
	groups, err := r.svc.store.ListMentionGroups()
	if err != nil {
		log.Warn("team groups: list groups", "err", err)
		return
	}
	for i := range groups {
		g := &groups[i]
		if wanted[g.Slug] || !r.owned(g, bot) {
			continue
		}
		if err := r.svc.store.DeleteMentionGroup(g.ID); err != nil {
			log.Warn("team groups: delete", "group", g.Slug, "err", err)
			continue
		}
		log.Info("team groups: removed; the team is gone from Hive", "group", g.Slug)
	}
}
