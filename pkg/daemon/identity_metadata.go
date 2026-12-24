// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/charmbracelet/log"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

func writeMyMetadata(w http.ResponseWriter, username string, metadata *string) {
	raw := json.RawMessage("{}")
	if metadata != nil {
		raw = json.RawMessage(*metadata)
	}
	writeJSON(w, http.StatusOK, clientJSON{
		msg: &sharkfinv1.MyMetadataResponse{Username: username},
		raw: map[string]any{"metadata": raw}, // as it is stored
	})
}

// --- GET /api/v1/me/metadata ---

func (h *RESTHandler) handleGetMyMetadata(w http.ResponseWriter, r *http.Request) {
	_, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	writeMyMetadata(w, identity.Username, identity.Metadata)
}

// --- PUT /api/v1/me/metadata ---

func (h *RESTHandler) handlePutMyMetadata(w http.ResponseWriter, r *http.Request) {
	h.updateMyMetadata(w, r, func(_ domain.IdentityMetadata, body []byte) (domain.IdentityMetadata, error) {
		return domain.ParseIdentityMetadata(body)
	})
}

// --- PATCH /api/v1/me/metadata ---

func (h *RESTHandler) handlePatchMyMetadata(w http.ResponseWriter, r *http.Request) {
	h.updateMyMetadata(w, r, domain.IdentityMetadata.Patch)
}

func (h *RESTHandler) updateMyMetadata(w http.ResponseWriter, r *http.Request, apply func(current domain.IdentityMetadata, body []byte) (domain.IdentityMetadata, error)) {
	_, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16<<10))
	if err != nil {
		http.Error(w, "metadata: request body is unreadable or too large", http.StatusBadRequest)
		return
	}

	// Serialize read-modify-write so concurrent patches both apply and
	// broadcasts go out in the order of the writes.
	h.metadataMu.Lock()
	defer h.metadataMu.Unlock()

	fail := func(err error) {
		log.Error("rest: update identity metadata", "username", identity.Username, "err", err)
		http.Error(w, "update metadata failed", http.StatusInternalServerError)
	}
	fresh, err := h.store.GetIdentityByID(identity.ID)
	if err != nil {
		fail(err)
		return
	}
	current := domain.IdentityMetadata{}
	if fresh.Metadata != nil {
		if current, err = domain.ParseIdentityMetadata([]byte(*fresh.Metadata)); err != nil {
			fail(err)
			return
		}
	}
	next, err := apply(current, body)
	if err != nil {
		if errors.Is(err, domain.ErrInvalidIdentityMetadata) {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		fail(err)
		return
	}
	var stored *string
	if len(next) > 0 {
		s := next.JSON()
		stored = &s
	}
	if err := h.store.SetIdentityMetadata(identity.ID, stored); err != nil {
		fail(err)
		return
	}
	if h.hub != nil {
		h.hub.BroadcastUserUpdated(identity.Username, stored)
	}
	writeMyMetadata(w, identity.Username, stored)
}
