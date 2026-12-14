// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/log"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// delegableScope is the only scope a caller below super_admin may put on a key.
// Scopes add policy groups to a key rather than limiting it, so any other value
// could grant whatever rules name that group.
const delegableScope = "agent-build"

const maxKeyNameLen = 128

var principalRe = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

type apiKeyResponse struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Principal  string   `json:"principal"`
	KeyPrefix  string   `json:"key_prefix"`
	Scopes     []string `json:"scopes"`
	ExpiresAt  string   `json:"expires_at,omitempty"`
	RevokedAt  string   `json:"revoked_at,omitempty"`
	LastUsedAt string   `json:"last_used_at,omitempty"`
	CreatedAt  string   `json:"created_at"`
	Key        string   `json:"key,omitempty"`
}

func newAPIKeyResponse(k domain.APIKey) apiKeyResponse {
	resp := apiKeyResponse{
		ID:        k.ID,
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

// isPrivilegedPrincipal reports whether a key for this principal would carry
// administrative rights: from the stored role, from policy membership (which
// matches username or subject, so it applies before any identity row exists),
// or from the bootstrap allowlist.
func (h *RESTHandler) isPrivilegedPrincipal(subject, username, storedRole string) (bool, error) {
	if h.bootstrap.Matches(subject, username) {
		return true, nil
	}
	if h.policy != nil {
		groups := h.policy.Current()
		if groups != nil {
			for _, g := range groups.EffectiveGroups(subject, username, nil) {
				if g == domain.RoleSuperAdmin || g == domain.RoleAdmin {
					return true, nil
				}
			}
		}
	}
	switch storedRole {
	case "":
		return false, nil
	case domain.RoleSuperAdmin, domain.RoleAdmin:
		return true, nil
	}
	perms, err := h.store.GetRolePermissions(storedRole)
	if err != nil {
		return false, err
	}
	return slices.Contains(perms, "manage_roles"), nil
}

// --- POST /api/v1/api-keys ---

func (h *RESTHandler) handleCreateAPIKey(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	actor := h.requireManageRoles(w, r)
	if actor == nil {
		return
	}
	var req struct {
		Name      string     `json:"name"`
		Principal string     `json:"principal"`
		Scopes    []string   `json:"scopes"`
		ExpiresAt *time.Time `json:"expires_at"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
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
		expiresAt = req.ExpiresAt.UTC()
		if !expiresAt.After(time.Now()) || !expiresAt.Before(domain.NoExpiry) {
			http.Error(w, "expires_at must be a future time", http.StatusBadRequest)
			return
		}
	}

	super := actor.Role == domain.RoleSuperAdmin
	if !super {
		for _, s := range req.Scopes {
			if s != delegableScope {
				http.Error(w, "forbidden: only super_admin can grant scopes other than "+delegableScope, http.StatusForbidden)
				return
			}
		}
	}

	// guard refuses a principal with administrative rights to anyone but a
	// super_admin or the principal itself. super_admin targets are never
	// available below super_admin.
	guard := func(subject, storedRole string) bool {
		if super || req.Principal == actor.Username {
			return true
		}
		privileged, err := h.isPrivilegedPrincipal(subject, req.Principal, storedRole)
		if err != nil {
			log.Error("rest: check key principal", "principal", req.Principal, "err", err)
			http.Error(w, "create api key failed", http.StatusInternalServerError)
			return false
		}
		if privileged {
			http.Error(w, "forbidden: only super_admin can create keys for an administrator", http.StatusForbidden)
			return false
		}
		return true
	}

	// Check by name before creating anything, then again against the stored row.
	authID := "key:" + req.Principal
	if !guard(authID, "") {
		return
	}
	target, err := h.store.CreateIdentityIfAbsent(authID, req.Principal, req.Principal, "agent", domain.RoleAgent)
	if err != nil {
		log.Error("rest: ensure key principal", "principal", req.Principal, "err", err)
		http.Error(w, "create api key failed", http.StatusInternalServerError)
		return
	}
	if !guard(target.AuthID, target.Role) {
		return
	}
	if target.IsDeactivated() {
		http.Error(w, "forbidden: principal is deactivated", http.StatusForbidden)
		return
	}

	raw, key, err := auth.NewAPIKey(target.ID, req.Name, req.Scopes, expiresAt)
	if err == nil {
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
	writeJSON(w, http.StatusCreated, resp)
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
	resp := make([]apiKeyResponse, 0, len(keys))
	for _, k := range keys {
		resp = append(resp, newAPIKeyResponse(k))
	}
	writeJSON(w, http.StatusOK, resp)
}

// --- DELETE /api/v1/api-keys/{id} ---

func (h *RESTHandler) handleRevokeAPIKey(w http.ResponseWriter, r *http.Request) {
	actor := h.requireManageRoles(w, r)
	if actor == nil {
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

	if actor.Role != domain.RoleSuperAdmin && key.IdentityID != actor.ID {
		owner, err := h.store.GetIdentityByID(key.IdentityID)
		if err != nil {
			log.Error("rest: get api key owner", "err", err)
			http.Error(w, "revoke api key failed", http.StatusInternalServerError)
			return
		}
		privileged, err := h.isPrivilegedPrincipal(owner.AuthID, owner.Username, owner.Role)
		if err != nil {
			log.Error("rest: check api key owner", "err", err)
			http.Error(w, "revoke api key failed", http.StatusInternalServerError)
			return
		}
		if privileged || slices.Contains(key.Scopes, domain.RoleSuperAdmin) || slices.Contains(key.Scopes, domain.RoleAdmin) {
			http.Error(w, "forbidden: only super_admin can revoke an administrator's key", http.StatusForbidden)
			return
		}
	}

	if err := h.store.RevokeAPIKey(key.ID); err != nil {
		log.Error("rest: revoke api key", "err", err)
		http.Error(w, "revoke api key failed", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
