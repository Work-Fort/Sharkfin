// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"

	"github.com/mark3labs/mcp-go/mcp"

	"github.com/Work-Fort/sharkfin/pkg/a2uicard"
	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// A viewer's app tells the server when the card as the agent sent it doesn't
// draw. The agent can read it, so it can repair the card. A report holds no
// name, count or time, and never the error's text (it may hold what someone
// typed): only a code from the spec's list and, when they exist in that
// revision, the component ID and path. It wakes nobody, and is no proof: it
// comes from a person's app.

// cardErrorLimiter limits the reports of one person.
var cardErrorLimiter = newActionLimiter(30, time.Minute)

// cardErrorRequest is a report. Unknown fields are refused, so that no client
// can hand the server the error's text.
type cardErrorRequest struct {
	MessageID   int64
	Channel     string
	Seq         int64
	Revision    int
	Code        string
	ComponentID string
	Path        string
}

// cardErrorsView is what the agent reads.
type cardErrorsView struct {
	*sharkfinv1.ListCardErrorsResponse
	// errors are messages in the spec's renderer-to-agent `error` shape.
	errors []json.RawMessage
}

func (v cardErrorsView) MarshalJSON() ([]byte, error) {
	return json.Marshal(clientJSON{msg: v.ListCardErrorsResponse, raw: map[string]any{"errors": v.errors}})
}

// existsInCard says whether component id and JSON pointer path exist in the
// createSurface message of a stored card revision. The card as stored is what
// the agent sent: nothing typed is in it.
func existsInCard(card string, componentID, path string) (compOK, pathOK bool, surfaceID string) {
	var stored a2uicard.Card
	if json.Unmarshal([]byte(card), &stored) != nil || len(stored.Messages) != 1 {
		return false, false, ""
	}
	var msg struct {
		Create map[string]any `json:"createSurface"`
	}
	if json.Unmarshal(stored.Messages[0], &msg) != nil || msg.Create == nil {
		return false, false, stored.SurfaceID
	}
	if comps, ok := msg.Create["components"].([]any); ok && componentID != "" {
		for _, c := range comps {
			if m, ok := c.(map[string]any); ok && m["id"] == componentID {
				compOK = true
			}
		}
	}
	if path != "" && strings.HasPrefix(path, "/") && len(path) <= 512 {
		var cur any = msg.Create
		pathOK = true
		for _, part := range strings.Split(path[1:], "/") {
			part = strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")
			switch t := cur.(type) {
			case map[string]any:
				v, ok := t[part]
				if !ok {
					pathOK = false
				}
				cur = v
			case []any:
				i, err := strconv.Atoi(part)
				if err != nil || i < 0 || i >= len(t) {
					pathOK = false
				} else {
					cur = t[i]
				}
			default:
				pathOK = false
			}
			if !pathOK {
				break
			}
		}
	}
	return compOK, pathOK, stored.SurfaceID
}

// ReportCardError keeps a report for the latest revision of a card. Anyone who
// can read the channel may report. It posts nothing and wakes nobody.
func (p *promptService) ReportCardError(caller auth.Identity, identity *domain.Identity, req cardErrorRequest) error {
	messageID, status, err := resolveMessageRef(p.store, req.MessageID, req.Channel, req.Seq)
	if err != nil {
		return cardFail(status, "%s", err.Error())
	}
	msg, _, status, err := resolveReactionTarget(p.store, p.policy, caller, identity, messageID, "read")
	if err != nil {
		return cardFail(status, "%s", err.Error())
	}
	cardJSON, ok := metadataCard(msg.Metadata)
	if !ok {
		return cardFail(http.StatusBadRequest, "%s", domain.ErrCardNotFound.Error())
	}
	if !a2uicard.ReportableCode(req.Code) {
		return cardFail(http.StatusBadRequest, "code must be one of the error codes of the A2UI specification a renderer can report about a card (VALIDATION_FAILED, UNALLOWED_PARENT, UNALLOWED_CHILD, INTEGRITY_ERROR, CATALOG_NOT_FOUND, CATALOG_ERROR, EXPRESSION_ERROR, EXECUTION_ERROR, RECURSION_LIMIT_EXCEEDED, DATA_ERROR, INVALID_ACTION, INVALID_RESERVED_KEY)")
	}
	if req.Revision < 1 {
		return cardFail(http.StatusBadRequest, "revision is required: the revision of the card that failed")
	}
	latest, err := p.store.GetCardRevision(msg.ID, 0)
	if errors.Is(err, domain.ErrCardRevisionNotFound) {
		if err := p.store.EnsureCardRevision(msg.ID, cardJSON, nil); err != nil {
			return cardFail(http.StatusInternalServerError, "store card revision: %v", err)
		}
		latest, err = p.store.GetCardRevision(msg.ID, 0)
	}
	if err != nil {
		return cardFail(http.StatusInternalServerError, "load card revision: %v", err)
	}
	if latest.Revision != req.Revision || latest.Closed {
		return staleError(latest)
	}
	if !cardErrorLimiter.allow(identity.ID) {
		return cardFail(http.StatusTooManyRequests, "too many card error reports: wait a moment")
	}
	e := domain.CardError{Code: req.Code}
	compOK, pathOK, _ := existsInCard(latest.Card, req.ComponentID, req.Path)
	if compOK {
		e.ComponentID = req.ComponentID
	}
	if pathOK {
		e.Path = req.Path
	}
	if _, err := p.store.AddCardError(msg.ID, latest.Revision, e); err != nil {
		return cardFail(http.StatusInternalServerError, "store card error: %v", err)
	}
	return nil
}

