// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	commonv1 "github.com/Work-Fort/Proto/gen/go/workfort/common/v1"
	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/Work-Fort/Proto/wire"
	"github.com/charmbracelet/log"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
	"github.com/Work-Fort/sharkfin/pkg/teams"
)

// Channels that a service (Flow) provisions for a person, by the contract in
// workfort/sharkfin/v1/channel_provisioning.proto. The service is authenticated
// like any caller and needs a grant by name: see setup_grants.go. What it
// may do is decided by the person's rights at that moment, never by its own.

const (
	delegationContract   = "workfort.common.v1.delegation"
	maxIdempotencyKeyLen = 128
)

// actorIssuer says which people a service may act for: those of the primary OIDC
// issuer. The callers of additional issuers are outsiders.
type actorIssuer struct {
	issuer   string
	external auth.ExternalSubjects
}

// provisionError is a refusal, answered as a workfort.common.v1.ProvisioningError.
type provisionError struct {
	status  int
	code    commonv1.ProvisioningErrorCode
	message string
	missing bool // a fresh directory doesn't have what was looked up
}

func (e *provisionError) Error() string { return e.message }

func invalidContext(format string, args ...any) error {
	return &provisionError{status: http.StatusBadRequest, code: commonv1.ProvisioningErrorCode_PROVISIONING_ERROR_CODE_INVALID_CONTEXT, message: fmt.Sprintf(format, args...)}
}

func provisionUnavailable(message string) error {
	return &provisionError{status: http.StatusServiceUnavailable, code: commonv1.ProvisioningErrorCode_PROVISIONING_ERROR_CODE_UNAVAILABLE, message: message}
}

func provisionConflict(code commonv1.ProvisioningErrorCode, message string) error {
	return &provisionError{status: http.StatusConflict, code: code, message: message}
}

var (
	// errDelegationDenied is the same for every failed check: it must not tell
	// which one it was.
	errDelegationDenied  = &provisionError{status: http.StatusForbidden, code: commonv1.ProvisioningErrorCode_PROVISIONING_ERROR_CODE_DELEGATION_DENIED, message: "Not allowed."}
	errContextIncomplete = invalidContext("The context needs actor_issuer, actor_subject and team_id.")
	errAudience          = &provisionError{status: http.StatusUnprocessableEntity, code: commonv1.ProvisioningErrorCode_PROVISIONING_ERROR_CODE_AUDIENCE_UNSUPPORTED, message: "The audience is missing, unknown or can't be enforced."}
)

// provisionCall is one request on behalf of a person.
type provisionCall struct {
	h         *RESTHandler
	ctx       context.Context
	op        string
	caller    auth.Identity
	callerID  string // identity ID
	issuer    string
	subject   string
	run, step string
	people    *policyPeople
	actor     *domain.Identity
	team      *domain.Team
	refreshed bool
	// history is that of the last directory this call read from Hive.
	history *teams.History
}

// The operations of the routes, as the audit log names them.
const opChannelPreview = "channel.preview"

// provisionCapabilities maps each route's operation to its name in the policy and
// in setup grants. The body of a request never names one.
var provisionCapabilities = map[string]string{
	opChannelPreview:        policy.CapProvisionChannelPreview,
	domain.OpChannelCreate:  policy.CapProvisionChannelCreate,
	domain.OpChannelArchive: policy.CapProvisionChannelArchive,
}

