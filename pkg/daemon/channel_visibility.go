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

const permChangeChannelVisibility = "change_channel_visibility"

// executeChannelVisibility makes a channel public or private. Sub-channels
// keep their own visibility. Setting the current visibility again succeeds
// without a broadcast.
func executeChannelVisibility(
	store domain.Store,
	hub *Hub,
	polRel *policy.Reloader,
	caller auth.Identity,
	username string,
	channelRef string,
	public *bool,
) (*sharkfinv1.SetChannelVisibilityResponse, error) {
	ref := strings.TrimPrefix(strings.TrimSpace(channelRef), "#")
	if ref == "" {
		return nil, &channelRenameError{status: http.StatusBadRequest, message: "channel is required"}
	}
	if public == nil {
		return nil, &channelRenameError{status: http.StatusBadRequest, message: "public is required (true or false)"}
	}

	ok, err := authorizer{store, polRel}.Has(username, permChangeChannelVisibility)
	if err != nil {
		return nil, &channelRenameError{status: http.StatusInternalServerError, message: fmt.Sprintf("check permission: %v", err)}
	}
	if !ok {
		return nil, &channelRenameError{status: http.StatusForbidden, message: "permission denied: " + permChangeChannelVisibility}
	}

	ch, err := store.GetChannelByRef(ref)
	if err != nil {
		if errors.Is(err, domain.ErrChannelNotFound) {
			return nil, &channelRenameError{status: http.StatusNotFound, message: "channel not found"}
		}
		return nil, &channelRenameError{status: http.StatusInternalServerError, message: fmt.Sprintf("get channel: %v", err)}
	}
	if ch.Type != "channel" {
		return nil, &channelRenameError{status: http.StatusBadRequest, message: "cannot change the visibility of a direct message"}
	}
	if err := (authorizer{store, polRel}).requireOn(username, permChangeChannelVisibility, ch); err != nil {
		return nil, err
	}
	if !checkPolicyChannel(polRel, caller, ch.UUID, ch.Name, "manage") {
		return nil, &channelRenameError{status: http.StatusForbidden, message: "permission denied by policy: manage " + ch.Name}
	}
	if ch.IsArchived() {
		return nil, &channelRenameError{status: http.StatusConflict, message: domain.ErrChannelArchived.Error()}
	}

	res := &sharkfinv1.SetChannelVisibilityResponse{Id: ch.ID, Uuid: ch.UUID, Name: ch.Name, Public: *public}
	if ch.Public == *public {
		return res, nil
	}

	// Same rule as creating a sub-channel.
	if *public && ch.ParentID != nil {
		parent, err := store.GetChannelByID(*ch.ParentID)
		if err != nil {
			return nil, &channelRenameError{status: http.StatusInternalServerError, message: fmt.Sprintf("get parent channel: %v", err)}
		}
		if !parent.Public {
			return nil, &channelRenameError{status: http.StatusBadRequest, message: "sub-channel of a private channel cannot be public"}
		}
	}

	if err := store.SetChannelPublic(ch.ID, *public); err != nil {
		if errors.Is(err, domain.ErrChannelNotFound) {
			return nil, &channelRenameError{status: http.StatusNotFound, message: "channel not found"}
		}
		return nil, &channelRenameError{status: http.StatusInternalServerError, message: err.Error()}
	}
	if hub != nil {
		reach := ch.Access()
		// Who may use the channel is now up to its visibility alone.
		ch.SetAccess(domain.ChannelAccess{Public: *public})
		if *public {
			reach = ch.Access()
		}
		hub.BroadcastChannelUpdated(ch, reach, store)
	}
	return res, nil
}
