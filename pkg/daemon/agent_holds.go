// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	commonv1 "github.com/Work-Fort/Proto/gen/go/workfort/common/v1"
	flowv1 "github.com/Work-Fort/Proto/gen/go/workfort/flow/v1"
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
	maxFlowResponse     = 1 << 20
	maxFlowDetailChars  = 300
)

var holdIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

// isPerson reports whether a request comes from a signed-in person. Agents,
// services, client certificates and API keys do not count, whatever their role.
func isPerson(ctx context.Context, caller auth.Identity, identity *domain.Identity) bool {
	switch caller.AuthMethod {
	case auth.AuthMethodMTLS, "passport-apikey":
		return false
	}
	if tok, ok := auth.SessionTokenFromContext(ctx); ok && strings.HasPrefix(tok, auth.KeyTokenPrefix) {
		return false
	}
	return isPersonType(caller.Type) && isPersonType(identity.Type)
}

func isPersonType(t string) bool {
	return t == domain.IdentityTypeUser || t == "id-token"
}

// withoutAgentControl removes the agent control permissions, which are only
// reported to people, and only when Flow is configured.
func withoutAgentControl(perms []string) []string {
	return slices.DeleteFunc(perms, func(p string) bool { return p == permAgentHold || p == permAgentRelease })
}

// flowError is a failed Flow request, with text that is safe to show.
type flowError struct {
	status  int
	message string
}

func (e *flowError) Error() string { return e.message }

// flowClient calls Flow's holds API with Sharkfin's own client certificate. It
// never retries.
type flowClient struct {
	base *url.URL
	hc   *webhookHTTPClient
}

// newFlowClient checks the settings. Plain HTTP is only accepted on loopback,
// for a Flow on the same host.
func newFlowClient(rawURL string, tlsCfg *WebhookTLSConfig) (*flowClient, error) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return nil, errors.New("the Flow URL must be an https URL")
	}
	switch {
	case u.Scheme == "https":
		if tlsCfg == nil || tlsCfg.CertFile == "" {
			return nil, errors.New("the Flow URL needs a client certificate (--webhook-client-cert and --webhook-client-key)")
		}
	case u.Scheme == "http" && isLoopbackHost(u.Hostname()):
	default:
		return nil, errors.New("the Flow URL must be an https URL")
	}
	hc, err := newWebhookHTTPClient(tlsCfg)
	if err != nil {
		return nil, fmt.Errorf("client certificate for Flow: %w", err)
	}
	return &flowClient{base: u, hc: hc}, nil
}

func isLoopbackHost(host string) bool {
	ip := net.ParseIP(host)
	return host == "localhost" || (ip != nil && ip.IsLoopback())
}

// call sends one request and returns the status and body of a 2xx or 409
// answer. Everything else is a *flowError.
func (f *flowClient) call(ctx context.Context, method string, u *url.URL, in proto.Message) (int, []byte, error) {
	var body io.Reader
	if in != nil {
		raw, err := wire.Marshal(in)
		if err != nil {
			return 0, nil, fmt.Errorf("encode Flow request: %w", err)
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return 0, nil, fmt.Errorf("build Flow request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := f.hc.client().Do(req)
	if err != nil {
		log.Warn("flow: request failed", "method", method, "path", u.Path, "err", err)
		return 0, nil, &flowError{http.StatusBadGateway, "Flow could not be reached or did not answer."}
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxFlowResponse))
	if err != nil {
		log.Warn("flow: read response failed", "method", method, "path", u.Path, "err", err)
		return 0, nil, &flowError{http.StatusBadGateway, "Flow could not be reached or did not answer."}
	}
	if resp.StatusCode/100 == 2 || resp.StatusCode == http.StatusConflict {
		return resp.StatusCode, raw, nil
	}
	log.Warn("flow: request refused", "method", method, "path", u.Path, "status", resp.StatusCode)
	return 0, nil, refusedByFlow(resp.StatusCode, raw)
}

func refusedByFlow(status int, body []byte) *flowError {
	var problem struct {
		Detail string `json:"detail"`
	}
	_ = json.Unmarshal(body, &problem)
	message := "Flow refused the request."
	if d := strings.TrimSpace(problem.Detail); d != "" {
		if r := []rune(d); len(r) > maxFlowDetailChars {
			d = string(r[:maxFlowDetailChars]) + "…"
		}
		message = "Flow refused the request: " + d
	}
	// Flow's 401 is about Sharkfin's certificate, not about the person's sign-in.
	if status < 400 || status >= 500 || status == http.StatusUnauthorized {
		status = http.StatusBadGateway
	}
	return &flowError{status, message}
}

var errUnexpectedFlowAnswer = &flowError{http.StatusBadGateway, "Flow sent an answer Sharkfin does not understand."}

// decodeHold reads a hold and refuses anything that names none.
func decodeHold(raw []byte) (*flowv1.Hold, error) {
	var hold flowv1.Hold
	if err := wire.Unmarshal(raw, &hold); err != nil || hold.GetHoldId() == "" {
		return nil, errUnexpectedFlowAnswer
	}
	return &hold, nil
}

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

func holdActor(caller auth.Identity, identity *domain.Identity) *commonv1.ActorRef {
	return &commonv1.ActorRef{Id: identity.ID, Username: identity.Username, Kind: "user", Subject: caller.ID}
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

func readHoldRequest(w http.ResponseWriter, r *http.Request, dst any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxHoldRequestBytes)).Decode(dst); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return false
	}
	return true
}

