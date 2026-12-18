// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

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
	Channel       string                `json:"channel"`
	Question      string                `json:"question"`
	Options       []domain.PromptOption `json:"options"`
	Multi         bool                  `json:"multi"`
	Other         bool                  `json:"other"`
	For           []string              `json:"for"`
	AttachmentIDs []string              `json:"attachment_ids"`
	// Media is an attachment shown above the options (e.g. a cut to review).
	Media string `json:"media,omitempty"`
	// OtherLabel names the free text answer (default "Other").
	OtherLabel string `json:"other_label,omitempty"`
	// SenderMetadata, when set, replaces the asker's identity metadata in
	// the question's sender_metadata snapshot (per-process model/harness).
	SenderMetadata json.RawMessage `json:"sender_metadata,omitempty"`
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
}

// answerResult is a recorded answer.
type answerResult struct {
	MessageID   int64                 `json:"message_id"`
	Seq         int64                 `json:"seq"`
	Channel     string                `json:"channel"`
	ChannelUUID string                `json:"channel_uuid,omitempty"`
	Summary     string                `json:"summary"`
	Response    domain.PromptResponse `json:"response"`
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

	mode := domain.PromptModeSingle
	if req.Multi {
		mode = domain.PromptModeMulti
	}
	prompt, err := domain.NormalizePrompt(domain.Prompt{
		Mode: mode, Question: req.Question, Options: req.Options, For: req.For, Other: req.Other,
		Media: req.Media, OtherLabel: req.OtherLabel,
	}, req.AttachmentIDs)
	if err != nil {
		return nil, http.StatusBadRequest, err
	}
	for _, u := range prompt.For {
		if _, err := p.store.GetIdentityByUsername(u); err != nil {
			return nil, http.StatusBadRequest, fmt.Errorf("%w: unknown user %q in for", domain.ErrInvalidPrompt, u)
		}
	}

	body := domain.PromptBody(prompt)
	var override *string
	if raw := bytes.TrimSpace(req.SenderMetadata); len(raw) > 0 && !bytes.Equal(raw, []byte("null")) {
		wrapped, err := json.Marshal(map[string]json.RawMessage{domain.SenderMetadataKey: raw})
		if err != nil {
			return nil, http.StatusBadRequest, fmt.Errorf("%s: %w: must be a JSON object", domain.SenderMetadataKey, domain.ErrInvalidIdentityMetadata)
		}
		w := string(wrapped)
		override = &w
	}
	base, err := domain.StampSenderMetadata(override, identity.Metadata)
	if err != nil {
		return nil, http.StatusBadRequest, err
	}
	metaStr, err := domain.PromptMetadata(base, prompt)
	if err != nil {
		return nil, http.StatusInternalServerError, err
	}
	metadata := &metaStr

	mentionIDs, mentionUsernames := resolveMentions(p.store, ch.ID, identity.ID, body)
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
	if len(prompt.For) > 0 {
		if !slices.Contains(prompt.For, identity.Username) {
			return nil, http.StatusForbidden, fmt.Errorf("%w: it is for %v", domain.ErrPromptNotForYou, prompt.For)
		}
	} else if identity.Type != domain.IdentityTypeUser {
		return nil, http.StatusForbidden, fmt.Errorf("%w: only people may answer a question without a for list", domain.ErrPromptNotForYou)
	}
	if len(msg.PromptResponses) > 0 {
		return nil, http.StatusConflict, domain.ErrPromptAnswered
	}
	choices, other, err := domain.ValidateAnswer(prompt, req.Choices, req.OtherText)
	if err != nil {
		return nil, http.StatusBadRequest, err
	}

	summary := domain.AnswerSummary(prompt, choices, other)
	body := domain.AnswerBody(msg.From, ch.Name, msg.Seq, summary)
	metadata, err := answerMetadata(identity, msg, choices, other)
	if err != nil {
		return nil, http.StatusInternalServerError, err
	}
	mentionIDs, mentionUsernames := resolveMentions(p.store, ch.ID, identity.ID, body)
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

func answerMetadata(identity *domain.Identity, question *domain.Message, choices []string, other *string) (*string, error) {
	base, err := domain.StampSenderMetadata(nil, identity.Metadata)
	if err != nil {
		return nil, err
	}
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
