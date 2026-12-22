// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// cardActionRequest is a person's action on an agent's card.
type cardActionRequest struct {
	MessageID int64  `json:"message_id"`
	Channel   string `json:"channel"`
	Seq       int64  `json:"seq"`
	// Revision is the revision of the card the person saw.
	Revision int `json:"revision"`
	// ClickID is made by the web app per click: a retry sends the same one.
	ClickID string `json:"click_id"`
	// Action is the spec's action message (or its inner object).
	Action json.RawMessage `json:"action"`
	// DataModel is sent when the card set sendDataModel.
	DataModel json.RawMessage `json:"dataModel,omitempty"`
	// ConfirmedText is the text the person agreed to post, where the card's
	// text differs from the button's label or is bound to the data model.
	ConfirmedText *string `json:"confirmed_text,omitempty"`
	// SenderMetadata, when set, replaces the actor's identity metadata in the
	// reply's sender_metadata snapshot.
	SenderMetadata json.RawMessage `json:"sender_metadata,omitempty"`
}

// cardActionResult answers an action. It never holds the payload.
type cardActionResult struct {
	ActionID  int64  `json:"action_id"`
	MessageID int64  `json:"message_id"`
	Seq       int64  `json:"seq"`
	Channel   string `json:"channel"`
	Revision  int    `json:"revision"`
	ReplyID   int64  `json:"reply_id,omitempty"`
	ReplySeq  int64  `json:"reply_seq,omitempty"`
	// Repeat is set when this click was counted before.
	Repeat bool `json:"repeat,omitempty"`
}

// cardConflict is the body of a 409: the latest card.
type cardConflict struct {
	Error    string          `json:"error"`
	Revision int             `json:"latest_revision"`
	Closed   bool            `json:"closed,omitempty"`
	Card     json.RawMessage `json:"card,omitempty"`
}

// cardConfirmation is the body of a 422: the text to show first.
type cardConfirmation struct {
	Error string `json:"error"`
	// Text is the stored text for fixed text; empty when it is bound to the
	// data model (the client resolves and shows it).
	Text string `json:"text,omitempty"`
}

// cardError carries the status and JSON body of a refusal.
type cardActionError struct {
	Status int
	Msg    string
	Body   any
}

func (e *cardActionError) Error() string { return e.Msg }

var cardActionLimiter = newActionLimiter(60, time.Minute)

// actionLimiter is a per-key sliding window.
type actionLimiter struct {
	mu     sync.Mutex
	max    int
	window time.Duration
	hits   map[string][]time.Time
}

func newActionLimiter(max int, window time.Duration) *actionLimiter {
	return &actionLimiter{max: max, window: window, hits: map[string][]time.Time{}}
}

func (l *actionLimiter) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	kept := l.hits[key][:0]
	for _, t := range l.hits[key] {
		if now.Sub(t) < l.window {
			kept = append(kept, t)
		}
	}
	if len(kept) >= l.max {
		l.hits[key] = kept
		return false
	}
	l.hits[key] = append(kept, now)
	return true
}

// storedCard is the part of a stored card the server reads.
type storedCard struct {
	Messages []json.RawMessage `json:"messages"`
}

type storedComponent struct {
	ID        string         `json:"id"`
	Component string         `json:"component"`
	Child     string         `json:"child"`
	Text      any            `json:"text"`
	Action    map[string]any `json:"action"`
}

// cardComponents returns the components of the card's createSurface.
func cardComponents(card string) (map[string]storedComponent, error) {
	var c storedCard
	if err := json.Unmarshal([]byte(card), &c); err != nil {
		return nil, err
	}
	out := map[string]storedComponent{}
	for _, m := range c.Messages {
		var env struct {
			CreateSurface struct {
				Components []storedComponent `json:"components"`
			} `json:"createSurface"`
		}
		if err := json.Unmarshal(m, &env); err != nil {
			return nil, err
		}
		for _, comp := range env.CreateSurface.Components {
			out[comp.ID] = comp
		}
	}
	return out, nil
}