// --- GET /api/v1/agent-holds?target=<kind>:<id> ---

func (h *RESTHandler) handleGetAgentHold(w http.ResponseWriter, r *http.Request) {
	if _, identity := h.agentHoldCaller(w, r, permAgentHold, permAgentRelease); identity == nil {
		return
	}
	target := r.URL.Query().Get("target")
	if _, _, ok := domain.ParseHoldTarget(target); !ok {
		http.Error(w, "target must be agent:<id> or worker:<id>", http.StatusBadRequest)
		return
	}
	u := h.flow.base.JoinPath("v1", "holds")
	u.RawQuery = url.Values{"target": {target}, "active": {"true"}}.Encode()
	status, raw, err := h.flow.call(r.Context(), http.MethodGet, u, nil)
	if err != nil {
		writeFlowError(w, err)
		return
	}
	var active flowv1.ActiveHoldResponse
	if status != http.StatusOK || wire.Unmarshal(raw, &active) != nil || active.Active == nil ||
		(active.GetActive() && active.GetHold().GetHoldId() == "") {
		writeFlowError(w, errUnexpectedFlowAnswer)
		return
	}
	writeProto(w, http.StatusOK, &active)
}

// --- POST /api/v1/agent-holds ---

func (h *RESTHandler) handleCreateAgentHold(w http.ResponseWriter, r *http.Request) {
	caller, identity := h.agentHoldCaller(w, r, permAgentHold)
	if identity == nil {
		return
	}
	var req struct {
		Target string `json:"target"`
		Reason string `json:"reason"`
	}
	if !readHoldRequest(w, r, &req) {
		return
	}
	kind, id, ok := domain.ParseHoldTarget(req.Target)
	if !ok {
		http.Error(w, "target must be agent:<id> or worker:<id>", http.StatusBadRequest)
		return
	}
	reason := strings.TrimSpace(req.Reason)
	if utf8.RuneCountInString(reason) > maxHoldReasonChars {
		http.Error(w, fmt.Sprintf("reason must be at most %d characters", maxHoldReasonChars), http.StatusBadRequest)
		return
	}
	status, raw, err := h.flow.call(r.Context(), http.MethodPost, h.flow.base.JoinPath("v1", "holds"), &flowv1.CreateHoldRequest{
		TargetKind: kind, TargetId: id, Reason: reason, Actor: holdActor(caller, identity),
	})
	if err != nil {
		writeFlowError(w, err)
		return
	}
	if status == http.StatusConflict {
		writeFlowError(w, refusedByFlow(status, raw))
		return
	}
	hold, err := decodeHold(raw)
	if err != nil {
		writeFlowError(w, err)
		return
	}
	log.Info("agent hold requested", "user", identity.Username, "target", req.Target, "hold", hold.GetHoldId(), "new", status == http.StatusCreated)
	if status != http.StatusCreated {
		status = http.StatusOK // the hold that was already open
	}
	writeProto(w, status, hold)
}

// --- POST /api/v1/agent-holds/{id}/release ---

func (h *RESTHandler) handleReleaseAgentHold(w http.ResponseWriter, r *http.Request) {
	caller, identity := h.agentHoldCaller(w, r, permAgentRelease)
	if identity == nil {
		return
	}
	id := r.PathValue("id")
	if !holdIDRe.MatchString(id) {
		http.Error(w, "invalid hold ID", http.StatusBadRequest)
		return
	}
	var req struct {
		Generation uint32 `json:"generation"`
	}
	if !readHoldRequest(w, r, &req) {
		return
	}
	if req.Generation == 0 {
		http.Error(w, "generation is required", http.StatusBadRequest)
		return
	}
	status, raw, err := h.flow.call(r.Context(), http.MethodPost, h.flow.base.JoinPath("v1", "holds", id, "release"), &flowv1.ReleaseHoldRequest{
		Generation: req.Generation, Actor: holdActor(caller, identity),
	})
	if err != nil {
		writeFlowError(w, err)
		return
	}
	if status == http.StatusConflict {
		var conflict flowv1.HoldConflict
		if wire.Unmarshal(raw, &conflict) != nil || conflict.GetHold().GetHoldId() == "" {
			writeFlowError(w, errUnexpectedFlowAnswer)
			return
		}
		writeProto(w, http.StatusConflict, &conflict)
		return
	}
	hold, err := decodeHold(raw)
	if err != nil {
		writeFlowError(w, err)
		return
	}
	log.Info("agent hold released", "user", identity.Username, "hold", id, "generation", req.Generation)
	writeProto(w, http.StatusOK, hold)
}
