// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"

	"github.com/charmbracelet/log"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

// promptService asks questions in chat and records their answers. WS, REST
// and MCP share it so the rules are the same everywhere.
type promptService struct {
	store        domain.Store
	hub          *Hub
	bus          domain.EventBus
	policy       *policy.Reloader
	mediaEnabled bool
}

// askRequest is a question to post.
type askRequest struct {
	Channel  string
	Question string
	Options  []domain.PromptOption
	Multi    bool
	// Checklist posts a stateful checklist card (items ticked one by one);
	// it excludes Multi.
	Checklist     bool
	Other         bool
	For           []string
	AttachmentIDs []string
	// Media is an attachment shown above the options (e.g. a cut to review).
	Media string
	// OtherLabel names the free text answer (default "Other").
	OtherLabel string
	// SenderMetadata, when set, replaces the asker's identity metadata in
	// the question's sender_metadata snapshot (per-process model/harness).
	SenderMetadata json.RawMessage
	// ReplyTo names who the answers mention instead of the asker (users,
	// mention groups or project handles).
	ReplyTo []string
	// Header and Steps make the question a decision card.
	Header *domain.PromptHeader
	Steps  []domain.PromptStep
}

// answerRequest is an answer to a question.
type answerRequest struct {
	MessageID int64
	Channel   string
	Seq       int64
	Choices   []string
	OtherText *string
	// Note goes with the chosen option; it is never the free text answer.
	Note string
	// SenderMetadata, when set, replaces the responder's identity metadata
	// in the answer message's sender_metadata snapshot.
	SenderMetadata json.RawMessage
}

const permSendMessage = "send_message"

func (p *promptService) canSend(identity *domain.Identity) (int, error) {
	ok, err := authorizer{p.store, p.policy}.Has(identity.Username, permSendMessage)
	if err != nil {
		return http.StatusInternalServerError, fmt.Errorf("check permission: %w", err)
	}
	if !ok {
		return http.StatusForbidden, errors.New("permission denied: " + permSendMessage)
	}
	return 0, nil
}

