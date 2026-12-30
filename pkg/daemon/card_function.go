// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/mark3labs/mcp-go/mcp"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/Work-Fort/sharkfin/pkg/a2uicard"
	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// An open card can call a function of the agent that sent it (A2UI v1.0
// callAgentFunction) and gets the answer without being submitted. A call lives
// in memory only: it posts no message, stores nothing, is told to nobody but
// the agent, and its arguments and result are never logged. The contract is in
// Proto, sharkfin/v1/card_api.proto ("Function calls").

const (
	// cardFunctionTimeout is how long the agent has: less than the renderer's 30
	// seconds, so that the answer still arrives.
	cardFunctionTimeout = 25 * time.Second
	// maxCardFunctionResponseBytes bounds an agent's response.
	maxCardFunctionResponseBytes = 256 * 1024
	maxCardFunctionRequestID     = 128
	// Bounds of what is kept in memory: calls that wait, in all and for one
	// viewer, and request IDs, which are kept until the deadline of their call.
	maxCardFunctionCalls         = 1024
	maxCardFunctionCallsPerActor = 16
	maxCardFunctionRequests      = 8192
	// cardFunctionEvent is the socket event that carries a call.
	cardFunctionEvent = "card.function_call"
)

// cardFunctionLimiter limits the calls of one person.
var cardFunctionLimiter = newActionLimiter(120, time.Minute)

// cardFunctionViewer is who calls, and from which session.
type cardFunctionViewer struct {
	caller   auth.Identity
	identity *domain.Identity
	// session is the socket connection or, over REST, the sign-in or API key. It
	// is a derived name, never a credential.
	session string
	// tokenHash is of the session or API key, if one was used.
	tokenHash string
}

// cardFunctionRequest is a viewer's call.
type cardFunctionRequest struct {
	MessageID int64
	Channel   string
	Seq       int64
	Revision  int
	RequestID string
	// Call is the callAgentFunction message as sent.
	Call json.RawMessage
}

type cardFunctionKey struct {
	actorID, session string
	messageID        int64
	requestID        string
}

// cardFunctionSeen remembers a request ID until its call's deadline.
type cardFunctionSeen struct {
	print    [sha256.Size]byte // of the revision and the whole call
	finished bool
	deadline time.Time
}

type cardFunctionResult struct {
	response json.RawMessage
	err      error
}

// cardFunctionCall is a call that waits for its agent.
type cardFunctionCall struct {
	id             string
	key            cardFunctionKey
	viewer         cardFunctionViewer
	senderID       string
	revision       int
	functionCallID string
	result         chan cardFunctionResult // holds one
	ended          bool                    // it has its result, or nobody waits for it
}

// cardFunctions are the calls that wait and the connections that take them.
type cardFunctions struct {
	mu       sync.Mutex
	timeout  time.Duration // cardFunctionTimeout when 0
	handlers map[string][]*WSClient
	calls    map[string]*cardFunctionCall
	waiting  map[string]int // calls by viewer, until they end
	seen     map[cardFunctionKey]*cardFunctionSeen
}

func (f *cardFunctions) limit() time.Duration {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.timeout > 0 {
		return f.timeout
	}
	return cardFunctionTimeout
}

// register makes a connection take the calls of its user's cards, or not.
func (f *cardFunctions) register(c *WSClient, on bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	list := slices.DeleteFunc(slices.Clone(f.handlers[c.identityID]), func(o *WSClient) bool { return o == c })
	if on {
		list = append(list, c)
	}
	if len(list) == 0 {
		delete(f.handlers, c.identityID)
		return
	}
	if f.handlers == nil {
		f.handlers = map[string][]*WSClient{}
	}
	f.handlers[c.identityID] = list
}

// handlersOf returns the registered connections of an identity, newest first.
func (f *cardFunctions) handlersOf(identityID string) []*WSClient {
	f.mu.Lock()
	defer f.mu.Unlock()
	list := slices.Clone(f.handlers[identityID])
	slices.Reverse(list)
	return list
}

