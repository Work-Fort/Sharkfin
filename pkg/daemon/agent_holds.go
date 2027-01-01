// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	flowv1 "github.com/Work-Fort/Proto/gen/go/workfort/flow/v1"
	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/Work-Fort/Proto/wire"
	"github.com/charmbracelet/log"
	"google.golang.org/protobuf/proto"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// Holding and releasing agents. Flow owns the holds: Sharkfin passes on what a
// person asks for and shows Flow's answer, and stores nothing.

const (
	permAgentHold    = "agent_control:hold"
	permAgentRelease = "agent_control:release"

	maxHoldReasonChars  = 500
	maxHoldRequestBytes = 16 << 10
)

var holdIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

// isPerson reports whether a request comes from a person whose sign-in said so.
// Agents, services, client certificates and API keys do not count, nor do
// sessions made from them, whatever their role or stored type.
func isPerson(ctx context.Context, caller auth.Identity, identity *domain.Identity) bool {
	method := caller.AuthMethod
	if method == "session" {
		method = caller.SessionMethod
	}
	if method != "oidc" && method != auth.AuthMethodPassportJWT {
		return false
	}
	if tok, ok := auth.SessionTokenFromContext(ctx); ok && strings.HasPrefix(tok, auth.KeyTokenPrefix) {
		return false
	}
	return caller.Person && caller.Type == domain.IdentityTypeUser && identity.Type == domain.IdentityTypeUser
}

// withoutAgentControl removes the agent control permissions, which are only
// reported to people, and only when Flow is configured.
func withoutAgentControl(perms []string) []string {
	return slices.DeleteFunc(perms, func(p string) bool { return p == permAgentHold || p == permAgentRelease })
}

// holdClient is the port to Flow, which owns the holds. Implementations never
// retry. An error with text that is safe to show is a *flowError. The handlers
// check that an answer is about the hold and target they asked for.
type holdClient interface {
	// ActiveHold says whether target is held, and by which hold.
	ActiveHold(ctx context.Context, target *flowv1.HoldTarget) (*flowv1.ActiveHoldResponse, error)
	// Hold returns the hold with this ID.
	Hold(ctx context.Context, id string) (*flowv1.Hold, error)
	// CreateHold returns a new hold (created), or the one that was already open.
	CreateHold(ctx context.Context, req *flowv1.CreateDelegatedHoldRequest) (hold *flowv1.Hold, created bool, err error)
	// ReleaseHold returns the released hold, or a conflict when the request
	// names an outdated generation. Exactly one result is not nil.
	ReleaseHold(ctx context.Context, req *flowv1.ReleaseDelegatedHoldRequest) (*flowv1.Hold, *flowv1.HoldConflict, error)
}

// flowError is a failed Flow request, with text that is safe to show.
type flowError struct {
	status  int
	message string
}

func (e *flowError) Error() string { return e.message }

var errUnexpectedFlowAnswer = &flowError{http.StatusBadGateway, "Workflows sent an answer Chat does not understand."}

func (h *RESTHandler) agentHoldCaller(w http.ResponseWriter, r *http.Request, permissions ...string) (auth.Identity, *domain.Identity) {
	if h.flow == nil {
		http.NotFound(w, r)
		return auth.Identity{}, nil
	}
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return auth.Identity{}, nil
	}
	if !isPerson(r.Context(), caller, identity) {
		http.Error(w, "only a signed-in person can hold or release agents", http.StatusForbidden)
		return auth.Identity{}, nil
	}
	if !h.requirePermission(w, identity, permissions...) {
		return auth.Identity{}, nil
	}
	return caller, identity
}

// messageHoldTarget returns the hold target recorded on a message the caller can
// read. Requests name the message, never the target, so nobody can act on an
// agent they only know the ID of. On failure it writes the error.
func (h *RESTHandler) messageHoldTarget(w http.ResponseWriter, caller auth.Identity, identity *domain.Identity, messageID int64) (*flowv1.HoldTarget, bool) {
	if messageID <= 0 {
		http.Error(w, "message_id is required", http.StatusBadRequest)
		return nil, false
	}
	if !h.requirePermission(w, identity, "history") {
		return nil, false
	}
	msg, err := h.store.GetMessageByID(messageID)
	var ch *domain.Channel
	if err == nil {
		ch, err = h.store.GetChannelByID(msg.ChannelID)
	}
	if err != nil || !canReadChannel(h.store, h.policy, caller, ch, identity.ID) {
		// The same answer for both, so it doesn't tell which messages exist.
		http.Error(w, "message not found", http.StatusNotFound)
		return nil, false
	}
	kind, id, ok := domain.ParseHoldTarget(domain.MessageHoldTarget(msg.Metadata))
	if !ok {
		http.Error(w, "this message does not say which agent to hold", http.StatusBadRequest)
		return nil, false
	}
	return &flowv1.HoldTarget{Kind: kind, Id: id}, true
}

// isOnTarget reports whether hold is an actual hold, and on target.
func isOnTarget(hold *flowv1.Hold, target *flowv1.HoldTarget) bool {
	return hold.GetHoldId() != "" && hold.GetTarget().GetKind() == target.GetKind() && hold.GetTarget().GetId() == target.GetId()
}

// holdActor names the caller to Flow by the issuer and subject of their verified
// OIDC token, the only proof of who they are that Flow accepts. It refuses a
// sign-in without one, and a session whose issuer is no longer trusted or whose
// issuer and subject would now sign in as someone else. On refusal it writes the
// error and returns nil.
func (h *RESTHandler) holdActor(w http.ResponseWriter, caller auth.Identity, identity *domain.Identity) *flowv1.DelegatedHoldActor {
	id, trusted := h.issuers.SignInID(caller.OIDCIssuer, caller.OIDCSubject)
	if !trusted || id != caller.ID || id != identity.AuthID || identity.IsDeactivated() {
		http.Error(w, "holding and releasing agents needs a current OIDC sign-in; sign in again", http.StatusForbidden)
		return nil
	}
	return &flowv1.DelegatedHoldActor{ActorIssuer: caller.OIDCIssuer, ActorSubject: caller.OIDCSubject}
}

