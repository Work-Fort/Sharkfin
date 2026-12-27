// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/charmbracelet/log"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
	"github.com/Work-Fort/sharkfin/pkg/teams"
)

const permSetChannelTeam = "set_channel_team"

// newClientCapabilities is the reply to a capabilities request. It has both
// lists also when they are empty.
func newClientCapabilities(perms []string, own []*sharkfinv1.ChannelTeam) clientJSON {
	c := capabilitiesChanged(perms)
	c.msg = &sharkfinv1.ClientCapabilities{Permissions: perms, Teams: own}
	c.always = []string{"teams"}
	return c
}

// capabilitiesChanged is the capabilities event, which has only the
// permissions. Clients get null, not [], for a role without any.
func capabilitiesChanged(perms []string) clientJSON {
	c := clientJSON{msg: &sharkfinv1.ClientCapabilities{Permissions: perms}}
	if perms == nil {
		c.raw = map[string]any{"permissions": nil}
	}
	return c
}

func newChannelTeam(t *domain.Team) *sharkfinv1.ChannelTeam {
	name := t.DisplayName
	if name == "" {
		name = t.Slug
	}
	return &sharkfinv1.ChannelTeam{Id: t.ID, Slug: t.Slug, Name: name}
}

// ownTeams returns the teams the caller is in, never nil.
func ownTeams(dir *teams.Directory, caller auth.Identity) []*sharkfinv1.ChannelTeam {
	out := []*sharkfinv1.ChannelTeam{}
	for _, t := range dir.TeamsOf(caller.ID, callerPerson(caller).GrantName()) {
		out = append(out, newChannelTeam(t))
	}
	return out
}

// teamView is which channel teams one caller may see: all of them with the
// policy's directory grant, otherwise only their own.
type teamView struct {
	dir    *teams.Directory
	caller policy.Person
	full   bool
}

func newTeamView(dir *teams.Directory, polRel *policy.Reloader, caller auth.Identity) teamView {
	p := callerPerson(caller)
	return teamView{dir: dir, caller: p, full: polRel.Current().CanReadDirectory(p)}
}

// team returns the team to show for a channel, or nil when it has none, Hive no
// longer has it, or the caller may not see it.
func (v teamView) team(id string) *sharkfinv1.ChannelTeam {
	t := v.dir.TeamByID(id)
	if t == nil || (!v.full && !t.HasMember(v.caller.Subject, v.caller.GrantName())) {
		return nil
	}
	return newChannelTeam(t)
}

var errSubChannelTeam = &channelRenameError{status: http.StatusBadRequest, message: "a sub-channel always has its parent's team"}

func requireSetChannelTeam(store domain.Store, polRel *policy.Reloader, username string) error {
	ok, err := authorizer{store, polRel}.Has(username, permSetChannelTeam)
	if err != nil {
		return &channelRenameError{status: http.StatusInternalServerError, message: fmt.Sprintf("check permission: %v", err)}
	}
	if !ok {
		return &channelRenameError{status: http.StatusForbidden, message: "permission denied: " + permSetChannelTeam}
	}
	return nil
}

// findTeam looks up a team that a channel is about to get.
func findTeam(dir *teams.Directory, slug string) (*domain.Team, error) {
	t, err := dir.TeamBySlug(slug)
	if err != nil {
		return nil, &channelRenameError{status: http.StatusServiceUnavailable, message: "cannot set a team: " + err.Error()}
	}
	if t == nil {
		return nil, &channelRenameError{status: http.StatusBadRequest, message: "unknown team: " + slug}
	}
	return t, nil
}

// executeChannelTeam groups a top-level channel, and with it its sub-channels,
// under the team with the given slug, or under none when it is empty. This never
// changes who may use the channel. Setting the current team again succeeds
// without a broadcast.
func executeChannelTeam(
	store domain.Store,
	hub *Hub,
	polRel *policy.Reloader,
	dir *teams.Directory,
	caller auth.Identity,
	username string,
	channelRef string,
	slug *string,
) (*sharkfinv1.SetChannelTeamResponse, error) {
	ref := strings.TrimPrefix(strings.TrimSpace(channelRef), "#")
	if ref == "" {
		return nil, &channelRenameError{status: http.StatusBadRequest, message: "channel is required"}
	}
	if slug == nil {
		return nil, &channelRenameError{status: http.StatusBadRequest, message: `team is required (a team slug, or "" for none)`}
	}
	if err := requireSetChannelTeam(store, polRel, username); err != nil {
		return nil, err
	}

	ch, err := store.GetChannelByRef(ref)
	if err != nil {
		if errors.Is(err, domain.ErrChannelNotFound) {
			return nil, &channelRenameError{status: http.StatusNotFound, message: "channel not found"}
		}
		return nil, &channelRenameError{status: http.StatusInternalServerError, message: fmt.Sprintf("get channel: %v", err)}
	}
	if ch.Type != "channel" {
		return nil, &channelRenameError{status: http.StatusBadRequest, message: "a direct message cannot have a team"}
	}
	if err := (authorizer{store, polRel}).requireOn(username, permSetChannelTeam, ch); err != nil {
		return nil, err
	}
	if !checkPolicyChannel(polRel, caller, ch.UUID, ch.Name, "manage") {
		return nil, &channelRenameError{status: http.StatusForbidden, message: "permission denied by policy: manage " + ch.Name}
	}
	if ch.IsArchived() {
		return nil, &channelRenameError{status: http.StatusConflict, message: domain.ErrChannelArchived.Error()}
	}
	if ch.ParentID != nil {
		return nil, errSubChannelTeam
	}

	teamID := ""
	if want := strings.TrimSpace(*slug); want != "" {
		team, err := findTeam(dir, want)
		if err != nil {
			return nil, err
		}
		teamID = team.ID
	}
	res := &sharkfinv1.SetChannelTeamResponse{
		Id:   ch.ID,
		Uuid: ch.UUID,
		Name: ch.Name,
		Team: newTeamView(dir, polRel, caller).team(teamID),
	}
	if ch.TeamID == teamID {
		return res, nil
	}
	if err := store.SetChannelTeam(ch.ID, teamID); err != nil {
		if errors.Is(err, domain.ErrChannelNotFound) {
			return nil, &channelRenameError{status: http.StatusNotFound, message: "channel not found"}
		}
		return nil, &channelRenameError{status: http.StatusInternalServerError, message: err.Error()}
	}
	if hub != nil {
		ch.TeamID = teamID
		hub.BroadcastChannelUpdated(ch, ch.Access(), store)
		broadcastSubChannelsUpdated(store, hub, ch.ID)
	}
	return res, nil
}

// broadcastSubChannelsUpdated announces the sub-channels of a channel whose team
// changed: some people can read only those.
func broadcastSubChannelsUpdated(store domain.Store, hub *Hub, parentID int64) {
	all, err := store.ListAllChannelsWithMembership("")
	if err != nil {
		log.Warn("channel team: list sub-channels", "err", err)
		return
	}
	for _, sub := range all {
		if sub.ParentID != nil && *sub.ParentID == parentID {
			hub.BroadcastChannelUpdated(&sub.Channel, sub.Access(), store)
		}
	}
}