// Ask posts a question as identity.
func (p *promptService) Ask(caller auth.Identity, identity *domain.Identity, req askRequest) (*sharkfinv1.AskQuestionResponse, int, error) {
	switch identity.Type {
	case domain.IdentityTypeUser, domain.IdentityTypeAgent, domain.IdentityTypeService:
	default:
		return nil, http.StatusForbidden, errors.New("only people, agents and services can ask questions")
	}
	if status, err := p.canSend(identity); err != nil {
		return nil, status, err
	}
	if err := validateAttachmentIDs(req.AttachmentIDs); err != nil {
		return nil, http.StatusBadRequest, err
	}
	if len(req.AttachmentIDs) > 0 && !p.mediaEnabled {
		return nil, http.StatusServiceUnavailable, errors.New("media uploads are disabled")
	}
	ch, err := p.store.GetChannelByRef(req.Channel)
	if err != nil {
		return nil, http.StatusNotFound, domain.ErrChannelNotFound
	}
	if !checkPolicyChannelAccess(p.policy, caller, ch.UUID, ch.Name, ch.Access(), "write") {
		return nil, http.StatusForbidden, errors.New("permission denied by policy: write " + ch.Name)
	}
	if ch.IsArchived() {
		return nil, http.StatusConflict, domain.ErrChannelArchived
	}
	if status, err := requireWriteMembership(p.store, p.policy, caller, ch, identity.ID); err != nil {
		return nil, status, err
	}

	if req.Checklist && req.Multi {
		return nil, http.StatusBadRequest, fmt.Errorf("%w: checklist and multi are mutually exclusive", domain.ErrInvalidPrompt)
	}
	kind, mode := domain.PromptKindQuestion, domain.PromptModeSingle
	switch {
	case req.Checklist:
		kind, mode = domain.PromptKindChecklist, domain.PromptModeChecklist
	case req.Multi:
		mode = domain.PromptModeMulti
	}
	prompt, err := domain.NormalizePrompt(domain.Prompt{
		Kind: kind, Mode: mode, Question: req.Question, Options: req.Options, For: req.For, Other: req.Other,
		Media: req.Media, OtherLabel: req.OtherLabel, Header: req.Header, Steps: req.Steps,
	}, req.AttachmentIDs)
	if err != nil {
		return nil, http.StatusBadRequest, err
	}
	// A refusal comes before the check for unknown names, so that it doesn't tell
	// which names exist.
	if err := checkCardTargets(p.store, p.policy.Current(), callerPerson(caller), prompt.For); err != nil {
		return nil, http.StatusForbidden, err
	}
	for _, u := range prompt.For {
		if _, err := p.store.GetIdentityByUsername(u); err != nil {
			return nil, http.StatusBadRequest, fmt.Errorf("%w: unknown user %q in for", domain.ErrInvalidPrompt, u)
		}
	}

	body := domain.PromptBody(prompt)
	base, err := senderSnapshot(req.SenderMetadata, identity)
	if err != nil {
		return nil, http.StatusBadRequest, err
	}
	if base, err = domain.ApplyReplyToForSender(p.store, base, req.ReplyTo, identity, ch, func(e error) { log.Error("reply_to handle lookup", "err", e) }); err != nil {
		return nil, http.StatusBadRequest, err
	}
	view, err := newDirectoryView(p.store, p.policy, caller, identity.ID)
	if err != nil {
		return nil, http.StatusInternalServerError, err
	}
	if base, err = (&handleService{store: p.store}).limitReplyTo(view, base); err != nil {
		return nil, http.StatusInternalServerError, err
	}
	metaStr, err := domain.PromptMetadata(base, prompt)
	if err != nil {
		return nil, http.StatusInternalServerError, err
	}
	metadata := &metaStr

	mentionIDs, mentionUsernames := resolveMentionsFor(p.store, view.allowing(prompt.For...), ch.ID, identity.ID, body)
	sent, err := p.store.SendMessageOnce(domain.NewMessage{
		ChannelID:          ch.ID,
		IdentityID:         identity.ID,
		Body:               body,
		MentionIdentityIDs: mentionIDs,
		Metadata:           metadata,
		AttachmentIDs:      req.AttachmentIDs,
	})
	if err != nil {
		if errors.Is(err, domain.ErrAttachmentUnavailable) {
			return nil, http.StatusBadRequest, err
		}
		return nil, http.StatusInternalServerError, fmt.Errorf("send question: %w", err)
	}
	p.broadcastMessage(ch, identity, domain.Message{
		ID:          sent.ID,
		Seq:         sent.Seq,
		ChannelID:   ch.ID,
		IdentityID:  identity.ID,
		Body:        body,
		CreatedAt:   time.Now(),
		From:        identity.Username,
		FromType:    identity.Type,
		FromSubject: caller.ID,
		FromGranted: caller.Granted,
		Metadata:    metadata,
		Attachments: orderedAttachments(p.store, req.AttachmentIDs),
	}, mentionUsernames, mentionIDs)

	return &sharkfinv1.AskQuestionResponse{
		Id: sent.ID, Seq: sent.Seq, Channel: ch.Name, ChannelUuid: ch.UUID, Body: body, Prompt: protoPrompt(prompt),
	}, 0, nil
}

