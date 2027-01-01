// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/charmbracelet/log"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

// Outcomes of an owner check. Only ownerInactive lets the service end what
// depends on the live design, so whatever isn't certain is ownerIndeterminate.
const (
	ownerLive          = "live"
	ownerInactive      = "inactive"
	ownerIndeterminate = "indeterminate"
)

// --- POST /api/v1/live-designs/owner-check ---

// handleCheckLiveDesignOwnerSession tells a service whether a live design still
// stands: it is live, and its owner may still read its channel. It never says
// why not.
func (h *RESTHandler) handleCheckLiveDesignOwnerSession(w http.ResponseWriter, r *http.Request) {
	who, ok := h.liveDesignCaller(w, r)
	if !ok {
		return
	}
	if !h.mayCheckAccess(who.Identity, who.stored, policy.CapLiveDesignCheckAccess) {
		http.Error(w, "permission denied: "+policy.CapLiveDesignCheckAccess, http.StatusForbidden)
		return
	}
	body, ok := readBody(w, r, maxAccessCheckBytes)
	if !ok {
		return
	}
	var req sharkfinv1.CheckLiveDesignOwnerSessionRequest
	if err := decodeKnownRequest(bytes.NewReader(body), &req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	err := errors.Join(checkOpaqueID("session_id", req.GetSessionId()), checkOpaqueID("channel_id", req.GetChannelId()))
	if req.GetPreviewRef() != "" {
		err = errors.Join(err, checkOpaqueID("preview_ref", req.GetPreviewRef()))
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	d, outcome, err := h.liveDesignOwnerOutcome(&req)
	if err != nil {
		log.Error("rest: check live design owner", "service", who.Username, "err", err)
		http.Error(w, "owner check failed", http.StatusInternalServerError)
		return
	}
	// Only IDs that Sharkfin made are logged, not what the request says.
	var id, owner string
	if d != nil {
		id, owner = d.ID, d.OwnerIdentityID
	}
	log.Info("audit: live design owner check", "service", who.Username, "live_design", id, "owner", owner, "outcome", outcome)
	out := &sharkfinv1.CheckLiveDesignOwnerSessionResponse{Outcome: outcome}
	if outcome == ownerLive {
		out.Status, out.SessionId = d.Status, d.ID
	}
	writeProto(w, http.StatusOK, out)
}

// liveDesignOwnerOutcome returns the outcome, and the design if there is one with
// this ID. An error only means that the store failed.
func (h *RESTHandler) liveDesignOwnerOutcome(req *sharkfinv1.CheckLiveDesignOwnerSessionRequest) (*domain.LiveDesign, string, error) {
	d, err := h.store.GetLiveDesign(req.GetSessionId())
	if errors.Is(err, domain.ErrLiveDesignNotFound) {
		return nil, ownerInactive, nil
	}
	if err != nil {
		return nil, "", fmt.Errorf("get live design: %w", err)
	}
	if d.Status != domain.LiveDesignLive || d.ChannelUUID != req.GetChannelId() ||
		(req.GetPreviewRef() != "" && d.PreviewRef != req.GetPreviewRef()) {
		return d, ownerInactive, nil
	}
	ch, err := h.store.GetChannelByID(d.ChannelID)
	if errors.Is(err, domain.ErrChannelNotFound) {
		return d, ownerInactive, nil
	}
	if err != nil {
		return nil, "", fmt.Errorf("get channel: %w", err)
	}
	// GetIdentityByID doesn't tell a missing identity from a failed read.
	list, err := h.store.ListIdentities()
	if err != nil {
		return nil, "", fmt.Errorf("list identities: %w", err)
	}
	i := slices.IndexFunc(list, func(i domain.Identity) bool { return i.ID == d.OwnerIdentityID })
	if i < 0 || list[i].IsDeactivated() {
		return d, ownerInactive, nil
	}
	outcome, err := h.absentOwnerReads(&list[i], ch)
	return d, outcome, err
}

// absentOwnerReads says whether an identity of any type could read ch if it
// signed in now: ownerLive when it could whatever its login token says,
// ownerInactive when it couldn't whatever its token says.
func (h *RESTHandler) absentOwnerReads(ident *domain.Identity, ch *domain.Channel) (string, error) {
	pol := h.policy.Current()
	if pol == nil || pol.DeniesAll() {
		return ownerIndeterminate, nil // no policy is loaded
	}
	scopes, err := activeKeyScopes(h.store, ident.Username, time.Now().Unix)
	if err != nil {
		return "", err
	}
	owner := auth.Identity{
		ID: ident.AuthID, Username: ident.Username, DisplayName: ident.DisplayName, Type: ident.Type,
		External: ident.External, Granted: scopes[ident.Username],
	}
	// Once the policy decides, a stored super_admin role may be left over.
	if h.bootstrap.MatchesStored(ident) || (ident.Role == domain.RoleSuperAdmin && !ident.External && !h.policy.Unified()) {
		owner = ensureSuperAdminGroups(owner)
	}
	// Only refuses external people, whose name may have been reserved since.
	switch err := auth.CheckSignIn(h.store, owner, h.policy, h.bootstrap); {
	case errors.Is(err, domain.ErrIdentityConflict):
		return ownerInactive, nil
	case err != nil:
		return ownerIndeterminate, nil
	}

	roles := []string{pol.ResolvedRole(owner.Principal(), ident.Type)}
	best := owner
	// Keys and certificates have no login token.
	if !domain.IsReservedAuthID(ident.AuthID) {
		for _, group := range []string{"human", "agent-build"} { // the groups that choose a role
			as := owner.Principal()
			as.TokenGroups = append(slices.Clone(as.TokenGroups), group)
			roles = append(roles, pol.ResolvedRole(as, ident.Type))
		}
		best.Groups = slices.Concat(owner.Groups, pol.ReadGroups(), []string{"human", "agent-build"})
	}
	// reads reports whether the owner could read ch as this caller: with every one
	// of the roles when all is set, otherwise with at least one.
	reads := func(rel *policy.Reloader, as auth.Identity, all bool) (bool, error) {
		pol := rel.Current()
		if !pol.HasAnyAccess(as.Principal()) {
			return false, nil // can't sign in
		}
		history := all
		for _, role := range roles {
			ok, err := h.roleHasHistory(rel, ident, role)
			if err != nil {
				return false, err
			}
			if ok != all {
				history = ok
				break
			}
		}
		if !history {
			return false, nil
		}
		return checkReadChannel(h.store, rel, as, ch, ident.ID)
	}
	if ok, err := reads(h.policy, owner, true); err != nil {
		return "", err
	} else if ok {
		return ownerLive, nil
	}
	rel := h.policy
	if h.teams.Usable() != nil {
		rel = rel.AssumingTeams() // without a usable team list nobody counts as being in a team
	}
	if ok, err := reads(rel, best, false); err != nil {
		return "", err
	} else if ok {
		return ownerIndeterminate, nil
	}
	if h.policy.Current() != pol {
		return ownerIndeterminate, nil // the policy changed meanwhile
	}
	return ownerInactive, nil
}
