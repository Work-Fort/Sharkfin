// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/charmbracelet/log"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
)

const maxExternalIdentityRequestBytes = 64 << 10

var errPrivilegedTarget = errors.New("the target has administrative rights")

// checkOpaqueID refuses an issuer or subject that can't be compared exactly.
// Decoding JSON turns invalid text into U+FFFD, so that may stand for anything.
func checkOpaqueID(name, v string) error {
	if v == "" {
		return errors.New(name + " is required")
	}
	if strings.ContainsFunc(v, unicode.IsControl) || strings.ContainsRune(v, utf8.RuneError) {
		return errors.New(name + " has control or invalid characters")
	}
	return nil
}

// --- POST /api/v1/admin/external-identities/deactivate ---

// handleAdminDeactivateExternalIdentity deactivates the person whom an
// additional OIDC issuer knows by a subject, and ends their connections. It
// succeeds only when all of that is done, and a repeated call does it all again.
func (h *RESTHandler) handleAdminDeactivateExternalIdentity(w http.ResponseWriter, r *http.Request) {
	actor := h.requireManageRoles(w, r)
	if actor == nil {
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxExternalIdentityRequestBytes))
	if err != nil {
		http.Error(w, "read request body failed", http.StatusBadRequest)
		return
	}
	if !utf8.Valid(body) {
		http.Error(w, "request body is not valid UTF-8", http.StatusBadRequest)
		return
	}
	var req sharkfinv1.DeactivateExternalIdentityRequest
	if err := decodeKnownRequest(bytes.NewReader(body), &req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	// Both are opaque: compared as they are, never trimmed or normalized.
	who := domain.ExternalSignIn{Issuer: req.GetIssuer(), Subject: req.GetSubject()}
	if err := errors.Join(checkOpaqueID("issuer", who.Issuer), checkOpaqueID("subject", who.Subject)); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	who.AuthID, err = h.issuers.ExternalSignInID(who.Issuer, who.Subject)
	switch {
	case errors.Is(err, auth.ErrPrimaryIssuer):
		http.Error(w, "forbidden: "+err.Error(), http.StatusForbidden)
		return
	case err != nil:
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	// The store only accepts the user role. Somebody may have made that one
	// administrative; check can't look, because it must not use the store.
	protected, err := isAdministrativeRole(h.store, domain.RoleUser)
	if err != nil {
		log.Error("rest: deactivate external identity", "err", err)
		http.Error(w, "update identity state failed", http.StatusInternalServerError)
		return
	}
	updated, err := h.store.DeactivateExternalIdentity(who, func(target domain.Identity) error {
		if protected || h.bootstrap.Matches(target.AuthID, target.Username) || policyPrivileged(h.policy, &target) {
			return errPrivilegedTarget
		}
		return nil
	})
	switch {
	case errors.Is(err, domain.ErrExternalIdentityNotFound):
		http.Error(w, err.Error()+"; this does not prove that one was removed", http.StatusNotFound)
		return
	case errors.Is(err, domain.ErrNotExternalUser), errors.Is(err, errPrivilegedTarget):
		http.Error(w, "forbidden: only ordinary external users can be deactivated here: "+err.Error(), http.StatusForbidden)
		return
	case errors.Is(err, domain.ErrExternalIdentityAmbiguous):
		http.Error(w, "nothing changed: "+err.Error()+"; check the account and deactivate it by username", http.StatusConflict)
		return
	case err != nil:
		log.Error("rest: deactivate external identity", "err", err)
		http.Error(w, "update identity state failed", http.StatusInternalServerError)
		return
	}
	if h.hub == nil || !updated.IsDeactivated() {
		log.Error("rest: deactivate external identity: cannot confirm", "identity", updated.ID)
		http.Error(w, "could not confirm that the identity's connections ended; try again", http.StatusInternalServerError)
		return
	}
	h.hub.cutIdentity(updated)
	h.hub.BroadcastPresence(updated.Username, false, "")
	log.Info("rest: external identity deactivated", "identity", updated.ID, "user", updated.Username, "by", actor.Username)
	writeJSON(w, http.StatusOK, &sharkfinv1.ChatIdentityActivation{
		Username: updated.Username, Deactivated: true, DeactivatedAt: updated.DeactivatedAt.UTC().Format(time.RFC3339),
	})
}
