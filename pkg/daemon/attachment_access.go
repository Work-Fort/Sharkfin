// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"unicode/utf8"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/charmbracelet/log"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/media"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

// Lets a service ask whether a person may read the bytes of an attachment, by
// the contract in workfort/sharkfin/v1/attachment_access.proto. The person isn't
// signed in here, so whatever only their token could tell counts against them.

const maxAccessCheckBytes = 64 << 10

// privateNoStore keeps every answer of next out of caches, also a refusal of
// the sign-in middleware.
func privateNoStore(next http.Handler) http.Handler {
	return withCacheControl("private, no-store", next)
}

func withCacheControl(value string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", value)
		next.ServeHTTP(w, r)
	})
}

// mayCheckAccess reports whether caller is a service of this server that holds
// capability, one that asks about the access of others.
func (h *RESTHandler) mayCheckAccess(caller auth.Identity, identity *domain.Identity, capability string) bool {
	// The type is checked apart from the grant, so that a rule which names a
	// person or an agent by mistake gives them nothing.
	isService := identity.Type == domain.IdentityTypeService && !identity.External && !caller.External
	return isService && h.policy.Current().Holds(policy.Subject{Person: caller.Principal()}, capability, nil)
}

// --- POST /api/v1/attachments/{id}/check-access ---

func (h *RESTHandler) handleCheckAttachmentAccess(w http.ResponseWriter, r *http.Request) {
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	if !h.mayCheckAccess(caller, identity, policy.CapAttachmentCheckAccess) {
		http.Error(w, "permission denied: "+policy.CapAttachmentCheckAccess, http.StatusForbidden)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxAccessCheckBytes))
	if err != nil {
		http.Error(w, "read request body failed", http.StatusBadRequest)
		return
	}
	if !utf8.Valid(body) {
		http.Error(w, "request body is not valid UTF-8", http.StatusBadRequest)
		return
	}
	var req sharkfinv1.CheckAttachmentAccessRequest
	if err := decodeKnownRequest(bytes.NewReader(body), &req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := errors.Join(checkOpaqueID("issuer", req.GetIssuer()), checkOpaqueID("subject", req.GetSubject())); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if h.media == nil {
		http.Error(w, "media is disabled", http.StatusServiceUnavailable)
		return
	}

	id := r.PathValue("id")
	allowed, err := h.absentPersonMayRead(req.GetIssuer(), req.GetSubject(), id)
	if err != nil {
		log.Error("rest: check attachment access", "service", caller.Username, "err", err)
		http.Error(w, "access check failed", http.StatusInternalServerError)
		return
	}
	log.Info("audit: attachment access check", "service", caller.Username, "issuer", req.GetIssuer(),
		"subject", req.GetSubject(), "attachment_id", id, "allowed", allowed)
	writeProto(w, http.StatusOK, &sharkfinv1.CheckAttachmentAccessResponse{Allowed: allowed})
}

// absentPersonMayRead reports whether the person that issuer knows as subject
// could certainly get the bytes of an attachment now. Doubt is a no, and an
// error only means that the store failed.
func (h *RESTHandler) absentPersonMayRead(issuer, subject, attachmentID string) (bool, error) {
	if !media.ValidAttachmentID(attachmentID) {
		return false, nil
	}
	person, ident, err := h.absentReader(issuer, subject)
	if err != nil || ident == nil {
		return false, err
	}

	rows, err := h.store.GetAttachments([]string{attachmentID})
	if err != nil {
		return false, err
	}
	if len(rows) != 1 || rows[0].ID != attachmentID || rows[0].Removal != nil {
		return false, nil
	}
	switch a := rows[0]; a.Status {
	case domain.AttachmentPending:
		return a.UploaderIdentityID == ident.ID, nil
	case domain.AttachmentAttached:
		ch, err := h.store.GetChannelByID(a.ChannelID)
		if errors.Is(err, domain.ErrChannelNotFound) {
			return false, nil
		}
		if err != nil {
			return false, fmt.Errorf("get channel: %w", err)
		}
		return h.absentPersonReadsChannel(person, ident, ch)
	}
	return false, nil // removed, or a status of a newer version
}

// absentReader returns the person that issuer knows as subject, or nil unless
// they could certainly sign in now and would have the "history" permission.
func (h *RESTHandler) absentReader(issuer, subject string) (auth.Identity, *domain.Identity, error) {
	ident, err := h.absentPerson(issuer, subject)
	if err != nil || ident == nil {
		return auth.Identity{}, nil, err
	}
	person := auth.Identity{
		ID: ident.AuthID, Username: ident.Username, DisplayName: ident.DisplayName, Type: ident.Type,
		Issuer: issuer, External: ident.External,
	}
	// The bootstrap list is configuration. The stored role isn't used: it may be
	// left over from an earlier sign-in.
	bootstrap := h.bootstrap.MatchesStored(ident)
	if bootstrap {
		person = ensureSuperAdminGroups(person)
	}
	if ok, err := h.absentPersonHasHistory(person, ident, bootstrap); err != nil || !ok {
		return auth.Identity{}, nil, err
	}
	return person, ident, nil
}