// CardErrors returns the reports of a revision (default: the latest) to the
// agent that sent the card and the readers saved with it. Anyone else gets
// ErrCardActionNotFound (a 404), also for a card or channel they can't see.
func (p *promptService) CardErrors(caller auth.Identity, identity *domain.Identity, ref cardErrorRequest, revision int) (*cardErrorsView, error) {
	notFound := func() error { return domain.ErrCardActionNotFound }
	messageID, _, err := resolveMessageRef(p.store, ref.MessageID, ref.Channel, ref.Seq)
	if err != nil {
		return nil, notFound()
	}
	msg, ch, _, err := resolveReactionTarget(p.store, p.policy, caller, identity, messageID, "read")
	if err != nil {
		return nil, notFound()
	}
	cardJSON, ok := metadataCard(msg.Metadata)
	if !ok {
		return nil, notFound()
	}
	allowed := msg.IdentityID == identity.ID
	if !allowed {
		if allowed, err = p.store.IsCardReader(msg.ID, identity.ID); err != nil {
			return nil, err
		}
	}
	if !allowed {
		return nil, notFound()
	}
	latest, err := p.store.GetCardRevision(msg.ID, 0)
	if errors.Is(err, domain.ErrCardRevisionNotFound) {
		if err := p.store.EnsureCardRevision(msg.ID, cardJSON, nil); err != nil {
			return nil, err
		}
		latest, err = p.store.GetCardRevision(msg.ID, 0)
	}
	if err != nil {
		return nil, err
	}
	if revision < 1 {
		revision = latest.Revision
	}
	rev, err := p.store.GetCardRevision(msg.ID, revision)
	if errors.Is(err, domain.ErrCardRevisionNotFound) {
		return nil, notFound()
	}
	if err != nil {
		return nil, err
	}
	rows, err := p.store.ListCardErrors(msg.ID, revision)
	if err != nil {
		return nil, err
	}
	_, _, surface := existsInCard(rev.Card, "", "")
	out := &cardErrorsView{
		ListCardErrorsResponse: &sharkfinv1.ListCardErrorsResponse{
			MessageId: msg.ID, Seq: msg.Seq, Channel: ch.Name, Revision: int32(revision), LatestRevision: int32(latest.Revision),
		},
		errors: []json.RawMessage{},
	}
	for _, r := range rows {
		m, err := a2uicard.ErrorMessage(r.Code, surface, r.Path, r.ComponentID)
		if err != nil {
			continue
		}
		out.errors = append(out.errors, m)
	}
	return out, nil
}

// --- POST/GET .../messages/{seq}/card-errors ---

func (h *RESTHandler) handleCardErrorReport(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	msgID, ok := h.parseReactionMessageID(w, r)
	if !ok {
		return
	}
	var body sharkfinv1.ReportCardErrorRequest
	if err := decodeKnownRequest(r.Body, &body); err != nil {
		http.Error(w, "invalid JSON body: only revision, code, component_id and path are accepted", http.StatusBadRequest)
		return
	}
	req := cardErrorRequestFromProto(&body)
	req.MessageID, req.Channel, req.Seq = msgID, "", 0
	if err := h.prompts().ReportCardError(caller, identity, req); err != nil {
		writeCardActionError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, &sharkfinv1.ReportCardErrorResponse{})
}