// begin takes the request ID and adds the call. It refuses a request ID that is
// taken, and a call too many.
func (f *cardFunctions) begin(call *cardFunctionCall, print [sha256.Size]byte, deadline time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := time.Now()
	for k, s := range f.seen {
		if !now.Before(s.deadline) && s.finished {
			delete(f.seen, k)
		}
	}
	if s := f.seen[call.key]; s != nil {
		switch {
		case s.print != print:
			return cardFunctionConflict("request_id_reused", "this request_id was used for another call: send a new one")
		case s.finished:
			return cardFunctionConflict("call_finished", "this call has ended, and its answer isn't sent again: send a new request_id to ask again")
		}
		return cardFunctionConflict("call_pending", "this call still waits for its answer, which goes to the first request")
	}
	if f.waiting[call.key.actorID] >= maxCardFunctionCallsPerActor {
		return cardFail(http.StatusTooManyRequests, "too many card function calls at once: wait for an answer")
	}
	if len(f.calls) >= maxCardFunctionCalls || len(f.seen) >= maxCardFunctionRequests {
		return cardFail(http.StatusServiceUnavailable, "too many card function calls: try again in a moment")
	}
	if f.calls == nil {
		f.calls, f.waiting, f.seen = map[string]*cardFunctionCall{}, map[string]int{}, map[cardFunctionKey]*cardFunctionSeen{}
	}
	f.calls[call.id] = call
	f.waiting[call.key.actorID]++
	f.seen[call.key] = &cardFunctionSeen{print: print, deadline: deadline}
	return nil
}

// end gives the call its result, unless it has ended. Afterwards nothing can
// revive it; only its request ID is remembered.
func (f *cardFunctions) end(call *cardFunctionCall, res cardFunctionResult) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if call.ended {
		return false
	}
	call.ended = true
	call.result <- res
	delete(f.calls, call.id)
	if f.waiting[call.key.actorID]--; f.waiting[call.key.actorID] <= 0 {
		delete(f.waiting, call.key.actorID)
	}
	if s := f.seen[call.key]; s != nil {
		s.finished = true
	}
	return true
}

// waitingFor returns the call with this ID if it waits for this identity.
func (f *cardFunctions) waitingFor(callID, senderID string) *cardFunctionCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	if call := f.calls[callID]; call != nil && call.senderID == senderID {
		return call
	}
	return nil
}

// claim takes the call out, so that only one response is considered. The viewer
// still waits for end.
func (f *cardFunctions) claim(call *cardFunctionCall) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if call.ended || f.calls[call.id] != call {
		return false
	}
	delete(f.calls, call.id)
	return true
}

func cardFunctionConflict(code, msg string) error {
	return &cardActionError{Status: http.StatusConflict, Msg: msg, Body: &sharkfinv1.CardFunctionCallConflict{Error: msg, Code: code}}
}

// trySend sends to one client and says whether it is connected and had room.
func (h *Hub) trySend(client *WSClient, data []byte) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	if _, ok := h.clients[client.username][client]; !ok {
		return false
	}
	select {
	case client.send <- data:
		return true
	default:
		h.metrics.RecordWSDrop()
		return false
	}
}

// mayUseCard checks, with what holds now, that a login is valid and that its
// identity may read and post where the card is.
func (p *promptService) mayUseCard(caller auth.Identity, identityID, tokenHash string, messageID int64) (*domain.Identity, *domain.Message, *domain.Channel, error) {
	ref := domain.CredentialRef{IdentityID: identityID, TokenHash: tokenHash}
	st, err := p.hub.live.checker.check(p.store, ref)
	if err != nil {
		return nil, nil, nil, cardFail(http.StatusServiceUnavailable, "login check unavailable")
	}
	if reason := st.Refusal(ref, time.Now()); reason != "" {
		return nil, nil, nil, cardFail(http.StatusForbidden, "%s", reason)
	}
	identity, err := p.store.GetIdentityByID(identityID)
	if err != nil {
		return nil, nil, nil, cardFail(http.StatusInternalServerError, "load identity failed")
	}
	if _, _, status, err := resolveReactionTarget(p.store, p.policy, caller, identity, messageID, "read"); err != nil {
		return nil, nil, nil, cardFail(status, "%s", err.Error())
	}
	msg, ch, status, err := resolveReactionTarget(p.store, p.policy, caller, identity, messageID, "write")
	if err != nil {
		return nil, nil, nil, cardFail(status, "%s", err.Error())
	}
	if status, err := p.canSend(identity); err != nil {
		return nil, nil, nil, cardFail(status, "%s", err.Error())
	}
	if ch.IsArchived() {
		return nil, nil, nil, cardFail(http.StatusConflict, "%s", domain.ErrChannelArchived.Error())
	}
	return identity, msg, ch, nil
}

