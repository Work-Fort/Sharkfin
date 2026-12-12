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

type channelRenameResult struct {
	ID      int64  `json:"id"`
	UUID    string `json:"uuid"`
	OldName string `json:"old_name"`
	NewName string `json:"new_name"`
	Public  bool   `json:"public"`
}

type channelRenameError struct {
	status  int
	message string
}

func (e *channelRenameError) Error() string {
	return e.message
}

func executeChannelRename(
	store domain.Store,
	hub *Hub,
	polRel *policy.Reloader,
	caller auth.Identity,
	username string,
	channelRef string,
	rawNewName string,
) (*channelRenameResult, error) {
	ref := strings.TrimPrefix(strings.TrimSpace(channelRef), "#")
	if ref == "" {
		return nil, &channelRenameError{status: http.StatusBadRequest, message: "channel is required"}
	}
	newName := strings.TrimPrefix(strings.TrimSpace(rawNewName), "#")
	if err := domain.ValidateChannelName(newName); err != nil {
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
		if errors.Is(err, domain.ErrChannelNotFound) {
			return nil, &channelRenameError{status: http.StatusNotFound, message: "channel not found"}
		}
		return nil, &channelRenameError{status: http.StatusInternalServerError, message: fmt.Sprintf("get channel: %v", err)}
	}
	if ch.Type != "channel" {
		return nil, &channelRenameError{status: http.StatusBadRequest, message: domain.ErrCannotRenameDM.Error()}
	}
	if ch.IsArchived() {
		return nil, &channelRenameError{status: http.StatusConflict, message: domain.ErrChannelArchived.Error()}
	}
	if ch.Name == newName {
		return nil, &channelRenameError{status: http.StatusBadRequest, message: "new channel name must be different"}
	}

	if !checkPolicyChannel(polRel, caller, ch.UUID, ch.Name, "manage") {
		return nil, &channelRenameError{status: http.StatusForbidden, message: "permission denied by policy: manage " + ch.Name}
	}
	if !checkPolicyChannel(polRel, caller, ch.UUID, newName, "manage") {
		return nil, &channelRenameError{status: http.StatusForbidden, message: "permission denied by policy: manage " + newName}
	}

	if err := store.RenameChannel(ch.ID, newName); err != nil {
		switch {
		case errors.Is(err, domain.ErrChannelExists):
			return nil, &channelRenameError{status: http.StatusConflict, message: fmt.Sprintf("channel name already exists: %s", newName)}
		case errors.Is(err, domain.ErrCannotRenameDM):
			return nil, &channelRenameError{status: http.StatusBadRequest, message: domain.ErrCannotRenameDM.Error()}
		case errors.Is(err, domain.ErrChannelNotFound):
			return nil, &channelRenameError{status: http.StatusNotFound, message: "channel not found"}
		default:
			return nil, &channelRenameError{status: http.StatusInternalServerError, message: fmt.Sprintf("rename channel: %v", err)}
		}
	}

	if hub != nil {
		hub.BroadcastChannelRenamed(ch.ID, ch.UUID, ch.Public, ch.Name, newName, store)
	}

	return &channelRenameResult{
		ID:      ch.ID,
		UUID:    ch.UUID,
		OldName: ch.Name,
		NewName: newName,
		Public:  ch.Public,
	}, nil
}
