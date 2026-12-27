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
)

type channelRenameError struct {
	status  int
	message string
}

func (e *channelRenameError) Error() string {
	return e.message
}

// executeChannelRename renames a channel together with its sub-channels named
// "<old name>-...". The caller must be allowed to manage each of them under both
// names, because policy rules match channel names.
func executeChannelRename(
	store domain.Store,
	hub *Hub,
	polRel *policy.Reloader,
	caller auth.Identity,
	username string,
	channelRef string,
	rawNewName string,
) (*sharkfinv1.RenameChannelResponse, error) {
	ref := strings.TrimPrefix(strings.TrimSpace(channelRef), "#")
	if ref == "" {
		return nil, &channelRenameError{status: http.StatusBadRequest, message: "channel is required"}
	}
	newName := strings.TrimPrefix(strings.TrimSpace(rawNewName), "#")
	if err := domain.ValidateChannelName(newName); err != nil {
		return nil, &channelRenameError{status: http.StatusBadRequest, message: err.Error()}
	}

	ok, err := authorizer{store, polRel}.Has(username, "rename_channel")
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
	if err := (authorizer{store, polRel}).requireOn(username, "rename_channel", ch); err != nil {
		return nil, err
	}
	if ch.IsArchived() {
		return nil, &channelRenameError{status: http.StatusConflict, message: domain.ErrChannelArchived.Error()}
	}
	if ch.Name == newName {
		return nil, &channelRenameError{status: http.StatusBadRequest, message: "new channel name must be different"}
	}

	// The store calls this for the channel and each sub-channel it renames, in the
	// rename's transaction, so none can be added or renamed unchecked meanwhile.
	renames, err := store.RenameChannelFamily(ch.ID, newName, func(r domain.ChannelRename) error {
		if err := domain.ValidateChannelName(r.NewName); err != nil {
			return &channelRenameError{status: http.StatusBadRequest, message: "sub-channel: " + err.Error()}
		}
		if err := requireManage(polRel, caller, r.UUID, r.OldName); err != nil {
			return err
		}
		return requireManage(polRel, caller, r.UUID, r.NewName)
	})
	if err != nil {
		var refused *channelRenameError
		switch {
		case errors.As(err, &refused):
			return nil, refused
		case errors.Is(err, domain.ErrChannelExists):
			return nil, &channelRenameError{status: http.StatusConflict, message: err.Error()}
		case errors.Is(err, domain.ErrCannotRenameDM):
			return nil, &channelRenameError{status: http.StatusBadRequest, message: domain.ErrCannotRenameDM.Error()}
		case errors.Is(err, domain.ErrChannelNotFound):
			return nil, &channelRenameError{status: http.StatusNotFound, message: "channel not found"}
		default:
			return nil, &channelRenameError{status: http.StatusInternalServerError, message: fmt.Sprintf("rename channel: %v", err)}
		}
	}

	if hub != nil {
		for _, r := range renames {
			access := domain.ChannelAccess{} // members only
			if renamed, err := store.GetChannelByID(r.ID); err == nil {
				access = renamed.Access()
			}
			hub.BroadcastChannelRenamed(r.ID, r.UUID, access, r.OldName, r.NewName, store)
		}
	}

	res := &sharkfinv1.RenameChannelResponse{
		Id:      ch.ID,
		Uuid:    ch.UUID,
		OldName: ch.Name,
		NewName: newName,
		Public:  ch.Public,
	}
	for _, r := range renames {
		if r.ID != ch.ID {
			res.SubChannels = append(res.SubChannels, &sharkfinv1.RenamedSubChannel{Id: r.ID, Uuid: r.UUID, OldName: r.OldName, NewName: r.NewName})
		}
	}
	return res, nil
}