// openCardFor checks that the viewer may act on the card, and that revision is
// its latest and it is open. It is called before a call goes to the agent and
// again before the answer goes to the viewer.
func (p *promptService) openCardFor(v cardFunctionViewer, messageID int64, revision int) (*domain.Message, *domain.Channel, string, error) {
	identity, msg, ch, err := p.mayUseCard(v.caller, v.identity.ID, v.tokenHash, messageID)
	if err != nil {
		return nil, nil, "", err
	}
	cardJSON, ok := metadataCard(msg.Metadata)
	if !ok {
		return nil, nil, "", cardFail(http.StatusBadRequest, "%s", domain.ErrCardNotFound.Error())
	}
	if forList := cardFor(msg.Metadata); len(forList) > 0 && !slices.Contains(forList, identity.Username) {
		return nil, nil, "", cardFail(http.StatusForbidden, "this card is for %v", forList)
	}
	latest, err := p.store.GetCardRevision(msg.ID, 0)
	if errors.Is(err, domain.ErrCardRevisionNotFound) {
		// A card sent before revisions were stored is revision 1. A call stores
		// nothing, so it isn't added here.
		latest, err = &domain.CardRevision{MessageID: msg.ID, Revision: 1, Card: cardJSON}, nil
	}
	if err != nil {
		return nil, nil, "", cardFail(http.StatusInternalServerError, "load card revision failed")
	}
	if latest.Revision != revision || latest.Closed {
		return nil, nil, "", staleError(latest)
	}
	return msg, ch, latest.Card, nil
}

