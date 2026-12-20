// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/charmbracelet/log"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

// channelStar is the reply to a star change and the channel.starred push.
type channelStar struct {
	Channel string `json:"channel"`
	UUID    string `json:"uuid"`
	Type    string `json:"type"`
	Starred bool   `json:"starred"`
}

var (
	errStarNotParticipant = errors.New("you are not a participant of this channel")
	errStarPrivate        = errors.New("channel is private, requires an invite")
	errStarPolicy         = errors.New("permission denied by policy")
)

// executeChannelStar stars or unstars ch for identityID after checking that the
// caller may see it, then syncs the identity's other sessions.
func executeChannelStar(store domain.ChannelStore, hub *Hub, pol *policy.Reloader, caller auth.Identity, identityID string, ch *domain.Channel, starred bool) (channelStar, error) {
	if ch.Type != "dm" && !checkPolicyChannelAccess(pol, caller, ch.UUID, ch.Name, ch.Public, "read") {
		return channelStar{}, errStarPolicy
	}
	if ch.Type == "dm" || (!ch.Public && (pol == nil || pol.Current() == nil)) {
		isMember, err := store.IsChannelMember(ch.ID, identityID)
		if err != nil {
			return channelStar{}, err
		}
		if !isMember {
			if ch.Type == "dm" {
				return channelStar{}, errStarNotParticipant
			}
			return channelStar{}, errStarPrivate
		}
	}
	// Unstarring stays allowed so archived channels can be cleaned up.
	if starred && ch.IsArchived() {
		return channelStar{}, domain.ErrChannelArchived
	}
	if err := store.SetChannelStarred(ch.ID, identityID, starred); err != nil {
		return channelStar{}, err
	}
	star := channelStar{Channel: ch.Name, UUID: ch.UUID, Type: ch.Type, Starred: starred}
	if hub != nil {
		hub.BroadcastChannelStarred(identityID, star)
	}
	return star, nil
}

func (h *WSHandler) handleWSChannelStar(sendCh chan<- []byte, ref string, rawD json.RawMessage, caller auth.Identity, username, identityID string) {
	var d struct {
		Channel string `json:"channel"`
		Starred *bool  `json:"starred"`
	}
	if err := json.Unmarshal(rawD, &d); err != nil || d.Channel == "" || d.Starred == nil {
		sendError(sendCh, ref, "channel and starred are required")
		return
	}
	ch, err := h.store.GetChannelByRef(d.Channel)
	if err != nil {
		sendError(sendCh, ref, "channel not found")
		return
	}
	permission := "channel_list"
	if ch.Type == "dm" {
		permission = "dm_list"
	}
	if !h.checkPermission(sendCh, ref, username, permission) {
		return
	}
	star, err := executeChannelStar(h.store, h.hub, h.policy, caller, identityID, ch, *d.Starred)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	sendReply(sendCh, ref, true, star)
}

// --- PUT /api/v1/channels/{channel}/star ---

func (h *RESTHandler) handleSetChannelStar(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20) // 1 MiB
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	var req struct {
		Starred *bool `json:"starred"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Starred == nil {
		http.Error(w, "starred is required", http.StatusBadRequest)
		return
	}
	ch, err := h.store.GetChannelByRef(r.PathValue("channel"))
	if err != nil {
		http.Error(w, "channel not found", http.StatusNotFound)
		return
	}
	permission := "channel_list"
	if ch.Type == "dm" {
		permission = "dm_list"
	}
	if !h.requirePermission(w, identity, permission) {
		return
	}
	star, err := executeChannelStar(h.store, h.hub, h.policy, caller, identity.ID, ch, *req.Starred)
	switch {
	case errors.Is(err, errStarPolicy), errors.Is(err, errStarPrivate), errors.Is(err, errStarNotParticipant):
		http.Error(w, err.Error(), http.StatusForbidden)
	case errors.Is(err, domain.ErrChannelArchived):
		http.Error(w, err.Error(), http.StatusConflict)
	case err != nil:
		log.Error("rest: set channel star", "err", err)
		http.Error(w, "set channel star failed", http.StatusInternalServerError)
	default:
		writeJSON(w, http.StatusOK, star)
	}
}
