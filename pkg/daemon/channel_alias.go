// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"

	"github.com/charmbracelet/log"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

func newChannelAlias(a domain.ChannelAlias) *sharkfinv1.ChannelAlias {
	return &sharkfinv1.ChannelAlias{
		Alias:       a.Alias,
		ChannelId:   a.ChannelID,
		ChannelUuid: a.ChannelUUID,
		ChannelName: a.ChannelName,
		CreatedAt:   a.CreatedAt.UTC().Format(time.RFC3339),
	}
}

// requireRenamePermission writes 403 unless username holds rename_channel.
func (h *RESTHandler) requireRenamePermission(w http.ResponseWriter, username string) bool {
	ok, err := authorizer{h.store, h.policy}.Has(username, "rename_channel")
	if err != nil {
		http.Error(w, fmt.Sprintf("check permission: %v", err), http.StatusInternalServerError)
		return false
	}
	if !ok {
		http.Error(w, "permission denied: rename_channel", http.StatusForbidden)
		return false
	}
	return true
}

// --- GET /api/v1/channel-aliases[?channel=<ref>] ---

func (h *RESTHandler) handleListChannelAliases(w http.ResponseWriter, r *http.Request) {
	_, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	if !h.requireRenamePermission(w, identity.Username) {
		return
	}
	var channelID int64
	if ref := strings.TrimPrefix(strings.TrimSpace(r.URL.Query().Get("channel")), "#"); ref != "" {
		ch, err := h.store.GetChannelByRef(ref)
		if err != nil {
			if errors.Is(err, domain.ErrChannelNotFound) {
				http.Error(w, "channel not found", http.StatusNotFound)
				return
			}
			http.Error(w, "get channel failed", http.StatusInternalServerError)
			return
		}
		channelID = ch.ID
	}
	aliases, err := h.store.ListChannelAliases()
	if err != nil {
		log.Error("rest: list channel aliases", "err", err)
		http.Error(w, "list channel aliases failed", http.StatusInternalServerError)
		return
	}
	var out []*sharkfinv1.ChannelAlias
	for _, a := range aliases {
		if channelID != 0 && a.ChannelID != channelID {
			continue
		}
		out = append(out, newChannelAlias(a))
	}
	writeJSON(w, http.StatusOK, clientList(out))
}

// --- POST /api/v1/channels/{channel}/aliases ---

func (h *RESTHandler) handleAddChannelAlias(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<16)
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	var req sharkfinv1.AddChannelAliasRequest
	if _, err := decodeRequest(r.Body, &req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	alias := domain.NormalizeChannelAlias(req.Alias)
	if err := domain.ValidateChannelName(alias); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if !h.requireRenamePermission(w, identity.Username) {
		return
	}
	ch, err := h.store.GetChannelByRef(strings.TrimPrefix(strings.TrimSpace(r.PathValue("channel")), "#"))
	if err != nil {
		if errors.Is(err, domain.ErrChannelNotFound) {
			http.Error(w, "channel not found", http.StatusNotFound)
			return
		}
		http.Error(w, "get channel failed", http.StatusInternalServerError)
		return
	}
	if ch.Type != "channel" {
		http.Error(w, "cannot alias a direct message", http.StatusBadRequest)
		return
	}
	if !checkPolicyChannel(h.policy, caller, ch.UUID, ch.Name, "manage") {
		http.Error(w, "permission denied by policy: manage "+ch.Name, http.StatusForbidden)
		return
	}
	if err := h.store.AddChannelAlias(ch.ID, alias); err != nil {
		switch {
		case errors.Is(err, domain.ErrChannelExists):
			http.Error(w, fmt.Sprintf("name already in use: %s", alias), http.StatusConflict)
		case errors.Is(err, domain.ErrCannotRenameDM):
			http.Error(w, "cannot alias a direct message", http.StatusBadRequest)
		case errors.Is(err, domain.ErrChannelNotFound):
			http.Error(w, "channel not found", http.StatusNotFound)
		default:
			log.Error("rest: add channel alias", "err", err)
			http.Error(w, "add channel alias failed", http.StatusInternalServerError)
		}
		return
	}
	if h.hub != nil {
		h.hub.BroadcastChannelAliases(ch, h.store)
	}
	writeJSON(w, http.StatusCreated, &sharkfinv1.ChannelAlias{
		Alias:       alias,
		ChannelId:   ch.ID,
		ChannelUuid: ch.UUID,
		ChannelName: ch.Name,
		CreatedAt:   time.Now().UTC().Format(time.RFC3339),
	})
}

// --- DELETE /api/v1/channel-aliases/{alias} ---

func (h *RESTHandler) handleRemoveChannelAlias(w http.ResponseWriter, r *http.Request) {
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	if !h.requireRenamePermission(w, identity.Username) {
		return
	}
	alias := domain.NormalizeChannelAlias(r.PathValue("alias"))
	var owner *domain.Channel
	aliases, err := h.store.ListChannelAliases()
	if err != nil {
		http.Error(w, "list channel aliases failed", http.StatusInternalServerError)
		return
	}
	for _, a := range aliases {
		if a.Alias == alias {
			owner, err = h.store.GetChannelByID(a.ChannelID)
			if err != nil {
				http.Error(w, "get channel failed", http.StatusInternalServerError)
				return
			}
			break
		}
	}
	if owner == nil {
		http.Error(w, "channel alias not found", http.StatusNotFound)
		return
	}
	if !checkPolicyChannel(h.policy, caller, owner.UUID, owner.Name, "manage") {
		http.Error(w, "permission denied by policy: manage "+owner.Name, http.StatusForbidden)
		return
	}
	if err := h.store.RemoveChannelAlias(alias); err != nil {
		if errors.Is(err, domain.ErrChannelAliasNotFound) {
			http.Error(w, "channel alias not found", http.StatusNotFound)
			return
		}
		log.Error("rest: remove channel alias", "err", err)
		http.Error(w, "remove channel alias failed", http.StatusInternalServerError)
		return
	}
	if h.hub != nil {
		h.hub.BroadcastChannelAliases(owner, h.store)
	}
	w.WriteHeader(http.StatusNoContent)
}