// Answer records identity's answer to a question and posts the answer
// message, which mentions the asker.
func (p *promptService) Answer(caller auth.Identity, identity *domain.Identity, req answerRequest) (*sharkfinv1.AnswerQuestionResponse, int, error) {
	messageID, status, err := resolveMessageRef(p.store, req.MessageID, req.Channel, req.Seq)
	if err != nil {
		return nil, status, err
	}
	msg, ch, status, err := resolveReactionTarget(p.store, p.policy, caller, identity, messageID, "write")
	if err != nil {
		return nil, status, err
	}
	if status, err := p.canSend(identity); err != nil {
		return nil, status, err
	}
	if ch.IsArchived() {
		return nil, http.StatusConflict, domain.ErrChannelArchived
	}
	prompt, ok := domain.ParsePrompt(msg.Metadata)
	if !ok {
		return nil, http.StatusBadRequest, domain.ErrNotAPrompt
	}
	if status, err := p.mayRespond(msg.ID, prompt, identity); err != nil {
		return nil, status, err
	}
	if len(msg.PromptResponses) > 0 {
		return nil, http.StatusConflict, domain.ErrPromptAnswered
	}
	sender, err := senderSnapshot(req.SenderMetadata, identity)
	if err != nil {
		return nil, http.StatusBadRequest, err
	}
	if prompt.IsChecklist() {
		// A note on an open checklist: posted, but the checklist stays open.
		return p.noteOnChecklist(caller, identity, msg, ch, prompt, req, sender)
	}
	choices, other, err := domain.ValidateAnswer(prompt, req.Choices, req.OtherText)
	if err != nil {
		return nil, http.StatusBadRequest, err
	}
	note, err := domain.ValidateAnswerNote(prompt, choices, req.Note)
	if err != nil {
		return nil, http.StatusBadRequest, err
	}

	summary := domain.WithNote(prompt, choices, domain.AnswerSummary(prompt, choices, other), strings.ReplaceAll(note, "\n", " "))
	body := domain.AnswerBody(domain.FormatReplyMentionPrefix(msg.From, domain.ParseReplyToPtr(msg.Metadata)), ch.Name, msg.Seq, domain.WithNote(prompt, choices, domain.AnswerText(prompt, choices, other), note))
	metadata, err := answerMetadata(sender, msg, choices, other, note)
	if err != nil {
		return nil, http.StatusInternalServerError, err
	}
	view, err := newDirectoryView(p.store, p.policy, caller, identity.ID)
	if err != nil {
		return nil, http.StatusInternalServerError, err
	}
	mentionIDs, mentionUsernames := resolveMentionsFor(p.store, view.allowing(replyNames(msg)...), ch.ID, identity.ID, body)
	resp, sent, err := p.store.AnswerPrompt(domain.NewPromptAnswer{
		MessageID:           msg.ID,
		Kind:                prompt.Kind,
		ResponderIdentityID: identity.ID,
		Choices:             choices,
		OtherText:           other,
		Note:                note,
	}, domain.NewMessage{
		ChannelID:          ch.ID,
		IdentityID:         identity.ID,
		Body:               body,
		MentionIdentityIDs: mentionIDs,
		Metadata:           metadata,
	})
	if err != nil {
		if errors.Is(err, domain.ErrPromptAnswered) {
			return nil, http.StatusConflict, err
		}
		return nil, http.StatusInternalServerError, fmt.Errorf("save answer: %w", err)
	}

	p.broadcastMessage(ch, identity, domain.Message{
		ID:          sent.ID,
		Seq:         sent.Seq,
		ChannelID:   ch.ID,
		IdentityID:  identity.ID,
		Body:        body,
		CreatedAt:   resp.RespondedAt,
		From:        identity.Username,
		FromType:    identity.Type,
		FromSubject: caller.ID,
		FromGranted: caller.Granted,
		Metadata:    metadata,
	}, mentionUsernames, mentionIDs)
	ev := domain.PromptRespondedEvent{
		ChannelID:     ch.ID,
		ChannelUUID:   ch.UUID,
		ChannelName:   ch.Name,
		ChannelType:   ch.Type,
		ChannelAccess: ch.Access(),
		MessageID:     msg.ID,
		MessageSeq:    msg.Seq,
		Response:      resp,
		Summary:       summary,
		// QuestionIdentityID lets the asker's webhooks hear the answer even
		// when the asker is not a channel member.
		QuestionIdentityID: msg.IdentityID,
		ResponderType:      identity.Type,
	}
	if p.hub != nil {
		p.hub.BroadcastPromptResponse(ev, p.store)
	} else if p.bus != nil {
		p.bus.Publish(domain.Event{Type: domain.EventPromptResponded, Payload: ev})
	}

	return &sharkfinv1.AnswerQuestionResponse{
		MessageId: msg.ID, Seq: msg.Seq, Channel: ch.Name, ChannelUuid: ch.UUID, Summary: summary, Response: protoAnswer(resp),
	}, 0, nil
}

