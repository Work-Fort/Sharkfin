// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

func executeChannelArchive(
	store domain.Store,
	hub *Hub,
	polRel *policy.Reloader,
	caller auth.Identity,
	username string,
	channelRef string,
	archived bool,
) (*sharkfinv1.ArchiveChannelResponse, error) {
	ref := strings.TrimPrefix(strings.TrimSpace(channelRef), "#")
	if ref == "" {
		return nil, &channelRenameError{status: http.StatusBadRequest, message: "channel is required"}
	}

	ok, err := authorizer{store, polRel}.Has(username, "archive_channel")
	if err != nil {
		return nil, &channelRenameError{status: http.StatusInternalServerError, message: fmt.Sprintf("check permission: %v", err)}
	}
	if !ok {
		return nil, &channelRenameError{status: http.StatusForbidden, message: "permission denied: archive_channel"}
	}

	ch, err := store.GetChannelByRef(ref)
	if err != nil {
		if errors.Is(err, domain.ErrChannelNotFound) {
			return nil, &channelRenameError{status: http.StatusNotFound, message: "channel not found"}
		}
		return nil, &channelRenameError{status: http.StatusInternalServerError, message: fmt.Sprintf("get channel: %v", err)}
	}
	if ch.Type != "channel" {
		return nil, &channelRenameError{status: http.StatusBadRequest, message: domain.ErrCannotArchiveDM.Error()}
	}
	if archived && strings.EqualFold(ch.Name, "general") {
		return nil, &channelRenameError{status: http.StatusBadRequest, message: domain.ErrCannotArchiveGeneral.Error()}
	}

	if err := (authorizer{store, polRel}).requireOn(username, "archive_channel", ch); err != nil {
		return nil, err
	}
	if !checkPolicyChannel(polRel, caller, ch.UUID, ch.Name, "manage") {
		return nil, &channelRenameError{status: http.StatusForbidden, message: "permission denied by policy: manage " + ch.Name}
	}

	updated, err := store.SetChannelArchived(ch.ID, archived, username)
	if err != nil {
		switch {
		case errors.Is(err, domain.ErrCannotArchiveDM):
			return nil, &channelRenameError{status: http.StatusBadRequest, message: err.Error()}
		case errors.Is(err, domain.ErrCannotArchiveGeneral):
			return nil, &channelRenameError{status: http.StatusBadRequest, message: err.Error()}
		case errors.Is(err, domain.ErrChannelNotFound):
			return nil, &channelRenameError{status: http.StatusNotFound, message: "channel not found"}
		default:
			return nil, &channelRenameError{status: http.StatusInternalServerError, message: fmt.Sprintf("archive channel: %v", err)}
		}
	}

	if hub != nil {
		hub.BroadcastChannelArchived(updated.ID, updated.UUID, updated.Access(), updated.Name, archived, updated.ArchivedAt, updated.ArchivedBy, store)
	}

	res := &sharkfinv1.ArchiveChannelResponse{
		Id:         updated.ID,
		Uuid:       updated.UUID,
		Name:       updated.Name,
		Public:     updated.Public,
		Archived:   archived,
		ArchivedBy: updated.ArchivedBy,
	}
	if updated.ArchivedAt != nil {
		res.ArchivedAt = updated.ArchivedAt.UTC().Format(time.RFC3339)
	}
	return res, nil
}
