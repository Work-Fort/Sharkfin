// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// checklistToggleRequest ticks or unticks one checklist item.
type checklistToggleRequest struct {
	MessageID int64  `json:"message_id"`
	Channel   string `json:"channel"`
	Seq       int64  `json:"seq"`
	ItemID    string `json:"item_id"`
	Checked   *bool  `json:"checked"`
	// SenderMetadata, when set, replaces the responder's identity metadata
	// in the wake message's sender_metadata snapshot.
	SenderMetadata json.RawMessage `json:"sender_metadata,omitempty"`
}

// checklistToggleResult is a stored tick.
type checklistToggleResult struct {
	MessageID   int64                       `json:"message_id"`
	Seq         int64                       `json:"seq"`
	Channel     string                      `json:"channel"`
	ChannelUUID string                      `json:"channel_uuid,omitempty"`
	ItemID      string                      `json:"item_id"`
	Checked     bool                        `json:"checked"`
	Changed     bool                        `json:"changed"`
	Done        int                         `json:"done"`
	Total       int                         `json:"total"`
	Completed   bool                        `json:"completed"`
	State       []domain.ChecklistItemState `json:"checklist_state"`
	ReplyID     int64                       `json:"reply_id,omitempty"`
	ReplySeq    int64                       `json:"reply_seq,omitempty"`
	Response    *domain.PromptResponse      `json:"response,omitempty"`
}

// mayRespond applies the answer rules of a question to identity: listed in
// for, or a person when for is empty.
func mayRespond(prompt domain.Prompt, identity *domain.Identity) error {
	if len(prompt.For) > 0 {
		if !slices.Contains(prompt.For, identity.Username) {
			return fmt.Errorf("%w: it is for %v", domain.ErrPromptNotForYou, prompt.For)
		}
		return nil
	}
	if identity.Type != domain.IdentityTypeUser {
		return fmt.Errorf("%w: only people may answer a question without a for list", domain.ErrPromptNotForYou)
	}
	return nil
}