// replyNames are the names a reply to msg starts with.
func replyNames(msg *domain.Message) []string {
	return append(domain.ParseReplyToPtr(msg.Metadata), msg.From)
}

// senderSnapshot returns message metadata holding only sender_metadata: raw,
// a request's own record (validated), or identity's metadata when raw is
// absent or null. Nil when there is neither.
func senderSnapshot(raw json.RawMessage, identity *domain.Identity) (*string, error) {
	var override *string
	if raw = bytes.TrimSpace(raw); len(raw) > 0 && !bytes.Equal(raw, []byte("null")) {
		wrapped, err := json.Marshal(map[string]json.RawMessage{domain.SenderMetadataKey: raw})
		if err != nil {
			return nil, fmt.Errorf("%s: %w: must be a JSON object", domain.SenderMetadataKey, domain.ErrInvalidIdentityMetadata)
		}
		w := string(wrapped)
		override = &w
	}
	return domain.StampSenderMetadata(override, identity.Metadata)
}

// answerMetadata adds the answer to base, a senderSnapshot.
func answerMetadata(base *string, question *domain.Message, choices []string, other *string, note string) (*string, error) {
	obj := map[string]any{}
	if base != nil {
		if err := json.Unmarshal([]byte(*base), &obj); err != nil {
			return nil, err
		}
	}
	answer := map[string]any{"message_id": question.ID, "seq": question.Seq, "choices": choices}
	if other != nil {
		answer["other_text"] = *other
	}
	if note != "" {
		answer["note"] = note
	}
	obj[domain.PromptAnswerKey] = answer
	b, err := json.Marshal(obj)
	if err != nil {
		return nil, err
	}
	s := string(b)
	return &s, nil
}

func (p *promptService) broadcastMessage(ch *domain.Channel, identity *domain.Identity, msg domain.Message, mentionUsernames, mentionIDs []string) {
	if p.hub != nil {
		p.hub.BroadcastMessage(ch.ID, ch.UUID, ch.Name, ch.Type, msg, mentionUsernames, nil, p.store, mentionIDs)
		return
	}
	if p.bus != nil {
		p.bus.Publish(domain.Event{
			Type: domain.EventMessageNew,
			Payload: domain.MessageEvent{
				ChannelUUID:        ch.UUID,
				ChannelName:        ch.Name,
				ChannelType:        ch.Type,
				ChannelAccess:      ch.Access(),
				From:               identity.Username,
				FromType:           identity.Type,
				Body:               msg.Body,
				MessageID:          msg.ID,
				MessageSeq:         msg.Seq,
				SentAt:             msg.CreatedAt,
				Mentions:           mentionUsernames,
				MentionIdentityIDs: mentionIDs,
				MentionsExplicit:   msg.MentionsExplicit,
				FromSubject:        msg.FromSubject,
				FromGranted:        msg.FromGranted,
				Metadata:           msg.Metadata,
				Attachments:        msg.Attachments,
			},
		})
	}
}

// resolveRequest resolves (locks) a question that was acted upon outside
// Sharkfin, e.g. a Flow gate approved in Flow.
type resolveRequest struct {
	MessageID int64
	Channel   string
	Seq       int64
	// Summary is the readable resolution; optional when Choices is set.
	Summary string
	// Withdrawn closes the question without an answer; Summary is then the
	// optional reason, and ResolvedBy defaults to (and must be) the caller.
	Withdrawn bool
	// ResolvedBy is the username shown as the responder.
	ResolvedBy string
	// Silent, when nil or true, posts no chat reply.
	Silent  *bool
	Choices []string
	// Source names the system that resolved the question (e.g. "flow").
	Source string
	// Note came with the choice in the other system.
	Note string
	// Outcome says what the answer led to.
	Outcome *domain.PromptOutcome
}

const maxResolveSourceLen = 64

