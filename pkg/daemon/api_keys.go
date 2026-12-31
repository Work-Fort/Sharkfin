// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/charmbracelet/log"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

const maxKeyNameLen = 128

var principalRe = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

func newAPIKeyResponse(k domain.APIKey) *sharkfinv1.SharkfinApiKey {
	resp := &sharkfinv1.SharkfinApiKey{
		Id:        k.ID,
		Name:      k.Name,
		Principal: k.Principal,
		KeyPrefix: k.KeyPrefix,
		Scopes:    k.Scopes,
		CreatedAt: k.CreatedAt.UTC().Format(time.RFC3339),
	}
	if k.ExpiresAt.Before(domain.NoExpiry) {
		resp.ExpiresAt = k.ExpiresAt.UTC().Format(time.RFC3339)
	}
	if k.RevokedAt != nil {
		resp.RevokedAt = k.RevokedAt.UTC().Format(time.RFC3339)
	}
	if k.LastUsedAt.After(domain.KeyNeverUsed) {
		resp.LastUsedAt = k.LastUsedAt.UTC().Format(time.RFC3339)
	}
	return resp
}

// apiKeyJSON writes a key; a key stored without scopes has null, not [].
func apiKeyJSON(k *sharkfinv1.SharkfinApiKey) clientJSON {
	c := clientJSON{msg: k}
	if k.Scopes == nil {
		c.raw = map[string]any{"scopes": nil}
	}
	return c
}

// --- POST /api/v1/api-keys ---

func (h *RESTHandler) handleCreateAPIKey(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	actor := h.requireManageRoles(w, r, policy.CapKeyAdmin)
	if actor == nil {
		return
	}
	super, err := authorizer{h.store, h.policy}.ManagesSuperAdmins(actor.Username)
	if err != nil {
		log.Error("rest: check api key permission", "err", err)
		http.Error(w, "permission check failed", http.StatusInternalServerError)
		return
	}
	var req sharkfinv1.CreateSharkfinApiKeyRequest
	if _, err := decodeRequest(r.Body, &req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" || len(req.Name) > maxKeyNameLen {
		http.Error(w, "name is required (at most 128 bytes)", http.StatusBadRequest)
		return
	}
	if !principalRe.MatchString(req.Principal) {
		http.Error(w, "principal must be 1-64 characters of [a-zA-Z0-9_-]", http.StatusBadRequest)
		return
	}
	if len(req.Scopes) == 0 || slices.ContainsFunc(req.Scopes, func(s string) bool { return strings.TrimSpace(s) == "" }) {
		http.Error(w, "scopes must be a non-empty list of names", http.StatusBadRequest)
		return
	}
	var expiresAt time.Time
	if req.ExpiresAt != nil {
		expiresAt = req.ExpiresAt.AsTime()
		if !expiresAt.After(time.Now()) || !expiresAt.Before(domain.NoExpiry) {
			http.Error(w, "expires_at must be a future time", http.StatusBadRequest)
			return
		}
	}

	// A key signs in as its principal, and its scopes add policy groups. Only a
	// super admin may let a key be one, whichever of the two makes it so. The
	// policy may name a principal that doesn't exist yet.
	authID := "key:" + req.Principal
	target, err := h.store.GetIdentityByUsername(req.Principal)
	if err != nil {
		target = &domain.Identity{AuthID: authID, Username: req.Principal, Type: domain.IdentityTypeAgent}
	}
	if !super && !h.allowOrdinaryKey(w, "create", target, req.Scopes) {
		return
	}

	raw, key, err := auth.NewAPIKey("", req.Name, req.Scopes, expiresAt)
	if err != nil {
		log.Error("rest: create api key", "principal", req.Principal, "err", err)
		http.Error(w, "create api key failed", http.StatusInternalServerError)
		return
	}
	target, err = h.store.CreateIdentityIfAbsent(authID, req.Principal, req.Principal, "agent", domain.RoleAgent)
	if err == nil && target.IsDeactivated() {
		http.Error(w, "forbidden: principal is deactivated", http.StatusForbidden)
		return
	}
	if err == nil {
		// Again for the stored identity: the first lookup may have failed.
		if !super && !h.allowOrdinaryKey(w, "create", target, req.Scopes) {
			return
		}
		key.IdentityID = target.ID
		err = h.store.CreateAPIKey(key)
	}
	if err != nil {
		log.Error("rest: create api key", "principal", req.Principal, "err", err)
		http.Error(w, "create api key failed", http.StatusInternalServerError)
		return
	}
	key.Principal = target.Username
	resp := newAPIKeyResponse(key)
	resp.Key = raw
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, apiKeyJSON(resp))
}

// allowOrdinaryKey answers the request and returns false when owner is a
// super admin, or would be with a key that has these scopes.
func (h *RESTHandler) allowOrdinaryKey(w http.ResponseWriter, action string, owner *domain.Identity, scopes []string) bool {
	super, err := isSuperAdminIdentity(h.store, h.bootstrap, h.policy, owner, scopes...)
	if err != nil {
		log.Error("rest: check api key owner", "err", err)
		http.Error(w, action+" api key failed", http.StatusInternalServerError)
		return false
	}
	if super {
		http.Error(w, "forbidden: only super_admin can "+action+" a key of a super_admin, or with super_admin rights", http.StatusForbidden)
		return false
	}
	return true
}

// --- GET /api/v1/api-keys ---

func (h *RESTHandler) handleListAPIKeys(w http.ResponseWriter, r *http.Request) {
	if h.requireManageRoles(w, r) == nil {
		return
	}
	keys, err := h.store.ListAPIKeys(r.URL.Query().Get("principal"))
	if err != nil {
		log.Error("rest: list api keys", "err", err)
		http.Error(w, "list api keys failed", http.StatusInternalServerError)
		return
	}
	resp := make([]clientJSON, 0, len(keys))
	for _, k := range keys {
		resp = append(resp, apiKeyJSON(newAPIKeyResponse(k)))
	}
	writeJSON(w, http.StatusOK, resp)
}

// --- DELETE /api/v1/api-keys/{id} ---

func (h *RESTHandler) handleRevokeAPIKey(w http.ResponseWriter, r *http.Request) {
	actor := h.requireManageRoles(w, r, policy.CapKeyAdmin)
	if actor == nil {
		return
	}
	super, err := authorizer{h.store, h.policy}.ManagesSuperAdmins(actor.Username)
	if err != nil {
		log.Error("rest: check api key permission", "err", err)
		http.Error(w, "permission check failed", http.StatusInternalServerError)
		return
	}
	key, err := h.store.GetAPIKey(r.PathValue("id"))
	if errors.Is(err, domain.ErrAPIKeyNotFound) {
		http.Error(w, "api key not found", http.StatusNotFound)
		return
	}
	if err != nil {
		log.Error("rest: get api key", "err", err)
		http.Error(w, "revoke api key failed", http.StatusInternalServerError)
		return
	}

	if !super {
		owner, err := h.store.GetIdentityByID(key.IdentityID)
		if err != nil {
			log.Error("rest: get api key owner", "err", err)
			http.Error(w, "revoke api key failed", http.StatusInternalServerError)
			return
		}
		if !h.allowOrdinaryKey(w, "revoke", owner, key.Scopes) {
			return
		}
	}

	if err := h.store.RevokeAPIKey(key.ID); err != nil {
		log.Error("rest: revoke api key", "err", err)
		http.Error(w, "revoke api key failed", http.StatusInternalServerError)
		return
	}
	h.hub.cutToken(key.TokenHash)
	w.WriteHeader(http.StatusNoContent)
}
