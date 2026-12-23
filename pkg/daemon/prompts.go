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
	Channel  string                `json:"channel"`
	Question string                `json:"question"`
	Options  []domain.PromptOption `json:"options"`
	Multi    bool                  `json:"multi"`
	// Checklist posts a stateful checklist card (items ticked one by one);
	// it excludes Multi.
	Checklist     bool     `json:"checklist"`
	Other         bool     `json:"other"`
	For           []string `json:"for"`
	AttachmentIDs []string `json:"attachment_ids"`
	// Media is an attachment shown above the options (e.g. a cut to review).
	Media string `json:"media,omitempty"`
	// OtherLabel names the free text answer (default "Other").
	OtherLabel string `json:"other_label,omitempty"`
	// SenderMetadata, when set, replaces the asker's identity metadata in
	// the question's sender_metadata snapshot (per-process model/harness).
	SenderMetadata json.RawMessage `json:"sender_metadata,omitempty"`
	// ReplyTo names who the answers mention instead of the asker (users,
	// mention groups or project handles).
	ReplyTo []string `json:"reply_to,omitempty"`
}

// askResult is the posted question.
type askResult struct {
	ID          int64         `json:"id"`
	Seq         int64         `json:"seq"`
	Channel     string        `json:"channel"`
	ChannelUUID string        `json:"channel_uuid,omitempty"`
	Body        string        `json:"body"`
	Prompt      domain.Prompt `json:"prompt"`
}

// answerRequest is an answer to a question.
type answerRequest struct {
	MessageID int64    `json:"message_id"`
	Channel   string   `json:"channel"`
	Seq       int64    `json:"seq"`
	Choices   []string `json:"choices"`
	OtherText *string  `json:"other_text"`
	// SenderMetadata, when set, replaces the responder's identity metadata
	// in the answer message's sender_metadata snapshot.
	SenderMetadata json.RawMessage `json:"sender_metadata,omitempty"`
}

// answerResult is a recorded answer.
type answerResult struct {
	MessageID   int64  `json:"message_id"`
	Seq         int64  `json:"seq"`
	Channel     string `json:"channel"`
	ChannelUUID string `json:"channel_uuid,omitempty"`
	Summary     string `json:"summary"`
	// Response is the stored answer; absent for a note on an open
	// checklist, which locks nothing.
	Response domain.PromptResponse `json:"response,omitzero"`
	// NoteMessageID and NoteSeq are the note message posted on an open
	// checklist.
	NoteMessageID int64 `json:"note_message_id,omitempty"`
	NoteSeq       int64 `json:"note_seq,omitempty"`
}

const permSendMessage = "send_message"

func (p *promptService) canSend(identity *domain.Identity) (int, error) {
	ok, err := p.store.HasPermission(identity.Username, permSendMessage)
	if err != nil {
		return http.StatusInternalServerError, fmt.Errorf("check permission: %w", err)
	}
	if !ok {
		return http.StatusForbidden, errors.New("permission denied: " + permSendMessage)
	}
	return 0, nil
}

// Ask posts a question as identity.
func (p *promptService) Ask(caller auth.Identity, identity *domain.Identity, req askRequest) (*askResult, int, error) {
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
	if !checkPolicyChannelAccess(p.policy, caller, ch.UUID, ch.Name, ch.Public, "write") {
		return nil, http.StatusForbidden, errors.New("permission denied by policy: write " + ch.Name)
	}
	if ch.IsArchived() {
		return nil, http.StatusConflict, domain.ErrChannelArchived
	}
	if ch.Type == "dm" || (!ch.Public && (p.policy == nil || p.policy.Current() == nil)) {
		isMember, err := p.store.IsChannelMember(ch.ID, identity.ID)
		if err != nil {
			return nil, http.StatusInternalServerError, fmt.Errorf("check membership: %w", err)
		}
		if !isMember {
			return nil, http.StatusForbidden, errors.New("you are not a participant of this channel")
		}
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
		Media: req.Media, OtherLabel: req.OtherLabel,
	}, req.AttachmentIDs)
	if err != nil {
		return nil, http.StatusBadRequest, err
	}
	for _, u := range prompt.For {
		if _, err := resolveDMTarget(p.store, p.policy, caller, u); isDMDenied(err) {
			return nil, http.StatusForbidden, err
		} else if err != nil {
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
		FromGroups:  caller.Groups,
		Metadata:    metadata,
		Attachments: orderedAttachments(p.store, req.AttachmentIDs),
	}, mentionUsernames, mentionIDs)

	return &askResult{
		ID: sent.ID, Seq: sent.Seq, Channel: ch.Name, ChannelUUID: ch.UUID, Body: body, Prompt: prompt,
	}, 0, nil
}

