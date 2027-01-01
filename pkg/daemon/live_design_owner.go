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
// why not. can_write says whether that owner certainly may write there too.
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
	if req.GetExpectedOwnerAuthId() != "" {
		err = errors.Join(err, checkOpaqueID("expected_owner_auth_id", req.GetExpectedOwnerAuthId()))
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	d, outcome, canWrite, err := h.liveDesignOwnerOutcome(&req)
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
	log.Info("audit: live design owner check", "service", who.Username, "live_design", id, "owner", owner, "outcome", outcome, "can_write", canWrite)
	out := &sharkfinv1.CheckLiveDesignOwnerSessionResponse{Outcome: outcome}
	if outcome == ownerLive {
		out.Status, out.SessionId, out.CanWrite = d.Status, d.ID, canWrite
	}
	writeProto(w, http.StatusOK, out)
}

// liveDesignOwnerOutcome returns the outcome, and the design if there is one with
// this ID. canWrite is only ever true for a live one. An error only means that the
// store failed.
func (h *RESTHandler) liveDesignOwnerOutcome(req *sharkfinv1.CheckLiveDesignOwnerSessionRequest) (d *domain.LiveDesign, outcome string, canWrite bool, err error) {
	d, err = h.store.GetLiveDesign(req.GetSessionId())
	if errors.Is(err, domain.ErrLiveDesignNotFound) {
		return nil, ownerInactive, false, nil
	}
	if err != nil {
		return nil, "", false, fmt.Errorf("get live design: %w", err)
	}
	if d.Status != domain.LiveDesignLive || d.ChannelUUID != req.GetChannelId() ||
		(req.GetPreviewRef() != "" && d.PreviewRef != req.GetPreviewRef()) {
		return d, ownerInactive, false, nil
	}
	ch, err := h.store.GetChannelByID(d.ChannelID)
	if errors.Is(err, domain.ErrChannelNotFound) {
		return d, ownerInactive, false, nil
	}
	if err != nil {
		return nil, "", false, fmt.Errorf("get channel: %w", err)
	}
	// GetIdentityByID doesn't tell a missing identity from a failed read.
	list, err := h.store.ListIdentities()
	if err != nil {
		return nil, "", false, fmt.Errorf("list identities: %w", err)
	}
	i := slices.IndexFunc(list, func(i domain.Identity) bool { return i.ID == d.OwnerIdentityID })
	if i < 0 || list[i].IsDeactivated() ||
		(req.GetExpectedOwnerAuthId() != "" && list[i].AuthID != req.GetExpectedOwnerAuthId()) {
		return d, ownerInactive, false, nil
	}
	outcome, canWrite, err = h.absentOwnerAccess(&list[i], ch)
	return d, outcome, canWrite, err
}

// absentOwnerAccess says whether an identity of any type could read ch if it
// signed in now: ownerLive when it could whatever its login token says,
// ownerInactive when it couldn't whatever its token says. canWrite is true only
// with ownerLive, when it could write to ch too whatever its token says.
func (h *RESTHandler) absentOwnerAccess(ident *domain.Identity, ch *domain.Channel) (outcome string, canWrite bool, err error) {
	pol := h.policy.Current()
	if pol == nil || pol.DeniesAll() {
		return ownerIndeterminate, false, nil // no policy is loaded
	}
	scopes, err := activeKeyScopes(h.store, ident.Username, time.Now().Unix)
	if err != nil {
		return "", false, err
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
		return ownerInactive, false, nil
	case err != nil:
		return ownerIndeterminate, false, nil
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
		return "", false, err
	} else if ok {
		return ownerLive, h.absentOwnerWrites(pol, owner, ident, roles, ch), nil
	}
	rel := h.policy
	if h.teams.Usable() != nil {
		rel = rel.AssumingTeams() // without a usable team list nobody counts as being in a team
	}
	if ok, err := reads(rel, best, false); err != nil {
		return "", false, err
	} else if ok {
		return ownerIndeterminate, false, nil
	}
	if h.policy.Current() != pol {
		return ownerIndeterminate, false, nil // the policy changed meanwhile
	}
	return ownerInactive, false, nil
}

// absentOwnerWrites reports whether owner, who may read ch, certainly may write to
// it: with every one of the roles that pol could give it, and with nothing that
// only a login token or an unusable team list could say. Doubt is a no.
func (h *RESTHandler) absentOwnerWrites(pol *policy.Policy, owner auth.Identity, ident *domain.Identity, roles []string, ch *domain.Channel) bool {
	if ch.IsArchived() {
		return false
	}
	for _, role := range roles {
		if ok, err := h.roleHolds(h.policy, ident, role, policy.CapMessageSend); err != nil {
			log.Error("rest: check live design owner may send", "owner", ident.ID, "err", err)
			return false
		} else if !ok {
			return false
		}
	}
	if _, err := canWriteChannel(h.store, h.policy, owner, ch, ident.ID); err != nil {
		return false
	}
	return h.policy.Current() == pol // the roles are those of pol
}