// CallCardFunction asks the agent that sent a card to run a function of it, and
// waits for the answer. A call that is well-formed but gets no value is answered
// with an error in the response, not with an error of its own.
func (p *promptService) CallCardFunction(ctx context.Context, v cardFunctionViewer, req cardFunctionRequest) (json.Marshaler, error) {
	if p.hub == nil {
		return nil, cardFail(http.StatusServiceUnavailable, "card function calls are unavailable")
	}
	timeout := p.hub.cardFunctions.limit()
	deadline := time.Now().Add(timeout)
	timer := time.NewTimer(timeout)
	defer timer.Stop()

	messageID, status, err := resolveMessageRef(p.store, req.MessageID, req.Channel, req.Seq)
	if err != nil {
		return nil, cardFail(status, "%s", err.Error())
	}
	if req.Revision < 1 {
		return nil, cardFail(http.StatusBadRequest, "revision is required")
	}
	if n := len(req.RequestID); n == 0 || n > maxCardFunctionRequestID {
		return nil, cardFail(http.StatusBadRequest, "request_id must be 1 to %d bytes", maxCardFunctionRequestID)
	}
	if len(req.Call) > domain.MaxCardActionPayloadBytes {
		return nil, cardFail(http.StatusRequestEntityTooLarge, "the call is larger than %d bytes", domain.MaxCardActionPayloadBytes)
	}
	if len(req.Call) == 0 {
		return nil, cardFail(http.StatusBadRequest, "call is required")
	}
	fn, err := a2uicard.ParseAgentCall(req.Call)
	if err != nil {
		return nil, cardFail(http.StatusBadRequest, "invalid call: %s", err.Error())
	}
	msg, ch, card, err := p.openCardFor(v, messageID, req.Revision)
	if err != nil {
		return nil, err
	}
	if !cardFunctionLimiter.allow(v.identity.ID) {
		return nil, cardFail(http.StatusTooManyRequests, "too many card function calls: wait a moment")
	}

	// Only a connection that registered for it gets the call, and only while its
	// agent may still use the card.
	declared := fn.In(card)
	var handlers []*WSClient
	if declared {
		var refused error
		for _, c := range p.hub.cardFunctions.handlersOf(msg.IdentityID) {
			if _, _, _, err := p.mayUseCard(c.authIdentity, c.identityID, c.tokenHash, msg.ID); err != nil {
				refused = err
				continue
			}
			handlers = append(handlers, c)
		}
		if len(handlers) == 0 && refused != nil {
			return nil, senderRefused(refused)
		}
	}

	f := &p.hub.cardFunctions
	call := &cardFunctionCall{
		id:     rand.Text(),
		key:    cardFunctionKey{actorID: v.identity.ID, session: v.session, messageID: msg.ID, requestID: req.RequestID},
		viewer: v, senderID: msg.IdentityID, revision: req.Revision, functionCallID: fn.FunctionCallID,
		result: make(chan cardFunctionResult, 1),
	}
	print := sha256.Sum256(fmt.Appendf(nil, "%d\n%s", req.Revision, fn.Raw))
	if err := f.begin(call, print, deadline); err != nil {
		return nil, err
	}
	fail := func(code, message string) {
		f.end(call, cardFunctionResult{response: a2uicard.AgentErrorResponse(fn.FunctionCallID, code, message)})
	}
	if !declared {
		fail(a2uicard.CodeInvalidFunctionCall, "The card has no call of this function with this catalog and these arguments.")
	} else {
		event, err := json.Marshal(wsEnvelope{Type: cardFunctionEvent, D: clientJSON{
			msg: &sharkfinv1.CardFunctionCalled{
				CallId: call.id, MessageId: msg.ID, ChannelUuid: ch.UUID, Channel: ch.Name, Seq: msg.Seq, Revision: uint32(req.Revision),
				ActorUsername: v.identity.Username, DeadlineAt: timestamppb.New(deadline.UTC()),
			},
			raw: map[string]any{"call": fn.Raw},
		}})
		if err != nil {
			f.end(call, cardFunctionResult{})
			return nil, cardFail(http.StatusInternalServerError, "write the call failed")
		}
		if !slices.ContainsFunc(handlers, func(c *WSClient) bool { return p.hub.trySend(c, event) }) {
			fail(a2uicard.CodeAgentOffline, "The agent is not connected.")
		}
	}

	var res cardFunctionResult
	select {
	case res = <-call.result:
	case <-ctx.Done():
		f.end(call, cardFunctionResult{err: ctx.Err()})
		res = <-call.result
	case <-timer.C:
		fail(a2uicard.CodeTimeout, "The agent did not respond in time.")
		res = <-call.result
	}
	if res.err != nil {
		return nil, res.err
	}
	return clientJSON{msg: &sharkfinv1.CallCardFunctionResponse{CallId: call.id}, raw: map[string]any{"response": res.response}}, nil
}

// senderRefused is what the viewer gets when the card's agent lost its access,
// without the reason. A check that couldn't be made stays a server error.
func senderRefused(err error) error {
	var ce *cardActionError
	if errors.As(err, &ce) && ce.Status >= 500 {
		return cardFail(ce.Status, "the agent's access can't be checked")
	}
	return cardFail(http.StatusForbidden, "the agent that sent this card may no longer use it")
}

// RespondCardFunction gives an agent's response to the viewer that waits for it.
// It returns false when no call with this ID waits for this identity, whatever
// the reason, so that nobody learns about the calls of others.
func (p *promptService) RespondCardFunction(caller auth.Identity, identity *domain.Identity, tokenHash, callID string, raw json.RawMessage) (*sharkfinv1.RespondCardFunctionResponse, error) {
	accepted := func(ok bool) *sharkfinv1.RespondCardFunctionResponse {
		return &sharkfinv1.RespondCardFunctionResponse{Accepted: &ok}
	}
	if p.hub == nil {
		return accepted(false), nil
	}
	if callID == "" {
		return nil, cardFail(http.StatusBadRequest, "call_id is required")
	}
	if len(raw) == 0 {
		return nil, cardFail(http.StatusBadRequest, "response is required")
	}
	if len(raw) > maxCardFunctionResponseBytes {
		return nil, cardFail(http.StatusRequestEntityTooLarge, "the response is larger than %d bytes", maxCardFunctionResponseBytes)
	}
	functionCallID, response, err := a2uicard.ParseAgentResponse(raw)
	if err != nil {
		return nil, cardFail(http.StatusBadRequest, "invalid response: %s", err.Error())
	}
	f := &p.hub.cardFunctions
	call := f.waitingFor(callID, identity.ID)
	if call == nil {
		return accepted(false), nil
	}
	if functionCallID != call.functionCallID {
		return nil, cardFail(http.StatusBadRequest, "functionCallId must be exactly the one of the call")
	}
	if !f.claim(call) {
		return accepted(false), nil
	}
	if _, _, _, err := p.openCardFor(call.viewer, call.key.messageID, call.revision); err != nil {
		f.end(call, cardFunctionResult{err: err})
		return accepted(false), nil
	}
	if _, _, _, err := p.mayUseCard(caller, identity.ID, tokenHash, call.key.messageID); err != nil {
		f.end(call, cardFunctionResult{err: senderRefused(err)})
		return accepted(false), nil
	}
	return accepted(f.end(call, cardFunctionResult{response: response})), nil
}