// absentPerson returns the active person that signs in as subject at issuer, or
// nil when there is none or the stored identity could be someone else's too.
func (h *RESTHandler) absentPerson(issuer, subject string) (*domain.Identity, error) {
	want := domain.ExternalSignIn{Issuer: issuer, Subject: subject}
	external := true
	var err error
	want.AuthID, err = h.issuers.ExternalSignInID(issuer, subject)
	switch {
	case errors.Is(err, auth.ErrPrimaryIssuer):
		// Its subjects have no prefix, so one may look like another kind of ID.
		if h.actors.external.Has(subject) || domain.IsReservedAuthID(subject) {
			return nil, nil
		}
		want.AuthID, external = subject, false
	case err != nil:
		return nil, nil // not an issuer that is trusted now
	}

	list, err := h.store.ListIdentities()
	if err != nil {
		return nil, fmt.Errorf("list identities: %w", err)
	}
	i := slices.IndexFunc(list, func(i domain.Identity) bool { return i.AuthID == want.AuthID })
	if i < 0 {
		return nil, nil
	}
	ident := &list[i]
	if ident.Type != domain.IdentityTypeUser || ident.IsDeactivated() || ident.External != external {
		return nil, nil
	}

	want.IdentityID = ident.ID
	related, err := h.store.ListExternalSignIns()
	if err != nil {
		return nil, fmt.Errorf("list external sign-ins: %w", err)
	}
	related = slices.DeleteFunc(related, func(s domain.ExternalSignIn) bool {
		return s.IdentityID != want.IdentityID && s.AuthID != want.AuthID && (s.Issuer != issuer || s.Subject != subject)
	})
	if external {
		if domain.CheckExternalSignIns(want, related) != nil {
			return nil, nil
		}
	} else if len(related) > 0 {
		return nil, nil
	}
	return ident, nil
}

// absentPersonHasHistory reports whether the person could sign in now and would
// have the "history" permission, whichever groups their token has.
func (h *RESTHandler) absentPersonHasHistory(person auth.Identity, ident *domain.Identity, bootstrap bool) (bool, error) {
	pol := h.policy.Current()
	if pol == nil || pol.DeniesAll() {
		return false, nil // the caller had its grant from a policy
	}
	if !bootstrap && !pol.HasAnyAccess(person.Principal()) {
		return false, nil // only a token group could let them sign in
	}
	// Only refuses external people, whose name may have been reserved since.
	if auth.CheckSignIn(h.store, person, h.policy, h.bootstrap) != nil {
		return false, nil
	}
	for _, role := range possibleRoles(pol, person, ident, bootstrap) {
		if ok, err := h.roleHasHistory(h.policy, ident, role); err != nil || !ok {
			return false, err
		}
	}
	return true, nil
}

// roleHasHistory reports whether ident would have the "history" permission with
// this role under the policy of rel.
func (h *RESTHandler) roleHasHistory(rel *policy.Reloader, ident *domain.Identity, role string) (bool, error) {
	return h.roleHolds(rel, ident, role, policy.CapChannelRead)
}

// roleHolds is roleHasHistory for any capability that has a role permission.
func (h *RESTHandler) roleHolds(rel *policy.Reloader, ident *domain.Identity, role, capability string) (bool, error) {
	if rel.Unified() {
		as := *ident
		as.Role = role
		return rel.Current().Holds(subjectOf(&as), capability, nil), nil
	}
	if role == domain.RoleSuperAdmin || (role == domain.RoleAdmin && !ident.External) {
		return true, nil // they have every permission
	}
	perms, err := h.store.GetRolePermissions(role)
	if err != nil {
		return false, fmt.Errorf("get role permissions: %w", err)
	}
	return slices.Contains(effectivePermissions(perms, ident.External), policy.LegacyPermission(capability)), nil
}

// possibleRoles returns every role that pol could give the person if they signed
// in now. All of them must allow what is asked.
func possibleRoles(pol *policy.Policy, person auth.Identity, ident *domain.Identity, bootstrap bool) []string {
	if bootstrap {
		return []string{domain.RoleSuperAdmin}
	}
	// Token groups never give an administrative role, and an agent role that the
	// policy itself gives comes before theirs. Any other person's token could
	// make them an agent.
	role := pol.ResolvedRole(person.Principal(), ident.Type)
	if role == domain.RoleUser {
		return []string{role, domain.RoleAgent}
	}
	return []string{role}
}

// absentPersonReadsChannel is checkReadChannel without the exception for super
// admins: a private channel is for its members, or its team.
func (h *RESTHandler) absentPersonReadsChannel(person auth.Identity, ident *domain.Identity, ch *domain.Channel) (bool, error) {
	access := ch.Access()
	if !checkPolicyChannelAccess(h.policy, person, ch.UUID, ch.Name, access, "read") {
		return false, nil
	}
	if access.Audience == domain.AudienceTeam {
		return h.policy.InTeamID(access.TeamID, person.Principal()), nil
	}
	if access.Open() {
		return true, nil
	}
	return h.store.IsChannelMember(ch.ID, ident.ID)
}