// ToggleChecklist ticks or unticks a checklist item as identity, posts the
// wake message that mentions the asker and, on the last tick, locks the
// checklist.
func (p *promptService) ToggleChecklist(caller auth.Identity, identity *domain.Identity, req checklistToggleRequest) (*checklistToggleResult, int, error) {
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
	if !ok || !prompt.IsChecklist() {
		return nil, http.StatusBadRequest, domain.ErrNotAChecklist
	}
	if err := mayRespond(prompt, identity); err != nil {
		return nil, http.StatusForbidden, err
	}
	if len(msg.PromptResponses) > 0 {
		return nil, http.StatusConflict, domain.ErrPromptAnswered
	}
	if req.Checked == nil {
		return nil, http.StatusBadRequest, fmt.Errorf("%w: checked is required", domain.ErrInvalidAnswer)
	}
	item, ok := prompt.Option(req.ItemID)
	if !ok {
		return nil, http.StatusBadRequest, fmt.Errorf("%w: %q", domain.ErrUnknownChecklistItem, strings.TrimSpace(req.ItemID))
	}
	checked := *req.Checked
	sender, err := senderSnapshot(req.SenderMetadata, identity)
	if err != nil {
		return nil, http.StatusBadRequest, err
	}

	// Resolve mentions before the store transaction (Build runs inside it
	// and must not query the store). The counts in the body do not change
	// who is mentioned.
	view, err := newDirectoryView(p.store, p.policy, caller, identity.ID)
	if err != nil {
		return nil, http.StatusInternalServerError, err
	}
	view = view.allowing(replyNames(msg)...)
	type mentions struct{ ids, usernames []string }
	resolve := func(body string) mentions {
		ids, names := resolveMentionsFor(p.store, view, ch.ID, identity.ID, body)
		return mentions{ids, names}
	}
	replyMention := domain.FormatReplyMentionPrefix(msg.From, domain.ParseReplyToPtr(msg.Metadata))
	tickMentions := resolve(domain.ChecklistTickBody(replyMention, ch.Name, msg.Seq, item, checked, 0, 0))
	var completeMentions mentions
	if checked {
		completeMentions = resolve(domain.ChecklistCompleteBody(replyMention, ch.Name, msg.Seq, prompt))
	}
	var mentionIDs, mentionUsernames []string
	res, err := p.store.ToggleChecklistItem(domain.ChecklistToggle{
		MessageID:           msg.ID,
		ItemID:              item.ID,
		Checked:             checked,
		ResponderIdentityID: identity.ID,
		ResponderUsername:   identity.Username,
		ItemIDs:             prompt.ItemIDs(),
		Build: func(state []domain.ChecklistItemState, done, total int) (domain.NewMessage, *domain.NewPromptAnswer, error) {
			var body string
			var answer *domain.NewPromptAnswer
			action := "check"
			m := tickMentions
			switch {
			case checked && done >= total:
				action = "complete"
				m = completeMentions
				body = domain.ChecklistCompleteBody(replyMention, ch.Name, msg.Seq, prompt)
				summary := domain.ChecklistCompleteSummary(prompt)
				answer = &domain.NewPromptAnswer{
					MessageID:           msg.ID,
					Kind:                prompt.Kind,
					ResponderIdentityID: identity.ID,
					Choices:             domain.ChecklistCheckedIDs(prompt, state),
					OtherText:           &summary,
				}
			case checked:
				body = domain.ChecklistTickBody(replyMention, ch.Name, msg.Seq, item, true, done, total)
			default:
				action = "uncheck"
				body = domain.ChecklistTickBody(replyMention, ch.Name, msg.Seq, item, false, done, total)
			}
			metadata, err := checklistEventMetadata(sender, msg, map[string]any{
				"action": action, "item_id": item.ID, "checked": checked, "done": done, "total": total,
			})
			if err != nil {
				return domain.NewMessage{}, nil, err
			}
			mentionIDs, mentionUsernames = m.ids, m.usernames
			return domain.NewMessage{
				ChannelID:          ch.ID,
				IdentityID:         identity.ID,
				Body:               body,
				MentionIdentityIDs: mentionIDs,
				Metadata:           metadata,
			}, answer, nil
		},
	})
	if err != nil {
		if errors.Is(err, domain.ErrPromptAnswered) {
			return nil, http.StatusConflict, err
		}
		return nil, http.StatusInternalServerError, fmt.Errorf("save checklist tick: %w", err)
	}
	out := &checklistToggleResult{
		MessageID: msg.ID, Seq: msg.Seq, Channel: ch.Name, ChannelUUID: ch.UUID,
		ItemID: item.ID, Checked: checked, Changed: res.Changed, Done: res.Done, Total: res.Total,
		Completed: res.Response != nil, State: res.State, Response: res.Response,
	}
	if out.State == nil {
		out.State = []domain.ChecklistItemState{}
	}
	if !res.Changed {
		return out, 0, nil
	}
	out.ReplyID, out.ReplySeq = res.Sent.ID, res.Sent.Seq

	now := time.Now()
	if res.Response != nil {
		now = res.Response.RespondedAt
	}
	p.broadcastMessage(ch, identity, domain.Message{
		ID:          res.Sent.ID,
		Seq:         res.Sent.Seq,
		ChannelID:   ch.ID,
		IdentityID:  identity.ID,
		Body:        res.Reply.Body,
		CreatedAt:   now,
		From:        identity.Username,
		FromType:    identity.Type,
		FromSubject: caller.ID,
		FromGroups:  caller.Groups,
		Metadata:    res.Reply.Metadata,
	}, mentionUsernames, mentionIDs)

	upd := domain.ChecklistUpdatedEvent{
		ChannelID: ch.ID, ChannelUUID: ch.UUID, ChannelName: ch.Name, ChannelType: ch.Type, ChannelPublic: ch.Public,
		MessageID: msg.ID, MessageSeq: msg.Seq, ItemID: item.ID, Checked: checked, By: identity.Username,
		Done: res.Done, Total: res.Total, Completed: res.Response != nil, State: out.State,
	}
	if p.hub != nil {
		p.hub.BroadcastChecklistUpdate(upd, p.store)
	} else if p.bus != nil {
		p.bus.Publish(domain.Event{Type: domain.EventChecklistUpdated, Payload: upd})
	}
	if res.Response != nil {
		ev := domain.PromptRespondedEvent{
			ChannelID: ch.ID, ChannelUUID: ch.UUID, ChannelName: ch.Name, ChannelType: ch.Type, ChannelPublic: ch.Public,
			MessageID: msg.ID, MessageSeq: msg.Seq, Response: *res.Response,
			Summary:            domain.AnswerSummary(prompt, res.Response.Choices, res.Response.OtherText),
			QuestionIdentityID: msg.IdentityID, ResponderType: identity.Type,
		}
		if p.hub != nil {
			p.hub.BroadcastPromptResponse(ev, p.store)
		} else if p.bus != nil {
			p.bus.Publish(domain.Event{Type: domain.EventPromptResponded, Payload: ev})
		}
	}
	return out, 0, nil
}