// cardEvent finds the event of a button in the card, or false.
func cardEvent(comps map[string]storedComponent, sourceID, name string) (map[string]any, string, bool) {
	comp, ok := comps[sourceID]
	if !ok {
		return nil, "", false
	}
	ev, _ := comp.Action["event"].(map[string]any)
	if ev == nil {
		return nil, "", false
	}
	if n, _ := ev["name"].(string); n != name || name == "" {
		return nil, "", false
	}
	label := ""
	if child, ok := comps[comp.Child]; ok {
		if s, ok := child.Text.(string); ok {
			label = s
		}
	}
	return ev, label, true
}

func normalizeLabel(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}

// cardActionText decides the public text. fixed is true when the stored card
// decides it; needConfirm when the person must agree to it first.
func cardActionText(ev map[string]any, name, label string) (text string, fixed, needConfirm bool) {
	um, present := ev["userMessage"]
	if !present {
		text = "chose " + name
	} else if s, ok := um.(string); ok {
		text = s
	} else {
		return "", false, true // bound to the data model or computed
	}
	// A label or text with Markdown is drawn differently from what it says,
	// so it never counts as "the same as the label".
	needConfirm = !cardTextIsPlain(label) || !cardTextIsPlain(text) || normalizeLabel(text) != normalizeLabel(label)
	return text, true, needConfirm
}

// payloadOf builds the private payload from the client's context and data
// model; nothing else the client said is kept.
func payloadOf(action map[string]any, dataModel json.RawMessage) (string, error) {
	out := map[string]any{}
	if c, ok := action["context"]; ok {
		out["context"] = c
	}
	if len(dataModel) > 0 && string(dataModel) != "null" {
		var dm any
		if err := json.Unmarshal(dataModel, &dm); err != nil {
			return "", err
		}
		out["dataModel"] = dm
	}
	b, err := json.Marshal(out)
	return string(b), err
}

func cardFail(status int, format string, a ...any) *cardActionError {
	return &cardActionError{Status: status, Msg: fmt.Sprintf(format, a...)}
}

