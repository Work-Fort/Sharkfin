// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/charmbracelet/log"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
	"github.com/Work-Fort/sharkfin/pkg/teams"
)

const permSetChannelTeam = "set_channel_team"

// The JSON below follows workfort.sharkfin.v1 channel.proto (ChannelTeam,
// SetChannelTeamRequest, SetChannelTeamResponse, ChannelUpdated and
// ClientCapabilities), plus the numeric id that existing clients read. Use the
// generated types once a Proto release has them.

// channelTeam is the team a channel is grouped under.
type channelTeam struct {
	ID   string `json:"id"`
	Slug string `json:"slug"`
	Name string `json:"name"`
}

type setChannelTeamRequest struct {
	Channel string  `json:"channel"`
	Team    *string `json:"team"`
}

type channelTeamResult struct {
	ID   int64        `json:"id"`
	UUID string       `json:"uuid"`
	Name string       `json:"name"`
	Team *channelTeam `json:"team,omitempty"`
}

type channelUpdatedEvent struct {
	ID     int64        `json:"id"`
	UUID   string       `json:"uuid"`
	Name   string       `json:"name"`
	Public bool         `json:"public"`
	Team   *channelTeam `json:"team,omitempty"`
}

type clientCapabilities struct {
	Permissions []string      `json:"permissions"`
	Teams       []channelTeam `json:"teams"`
}

func newChannelTeam(t *domain.Team) channelTeam {
	name := t.DisplayName
	if name == "" {
		name = t.Slug
	}
	return channelTeam{ID: t.ID, Slug: t.Slug, Name: name}
}

// ownTeams returns the teams the caller is in, never nil.
func ownTeams(dir *teams.Directory, caller auth.Identity) []channelTeam {
	out := []channelTeam{}
	for _, t := range dir.TeamsOf(caller.ID, caller.Username) {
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
func (v teamView) team(id string) *channelTeam {
	t := v.dir.TeamByID(id)
	if t == nil || (!v.full && !t.HasMember(v.caller.Subject, v.caller.Username)) {
		return nil
	}
	out := newChannelTeam(t)
	return &out
}

var errSubChannelTeam = &channelRenameError{status: http.StatusBadRequest, message: "a sub-channel always has its parent's team"}

func requireSetChannelTeam(store domain.Store, username string) error {
	ok, err := store.HasPermission(username, permSetChannelTeam)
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
) (*channelTeamResult, error) {
	ref := strings.TrimPrefix(strings.TrimSpace(channelRef), "#")
	if ref == "" {
		return nil, &channelRenameError{status: http.StatusBadRequest, message: "channel is required"}
	}
	if slug == nil {
		return nil, &channelRenameError{status: http.StatusBadRequest, message: `team is required (a team slug, or "" for none)`}
	}
	if err := requireSetChannelTeam(store, username); err != nil {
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
	res := &channelTeamResult{ID: ch.ID, UUID: ch.UUID, Name: ch.Name, Team: newTeamView(dir, polRel, caller).team(teamID)}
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
		hub.BroadcastChannelUpdated(ch, ch.Public, store)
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
			hub.BroadcastChannelUpdated(&sub.Channel, sub.Public, store)
		}
	}
}