// noteOnChecklist posts a note on an open checklist without locking it.
// sender is the note's senderSnapshot.
func (p *promptService) noteOnChecklist(caller auth.Identity, identity *domain.Identity, msg *domain.Message, ch *domain.Channel, prompt domain.Prompt, req answerRequest, sender *string) (*answerResult, int, error) {
	note, err := domain.ValidateChecklistNote(prompt, req.Choices, req.OtherText)
	if err != nil {
		return nil, http.StatusBadRequest, err
	}
	body := domain.ChecklistNoteBody(domain.FormatReplyMentionPrefix(msg.From, domain.ParseReplyToPtr(msg.Metadata)), ch.Name, msg.Seq, note)
	metadata, err := checklistEventMetadata(sender, msg, map[string]any{"action": "note", "other_text": note})
	if err != nil {
		return nil, http.StatusInternalServerError, err
	}
	view, err := newDirectoryView(p.store, p.policy, caller, identity.ID)
	if err != nil {
		return nil, http.StatusInternalServerError, err
	}
	mentionIDs, mentionUsernames := resolveMentionsFor(p.store, view.allowing(replyNames(msg)...), ch.ID, identity.ID, body)
	sent, err := p.store.SendMessageOnce(domain.NewMessage{
		ChannelID:          ch.ID,
		IdentityID:         identity.ID,
		Body:               body,
		MentionIdentityIDs: mentionIDs,
		Metadata:           metadata,
	})
	if err != nil {
		return nil, http.StatusInternalServerError, fmt.Errorf("send note: %w", err)
	}
	now := time.Now()
	p.broadcastMessage(ch, identity, domain.Message{
		ID:          sent.ID,
		Seq:         sent.Seq,
		ChannelID:   ch.ID,
		IdentityID:  identity.ID,
		Body:        body,
		CreatedAt:   now,
		From:        identity.Username,
		FromType:    identity.Type,
		FromSubject: caller.ID,
		FromGroups:  caller.Groups,
		Metadata:    metadata,
	}, mentionUsernames, mentionIDs)
	return &answerResult{
		MessageID: msg.ID, Seq: msg.Seq, Channel: ch.Name, ChannelUUID: ch.UUID,
		Summary:       prompt.OtherName() + " - " + strings.ReplaceAll(note, "\n", " "),
		NoteMessageID: sent.ID, NoteSeq: sent.Seq,
	}, 0, nil
}

// checklistEventMetadata adds event to base, a senderSnapshot.
func checklistEventMetadata(base *string, question *domain.Message, event map[string]any) (*string, error) {
	obj := map[string]any{}
	if base != nil {
		if err := json.Unmarshal([]byte(*base), &obj); err != nil {
			return nil, err
		}
	}
	event["message_id"] = question.ID
	event["seq"] = question.Seq
	obj[domain.ChecklistEventKey] = event
	b, err := json.Marshal(obj)
	if err != nil {
		return nil, err
	}
	s := string(b)
	return &s, nil
}