func (h *RESTHandler) handleCardErrors(w http.ResponseWriter, r *http.Request) {
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	var revision int
	if v := r.URL.Query().Get("revision"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			http.Error(w, "invalid revision", http.StatusBadRequest)
			return
		}
		revision = n
	}
	var ref cardErrorRequest
	if channel := r.PathValue("channel"); channel != "" {
		seq, err := strconv.ParseInt(r.PathValue("seq"), 10, 64)
		if err != nil || seq <= 0 {
			http.Error(w, "invalid seq", http.StatusBadRequest)
			return
		}
		ref.Channel, ref.Seq = channel, seq
	} else {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id <= 0 {
			http.Error(w, "invalid message id", http.StatusBadRequest)
			return
		}
		ref.MessageID = id
	}
	res, err := h.prompts().CardErrors(caller, identity, ref, revision)
	if err != nil {
		if errors.Is(err, domain.ErrCardActionNotFound) {
			http.Error(w, "not found, or you may not read it", http.StatusNotFound)
			return
		}
		http.Error(w, "load card errors failed", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// --- WebSocket a2ui_card_error ---

func (h *WSHandler) handleWSCardError(sendCh chan<- []byte, ref string, rawD json.RawMessage, caller auth.Identity, username string) {
	var d sharkfinv1.ReportCardErrorRequest
	if err := decodeKnownRequest(bytes.NewReader(rawD), &d); err != nil {
		sendError(sendCh, ref, "invalid arguments: only revision, code, component_id and path are accepted")
		return
	}
	identity, err := h.store.GetIdentityByUsername(username)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	if err := h.prompts().ReportCardError(caller, identity, cardErrorRequestFromProto(&d)); err != nil {
		var ce *cardActionError
		if errors.As(err, &ce) && ce.Body != nil {
			sendReply(sendCh, ref, false, ce.Body)
			return
		}
		sendError(sendCh, ref, err.Error())
		return
	}
	sendReply(sendCh, ref, true, &sharkfinv1.ReportCardErrorResponse{})
}

// --- MCP card_errors ---

func newCardErrorsTool() mcp.Tool {
	return mcp.NewTool("card_errors",
		mcp.WithDescription("Read the errors people's apps reported for a card you sent (only you, and who held your reply handle when you sent it, may). Each is a message in the A2UI spec's `error` shape: the renderer's own code from the spec's list, the surface and, only when the renderer names them and they exist in that revision, the component and path (for a failing expression, EXPRESSION_ERROR, it names the component when it is certain which one failed; a report without one says that something failed, but not where). A report holds no name, count or time, and not the error's text. It comes from a person's app and is no proof: it wakes nobody, so look when you want to know whether the card draws. Fix it with update_card."),
		mcp.WithNumber("message_id", mcp.Description("Global message ID of the card (or pass channel + seq)")),
		mcp.WithString("channel", mcp.Description("Channel name or UUID (with seq)")),
		mcp.WithNumber("seq", mcp.Description("Per-channel seq of the card message, the N in #channel#N (with channel)")),
		mcp.WithNumber("revision", mcp.Description("Revision to read (default: the latest)")),
	)
}

func (s *SharkfinMCP) handleCardErrors(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	msgID, errRes := s.reactionMessageID(req)
	if errRes != nil {
		return errRes, nil
	}
	identity, err := s.store.GetIdentityByUsername(usernameFromCtx(ctx))
	if err != nil {
		return nil, err
	}
	revision := 0
	if p := optionalInt64(req, "revision"); p != nil {
		revision = int(*p)
	}
	res, err := s.prompts().CardErrors(callerFromCtx(ctx), identity, cardErrorRequest{MessageID: msgID}, revision)
	if err != nil {
		if errors.Is(err, domain.ErrCardActionNotFound) {
			return mcp.NewToolResultError("not found, or you may not read it"), nil
		}
		return nil, err
	}
	data, _ := json.Marshal(res)
	return mcp.NewToolResultText(string(data)), nil
}
