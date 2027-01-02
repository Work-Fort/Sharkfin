// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// Builders from Sharkfin's domain types to the workfort.sharkfin.v1 types of its
// REST and WebSocket answers. clientJSON writes them.

func protoReactions(groups []domain.ReactionGroup, v mediaViewer) []*sharkfinv1.ReactionGroup {
	out := make([]*sharkfinv1.ReactionGroup, len(groups))
	for i, g := range groups {
		out[i] = &sharkfinv1.ReactionGroup{Count: int32(g.Count), Users: g.Users}
		out[i].Emoji, out[i].CustomEmojiId, out[i].CustomEmoji = v.reaction(g.Emoji, g.Custom)
	}
	return out
}

func protoAnswer(r domain.PromptResponse) *sharkfinv1.QuestionAnswer {
	return &sharkfinv1.QuestionAnswer{
		Id:             r.ID,
		MessageId:      r.MessageID,
		Responder:      r.Responder,
		Choices:        r.Choices,
		OtherText:      r.OtherText,
		ReplyMessageId: r.ReplyMessageID,
		ReplySeq:       r.ReplySeq,
		RespondedAt:    timestamppb.New(r.RespondedAt),
		Withdrawn:      r.Withdrawn,
		Reason:         r.Reason,
		Note:           r.Note,
		Outcome:        protoOutcome(r.Outcome),
	}
}

func protoSteps(steps []domain.PromptStep) []*sharkfinv1.PromptStep {
	var out []*sharkfinv1.PromptStep
	for _, s := range steps {
		out = append(out, &sharkfinv1.PromptStep{Label: s.Label, State: s.State})
	}
	return out
}

func protoOutcome(o *domain.PromptOutcome) *sharkfinv1.PromptOutcome {
	if o == nil {
		return nil
	}
	return &sharkfinv1.PromptOutcome{Verb: o.Verb, Detail: o.Detail, Steps: protoSteps(o.Steps)}
}

func protoChecklistState(state []domain.ChecklistItemState) []*sharkfinv1.ChecklistItemState {
	out := make([]*sharkfinv1.ChecklistItemState, len(state))
	for i, s := range state {
		out[i] = &sharkfinv1.ChecklistItemState{ItemId: s.ItemID, Checked: s.Checked, CheckedBy: s.CheckedBy, CheckedAt: timestamppb.New(s.CheckedAt)}
	}
	return out
}

func protoPrompt(p domain.Prompt) *sharkfinv1.QuestionPrompt {
	out := &sharkfinv1.QuestionPrompt{
		Kind: p.Kind, Mode: p.Mode, Question: p.Question, For: p.For, Other: p.Other, Media: p.Media, OtherLabel: p.OtherLabel,
		Steps: protoSteps(p.Steps),
	}
	if h := p.Header; h != nil {
		out.Header = &sharkfinv1.PromptHeader{Title: h.Title, Subtitle: h.Subtitle, Icon: h.Icon, ActionLabel: h.ActionLabel, ActionUrl: h.ActionURL}
	}
	for _, o := range p.Options {
		out.Options = append(out.Options, &sharkfinv1.QuestionOption{Id: o.ID, Label: o.Label, Image: o.Image, Media: o.Media, AllowNote: o.AllowNote, RequiresNote: o.RequiresNote})
	}
	return out
}

func protoMentionGroup(g domain.MentionGroup) *sharkfinv1.MentionGroup {
	return &sharkfinv1.MentionGroup{
		Id: g.ID, Slug: g.Slug, Mode: g.Mode, CreatedBy: g.CreatedBy, Members: g.Members, CreatedAt: timestamppb.New(g.CreatedAt),
	}
}

func protoMentionGroups(groups []domain.MentionGroup) []*sharkfinv1.MentionGroup {
	out := make([]*sharkfinv1.MentionGroup, len(groups))
	for i, g := range groups {
		out[i] = protoMentionGroup(g)
	}
	return out
}

// newChannelMessage converts a stored message; channel may be empty where the
// answer names the channel elsewhere. A nil media service leaves out the links.
func newChannelMessage(ctx context.Context, media *MediaService, channel string, m domain.Message, v mediaViewer) *sharkfinv1.ChannelMessage {
	custom := v.fields(m.Body, m.CustomContent)
	out := &sharkfinv1.ChannelMessage{
		Id:               m.ID,
		Seq:              m.Seq,
		Channel:          channel,
		From:             m.From,
		FromType:         m.FromType,
		Body:             custom.body,
		Metadata:         m.Metadata,
		ThreadId:         m.ThreadID,
		Reactions:        protoReactions(m.Reactions, v),
		ChecklistState:   protoChecklistState(m.ChecklistState),
		Attachments:      media.attachmentViews(ctx, m.Attachments),
		SentAt:           m.CreatedAt.UTC().Format(time.RFC3339),
		Mentions:         m.Mentions,
		MentionsExplicit: m.MentionsExplicit,
		CustomEmojiSpans: custom.spans,
		CustomEmojis:     custom.emojis,
		Sticker:          custom.sticker,
		ServiceCard:      metadataServiceCard(m.Metadata),

		LinkPreviews:        protoLinkPreviews(media, m.ID, m.LinkPreviews),
		LinkPreviewsPending: m.LinkPreviews.Pending,
		LinkPreviewsRemoved: m.LinkPreviews.Removed,
	}
	if out.FromType == "" {
		out.FromType = domain.IdentityTypeUser
	}
	for _, r := range m.PromptResponses {
		out.PromptResponses = append(out.PromptResponses, protoAnswer(r))
	}
	return out
}

func protoInt32(n *int) *int32 {
	if n == nil {
		return nil
	}
	return proto.Int32(int32(*n))
}

// rawMember returns a member as the client sent it, under the field's name or
// its json_name; nil when it is absent.
func rawMember(members map[string]json.RawMessage, names ...string) json.RawMessage {
	for _, n := range names {
		if raw, ok := members[n]; ok {
			return raw
		}
	}
	return nil
}

func rawSenderMetadata(members map[string]json.RawMessage) json.RawMessage {
	return rawMember(members, "sender_metadata", "senderMetadata")
}

// decodeSocketRequest is decodeRequest for the `d` of a WebSocket request.
func decodeSocketRequest(d json.RawMessage, m proto.Message) (map[string]json.RawMessage, error) {
	return decodeRequest(bytes.NewReader(d), m)
}

// socketDecodeError is the error text for a request decodeSocketRequest
// refused, naming the wrong member.
func socketDecodeError(err error) string {
	return "invalid arguments: " + strings.TrimPrefix(err.Error(), "invalid JSON body: ")
}