// Answer records identity's answer to a question and posts the answer
// message, which mentions the asker.
func (p *promptService) Answer(caller auth.Identity, identity *domain.Identity, req answerRequest) (*answerResult, int, error) {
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
	if err := mayRespond(prompt, identity); err != nil {
		return nil, http.StatusForbidden, err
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

	summary := domain.AnswerSummary(prompt, choices, other)
	body := domain.AnswerBody(domain.FormatReplyMentionPrefix(msg.From, domain.ParseReplyToPtr(msg.Metadata)), ch.Name, msg.Seq, domain.AnswerText(prompt, choices, other))
	metadata, err := answerMetadata(sender, msg, choices, other)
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
		FromGroups:  caller.Groups,
		Metadata:    metadata,
	}, mentionUsernames, mentionIDs)
	ev := domain.PromptRespondedEvent{
		ChannelID:     ch.ID,
		ChannelUUID:   ch.UUID,
		ChannelName:   ch.Name,
		ChannelType:   ch.Type,
		ChannelPublic: ch.Public,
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

	return &answerResult{
		MessageID: msg.ID, Seq: msg.Seq, Channel: ch.Name, ChannelUUID: ch.UUID, Summary: summary, Response: resp,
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
func answerMetadata(base *string, question *domain.Message, choices []string, other *string) (*string, error) {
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
				ChannelPublic:      ch.Public,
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
				FromGroups:         msg.FromGroups,
				Metadata:           msg.Metadata,
				Attachments:        msg.Attachments,
			},
		})
	}
}

// resolveRequest resolves (locks) a question that was acted upon outside
// Sharkfin, e.g. a Flow gate approved in Flow.
type resolveRequest struct {
	MessageID int64  `json:"message_id,omitempty"`
	Channel   string `json:"channel,omitempty"`
	Seq       int64  `json:"seq,omitempty"`
	// Summary is the readable resolution; optional when Choices is set.
	Summary string `json:"summary"`
	// Withdrawn closes the question without an answer; Summary is then the
	// optional reason, and ResolvedBy defaults to (and must be) the caller.
	Withdrawn bool `json:"withdrawn,omitempty"`
	// ResolvedBy is the username shown as the responder.
	ResolvedBy string `json:"resolved_by"`
	// Silent, when nil or true, posts no chat reply.
	Silent  *bool    `json:"silent,omitempty"`
	Choices []string `json:"choices,omitempty"`
	// Source names the system that resolved the question (e.g. "flow").
	Source string `json:"source,omitempty"`
}

// resolveResult is a recorded resolution.
type resolveResult struct {
	MessageID   int64                 `json:"message_id"`
	Seq         int64                 `json:"seq"`
	Channel     string                `json:"channel"`
	ChannelUUID string                `json:"channel_uuid,omitempty"`
	Summary     string                `json:"summary"`
	ResolvedBy  string                `json:"resolved_by"`
	Silent      bool                  `json:"silent"`
	Source      string                `json:"source,omitempty"`
	Response    domain.PromptResponse `json:"response"`
}

const maxResolveSourceLen = 64

var resolveSourceRe = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// canResolvePrompt reports whether the caller may resolve questions asked by
// others: stored super admins, prompts.resolvers when a policy is loaded,
// otherwise manage_roles holders.
func (p *promptService) canResolvePrompt(caller auth.Identity, identity *domain.Identity) bool {
	if auth.IsStoredSuperAdmin(p.store, caller.ID, identity.Username) {
		return true
	}
	if pol := p.policy.Current(); pol != nil {
		return pol.CanResolvePrompt(caller.ID, identity.Username, caller.Groups)
	}
	ok, err := p.store.HasPermission(identity.Username, "manage_roles")
	return err == nil && ok
}

// Resolve records a resolution of a question made outside Sharkfin on
// behalf of req.ResolvedBy. Only the asker or an authorized resolver may
// resolve; the question's for list does not apply. By default no chat reply
// is posted.
func (p *promptService) Resolve(caller auth.Identity, identity *domain.Identity, req resolveRequest) (*resolveResult, int, error) {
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

	bad := func(format string, a ...any) (*resolveResult, int, error) {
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
		summary = domain.AnswerSummary(prompt, choices, nil)
	}
	answer := domain.NewPromptAnswer{
		MessageID:           msg.ID,
		Kind:                prompt.Kind,
		ResponderIdentityID: actor.ID,
		Choices:             choices,
		OtherText:           other,
		Withdrawn:           req.Withdrawn,
		Reason:              reason,
	}

	var reply *domain.NewMessage
	var mentionUsernames, mentionIDs []string
	if !silent {
		body := fmt.Sprintf("%s Resolved #%s#%d by @%s: %s", domain.FormatReplyMentionPrefix(msg.From, domain.ParseReplyToPtr(msg.Metadata)), ch.Name, msg.Seq, actor.Username,
			strings.ReplaceAll(summary, "\n", " "))
		if source != "" {
			body += " (via " + source + ")"
		}
		metadata, err := resolveMetadata(identity, msg, choices, other, actor.Username, source)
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
			FromGroups:  caller.Groups,
			Metadata:    reply.Metadata,
		}, mentionUsernames, mentionIDs)
	}
	ev := domain.PromptRespondedEvent{
		ChannelID:          ch.ID,
		ChannelUUID:        ch.UUID,
		ChannelName:        ch.Name,
		ChannelType:        ch.Type,
		ChannelPublic:      ch.Public,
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

	return &resolveResult{
		MessageID: msg.ID, Seq: msg.Seq, Channel: ch.Name, ChannelUUID: ch.UUID,
		Summary: summary, ResolvedBy: actor.Username, Silent: silent, Source: source, Response: resp,
	}, 0, nil
}

func resolveMetadata(identity *domain.Identity, question *domain.Message, choices []string, other *string, resolvedBy, source string) (*string, error) {
	sender, err := senderSnapshot(nil, identity)
	if err != nil {
		return nil, err
	}
	base, err := answerMetadata(sender, question, choices, other)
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
