// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

const permMoveChannel = "move_channel"

// moveChannelRequest is the request of channel_move. It moves to
// workfort.sharkfin.v1 once a Proto release has it.
type moveChannelRequest struct {
	Channel string `json:"channel"`
	// Parent is the new parent's name or UUID, or "" for the top level. It is
	// required, so that a forgotten parent never moves a channel.
	Parent *string `json:"parent"`
}

type channelMoveResult struct {
	ID          int64  `json:"id"`
	UUID        string `json:"uuid"`
	Name        string `json:"name"`
	DisplayName string `json:"display_name,omitempty"`
	Public      bool   `json:"public"`
	ParentID    *int64 `json:"parent_id,omitempty"`
	ParentUUID  string `json:"parent_uuid,omitempty"`
	ParentName  string `json:"parent_name,omitempty"`
}

func newChannelMoveResult(ch *domain.Channel) *channelMoveResult {
	return &channelMoveResult{
		ID:          ch.ID,
		UUID:        ch.UUID,
		Name:        ch.Name,
		DisplayName: ch.DisplayName,
		Public:      ch.Public,
		ParentID:    ch.ParentID,
		ParentUUID:  ch.ParentUUID,
		ParentName:  ch.ParentName,
	}
}

// executeChannelMove makes a channel a sub-channel of a parent, or a top-level
// channel when parentRef is empty, under the same rules as creating one. The
// channel keeps its name, so policy rules, links and aliases keep matching.
// Changing its team that way needs set_channel_team as well. Moving it to where
// it already is succeeds without a broadcast.
func executeChannelMove(
	store domain.Store,
	hub *Hub,
	polRel *policy.Reloader,
	caller auth.Identity,
	username string,
	channelRef string,
	parentRef *string,
) (*channelMoveResult, error) {
	ref := strings.TrimPrefix(strings.TrimSpace(channelRef), "#")
	if ref == "" {
		return nil, &channelRenameError{status: http.StatusBadRequest, message: "channel is required"}
	}
	if parentRef == nil {
		return nil, &channelRenameError{status: http.StatusBadRequest, message: `parent is required (a channel, or "" for the top level)`}
	}

	ok, err := store.HasPermission(username, permMoveChannel)
	if err != nil {
		return nil, &channelRenameError{status: http.StatusInternalServerError, message: fmt.Sprintf("check permission: %v", err)}
	}
	if !ok {
		return nil, &channelRenameError{status: http.StatusForbidden, message: "permission denied: " + permMoveChannel}
	}

	ch, err := store.GetChannelByRef(ref)
	if err != nil {
		return nil, moveError(err, "channel not found")
	}
	if ch.Type != "channel" {
		return nil, moveError(domain.ErrCannotMoveDM, "")
	}
	if err := requireManage(polRel, caller, ch.UUID, ch.Name); err != nil {
		return nil, err
	}
	if ch.IsArchived() {
		return nil, moveError(domain.ErrChannelArchived, "")
	}

	var parentID *int64
	if pRef := strings.TrimPrefix(strings.TrimSpace(*parentRef), "#"); pRef != "" {
		parent, err := store.GetChannelByRef(pRef)
		if err != nil {
			return nil, moveError(err, "parent channel not found")
		}
		if err := requireManage(polRel, caller, parent.UUID, parent.Name); err != nil {
			return nil, err
		}
		if !parent.Public && parent.Type == "channel" {
			if err := requireParentMember(store, username, parent.ID); err != nil {
				return nil, err
			}
		}
		parentID = &parent.ID
	}
	if ch.ParentID != nil {
		if err := requireManage(polRel, caller, ch.ParentUUID, ch.ParentName); err != nil {
			return nil, err
		}
	}
	if (parentID == nil && ch.ParentID == nil) || (parentID != nil && ch.ParentID != nil && *parentID == *ch.ParentID) {
		return newChannelMoveResult(ch), nil
	}

	maySetTeam, err := store.HasPermission(username, permSetChannelTeam)
	if err != nil {
		return nil, &channelRenameError{status: http.StatusInternalServerError, message: fmt.Sprintf("check permission: %v", err)}
	}
	// The store checks the parent, the depth and the team in the same transaction.
	if err := store.MoveChannel(ch.ID, parentID, maySetTeam); err != nil {
		return nil, moveError(err, "channel not found")
	}
	moved, err := store.GetChannelByID(ch.ID)
	if err != nil {
		return nil, moveError(err, "channel not found")
	}
	if hub != nil {
		hub.BroadcastChannelUpdated(moved, moved.Public, store)
	}
	return newChannelMoveResult(moved), nil
}

func requireManage(polRel *policy.Reloader, caller auth.Identity, uuid, name string) error {
	if !checkPolicyChannel(polRel, caller, uuid, name, "manage") {
		return &channelRenameError{status: http.StatusForbidden, message: "permission denied by policy: manage " + name}
	}
	return nil
}

// requireParentMember lets only members of a private parent, or callers with
// manage_roles, put channels under it.
func requireParentMember(store domain.Store, username string, parentID int64) error {
	ident, err := store.GetIdentityByUsername(username)
	if err != nil {
		return &channelRenameError{status: http.StatusInternalServerError, message: fmt.Sprintf("get identity: %v", err)}
	}
	isMember, err := store.IsChannelMember(parentID, ident.ID)
	if err != nil {
		return &channelRenameError{status: http.StatusInternalServerError, message: fmt.Sprintf("check parent membership: %v", err)}
	}
	if isMember {
		return nil
	}
	if admin, _ := store.HasPermission(username, "manage_roles"); admin {
		return nil
	}
	return &channelRenameError{status: http.StatusForbidden, message: "permission denied: not a member of parent channel"}
}

func moveError(err error, notFound string) error {
	status := http.StatusInternalServerError
	message := err.Error()
	switch {
	case errors.Is(err, domain.ErrChannelNotFound):
		status, message = http.StatusNotFound, notFound
	case errors.Is(err, domain.ErrChannelArchived):
		status = http.StatusConflict
	case errors.Is(err, domain.ErrMoveChangesTeam):
		status, message = http.StatusForbidden, "permission denied: "+permSetChannelTeam+" ("+message+")"
	case errors.Is(err, domain.ErrCannotMoveDM),
		errors.Is(err, domain.ErrParentIsSelf),
		errors.Is(err, domain.ErrMaxChannelDepth),
		errors.Is(err, domain.ErrInvalidParentChannel),
		errors.Is(err, domain.ErrPublicSubChannel),
		errors.Is(err, domain.ErrChannelHasSubChannels):
		status = http.StatusBadRequest
	}
	return &channelRenameError{status: status, message: message}
}