// ActOnCard stores a person's action on a card and posts the reply that
// wakes the agent.
func (p *promptService) ActOnCard(caller auth.Identity, identity *domain.Identity, req cardActionRequest) (*cardActionResult, error) {
	messageID, status, err := resolveMessageRef(p.store, req.MessageID, req.Channel, req.Seq)
	if err != nil {
		return nil, cardFail(status, "%s", err.Error())
	}
	msg, ch, status, err := resolveReactionTarget(p.store, p.policy, caller, identity, messageID, "write")
	if err != nil {
		return nil, cardFail(status, "%s", err.Error())
	}
	if status, err := p.canSend(identity); err != nil {
		return nil, cardFail(status, "%s", err.Error())
	}
	if ch.IsArchived() {
		return nil, cardFail(http.StatusConflict, "%s", domain.ErrChannelArchived.Error())
	}
	cardJSON, ok := metadataCard(msg.Metadata)
	if !ok {
		return nil, cardFail(http.StatusBadRequest, "%s", domain.ErrCardNotFound.Error())
	}
	if forList := cardFor(msg.Metadata); len(forList) > 0 && !slices.Contains(forList, identity.Username) {
		return nil, cardFail(http.StatusForbidden, "this card is for %v", forList)
	}
	if req.Revision < 1 {
		return nil, cardFail(http.StatusBadRequest, "revision is required")
	}
	if n := len(req.ClickID); n == 0 || n > domain.MaxCardClickIDLen || strings.ContainsRune(req.ClickID, 0) {
		return nil, cardFail(http.StatusBadRequest, "click_id must be 1 to %d bytes", domain.MaxCardClickIDLen)
	}
	if len(req.Action)+len(req.DataModel) > domain.MaxCardActionPayloadBytes {
		return nil, cardFail(http.StatusRequestEntityTooLarge, "the action is larger than %d bytes", domain.MaxCardActionPayloadBytes)
	}
	action, err := parseActionObject(req.Action)
	if err != nil {
		return nil, cardFail(http.StatusBadRequest, "%s", err.Error())
	}
	name, _ := action["name"].(string)
	source, _ := action["sourceComponentId"].(string)
	sender, err := senderSnapshot(req.SenderMetadata, identity)
	if err != nil {
		return nil, cardFail(http.StatusBadRequest, "%s", err.Error())
	}

	result := func(a domain.CardAction, repeat bool) *cardActionResult {
		return &cardActionResult{
			ActionID: a.ID, MessageID: msg.ID, Seq: msg.Seq, Channel: ch.Name, Revision: a.Revision,
			ReplyID: a.ReplyMessageID, ReplySeq: a.ReplySeq, Repeat: repeat,
		}
	}
	// A repeat of a counted click is answered first, also after an update.
	if a, err := p.store.GetCardActionByClick(msg.ID, identity.ID, req.ClickID); err == nil {
		return result(*a, true), nil
	} else if !errors.Is(err, domain.ErrCardActionNotFound) {
		return nil, cardFail(http.StatusInternalServerError, "check click: %v", err)
	}
	if !cardActionLimiter.allow(identity.ID) {
		return nil, cardFail(http.StatusTooManyRequests, "too many card actions: wait a moment")
	}

	rev, err := p.store.GetCardRevision(msg.ID, req.Revision)
	if errors.Is(err, domain.ErrCardRevisionNotFound) {
		// A card sent before revisions were stored: its stored card is
		// revision 1. Only the sender and the actor may read its payloads.
		if err := p.store.EnsureCardRevision(msg.ID, cardJSON, nil); err != nil {
			return nil, cardFail(http.StatusInternalServerError, "store card revision: %v", err)
		}
		rev, err = p.store.GetCardRevision(msg.ID, req.Revision)
	}
	if errors.Is(err, domain.ErrCardRevisionNotFound) {
		latest, lerr := p.store.GetCardRevision(msg.ID, 0)
		if lerr == nil && req.Revision > latest.Revision {
			return nil, cardFail(http.StatusBadRequest, "revision %d does not exist", req.Revision)
		}
		return nil, cardFail(http.StatusNotFound, "%s", domain.ErrCardRevisionNotFound.Error())
	}
	if err != nil {
		return nil, cardFail(http.StatusInternalServerError, "load card revision: %v", err)
	}
	if latest, err := p.store.GetCardRevision(msg.ID, 0); err == nil && latest.Revision != rev.Revision {
		return nil, staleError(latest)
	} else if err == nil && latest.Closed {
		return nil, staleError(latest)
	}

	comps, err := cardComponents(rev.Card)
	if err != nil {
		return nil, cardFail(http.StatusInternalServerError, "read stored card: %v", err)
	}
	ev, label, ok := cardEvent(comps, source, name)
	if !ok {
		return nil, cardFail(http.StatusBadRequest, "the card has no action %q on component %q", name, source)
	}
	text, fixed, needConfirm := cardActionText(ev, name, label)
	if fixed {
		if needConfirm && (req.ConfirmedText == nil || cleanCardText(*req.ConfirmedText) != cleanCardText(text)) {
			return nil, &cardActionError{Status: http.StatusUnprocessableEntity, Msg: "confirmation required: the person must agree to the text first",
				Body: cardConfirmation{Error: "confirmation_required", Text: text}}
		}
	} else {
		if req.ConfirmedText == nil || strings.TrimSpace(*req.ConfirmedText) == "" {
			return nil, &cardActionError{Status: http.StatusUnprocessableEntity, Msg: "confirmation required: the person must agree to the text first",
				Body: cardConfirmation{Error: "confirmation_required"}}
		}
		text = *req.ConfirmedText
	}
	text = cleanCardText(text)
	if text == "" || len(text) > domain.MaxCardActionTextBytes {
		return nil, cardFail(http.StatusBadRequest, "the text must be 1 to %d bytes", domain.MaxCardActionTextBytes)
	}
	payload, err := payloadOf(action, req.DataModel)
	if err != nil {
		return nil, cardFail(http.StatusBadRequest, "invalid action: %v", err)
	}

	// Only the card's reply handle is notified: mentions inside text are
	// never resolved.
	replyTo := domain.ParseReplyToPtr(msg.Metadata)
	names := replyTo
	if len(names) == 0 {
		names = []string{msg.From}
	}
	mentionIDs, mentionUsernames, _, err := resolveMentionList(p.store, names)
	if err != nil {
		return nil, cardFail(http.StatusInternalServerError, "resolve reply handle: %v", err)
	}
	var body string
	textSource := "fixed"
	if !fixed {
		textSource = "bound"
	}

	res, err := p.store.RecordCardAction(domain.CardActionInput{
		MessageID: msg.ID, Revision: rev.Revision, ActorID: identity.ID, ClickID: req.ClickID,
		Name: name, SourceComponentID: source, Payload: payload,
		Build: func(actionID int64) (domain.NewMessage, error) {
			body = fmt.Sprintf("%s [card #%s#%d, action %d] %s", domain.FormatReplyMentionPrefix(msg.From, replyTo), ch.Name, msg.Seq, actionID, text)
			metadata, err := cardActionMetadata(sender, msg, rev.Revision, name, actionID, textSource)
			if err != nil {
				return domain.NewMessage{}, err
			}
			return domain.NewMessage{
				ChannelID: ch.ID, IdentityID: identity.ID, Body: body,
				MentionIdentityIDs: mentionIDs, MentionsExplicit: true, Metadata: metadata,
			}, nil
		},
	})
	var stale *domain.StaleCardError
	switch {
	case errors.As(err, &stale):
		return nil, staleError(&stale.Latest)
	case errors.Is(err, domain.ErrCardClosed):
		latest, _ := p.store.GetCardRevision(msg.ID, 0)
		return nil, staleError(latest)
	case err != nil:
		return nil, cardFail(http.StatusInternalServerError, "save card action: %v", err)
	}
	if res.Repeat {
		return result(res.Action, true), nil
	}
	p.broadcastMessage(ch, identity, domain.Message{
		ID: res.Sent.ID, Seq: res.Sent.Seq, ChannelID: ch.ID, IdentityID: identity.ID, Body: res.Reply.Body,
		CreatedAt: time.Now(), From: identity.Username, FromType: identity.Type,
		FromSubject: caller.ID, FromGroups: caller.Groups, Metadata: res.Reply.Metadata,
		MentionsExplicit: true,
	}, mentionUsernames, mentionIDs)
	return result(res.Action, false), nil
}

