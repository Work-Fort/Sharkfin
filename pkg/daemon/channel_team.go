// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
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

// These add to the generated workfort.sharkfin.v1 types what existing clients
// read and the types leave out: the numeric channel id, and empty lists. All of
// it goes through encoding/json, which gives these messages (only strings, bools
// and lists) the same field names and order as wire.Marshal.

type channelTeamResult struct {
	ID int64 `json:"id"`
	*sharkfinv1.SetChannelTeamResponse
}

type channelUpdatedEvent struct {
	ID int64 `json:"id"`
	*sharkfinv1.ChannelUpdated
	// These move into ChannelUpdated once a Proto release has them there. The
	// parent fields are absent for a top-level channel, and the display name for
	// one that has none.
	DisplayName string `json:"display_name,omitempty"`
	ParentID    *int64 `json:"parent_id,omitempty"`
	ParentUUID  string `json:"parent_uuid,omitempty"`
	ParentName  string `json:"parent_name,omitempty"`
}

type clientCapabilities struct {
	*sharkfinv1.ClientCapabilities
}

// MarshalJSON writes both lists also when they are empty.
func (c clientCapabilities) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Permissions []string                  `json:"permissions"`
		Teams       []*sharkfinv1.ChannelTeam `json:"teams"`
	}{c.GetPermissions(), c.GetTeams()})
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
func (v teamView) team(id string) *sharkfinv1.ChannelTeam {
	t := v.dir.TeamByID(id)
	if t == nil || (!v.full && !t.HasMember(v.caller.Subject, v.caller.Username)) {
		return nil
	}
	return newChannelTeam(t)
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
	res := &channelTeamResult{ID: ch.ID, SetChannelTeamResponse: &sharkfinv1.SetChannelTeamResponse{
		Uuid: ch.UUID,
		Name: ch.Name,
		Team: newTeamView(dir, polRel, caller).team(teamID),
	}}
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
