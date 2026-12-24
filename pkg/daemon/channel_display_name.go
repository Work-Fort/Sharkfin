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

type channelDisplayNameResult struct {
	ID          int64  `json:"id"`
	UUID        string `json:"uuid"`
	Name        string `json:"name"`
	DisplayName string `json:"display_name"`
}

// executeChannelNaming serves the rename request of WS and MCP, which changes
// either a channel's name or its display name.
func executeChannelNaming(
	store domain.Store,
	hub *Hub,
	polRel *policy.Reloader,
	caller auth.Identity,
	username string,
	channelRef string,
	newName string,
	displayName *string,
) (any, error) {
	if displayName == nil {
		return executeChannelRename(store, hub, polRel, caller, username, channelRef, newName)
	}
	if newName != "" {
		return nil, &channelRenameError{status: http.StatusBadRequest, message: "change name and display_name in separate requests"}
	}
	return executeChannelDisplayName(store, hub, polRel, caller, username, channelRef, *displayName)
}

// executeChannelDisplayName sets or, with an empty one, clears a top-level
// channel's display name, with the rights that renaming it needs. The name
// stays the channel's address. Without a change nobody is told.
func executeChannelDisplayName(
	store domain.Store,
	hub *Hub,
	polRel *policy.Reloader,
	caller auth.Identity,
	username string,
	channelRef string,
	rawDisplayName string,
) (*channelDisplayNameResult, error) {
	ref := strings.TrimPrefix(strings.TrimSpace(channelRef), "#")
	if ref == "" {
		return nil, &channelRenameError{status: http.StatusBadRequest, message: "channel is required"}
	}
	displayName, err := domain.CleanChannelDisplayName(rawDisplayName)
	if err != nil {
		return nil, &channelRenameError{status: http.StatusBadRequest, message: err.Error()}
	}

	ok, err := store.HasPermission(username, "rename_channel")
	if err != nil {
		return nil, &channelRenameError{status: http.StatusInternalServerError, message: fmt.Sprintf("check permission: %v", err)}
	}
	if !ok {
		return nil, &channelRenameError{status: http.StatusForbidden, message: "permission denied: rename_channel"}
	}
	ch, err := store.GetChannelByRef(ref)
	if err != nil {
		return nil, displayNameError(err)
	}
	if ch.Type != "channel" {
		return nil, displayNameError(domain.ErrCannotRenameDM)
	}
	if err := requireManage(polRel, caller, ch.UUID, ch.Name); err != nil {
		return nil, err
	}
	if ch.IsArchived() {
		return nil, displayNameError(domain.ErrChannelArchived)
	}
	if ch.ParentID != nil {
		return nil, displayNameError(domain.ErrSubChannelDisplayName)
	}

	res := &channelDisplayNameResult{ID: ch.ID, UUID: ch.UUID, Name: ch.Name, DisplayName: displayName}
	if ch.DisplayName == displayName {
		return res, nil
	}
	if err := store.SetChannelDisplayName(ch.ID, displayName); err != nil {
		return nil, displayNameError(err)
	}
	if hub != nil {
		updated, err := store.GetChannelByID(ch.ID)
		if err != nil {
			return nil, displayNameError(err)
		}
		hub.BroadcastChannelUpdated(updated, updated.Public, store)
	}
	return res, nil
}

func displayNameError(err error) error {
	switch {
	case errors.Is(err, domain.ErrChannelNotFound):
		return &channelRenameError{status: http.StatusNotFound, message: "channel not found"}
	case errors.Is(err, domain.ErrChannelArchived):
		return &channelRenameError{status: http.StatusConflict, message: err.Error()}
	case errors.Is(err, domain.ErrCannotRenameDM), errors.Is(err, domain.ErrSubChannelDisplayName):
		return &channelRenameError{status: http.StatusBadRequest, message: err.Error()}
	default:
		return &channelRenameError{status: http.StatusInternalServerError, message: fmt.Sprintf("set display_name: %v", err)}
	}
}