var resolveSourceRe = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// canResolvePrompt reports whether the caller may resolve questions asked by
// others: stored super admins, prompts.resolvers when a policy is loaded,
// otherwise manage_roles holders.
func (p *promptService) canResolvePrompt(caller auth.Identity, identity *domain.Identity) bool {
	if auth.IsStoredSuperAdmin(p.store, caller, identity.Username) {
		return true
	}
	if pol := p.policy.Current(); pol != nil {
		who := caller.Principal()
		who.Username = identity.Username
		return pol.CanResolvePrompt(who)
	}
	ok, err := authorizer{p.store, p.policy}.Has(identity.Username, "manage_roles")
	return err == nil && ok
}

// Resolve records a resolution of a question made outside Sharkfin on
// behalf of req.ResolvedBy. Only the asker or an authorized resolver may
// resolve; the question's for list does not apply. By default no chat reply
// is posted.
func (p *promptService) Resolve(caller auth.Identity, identity *domain.Identity, req resolveRequest) (*sharkfinv1.ResolveQuestionResponse, int, error) {
	messageID, status, err := resolveMessageRef(p.store, req.MessageID, req.Channel, req.Seq)
	if err != nil {
		return nil, status, err
	}
	msg, ch, status, err := resolveReactionTarget(p.store, p.policy, caller, identity, messageID, "write")
	if err != nil {
		return nil, status, err
	}
	if ch.IsArchived() {
		return nil, http.StatusConflict, domain.ErrChannelArchived
	}
	prompt, ok := domain.ParsePrompt(msg.Metadata)
	if !ok {
		return nil, http.StatusBadRequest, domain.ErrNotAPrompt
	}
	if msg.IdentityID != identity.ID && !p.canResolvePrompt(caller, identity) {
		return nil, http.StatusForbidden, errors.New("permission denied: only the asker or a prompt resolver may resolve this question")
	}
	silent := req.Silent == nil || *req.Silent
	if !silent {
		if status, err := p.canSend(identity); err != nil {
			return nil, status, err
		}
	}

	bad := func(format string, a ...any) (*sharkfinv1.ResolveQuestionResponse, int, error) {
		return nil, http.StatusBadRequest, fmt.Errorf("%w: %s", domain.ErrInvalidAnswer, fmt.Sprintf(format, a...))
	}
	resolvedBy := strings.TrimSpace(req.ResolvedBy)
	if req.Withdrawn {
		switch {
		case resolvedBy != "" && resolvedBy != identity.Username:
			return bad("resolved_by must be yourself when withdrawing")
		case len(req.Choices) > 0:
			return bad("a withdrawn question has no choices")
		case !silent:
			return bad("a withdrawal posts no reply (silent must not be false)")
		}
		resolvedBy = identity.Username
	}
	if resolvedBy == "" {
		return bad("resolved_by is required")
	}
	view, err := newDirectoryView(p.store, p.policy, caller, identity.ID)
	if err != nil {
		return nil, http.StatusInternalServerError, err
	}
	actor, err := p.store.GetIdentityByUsername(resolvedBy)
	if err != nil || (view.limited() && !view.sees(*actor) && !p.canResolvePrompt(caller, identity)) {
		return bad("unknown user %q in resolved_by", resolvedBy)
	}
	summary := strings.TrimSpace(req.Summary)
	if !utf8.ValidString(summary) || len(summary) > domain.MaxPromptOtherLen {
		return bad("summary must be valid UTF-8 of at most %d bytes", domain.MaxPromptOtherLen)
	}
	source := strings.TrimSpace(req.Source)
	if source != "" && (len(source) > maxResolveSourceLen || !resolveSourceRe.MatchString(source)) {
		return bad("source must be at most %d letters, digits, '.', '_' or '-'", maxResolveSourceLen)
	}
	choices := []string{}
	for _, c := range req.Choices {
		o, ok := prompt.Option(c)
		if !ok {
			return bad("unknown option %q", c)
		}
		if slices.Contains(choices, o.ID) {
			return bad("option %q chosen twice", o.ID)
		}
		choices = append(choices, o.ID)
	}
	if prompt.Mode == domain.PromptModeSingle && len(choices) > 1 {
		return bad("this question takes one choice")
	}
	if summary == "" && len(choices) == 0 && !req.Withdrawn {
		return bad("summary is required without choices")
	}
	note, err := domain.ValidateResolveNote(choices, req.Note)
	if err != nil {
		return nil, http.StatusBadRequest, err
	}
	outcome, err := domain.NormalizePromptOutcome(req.Outcome)
	if err != nil {
		return nil, http.StatusBadRequest, err
	}
	if len(msg.PromptResponses) > 0 {
		return nil, http.StatusConflict, domain.ErrPromptAnswered
	}

	var other, reason *string
	switch {
	case req.Withdrawn:
		if summary != "" {
			reason = &summary
		}
	case summary != "":
		other = &summary
	default:
		summary = domain.WithNote(prompt, choices, domain.AnswerSummary(prompt, choices, nil), strings.ReplaceAll(note, "\n", " "))
	}
	answer := domain.NewPromptAnswer{
		MessageID:           msg.ID,
		Kind:                prompt.Kind,
		ResponderIdentityID: actor.ID,
		Choices:             choices,
		OtherText:           other,
		Withdrawn:           req.Withdrawn,
		Reason:              reason,
		Note:                note,
		Outcome:             outcome,
	}

	var reply *domain.NewMessage
	var mentionUsernames, mentionIDs []string
	if !silent {
		body := fmt.Sprintf("%s Resolved #%s#%d by @%s: %s", domain.FormatReplyMentionPrefix(msg.From, domain.ParseReplyToPtr(msg.Metadata)), ch.Name, msg.Seq, actor.Username,
			strings.ReplaceAll(summary, "\n", " "))
		if source != "" {
			body += " (via " + source + ")"
		}
		metadata, err := resolveMetadata(identity, msg, choices, other, note, actor.Username, source)
		if err != nil {
			return nil, http.StatusInternalServerError, err
		}
		mentionIDs, mentionUsernames = resolveMentionsFor(p.store, view.allowing(append(replyNames(msg), actor.Username)...), ch.ID, identity.ID, body)
		reply = &domain.NewMessage{
			ChannelID:          ch.ID,
			IdentityID:         identity.ID,
			Body:               body,
			MentionIdentityIDs: mentionIDs,
			Metadata:           metadata,
		}
	}
	resp, sent, err := p.store.ResolvePrompt(answer, reply)
	if err != nil {
		if errors.Is(err, domain.ErrPromptAnswered) {
			return nil, http.StatusConflict, err
		}
		return nil, http.StatusInternalServerError, fmt.Errorf("save resolution: %w", err)
	}

	if reply != nil && sent != nil {
		p.broadcastMessage(ch, identity, domain.Message{
			ID:          sent.ID,
			Seq:         sent.Seq,
			ChannelID:   ch.ID,
			IdentityID:  identity.ID,
			Body:        reply.Body,
			CreatedAt:   resp.RespondedAt,
			From:        identity.Username,
			FromType:    identity.Type,
			FromSubject: caller.ID,
			FromGranted: caller.Granted,
			Metadata:    reply.Metadata,
		}, mentionUsernames, mentionIDs)
	}
	ev := domain.PromptRespondedEvent{
		ChannelID:          ch.ID,
		ChannelUUID:        ch.UUID,
		ChannelName:        ch.Name,
		ChannelType:        ch.Type,
		ChannelAccess:      ch.Access(),
		MessageID:          msg.ID,
		MessageSeq:         msg.Seq,
		Response:           resp,
		Summary:            summary,
		QuestionIdentityID: msg.IdentityID,
		ResponderType:      actor.Type,
		Source:             source,
		ResolverIdentityID: identity.ID,
	}
	switch {
	case p.hub != nil && req.Withdrawn:
		p.hub.BroadcastPromptWithdrawn(domain.PromptWithdrawnEvent(ev), p.store)
	case p.hub != nil:
		p.hub.BroadcastPromptResponse(ev, p.store)
	case p.bus != nil && req.Withdrawn:
		p.bus.Publish(domain.Event{Type: domain.EventPromptWithdrawn, Payload: domain.PromptWithdrawnEvent(ev)})
	case p.bus != nil:
		p.bus.Publish(domain.Event{Type: domain.EventPromptResponded, Payload: ev})
	}

	return &sharkfinv1.ResolveQuestionResponse{
		MessageId: msg.ID, Seq: msg.Seq, Channel: ch.Name, ChannelUuid: ch.UUID,
		Summary: summary, ResolvedBy: actor.Username, Silent: silent, Source: source, Response: protoAnswer(resp),
	}, 0, nil
}