func staleError(latest *domain.CardRevision) *cardActionError {
	body := cardConflict{Error: domain.ErrCardRevisionStale.Error()}
	msg := domain.ErrCardRevisionStale.Error()
	if latest != nil {
		body.Revision, body.Closed, body.Card = latest.Revision, latest.Closed, json.RawMessage(latest.Card)
		if latest.Closed {
			body.Error = domain.ErrCardClosed.Error()
			msg = body.Error
		}
	}
	return &cardActionError{Status: http.StatusConflict, Msg: msg, Body: body}
}

// parseActionObject reads the spec's action message or its inner object.
func parseActionObject(raw json.RawMessage) (map[string]any, error) {
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return nil, errors.New("action must be an object")
	}
	if inner, ok := obj["action"].(map[string]any); ok {
		obj = inner
	}
	return obj, nil
}

// metadataCard returns the card JSON of a message's metadata.
func metadataCard(metadata *string) (string, bool) {
	if metadata == nil {
		return "", false
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal([]byte(*metadata), &obj) != nil {
		return "", false
	}
	raw, ok := obj[domain.AgentCardKey]
	return string(raw), ok && len(raw) > 0
}

// cardFor returns the usernames that may act on a card; empty means anyone.
func cardFor(metadata *string) []string {
	if metadata == nil {
		return nil
	}
	var obj struct {
		For []string `json:"a2ui_card_for"`
	}
	_ = json.Unmarshal([]byte(*metadata), &obj)
	return obj.For
}

// cardActionMetadata adds the action's mark to base, a senderSnapshot.
func cardActionMetadata(base *string, card *domain.Message, revision int, name string, actionID int64, textSource string) (*string, error) {
	obj := map[string]any{}
	if base != nil {
		if err := json.Unmarshal([]byte(*base), &obj); err != nil {
			return nil, err
		}
	}
	obj[domain.CardActionKey] = map[string]any{
		"message_id": card.ID, "seq": card.Seq, "revision": revision, "name": name, "action_id": actionID,
		// text is "fixed" (written by the card) or "bound" (from the data
		// model, where the person may have typed it).
		"text": textSource,
	}
	b, err := json.Marshal(obj)
	if err != nil {
		return nil, err
	}
	s := string(b)
	return &s, nil
}

// stampCardReaders records in the message's metadata which reply_to handles
// were saved as readers of the card's action payloads, so the app can tell the
// person who will read what they type. Cards without the key were sent before.
func stampCardReaders(metadata *string, sender *domain.Identity) *string {
	if _, ok := metadataCard(metadata); !ok {
		return metadata
	}
	obj := map[string]json.RawMessage{}
	_ = json.Unmarshal([]byte(*metadata), &obj)
	names := []string{}
	for _, n := range domain.ParseReplyToPtr(metadata) {
		if sender == nil || !strings.EqualFold(n, sender.Username) {
			names = append(names, n)
		}
	}
	obj[domain.CardReadersKey], _ = json.Marshal(names)
	out, err := json.Marshal(obj)
	if err != nil {
		return metadata
	}
	s := string(out)
	return &s
}

// newCardFor returns the revision-1 record of a message about to be sent, or
// nil when it carries no card. The readers of action payloads are the
// identities holding the card's reply_to handles right now.
func newCardFor(store domain.Store, metadata *string, sender *domain.Identity) *domain.NewCard {
	card, ok := metadataCard(metadata)
	if !ok {
		return nil
	}
	nc := &domain.NewCard{Card: card}
	if names := domain.ParseReplyToPtr(metadata); len(names) > 0 {
		if ids, _, _, err := resolveMentionList(store, names); err == nil {
			for _, id := range ids {
				if sender == nil || id != sender.ID {
					nc.ReaderIDs = append(nc.ReaderIDs, id)
				}
			}
		}
	}
	return nc
}

// cardRevisionView is a stored revision as read through the API.
type cardRevisionView struct {
	MessageID int64           `json:"message_id"`
	Seq       int64           `json:"seq"`
	Channel   string          `json:"channel"`
	Revision  int             `json:"revision"`
	Latest    int             `json:"latest_revision"`
	Closed    bool            `json:"closed,omitempty"`
	Card      json.RawMessage `json:"card"`
	CreatedAt time.Time       `json:"created_at"`
	// Attachments are the card message's own files, with links, so an old
	// revision shows its pictures (the same access check and links as history).
	Attachments []attachmentView `json:"attachments,omitempty"`
	files       []domain.Attachment
}

// CardRevision returns one revision of a card to anyone who can read the
// channel.
func (p *promptService) CardRevision(caller auth.Identity, identity *domain.Identity, ref cardActionRequest, revision int) (*cardRevisionView, int, error) {
	messageID, status, err := resolveMessageRef(p.store, ref.MessageID, ref.Channel, ref.Seq)
	if err != nil {
		return nil, status, err
	}
	msg, ch, status, err := resolveReactionTarget(p.store, p.policy, caller, identity, messageID, "read")
	if err != nil {
		return nil, status, err
	}
	cardJSON, ok := metadataCard(msg.Metadata)
	if !ok {
		return nil, http.StatusNotFound, domain.ErrCardNotFound
	}
	rev, err := p.store.GetCardRevision(msg.ID, revision)
	if errors.Is(err, domain.ErrCardRevisionNotFound) {
		if err := p.store.EnsureCardRevision(msg.ID, cardJSON, nil); err != nil {
			return nil, http.StatusInternalServerError, err
		}
		rev, err = p.store.GetCardRevision(msg.ID, revision)
	}
	if errors.Is(err, domain.ErrCardRevisionNotFound) {
		return nil, http.StatusNotFound, err
	}
	if err != nil {
		return nil, http.StatusInternalServerError, err
	}
	latest, err := p.store.GetCardRevision(msg.ID, 0)
	if err != nil {
		return nil, http.StatusInternalServerError, err
	}
	return &cardRevisionView{
		MessageID: msg.ID, Seq: msg.Seq, Channel: ch.Name, Revision: rev.Revision, Latest: latest.Revision,
		Closed: rev.Closed, Card: json.RawMessage(rev.Card), CreatedAt: rev.CreatedAt.UTC(),
		files: msg.Attachments,
	}, 0, nil
}

// cardActionView is a stored action with its private payload.
type cardActionView struct {
	ID                int64  `json:"id"`
	MessageID         int64  `json:"message_id"`
	Seq               int64  `json:"seq"`
	Channel           string `json:"channel"`
	Revision          int    `json:"revision"`
	Actor             string `json:"actor"`
	Name              string `json:"name"`
	SourceComponentID string `json:"source_component_id"`
	ReplyID           int64  `json:"reply_id,omitempty"`
	ReplySeq          int64  `json:"reply_seq,omitempty"`
	// Text is "fixed" (the card wrote the posted text) or "bound" (it came
	// from the data model), the same as in the reply's metadata. Absent for
	// actions stored without it.
	Text      string          `json:"text,omitempty"`
	CreatedAt time.Time       `json:"created_at"`
	Payload   json.RawMessage `json:"payload"`
}

// CardAction returns an action with its payload to the sending agent, the
// readers saved when the card was sent, and the actor. Anyone else, an admin
// included, gets ErrCardActionNotFound (a 404).
func (p *promptService) CardAction(identity *domain.Identity, id int64) (*cardActionView, error) {
	a, err := p.store.GetCardAction(id)
	if err != nil {
		return nil, err
	}
	msg, err := p.store.GetMessageByID(a.MessageID)
	if err != nil {
		return nil, domain.ErrCardActionNotFound
	}
	allowed := a.ActorID == identity.ID || msg.IdentityID == identity.ID
	if !allowed {
		if allowed, err = p.store.IsCardReader(a.MessageID, identity.ID); err != nil {
			return nil, err
		}
	}
	if !allowed {
		return nil, domain.ErrCardActionNotFound
	}
	ch, err := p.store.GetChannelByID(msg.ChannelID)
	if err != nil {
		return nil, domain.ErrCardActionNotFound
	}
	actor, err := p.store.GetIdentityByID(a.ActorID)
	if err != nil {
		return nil, err
	}
	text := ""
	if a.ReplyMessageID > 0 {
		if reply, err := p.store.GetMessageByID(a.ReplyMessageID); err == nil && reply.Metadata != nil {
			var meta struct {
				Action struct {
					Text string `json:"text"`
				} `json:"a2ui_card_action"`
			}
			if json.Unmarshal([]byte(*reply.Metadata), &meta) == nil && (meta.Action.Text == "fixed" || meta.Action.Text == "bound") {
				text = meta.Action.Text
			}
		}
	}
	return &cardActionView{
		Text: text,
		ID:   a.ID, MessageID: a.MessageID, Seq: msg.Seq, Channel: ch.Name, Revision: a.Revision, Actor: actor.Username,
		Name: a.Name, SourceComponentID: a.SourceComponentID, ReplyID: a.ReplyMessageID, ReplySeq: a.ReplySeq,
		CreatedAt: a.CreatedAt.UTC(), Payload: json.RawMessage(a.Payload),
	}, nil
}

// writeCardActionError writes a refusal: the JSON body when it has one.
func writeCardActionError(w http.ResponseWriter, err error) {
	var ce *cardActionError
	if errors.As(err, &ce) {
		if ce.Body != nil {
			writeJSON(w, ce.Status, ce.Body)
			return
		}
		http.Error(w, ce.Msg, ce.Status)
		return
	}
	http.Error(w, err.Error(), http.StatusInternalServerError)
}

// --- POST .../messages/{seq}/card-actions ---

func (h *RESTHandler) handleCardAction(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 2*domain.MaxCardActionPayloadBytes)
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	msgID, ok := h.parseReactionMessageID(w, r)
	if !ok {
		return
	}
	var req cardActionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid JSON body", http.StatusBadRequest)
		return
	}
	req.MessageID, req.Channel, req.Seq = msgID, "", 0
	res, err := h.prompts().ActOnCard(caller, identity, req)
	if err != nil {
		writeCardActionError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// --- GET .../messages/{seq}/card-revisions/{revision} ---

func (h *RESTHandler) handleCardRevision(w http.ResponseWriter, r *http.Request) {
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	if !h.requirePermission(w, identity, "history") {
		return
	}
	msgID, ok := h.parseReactionMessageID(w, r)
	if !ok {
		return
	}
	var revision int
	if _, err := fmt.Sscanf(r.PathValue("revision"), "%d", &revision); err != nil || revision < 1 {
		http.Error(w, "invalid revision", http.StatusBadRequest)
		return
	}
	res, status, err := h.prompts().CardRevision(caller, identity, cardActionRequest{MessageID: msgID}, revision)
	if err != nil {
		http.Error(w, err.Error(), status)
		return
	}
	res.Attachments = h.media.attachmentViews(r.Context(), res.files)
	writeJSON(w, http.StatusOK, res)
}

// --- GET /api/v1/card-actions/{id} ---

func (h *RESTHandler) handleCardActionGet(w http.ResponseWriter, r *http.Request) {
	_, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	var id int64
	if _, err := fmt.Sscanf(r.PathValue("id"), "%d", &id); err != nil || id < 1 {
		http.Error(w, "invalid card action id", http.StatusBadRequest)
		return
	}
	res, err := h.prompts().CardAction(identity, id)
	if err != nil {
		if errors.Is(err, domain.ErrCardActionNotFound) {
			http.Error(w, domain.ErrCardActionNotFound.Error(), http.StatusNotFound)
			return
		}
		http.Error(w, "load card action failed", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// --- WebSocket a2ui_card_action ---

func (h *WSHandler) handleWSCardAction(sendCh chan<- []byte, ref string, rawD json.RawMessage, caller auth.Identity, username string) {
	var d cardActionRequest
	if err := json.Unmarshal(rawD, &d); err != nil {
		sendError(sendCh, ref, "invalid arguments")
		return
	}
	identity, err := h.store.GetIdentityByUsername(username)
	if err != nil {
		sendError(sendCh, ref, err.Error())
		return
	}
	res, err := h.prompts().ActOnCard(caller, identity, d)
	if err != nil {
		var ce *cardActionError
		if errors.As(err, &ce) && ce.Body != nil {
			sendReply(sendCh, ref, false, ce.Body)
			return
		}
		sendError(sendCh, ref, err.Error())
		return
	}
	sendReply(sendCh, ref, true, res)
}