func writeProto(w http.ResponseWriter, status int, m proto.Message) {
	raw, err := wire.Marshal(m)
	if err != nil {
		http.Error(w, "encode response failed", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(raw)
}

func writeFlowError(w http.ResponseWriter, err error) {
	var fe *flowError
	if errors.As(err, &fe) {
		http.Error(w, fe.message, fe.status)
		return
	}
	log.Error("flow: request failed", "err", err)
	http.Error(w, "hold request failed", http.StatusInternalServerError)
}

// --- GET /api/v1/agent-holds?message_id=<id> ---

func (h *RESTHandler) handleGetAgentHold(w http.ResponseWriter, r *http.Request) {
	caller, identity := h.agentHoldCaller(w, r, permAgentHold, permAgentRelease)
	if identity == nil {
		return
	}
	messageID, _ := strconv.ParseInt(r.URL.Query().Get("message_id"), 10, 64)
	target, ok := h.messageHoldTarget(w, caller, identity, messageID)
	if !ok {
		return
	}
	active, err := h.flow.ActiveHold(r.Context(), target)
	if err == nil && active.GetActive() && !isOnTarget(active.GetHold(), target) {
		err = errUnexpectedFlowAnswer
	}
	if err != nil {
		writeFlowError(w, err)
		return
	}
	writeProto(w, http.StatusOK, active)
}

// --- POST /api/v1/agent-holds ---

func (h *RESTHandler) handleCreateAgentHold(w http.ResponseWriter, r *http.Request) {
	caller, identity := h.agentHoldCaller(w, r, permAgentHold)
	if identity == nil {
		return
	}
	actor := h.holdActor(w, caller, identity)
	if actor == nil {
		return
	}
	var req sharkfinv1.HoldMessageSenderRequest
	if _, err := decodeRequest(http.MaxBytesReader(w, r.Body, maxHoldRequestBytes), &req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	reason := strings.TrimSpace(req.GetReason())
	if utf8.RuneCountInString(reason) > maxHoldReasonChars {
		http.Error(w, fmt.Sprintf("reason must be at most %d characters", maxHoldReasonChars), http.StatusBadRequest)
		return
	}
	target, ok := h.messageHoldTarget(w, caller, identity, req.GetMessageId())
	if !ok {
		return
	}
	hold, created, err := h.flow.CreateHold(r.Context(), &flowv1.CreateDelegatedHoldRequest{
		TargetKind: target.GetKind(), TargetId: target.GetId(), Reason: reason, Actor: actor,
	})
	if err == nil && !isOnTarget(hold, target) {
		err = errUnexpectedFlowAnswer
	}
	if err != nil {
		writeFlowError(w, err)
		return
	}
	log.Info("agent hold requested", "user", identity.Username, "target", target.GetKind()+":"+target.GetId(), "message", req.GetMessageId(), "hold", hold.GetHoldId(), "new", created)
	status := http.StatusOK // the hold that was already open
	if created {
		status = http.StatusCreated
	}
	writeProto(w, status, hold)
}

// --- POST /api/v1/agent-holds/{id}/release ---

func (h *RESTHandler) handleReleaseAgentHold(w http.ResponseWriter, r *http.Request) {
	caller, identity := h.agentHoldCaller(w, r, permAgentRelease)
	if identity == nil {
		return
	}
	actor := h.holdActor(w, caller, identity)
	if actor == nil {
		return
	}
	id := r.PathValue("id")
	if !holdIDRe.MatchString(id) {
		http.Error(w, "invalid hold ID", http.StatusBadRequest)
		return
	}
	var req sharkfinv1.ReleaseMessageSenderHoldRequest
	if _, err := decodeRequest(http.MaxBytesReader(w, r.Body, maxHoldRequestBytes), &req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if req.GetGeneration() == 0 {
		http.Error(w, "generation is required", http.StatusBadRequest)
		return
	}
	target, ok := h.messageHoldTarget(w, caller, identity, req.GetMessageId())
	if !ok {
		return
	}
	// The hold ID comes from the client too, so ask Flow what it is on first.
	current, err := h.flow.Hold(r.Context(), id)
	if err == nil && current.GetHoldId() != id {
		err = errUnexpectedFlowAnswer
	}
	if err != nil {
		writeFlowError(w, err)
		return
	}
	if !isOnTarget(current, target) {
		http.Error(w, "this hold is not on the sender of this message", http.StatusForbidden)
		return
	}
	hold, conflict, err := h.flow.ReleaseHold(r.Context(), &flowv1.ReleaseDelegatedHoldRequest{
		HoldId: id, Generation: req.GetGeneration(), Actor: actor,
	})
	switch {
	case err != nil:
	case conflict != nil:
		if !isOnTarget(conflict.GetHold(), target) {
			err = errUnexpectedFlowAnswer
		}
	case !isOnTarget(hold, target) || hold.GetHoldId() != id || hold.GetGeneration() != req.GetGeneration():
		err = errUnexpectedFlowAnswer
	}
	if err != nil {
		writeFlowError(w, err)
		return
	}
	if conflict != nil {
		writeProto(w, http.StatusConflict, conflict)
		return
	}
	log.Info("agent hold released", "user", identity.Username, "hold", id, "generation", req.GetGeneration())
	writeProto(w, http.StatusOK, hold)
}