// UpdateOutcome sets what the answer to a question led to. Only the asker may,
// not even a prompt resolver, and only once the question is answered. The
// answer stays as it is: no message is posted and a2ui.responded is not sent
// again. A request that changes nothing sends no event.
func (p *promptService) UpdateOutcome(caller auth.Identity, identity *domain.Identity, messageID, responseID int64, outcome *domain.PromptOutcome) (*sharkfinv1.UpdatePromptOutcomeResponse, int, error) {
	msg, ch, status, err := resolveReactionTarget(p.store, p.policy, caller, identity, messageID, "write")
	if err != nil {
		return nil, status, err
	}
	if msg.IdentityID != identity.ID {
		return nil, http.StatusForbidden, errors.New("permission denied: only the asker may set the outcome of this question")
	}
	if ch.IsArchived() {
		return nil, http.StatusConflict, domain.ErrChannelArchived
	}
	if _, ok := domain.ParsePrompt(msg.Metadata); !ok {
		return nil, http.StatusBadRequest, domain.ErrNotAPrompt
	}
	if outcome == nil {
		return nil, http.StatusBadRequest, fmt.Errorf("%w: outcome is required", domain.ErrInvalidOutcome)
	}
	if outcome, err = domain.NormalizePromptOutcome(outcome); err != nil {
		return nil, http.StatusBadRequest, err
	}
	resp, changed, err := p.store.UpdatePromptOutcome(msg.ID, responseID, *outcome)
	if err != nil {
		if errors.Is(err, domain.ErrPromptNotAnswered) || errors.Is(err, domain.ErrPromptResponseChanged) {
			return nil, http.StatusConflict, err
		}
		return nil, http.StatusInternalServerError, fmt.Errorf("save outcome: %w", err)
	}
	if changed && p.hub != nil {
		p.hub.BroadcastPromptOutcome(domain.PromptOutcomeEvent{
			ChannelID:     ch.ID,
			ChannelUUID:   ch.UUID,
			ChannelName:   ch.Name,
			ChannelType:   ch.Type,
			ChannelAccess: ch.Access(),
			MessageID:     msg.ID,
			MessageSeq:    msg.Seq,
			Response:      resp,
		}, p.store)
	}
	return &sharkfinv1.UpdatePromptOutcomeResponse{
		MessageId: msg.ID, Seq: msg.Seq, Channel: ch.Name, ChannelUuid: ch.UUID, Response: protoAnswer(resp),
	}, 0, nil
}

func resolveMetadata(identity *domain.Identity, question *domain.Message, choices []string, other *string, note, resolvedBy, source string) (*string, error) {
	sender, err := senderSnapshot(nil, identity)
	if err != nil {
		return nil, err
	}
	base, err := answerMetadata(sender, question, choices, other, note)
	if err != nil {
		return nil, err
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal([]byte(*base), &obj); err != nil {
		return nil, err
	}
	var answer map[string]any
	if err := json.Unmarshal(obj[domain.PromptAnswerKey], &answer); err != nil {
		return nil, err
	}
	answer["resolved_by"] = resolvedBy
	if source != "" {
		answer["source"] = source
	}
	raw, err := json.Marshal(answer)
	if err != nil {
		return nil, err
	}
	obj[domain.PromptAnswerKey] = raw
	b, err := json.Marshal(obj)
	if err != nil {
		return nil, err
	}
	s := string(b)
	return &s, nil
}
