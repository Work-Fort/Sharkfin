// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
	"github.com/Work-Fort/sharkfin/pkg/teams"
)

type channelCreateResult struct {
	ID          int64                   `json:"id"`
	UUID        string                  `json:"uuid"`
	Name        string                  `json:"name"`
	DisplayName string                  `json:"display_name,omitempty"`
	Public      bool                    `json:"public"`
	ParentID    *int64                  `json:"parent_id,omitempty"`
	ParentUUID  string                  `json:"parent_uuid,omitempty"`
	ParentName  string                  `json:"parent_name,omitempty"`
	Team        *sharkfinv1.ChannelTeam `json:"team,omitempty"`
}

func executeChannelCreate(
	store domain.Store,
	polRel *policy.Reloader,
	dir *teams.Directory,
	caller auth.Identity,
	creator *domain.Identity,
	rawName string,
	public bool,
	publicSet bool,
	parentRef string,
	memberUsernames []string,
	teamSlug string,
	rawDisplayName string,
) (*channelCreateResult, error) {
	cleanName := strings.TrimPrefix(strings.TrimSpace(rawName), "#")
	if cleanName == "" {
		return nil, &channelRenameError{status: http.StatusBadRequest, message: "name is required"}
	}
	if err := domain.ValidateChannelName(cleanName); err != nil {
		return nil, &channelRenameError{status: http.StatusBadRequest, message: err.Error()}
	}

	displayLabel, err := domain.CleanChannelDisplayName(rawDisplayName)
	if err != nil {
		return nil, &channelRenameError{status: http.StatusBadRequest, message: err.Error()}
	}

	if creator == nil {
		return nil, &channelRenameError{status: http.StatusUnauthorized, message: "identity required"}
	}

	memberIDs := []string{creator.ID}
	seenIDs := map[string]bool{creator.ID: true}
	var view *directoryView
	if len(memberUsernames) > 0 {
		var err error
		if view, err = newDirectoryView(store, polRel, caller, creator.ID); err != nil {
			return nil, &channelRenameError{status: http.StatusInternalServerError, message: err.Error()}
		}
	}
	for _, m := range memberUsernames {
		ident := view.find(store, m)
		if ident == nil {
			return nil, &channelRenameError{status: http.StatusBadRequest, message: fmt.Sprintf("user not found: %s", m)}
		}
		if ident.IsDeactivated() {
			return nil, &channelRenameError{status: http.StatusBadRequest, message: fmt.Sprintf("user is deactivated: %s", m)}
		}
		if !seenIDs[ident.ID] {
			seenIDs[ident.ID] = true
			memberIDs = append(memberIDs, ident.ID)
		}
	}

	pRef := strings.TrimPrefix(strings.TrimSpace(parentRef), "#")
	if pRef == "" {
		if !checkPolicyChannel(polRel, caller, "", cleanName, "manage") {
			return nil, &channelRenameError{status: http.StatusForbidden, message: "permission denied by policy: manage " + cleanName}
		}
		var team *domain.Team
		if teamSlug = strings.TrimSpace(teamSlug); teamSlug != "" {
			if err := requireSetChannelTeam(store, creator.Username); err != nil {
				return nil, err
			}
			var err error
			if team, err = findTeam(dir, teamSlug); err != nil {
				return nil, err
			}
		}
		chID, err := store.CreateChannel(cleanName, public, memberIDs, "channel")
		if err != nil {
			if errors.Is(err, domain.ErrChannelExists) || strings.Contains(strings.ToLower(err.Error()), "unique") {
				return nil, &channelRenameError{status: http.StatusConflict, message: fmt.Sprintf("channel name already exists: %s", cleanName)}
			}
			return nil, &channelRenameError{status: http.StatusInternalServerError, message: err.Error()}
		}
		res := &channelCreateResult{
			ID:     chID,
			Name:   cleanName,
			Public: public,
		}
		if displayLabel != "" {
			if err := store.SetChannelDisplayName(chID, displayLabel); err != nil {
				return nil, &channelRenameError{status: http.StatusInternalServerError, message: fmt.Sprintf("channel created, but without its display_name: %v", err)}
			}
			res.DisplayName = displayLabel
		}
		if team != nil {
			if err := store.SetChannelTeam(chID, team.ID); err != nil {
				return nil, &channelRenameError{status: http.StatusInternalServerError, message: fmt.Sprintf("channel created, but without its team: %v", err)}
			}
			res.Team = newTeamView(dir, polRel, caller).team(team.ID)
		}
		if created, err := store.GetChannelByID(chID); err == nil {
			res.UUID = created.UUID
		}
		return res, nil
	}

	if strings.TrimSpace(teamSlug) != "" {
		return nil, errSubChannelTeam
	}
	if displayLabel != "" {
		return nil, &channelRenameError{status: http.StatusBadRequest, message: domain.ErrSubChannelDisplayName.Error()}
	}
	parent, err := store.GetChannelByRef(pRef)
	if err != nil {
		if errors.Is(err, domain.ErrChannelNotFound) {
			return nil, &channelRenameError{status: http.StatusNotFound, message: "parent channel not found"}
		}
		return nil, &channelRenameError{status: http.StatusInternalServerError, message: fmt.Sprintf("get parent channel: %v", err)}
	}
	if parent.Type != "channel" {
		return nil, &channelRenameError{status: http.StatusBadRequest, message: domain.ErrInvalidParentChannel.Error()}
	}
	if parent.ParentID != nil {
		return nil, &channelRenameError{status: http.StatusBadRequest, message: domain.ErrMaxChannelDepth.Error()}
	}
	if parent.IsArchived() {
		return nil, &channelRenameError{status: http.StatusConflict, message: domain.ErrChannelArchived.Error()}
	}

	var slug, displayName string
	prefix := parent.Name + "-"
	if strings.HasPrefix(cleanName, prefix) && len(cleanName) > len(prefix) {
		slug = cleanName
		displayName = strings.TrimPrefix(cleanName, prefix)
	} else {
		slug = prefix + cleanName
		displayName = cleanName
	}
	if err := domain.ValidateChannelName(slug); err != nil {
		return nil, &channelRenameError{status: http.StatusBadRequest, message: err.Error()}
	}

	if !publicSet {
		public = parent.Public
	} else if !parent.Public && public {
		return nil, &channelRenameError{status: http.StatusBadRequest, message: "sub-channel of a private channel cannot be public"}
	}

	if !checkPolicyChannel(polRel, caller, parent.UUID, parent.Name, "manage") {
		return nil, &channelRenameError{status: http.StatusForbidden, message: "permission denied by policy: manage " + parent.Name}
	}
	if !checkPolicyChannel(polRel, caller, "", slug, "manage") {
		return nil, &channelRenameError{status: http.StatusForbidden, message: "permission denied by policy: manage " + slug}
	}

	if !parent.Public {
		isMember, mErr := store.IsChannelMember(parent.ID, creator.ID)
		if mErr != nil {
			return nil, &channelRenameError{status: http.StatusInternalServerError, message: fmt.Sprintf("check parent membership: %v", mErr)}
		}
		if !isMember {
			hasAdmin, _ := store.HasPermission(creator.Username, "manage_roles")
			if !hasAdmin {
				return nil, &channelRenameError{status: http.StatusForbidden, message: "permission denied: not a member of parent channel"}
			}
		}
	}

	chID, err := store.CreateSubChannel(parent.ID, slug, displayName, public, creator.ID, memberIDs)
	if err != nil {
		switch {
		case errors.Is(err, domain.ErrChannelExists):
			return nil, &channelRenameError{status: http.StatusConflict, message: err.Error()}
		case errors.Is(err, domain.ErrMaxChannelDepth), errors.Is(err, domain.ErrInvalidParentChannel):
			return nil, &channelRenameError{status: http.StatusBadRequest, message: err.Error()}
		case errors.Is(err, domain.ErrChannelArchived):
			return nil, &channelRenameError{status: http.StatusConflict, message: err.Error()}
		case errors.Is(err, domain.ErrChannelNotFound):
			return nil, &channelRenameError{status: http.StatusNotFound, message: err.Error()}
		default:
			return nil, &channelRenameError{status: http.StatusInternalServerError, message: err.Error()}
		}
	}

	res := &channelCreateResult{
		ID:          chID,
		Name:        slug,
		DisplayName: displayName,
		Public:      public,
		ParentID:    &parent.ID,
		ParentUUID:  parent.UUID,
		ParentName:  parent.Name,
	}
	if created, err := store.GetChannelByID(chID); err == nil {
		res.UUID = created.UUID
	}
	return res, nil
}