// serveProvisioning authenticates the calling service, decodes the body into req,
// runs the call, and answers every refusal as a ProvisioningError.
func (h *RESTHandler) serveProvisioning(w http.ResponseWriter, r *http.Request, op string, req proto.Message, run func(c *provisionCall) (status int, body []byte, err error)) {
	c := &provisionCall{h: h, ctx: r.Context(), op: op}
	status, body, err := func() (int, []byte, error) {
		if err := c.authenticate(); err != nil {
			return 0, nil, err
		}
		decodeErr := decodeProvisioning(http.MaxBytesReader(w, r.Body, 1<<20), req)
		// Before anything is asked of Hive, or said about the request.
		if ok, err := c.hasGrantPath(); err != nil {
			return 0, nil, err
		} else if !ok {
			if decodeErr == nil && !hasContext(req) {
				return 0, nil, errContextIncomplete
			}
			return 0, nil, errDelegationDenied
		}
		if decodeErr != nil {
			return 0, nil, decodeErr
		}
		return run(c)
	}()
	if err != nil {
		var refused *provisionError
		if !errors.As(err, &refused) {
			// Nothing was committed, or the same key finds the result.
			log.Error("provisioning: call failed", "op", op, "err", err)
			refused = provisionUnavailable("Sharkfin can't do this now. Try again with the same key.").(*provisionError)
		}
		c.audit("refused", "code", refused.code.String())
		status = refused.status
		if body, err = wire.Marshal(&commonv1.ProvisioningError{Code: refused.code, Message: refused.message}); err != nil {
			log.Error("provisioning: encode refusal", "err", err)
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

// hasContext reports whether a request says for whom and in which team it is.
func hasContext(req proto.Message) bool {
	m := req.ProtoReflect()
	field := m.Descriptor().Fields().ByName("context")
	if field == nil || !m.Has(field) {
		return false
	}
	c := m.Get(field).Message()
	for _, name := range []protoreflect.Name{"actor_issuer", "actor_subject", "team_id"} {
		if f := c.Descriptor().Fields().ByName(name); f == nil || !c.Has(f) {
			return false
		}
	}
	return true
}

// audit records a call with the service that made it and the person it is for.
func (c *provisionCall) audit(outcome string, more ...any) {
	actor := ""
	if c.actor != nil {
		actor = c.actor.Username
	}
	team := ""
	if c.team != nil {
		team = c.team.ID
	}
	log.Info("audit: provisioning", append([]any{
		"op", c.op, "outcome", outcome, "service", c.caller.Username, "actor", actor, "actor_issuer", c.issuer,
		"actor_subject", c.subject, "team", team, "run", c.run, "step", c.step,
	}, more...)...)
}

// authenticate checks the calling service itself. Nothing in the body counts.
func (c *provisionCall) authenticate() error {
	caller, ident, err := provisionCaller(c.ctx, c.h.store, c.h.policy, c.h.bootstrap)
	switch {
	case errors.Is(err, errForbidden), errors.Is(err, errUnauthorized), errors.Is(err, domain.ErrIdentityConflict):
		return errDelegationDenied
	case err != nil:
		return err
	}
	c.caller, c.callerID = caller, ident.ID
	if caller.External {
		return errDelegationDenied
	}
	return nil
}

// decodeProvisioning is stricter than decodeRequest: an unknown field may be a
// condition that this version would drop, such as a different context.
func decodeProvisioning(body io.Reader, req proto.Message) error {
	raw, err := io.ReadAll(body)
	if err != nil {
		return invalidContext("The body can't be read.")
	}
	var top map[string]any
	if json.Unmarshal(raw, &top) != nil || top == nil {
		return invalidContext("The body must be a JSON object.")
	}
	channel, _ := top["channel"].(map[string]any)
	// An audience this version doesn't know must not pass for a missing or
	// default one.
	for _, m := range []map[string]any{top, channel} {
		for _, key := range []string{"audience_mode", "audienceMode"} {
			if name, ok := m[key].(string); ok {
				if _, known := sharkfinv1.ChannelAudienceMode_value[name]; !known {
					return errAudience
				}
			}
		}
	}
	if err := protojson.Unmarshal(raw, req); err != nil {
		return invalidContext("The body is not a valid %s, or has fields this call doesn't take.", req.ProtoReflect().Descriptor().Name())
	}
	return nil
}

// refresh asks Hive for its directory, once per call. When the call was already
// authorized, it goes on with the team as it is now, if the person is still in it.
func (c *provisionCall) refresh() error {
	if c.refreshed {
		return nil
	}
	return c.readDirectory()
}

// readDirectory is refresh, also when the call did it before.
func (c *provisionCall) readDirectory() error {
	c.refreshed = true
	history, err := c.h.teams.ReadHistory(c.ctx)
	if err != nil {
		log.Warn("provisioning: cannot refresh the team directory", "err", err)
		return provisionUnavailable("The team directory can't be read now.")
	}
	c.history = history
	if c.team == nil {
		return nil
	}
	team, err := c.h.teams.CurrentTeam(c.team.ID)
	if err != nil || team == nil {
		return provisionUnavailable("The directory doesn't have the team now.")
	}
	if !team.HasMember(c.subject, "") {
		return errDelegationDenied
	}
	c.team = team
	return nil
}

// lookupTeam runs find on the directory, and once more on a fresh one when it
// finds nothing. A team that is still missing is unavailable, not a refusal.
func (c *provisionCall) lookupTeam(find func(*teams.Directory) (*domain.Team, error), what string) (*domain.Team, error) {
	t, err := find(c.h.teams)
	if err == nil && t != nil {
		return t, nil
	}
	if err := c.refresh(); err != nil {
		return nil, err
	}
	if t, err = find(c.h.teams); err != nil || t == nil {
		return nil, &provisionError{
			status: http.StatusServiceUnavailable, code: commonv1.ProvisioningErrorCode_PROVISIONING_ERROR_CODE_UNAVAILABLE,
			message: "The directory doesn't have the " + what + " yet.", missing: true,
		}
	}
	return t, nil
}

// authorize finds the person and the team of the context and checks that the
// person is in it now.
func (c *provisionCall) authorize(issuer, subject, teamID string) error {
	c.issuer, c.subject = issuer, subject
	if issuer == "" || subject == "" || teamID == "" {
		return errContextIncomplete
	}
	if c.h.actors.issuer == "" || issuer != c.h.actors.issuer || c.h.actors.external.Has(subject) || domain.IsReservedAuthID(subject) {
		return errDelegationDenied
	}
	people, err := c.h.people(c.h.policy.Current())
	if err != nil {
		return err
	}
	c.people = people
	i := slices.IndexFunc(people.list, func(i domain.Identity) bool { return i.AuthID == subject })
	if i < 0 || people.list[i].Type != domain.IdentityTypeUser || people.list[i].IsDeactivated() || people.pol.DeniesAll() {
		return errDelegationDenied
	}
	actor := &people.list[i]
	team, err := c.lookupTeam(func(d *teams.Directory) (*domain.Team, error) { return d.CurrentTeam(teamID) }, "team")
	if err != nil {
		return err
	}
	if !team.HasMember(subject, "") {
		return errDelegationDenied
	}
	c.actor, c.team = actor, team
	return nil
}

// authorizeExecution is authorize for calls that change something.
func (c *provisionCall) authorizeExecution(x *commonv1.DelegatedExecutionContext, key string) error {
	c.run, c.step = x.GetRunId(), x.GetStepId()
	if x.GetPlanId() == "" || x.GetRunId() == "" || x.GetStepId() == "" {
		return invalidContext("The context needs plan_id, run_id and step_id.")
	}
	if key == "" || utf8.RuneCountInString(key) > maxIdempotencyKeyLen {
		return invalidContext("idempotency_key is required and has at most %d characters.", maxIdempotencyKeyLen)
	}
	return c.authorize(x.GetActorIssuer(), x.GetActorSubject(), x.GetTeamId())
}

// authorizeProject checks that the project belongs to the team of the context,
// also when the person is in both teams.
func (c *provisionCall) authorizeProject(projectID string) error {
	if projectID == "" {
		return nil
	}
	owner, err := c.lookupTeam(func(d *teams.Directory) (*domain.Team, error) { return d.ProjectTeam(projectID) }, "project")
	if err != nil {
		return err
	}
	if owner.ID != c.team.ID {
		return errDelegationDenied
	}
	return nil
}

func (c *provisionCall) key(op, key string) domain.ProvisionKey {
	return domain.ProvisionKey{CallerID: c.callerID, ActorIssuer: c.issuer, ActorSubject: c.subject, TeamID: c.team.ID, Operation: op, Key: key}
}

// actorIdentity is the person as other checks see a caller.
func (c *provisionCall) actorIdentity() auth.Identity {
	who := c.people.subject(c.actor)
	return auth.Identity{
		ID: c.actor.AuthID, Username: c.actor.Username, DisplayName: c.actor.DisplayName, Type: c.actor.Type,
		Groups: who.TokenGroups, Granted: who.Granted, Issuer: c.issuer,
	}
}

// mayCreate reports whether the person could create the channel directly.
func (c *provisionCall) mayCreate(name string) (bool, error) {
	ok, err := authorizer{c.h.store, c.h.policy}.Has(c.actor.Username, "create_channel")
	return ok && checkPolicyChannel(c.h.policy, c.actorIdentity(), "", name, "manage"), err
}

// requestHash identifies a request that was normalized in place.
func requestHash(req proto.Message) (string, error) {
	b, err := wire.Marshal(req)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

func normalizeMembers(names []string) []string {
	out := make([]string, 0, len(names))
	for _, n := range names {
		out = append(out, strings.TrimPrefix(strings.TrimSpace(n), "@"))
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func normalizeChannelName(name string) string {
	return strings.TrimPrefix(strings.TrimSpace(name), "#")
}

func (h *RESTHandler) handlePreviewProvisioning(w http.ResponseWriter, r *http.Request) {
	var req sharkfinv1.PreviewChannelProvisioningRequest
	h.serveProvisioning(w, r, opChannelPreview, &req, func(c *provisionCall) (int, []byte, error) {
		x := req.GetContext()
		if err := c.authorize(x.GetActorIssuer(), x.GetActorSubject(), x.GetTeamId()); err != nil {
			return 0, nil, err
		}
		if err := c.authorizeDelegation(nil); err != nil {
			return 0, nil, err
		}
		mode, name := req.GetAudienceMode(), normalizeChannelName(req.GetName())
		if err := checkAudienceRequest(mode, req.GetMembers()); err != nil {
			return 0, nil, err
		}
		res := &sharkfinv1.PreviewChannelProvisioningResponse{SupportedAudienceModes: c.supportedModes(name)}
		block := func(code, field, message string) {
			res.BlockedReasons = append(res.BlockedReasons, &commonv1.BlockedReason{Code: code, Field: field, Message: message})
		}
		if err := domain.ValidateChannelName(name); err != nil {
			block("invalid_name", "name", err.Error())
		} else {
			switch _, err := h.store.GetChannelByRef(name); {
			case errors.Is(err, domain.ErrChannelNotFound):
				res.NameAvailable = true
			case err != nil:
				return 0, nil, err
			default:
				block("name_taken", "name", "The name is taken.")
			}
		}
		ok, err := c.mayCreate(name)
		if err != nil {
			return 0, nil, err
		}
		if !ok {
			block("missing_right", "", "You may not create this channel.")
		}
		if !slices.Contains(res.SupportedAudienceModes, mode) {
			block("isolation_unsupported", "audience_mode", "Sharkfin can't enforce this audience for the channel.")
		}
		members, err := c.resolveMembers(normalizeMembers(req.GetMembers()), true)
		if err != nil {
			return 0, nil, err
		}
		if members.unusable {
			block("member_unavailable", "members", "A named member is deactivated or never signed in.")
		}
		res.Audience = c.audience(mode, name, members, req.GetPlannedAgentIds())
		body, err := wire.Marshal(res)
		c.audit("previewed", "channel", name)
		return http.StatusOK, body, err
	})
}

func (h *RESTHandler) handleProvisionChannel(w http.ResponseWriter, r *http.Request) {
	var req sharkfinv1.ProvisionChannelRequest
	h.serveProvisioning(w, r, domain.OpChannelCreate, &req, func(c *provisionCall) (int, []byte, error) {
		want := req.GetChannel()
		if want == nil {
			return 0, nil, invalidContext("channel is required.")
		}
		mode := want.GetAudienceMode()
		if err := checkAudienceRequest(mode, want.GetMembers()); err != nil {
			return 0, nil, err
		}
		if want.Public != nil || want.GetParent() != "" {
			return 0, nil, invalidContext("public and parent must be unset.")
		}
		if req.GetExpectedAudienceDigest() == "" {
			return 0, nil, invalidContext("expected_audience_digest is required.")
		}
		want.Name, want.Members = normalizeChannelName(want.Name), normalizeMembers(want.Members)
		if err := domain.ValidateChannelName(want.Name); err != nil {
			return 0, nil, invalidContext("channel.name: %s", err)
		}
		label, err := domain.CleanChannelDisplayName(want.DisplayName)
		if err != nil {
			return 0, nil, invalidContext("channel.display_name: %s", err)
		}
		want.DisplayName = label

		if err := c.authorizeExecution(req.GetContext(), req.GetIdempotencyKey()); err != nil {
			return 0, nil, err
		}
		want.Team = strings.TrimSpace(want.Team)
		group := ""
		// What the directory and the policy allow the person now.
		checkRights := func() error {
			if err := c.authorizeProject(want.GetProjectId()); err != nil {
				return err
			}
			if ok, err := c.mayCreate(want.Name); err != nil {
				return err
			} else if !ok {
				return errDelegationDenied
			}
			if want.Team == "" {
				return nil
			}
			ok, err := authorizer{h.store, h.policy}.Has(c.actor.Username, permSetChannelTeam)
			if err != nil {
				return err
			}
			if !ok || (want.Team != c.team.ID && want.Team != c.team.Slug) {
				return errDelegationDenied
			}
			group = c.team.ID
			return nil
		}
		if err := checkRights(); err != nil {
			return 0, nil, err
		}
		if err := c.authorizeDelegation(checkRights); err != nil {
			return 0, nil, err
		}

		hash, err := requestHash(&req)
		if err != nil {
			return 0, nil, err
		}
		key := c.key(domain.OpChannelCreate, req.GetIdempotencyKey())
		replay := func(rec *domain.ProvisionRecord) (int, []byte, error) {
			if rec.RequestHash != hash {
				return 0, nil, provisionStoreError(domain.ErrProvisionConflict)
			}
			c.audit("replayed", "channel", rec.ResourceUUID)
			return rec.Status, []byte(rec.ResponseJSON), nil
		}
		// Before the audience: the result stands, also when that changed since.
		if rec, err := h.store.GetProvisionRecord(key); err != nil {
			return 0, nil, err
		} else if rec != nil {
			return replay(rec)
		}

		if !slices.Contains(c.supportedModes(want.Name), mode) {
			return 0, nil, errAudience
		}
		var members *provisionMembers
		confirmed := func() (ok bool, err error) {
			if members, err = c.resolveMembers(want.Members, false); err != nil || members.unusable {
				return false, err
			}
			return c.audience(mode, want.Name, members, nil).GetDigest() == req.GetExpectedAudienceDigest(), nil
		}
		wasFresh := c.refreshed
		ok, err := confirmed()
		if err == nil && !ok && !c.refreshed {
			// The saved directory may be older than the agents that the plan created
			// after the preview.
			if err = c.refresh(); err == nil {
				ok, err = confirmed()
			}
		}
		if err != nil {
			return 0, nil, err
		}
		if c.refreshed != wasFresh {
			if err := checkRights(); err != nil {
				return 0, nil, err
			}
		}
		if !ok {
			return 0, nil, provisionConflict(commonv1.ProvisioningErrorCode_PROVISIONING_ERROR_CODE_CONFIRMATION_REQUIRED, "The audience changed. It must be confirmed again.")
		}

		access := domain.ChannelAccess{Audience: audienceNames[mode]}
		switch mode {
		case modeTeam:
			access.TeamID = c.team.ID
		case modeFort:
			access.Public = true
		}
		view := newTeamView(h.teams, h.policy, c.actorIdentity())
		rec, created, err := h.store.ProvisionChannel(domain.NewProvisionedChannel{
			Key: key, RequestHash: hash, Name: want.Name, DisplayName: label, Access: access,
			ProjectID: want.GetProjectId(), GroupTeamID: group,
			CreatorID: c.actor.ID, MemberIDs: members.ids, Agents: members.agents,
			Response: func(ch *domain.Channel) (int, string, error) {
				body, err := wire.Marshal(&sharkfinv1.ProvisionChannelResponse{
					Channel: &sharkfinv1.CreateChannelResponse{
						Id: ch.ID, Uuid: ch.UUID, Name: ch.Name, DisplayName: ch.DisplayName, Public: ch.Public, Team: view.team(ch.TeamID),
					},
					Revision: ch.Revision, AudienceMode: mode, ProjectId: ch.ProjectID,
				})
				return http.StatusCreated, string(body), err
			},
		})
		if err != nil {
			return 0, nil, provisionStoreError(err)
		}
		if created == nil {
			return replay(rec)
		}
		c.audit("created", "channel", created.UUID, "name", created.Name, "project", created.ProjectID, "audience", created.Audience)
		if h.hub != nil {
			h.hub.BroadcastChannelUpdated(created, created.Access(), h.store)
		}
		return rec.Status, []byte(rec.ResponseJSON), nil
	})
}

func (h *RESTHandler) handleConditionalArchive(w http.ResponseWriter, r *http.Request) {
	var req sharkfinv1.ConditionalArchiveChannelRequest
	h.serveProvisioning(w, r, domain.OpChannelArchive, &req, func(c *provisionCall) (int, []byte, error) {
		id := strings.ToLower(req.GetChannelUuid())
		if !policy.IsUUID(id) || id != strings.ToLower(r.PathValue("channel_uuid")) {
			return 0, nil, invalidContext("channel_uuid must be a UUID, the same as in the path.")
		}
		if req.GetExpectedIdempotencyKey() == "" || req.GetExpectedRevision() <= 0 {
			return 0, nil, invalidContext("expected_idempotency_key and expected_revision are required.")
		}
		req.ChannelUuid = id
		if err := c.authorizeExecution(req.GetContext(), req.GetIdempotencyKey()); err != nil {
			return 0, nil, err
		}
		ch, err := h.store.GetChannelByUUID(id)
		if errors.Is(err, domain.ErrChannelNotFound) {
			// Without a channel the person's right to it can't be checked, so no grant
			// is issued for this.
			if ok, err := c.hasGrant(); err != nil {
				return 0, nil, err
			} else if !ok {
				return 0, nil, errDelegationDenied
			}
			return 0, nil, provisionStoreError(domain.ErrProvisionChanged)
		}
		if err != nil {
			return 0, nil, err
		}
		// The project may be gone already. The key that created the channel still
		// ties it to the team.
		checkRights := func() error {
			var refused *provisionError
			if err := c.authorizeProject(ch.ProjectID); err != nil && !(errors.As(err, &refused) && refused.missing) {
				return err
			}
			ok, err := authorizer{h.store, h.policy}.HasOn(c.actor.Username, "archive_channel", ch)
			if err != nil {
				return err
			}
			if !ok || !checkPolicyChannel(h.policy, c.actorIdentity(), ch.UUID, ch.Name, "manage") {
				return errDelegationDenied
			}
			return nil
		}
		if err := checkRights(); err != nil {
			return 0, nil, err
		}
		if err := c.authorizeDelegation(checkRights); err != nil {
			return 0, nil, err
		}

		hash, err := requestHash(&req)
		if err != nil {
			return 0, nil, err
		}
		body, err := wire.Marshal(&sharkfinv1.ConditionalArchiveChannelResponse{ChannelUuid: id})
		if err != nil {
			return 0, nil, err
		}
		already, err := h.store.ArchiveIfUnused(domain.ConditionalArchive{
			Key: c.key(domain.OpChannelArchive, req.GetIdempotencyKey()), RequestHash: hash, ChannelUUID: id,
			CreateKey: c.key(domain.OpChannelCreate, req.GetExpectedIdempotencyKey()), Revision: req.GetExpectedRevision(),
			ArchivedBy: c.actor.Username, Status: http.StatusOK, Response: string(body),
		})
		if err != nil {
			return 0, nil, provisionStoreError(err)
		}
		if already {
			c.audit("already archived", "channel", id)
			body, err = wire.Marshal(&sharkfinv1.ConditionalArchiveChannelResponse{ChannelUuid: id, AlreadyArchived: true})
			return http.StatusOK, body, err
		}
		c.audit("archived", "channel", id)
		if now, err := h.store.GetChannelByUUID(id); err == nil && h.hub != nil && now.IsArchived() {
			h.hub.BroadcastChannelArchived(now.ID, now.UUID, now.Access(), now.Name, true, now.ArchivedAt, now.ArchivedBy, h.store)
		}
		return http.StatusOK, body, nil
	})
}

// provisionStoreError gives the store's refusals their code. None says who has a
// name or what changed.
func provisionStoreError(err error) error {
	switch {
	case errors.Is(err, domain.ErrChannelExists):
		return provisionConflict(commonv1.ProvisioningErrorCode_PROVISIONING_ERROR_CODE_RESOURCE_NAME_TAKEN, "The name is taken.")
	case errors.Is(err, domain.ErrProvisionConflict):
		return provisionConflict(commonv1.ProvisioningErrorCode_PROVISIONING_ERROR_CODE_IDEMPOTENCY_CONFLICT, "The idempotency key was used for a different request.")
	case errors.Is(err, domain.ErrProvisionChanged):
		return provisionConflict(commonv1.ProvisioningErrorCode_PROVISIONING_ERROR_CODE_RESOURCE_CHANGED, "The channel changed, or another request created it.")
	case errors.Is(err, domain.ErrProvisionInUse):
		return provisionConflict(commonv1.ProvisioningErrorCode_PROVISIONING_ERROR_CODE_RESOURCE_IN_USE, "The channel is or was in use.")
	}
	return err
}