func requestTokenHash(ctx context.Context) string {
	if tok, ok := auth.SessionTokenFromContext(ctx); ok {
		return auth.HashToken(tok)
	}
	return ""
}

// readBody reads a body of at most limit bytes, or answers the request.
func readBody(w http.ResponseWriter, r *http.Request, limit int64) ([]byte, bool) {
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(http.MaxBytesReader(w, r.Body, limit)); err != nil {
		var large *http.MaxBytesError
		if errors.As(err, &large) {
			http.Error(w, "the request is too large", http.StatusRequestEntityTooLarge)
		} else {
			http.Error(w, "read request failed", http.StatusBadRequest)
		}
		return nil, false
	}
	return buf.Bytes(), true
}

// --- POST .../messages/{seq}/card-function-calls ---

func (h *RESTHandler) handleCardFunctionCall(w http.ResponseWriter, r *http.Request) {
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	msgID, ok := h.parseReactionMessageID(w, r)
	if !ok {
		return
	}
	raw, ok := readBody(w, r, 2*domain.MaxCardActionPayloadBytes)
	if !ok {
		return
	}
	// Unknown fields are refused, so that no client can send the whole form.
	var body sharkfinv1.CallCardFunctionRequest
	members, err := decodeKnownMembers(bytes.NewReader(raw), &body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	req := cardFunctionRequestFromProto(&body, members)
	req.MessageID, req.Channel, req.Seq = msgID, "", 0
	// The answer can take longer than the server's timeouts. A read deadline
	// that passes would also end the request's context.
	rc, until := http.NewResponseController(w), time.Now().Add(cardFunctionTimeout+10*time.Second)
	_ = rc.SetReadDeadline(until)
	_ = rc.SetWriteDeadline(until)
	viewer := cardFunctionViewer{caller: caller, identity: identity, tokenHash: requestTokenHash(r.Context())}
	if viewer.session = "token " + viewer.tokenHash; viewer.tokenHash == "" {
		viewer.session = strings.Join([]string{"login", caller.AuthMethod, caller.Issuer, caller.ID}, " ")
	}
	res, err := h.prompts().CallCardFunction(r.Context(), viewer, req)
	if err != nil {
		writeCardActionError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// --- POST /api/v1/card-function-calls/{call_id}/respond ---

func (h *RESTHandler) handleCardFunctionRespond(w http.ResponseWriter, r *http.Request) {
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	raw, ok := readBody(w, r, 2*maxCardFunctionResponseBytes)
	if !ok {
		return
	}
	var body sharkfinv1.RespondCardFunctionRequest
	members, err := decodeKnownMembers(bytes.NewReader(raw), &body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	res, err := h.prompts().RespondCardFunction(caller, identity, requestTokenHash(r.Context()), r.PathValue("call_id"), members["response"])
	if err != nil {
		writeCardActionError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// --- WebSocket card_function_handler, card_function_call, card_function_respond ---

func (h *WSHandler) handleWSCardFunctionHandler(client *WSClient, ref string, rawD json.RawMessage) {
	var d sharkfinv1.SetCardFunctionHandlerRequest
	if _, err := decodeKnownMembers(bytes.NewReader(rawD), &d); err != nil {
		sendError(client.send, ref, socketDecodeError(err))
		return
	}
	if d.Registered == nil {
		sendError(client.send, ref, "registered is required")
		return
	}
	h.hub.cardFunctions.register(client, d.GetRegistered())
	sendReply(client.send, ref, true, &sharkfinv1.SetCardFunctionHandlerResponse{Registered: d.Registered})
}

// handleWSCardFunctionCall answers later, so that the connection's other
// requests don't wait for the agent. ctx ends with the connection.
func (h *WSHandler) handleWSCardFunctionCall(ctx context.Context, client *WSClient, ref string, rawD json.RawMessage) {
	var d sharkfinv1.CallCardFunctionRequest
	members, err := decodeKnownMembers(bytes.NewReader(rawD), &d)
	if err != nil {
		sendError(client.send, ref, socketDecodeError(err))
		return
	}
	req := cardFunctionRequestFromProto(&d, members)
	if client.functionCalls.Add(1) > maxCardFunctionCallsPerActor {
		client.functionCalls.Add(-1)
		sendError(client.send, ref, "too many card function calls at once: wait for an answer")
		return
	}
	go func() {
		defer client.functionCalls.Add(-1)
		// client.send may be closed by now: only the hub knows.
		out := make(chan []byte, 1)
		identity, err := h.store.GetIdentityByID(client.identityID)
		if err != nil {
			sendError(out, ref, "load identity failed")
			h.hub.trySend(client, <-out)
			return
		}
		viewer := cardFunctionViewer{caller: client.authIdentity, identity: identity, session: "socket " + client.session, tokenHash: client.tokenHash}
		res, err := h.prompts().CallCardFunction(ctx, viewer, req)
		var ce *cardActionError
		switch {
		case err == nil:
			sendReply(out, ref, true, res)
		case errors.As(err, &ce) && ce.Body != nil:
			sendReply(out, ref, false, ce.Body)
		default:
			sendError(out, ref, err.Error())
		}
		h.hub.trySend(client, <-out)
	}()
}

func (h *WSHandler) handleWSCardFunctionRespond(client *WSClient, ref string, rawD json.RawMessage) {
	var d sharkfinv1.RespondCardFunctionRequest
	members, err := decodeKnownMembers(bytes.NewReader(rawD), &d)
	if err != nil {
		sendError(client.send, ref, socketDecodeError(err))
		return
	}
	identity, err := h.store.GetIdentityByID(client.identityID)
	if err != nil {
		sendError(client.send, ref, "load identity failed")
		return
	}
	res, err := h.prompts().RespondCardFunction(client.authIdentity, identity, client.tokenHash, d.GetCallId(), members["response"])
	if err != nil {
		sendError(client.send, ref, err.Error())
		return
	}
	sendReply(client.send, ref, true, res)
}

// --- MCP respond_card_function ---

func newRespondCardFunctionTool() mcp.Tool {
	return mcp.NewTool("respond_card_function",
		mcp.WithDescription("Answer a function call of a card you sent (the card.function_call event, which a WebSocket connection of yours gets after it registered with card_function_handler). Only the viewer who asked gets the answer: nothing is posted or stored. accepted is false when no call with this ID waits for you: it ended (a call waits at most 25 seconds), was answered before, or isn't yours."),
		mcp.WithString("call_id", mcp.Required(), mcp.Description("call_id of the event")),
		mcp.WithString("response", mcp.Required(), mcp.Description(`The A2UI v1.0 agentFunctionResponse message as JSON, with the functionCallId of the call and exactly one of value (any JSON; null for a function that returns nothing) and error: {"version":"1.0","agentFunctionResponse":{"functionCallId":"...","value":...}} or {"version":"1.0","agentFunctionResponse":{"functionCallId":"...","error":{"code":"NOT_FOUND","message":"..."}}}`)),
	)
}

func (s *SharkfinMCP) handleRespondCardFunction(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	identity, err := s.store.GetIdentityByUsername(usernameFromCtx(ctx))
	if err != nil {
		return nil, fmt.Errorf("get identity: %w", err)
	}
	res, err := s.prompts().RespondCardFunction(callerFromCtx(ctx), identity, requestTokenHash(ctx), req.GetString("call_id", ""), json.RawMessage(strings.TrimSpace(req.GetString("response", ""))))
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	data, _ := marshalClient(res)
	return mcp.NewToolResultText(string(data)), nil
}
