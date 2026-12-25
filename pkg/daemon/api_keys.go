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

// delegableScope is the only scope a caller below super_admin may put on a key.
// Scopes add policy groups to a key rather than limiting it, so any other value
// could grant whatever rules name that group.
const delegableScope = "agent-build"

// localWorkerPrefix starts the names of Flow's workers in local mode.
const localWorkerPrefix = "local-worker-"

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
	super, err := authorizer{h.store, h.policy}.Has(actor.Username, policy.CapKeyAdmin)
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
	localWorker := h.localMode && !super && len(req.Principal) > len(localWorkerPrefix) &&
		strings.HasPrefix(req.Principal, localWorkerPrefix)
	if len(req.Scopes) == 0 || slices.ContainsFunc(req.Scopes, func(s string) bool { return strings.TrimSpace(s) == "" }) {
		if localWorker {
			http.Error(w, "forbidden: a local worker's key needs the scope "+delegableScope, http.StatusForbidden)
			return
		}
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

	if !super {
		for _, s := range req.Scopes {
			if s != delegableScope {
				http.Error(w, "forbidden: only super_admin can grant scopes other than "+delegableScope, http.StatusForbidden)
				return
			}
		}
	}

	raw, key, err := auth.NewAPIKey("", req.Name, req.Scopes, expiresAt)
	if err != nil {
		log.Error("rest: create api key", "principal", req.Principal, "err", err)
		http.Error(w, "create api key failed", http.StatusInternalServerError)
		return
	}
	authID := "key:" + req.Principal
	var target *domain.Identity
	if super || req.Principal == actor.Username {
		target, err = h.store.CreateIdentityIfAbsent(authID, req.Principal, req.Principal, "agent", domain.RoleAgent)
		if err == nil && target.IsDeactivated() {
			http.Error(w, "forbidden: principal is deactivated", http.StatusForbidden)
			return
		}
		if err == nil {
			key.IdentityID = target.ID
			err = h.store.CreateAPIKey(key)
		}
	} else {
		// A key signs in as its principal, so a delegated admin may only make
		// the first key of an identity that this request creates. In local mode
		// Flow, a delegated admin, also makes new keys for workers it retries.
		// The policy may name the principal, or a scope of the key, already.
		protected, perr := h.firstKeyHoldsProtectedRight(authID, req.Principal, req.Scopes)
		if perr == nil && protected {
			http.Error(w, "forbidden: only super_admin can create keys for an administrator or a principal with a protected right", http.StatusForbidden)
			return
		}
		err = perr
		if err == nil {
			target, err = h.store.CreateIdentityWithKey(authID, req.Principal, req.Principal, "agent", domain.RoleAgent, key)
		}
		if localWorker && errors.Is(err, domain.ErrIdentityExists) {
			target, err = h.store.GetIdentityByUsername(req.Principal)
			allowed := false
			if err == nil {
				allowed, err = h.canRekeyLocalWorker(target, req.Scopes)
			}
			if err == nil && !allowed {
				http.Error(w, "forbidden: only super_admin can create keys for a deactivated or privileged local worker", http.StatusForbidden)
				return
			}
			if err == nil {
				key.IdentityID = target.ID
				err = h.store.CreateAPIKey(key)
			}
		}
		if errors.Is(err, domain.ErrIdentityExists) {
			http.Error(w, "forbidden: only super_admin can create keys for an existing identity", http.StatusForbidden)
			return
		}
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

// firstKeyHoldsProtectedRight reports whether the policy already gives a new
// principal an administrative or protected right by its name, or whether its
// first key would have a privileged one through the scopes. Channel manage
// counts for the name only: the policy may give it to every agent-build key.
func (h *RESTHandler) firstKeyHoldsProtectedRight(authID, username string, scopes []string) (bool, error) {
	privileged, err := isPrivilegedIdentity(h.store, h.bootstrap, h.policy, authID, username, "")
	if err != nil || privileged {
		return privileged, err
	}
	pol := h.policy.Current()
	if pol == nil {
		return false, nil
	}
	return pol.HasProtectedRight(policy.Person{Subject: authID, Username: username}) ||
		pol.HasPrivilegedRight(policy.Person{Subject: authID, Username: username, Granted: scopes}), nil
}

// canRekeyLocalWorker reports whether a delegated admin may make a further key
// with these scopes for an existing local worker: it must be active and hold no
// administrative or protected right, also not through the scopes.
func (h *RESTHandler) canRekeyLocalWorker(target *domain.Identity, scopes []string) (bool, error) {
	if target.IsDeactivated() {
		return false, nil
	}
	privileged, err := isPrivilegedIdentity(h.store, h.bootstrap, h.policy, target.AuthID, target.Username, target.Role)
	if err != nil || privileged {
		return false, err
	}
	pol := h.policy.Current()
	if pol == nil {
		return false, nil // local mode always has a policy
	}
	return !pol.HasProtectedRight(policy.Person{Subject: target.AuthID, Username: target.Username, Granted: scopes}), nil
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
	super, err := authorizer{h.store, h.policy}.Has(actor.Username, policy.CapKeyAdmin)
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

	if !super && key.IdentityID != actor.ID {
		owner, err := h.store.GetIdentityByID(key.IdentityID)
		if err != nil {
			log.Error("rest: get api key owner", "err", err)
			http.Error(w, "revoke api key failed", http.StatusInternalServerError)
			return
		}
		privileged, err := isPrivilegedIdentity(h.store, h.bootstrap, h.policy, owner.AuthID, owner.Username, owner.Role)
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
