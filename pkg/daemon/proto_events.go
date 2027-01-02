// SPDX-License-Identifier: Apache-2.0
package daemon

// Builders from Sharkfin's domain types to the shared WorkFort Protobuf wire
// types (github.com/Work-Fort/Proto): workfort.common.v1.Notification /
// NotificationDismissed for /notifications/subscribe, and the
// workfort.sharkfin.v1 events wrapped as Standard Webhooks.
//
// Webhooks registered with format "proto" get the Standard Webhooks bodies; the
// legacy webhook bodies (WebhookPayload, "message.new") and the current
// notification frames are unchanged.

import (
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	commonv1 "github.com/Work-Fort/Proto/gen/go/workfort/common/v1"
	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/Work-Fort/Proto/wire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// Standard Webhooks event types for workfort.sharkfin.v1.
const (
	EventTypeMessagePosted = "message.posted"
	EventTypeHandleChanged = domain.EventHandleChanged   // "handle.changed"
	EventTypeA2UIResponded = domain.EventPromptResponded // "a2ui.responded"
)

const protoEventSource = "sharkfin"

func idString(id int64) string { return strconv.FormatInt(id, 10) }

// ---- workfort.common.v1 notifications -------------------------------------

// notificationToProto converts a notification frame to
// workfort.common.v1.Notification: the id becomes a decimal string, sent_at a
// Timestamp, and seq / attachments / a2ui_card_action move into metadata.
func notificationToProto(p notificationPayload) (*commonv1.Notification, error) {
	n := &commonv1.Notification{
		Id:          idString(p.ID),
		Channel:     p.Channel,
		ChannelUuid: p.ChannelUUID,
		ChannelType: p.ChannelType,
		From:        p.From,
		FromType:    p.FromType,
		Title:       p.Title,
		Body:        p.Body,
		Urgency:     p.Urgency,
		Route:       p.Route,
	}
	if p.Sound != "" {
		n.Sound = proto.String(p.Sound)
	}
	if p.SentAt != "" {
		t, err := time.Parse(time.RFC3339Nano, p.SentAt)
		if err != nil {
			return nil, fmt.Errorf("notification sent_at: %w", err)
		}
		n.SentAt = timestamppb.New(t)
	}
	fields := map[string]*structpb.Value{}
	if p.Seq > 0 {
		fields["seq"] = structpb.NewNumberValue(float64(p.Seq))
	}
	if len(p.Attachments) > 0 {
		list := make([]*structpb.Value, len(p.Attachments))
		for i, a := range p.Attachments {
			fields := map[string]*structpb.Value{
				"id":           structpb.NewStringValue(a.ID),
				"filename":     structpb.NewStringValue(a.Filename),
				"content_type": structpb.NewStringValue(a.ContentType),
				"size_bytes":   structpb.NewNumberValue(float64(a.SizeBytes)),
			}
			if a.Removal != nil {
				fields["removal"] = structpb.NewStructValue(&structpb.Struct{Fields: map[string]*structpb.Value{
					"removed_at": structpb.NewStringValue(a.Removal.RemovedAt),
					"reason":     structpb.NewStringValue(a.Removal.Reason),
				}})
			}
			list[i] = structpb.NewStructValue(&structpb.Struct{Fields: fields})
		}
		fields["attachments"] = structpb.NewListValue(&structpb.ListValue{Values: list})
	}
	if len(p.CardAction) > 0 {
		action, err := structpb.NewStruct(p.CardAction)
		if err != nil {
			return nil, fmt.Errorf("notification %s: %w", domain.CardActionKey, err)
		}
		fields[domain.CardActionKey] = structpb.NewStructValue(action)
	}
	if len(fields) > 0 {
		n.Metadata = &structpb.Struct{Fields: fields}
	}
	return n, nil
}

// dismissToProto converts a dismiss frame to
// workfort.common.v1.NotificationDismissed (up_to_id as a decimal string).
func dismissToProto(d dismissPayload) *commonv1.NotificationDismissed {
	return &commonv1.NotificationDismissed{
		Type:        d.Type,
		Channel:     d.Channel,
		ChannelUuid: d.ChannelUUID,
		UpToId:      idString(d.UpToID),
	}
}

// ---- workfort.sharkfin.v1 events -------------------------------------------

// protoAttachmentBrief converts an attachment to metadata only: no signed
// URLs, storage backend or object keys.
func protoAttachmentBrief(a domain.Attachment) *sharkfinv1.AttachmentBrief {
	b := &sharkfinv1.AttachmentBrief{
		Id:          a.ID,
		Filename:    a.Filename,
		ContentType: a.ContentType,
		SizeBytes:   a.SizeBytes,
		DurationMs:  a.DurationMS,
		Removal:     protoRemoval(a),
	}
	if a.Width != nil {
		b.Width = proto.Int32(int32(*a.Width))
	}
	if a.Height != nil {
		b.Height = proto.Int32(int32(*a.Height))
	}
	return b
}

func protoAttachmentBriefs(atts []domain.Attachment) []*sharkfinv1.AttachmentBrief {
	if len(atts) == 0 {
		return nil
	}
	out := make([]*sharkfinv1.AttachmentBrief, len(atts))
	for i, a := range atts {
		out[i] = protoAttachmentBrief(a)
	}
	return out
}

// splitMessageMetadata parses a message's metadata JSON object into a Struct,
// moving any A2UI surfaces (the "a2ui" key) into their own ListValue.
// Absent or empty metadata yields nils.
func splitMessageMetadata(raw *string) (*structpb.Struct, *structpb.ListValue, error) {
	if raw == nil || *raw == "" || *raw == "null" {
		return nil, nil, nil
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(*raw), &m); err != nil {
		return nil, nil, fmt.Errorf("message metadata: %w", err)
	}
	var surfaces *structpb.ListValue
	if v, ok := m[domain.PromptA2UIKey]; ok {
		if list, isList := v.([]any); isList {
			lv, err := structpb.NewList(list)
			if err != nil {
				return nil, nil, fmt.Errorf("message metadata a2ui: %w", err)
			}
			surfaces = lv
			delete(m, domain.PromptA2UIKey)
		}
	}
	md, err := optionalStruct(m)
	if err != nil {
		return nil, nil, fmt.Errorf("message metadata: %w", err)
	}
	return md, surfaces, nil
}

func optionalStruct(m map[string]any) (*structpb.Struct, error) {
	if len(m) == 0 {
		return nil, nil
	}
	return structpb.NewStruct(m)
}

func optionalTimestamp(t time.Time) *timestamppb.Timestamp {
	if t.IsZero() {
		return nil
	}
	return timestamppb.New(t)
}

func messageSubject(channelUUID, channelName string, messageID int64) string {
	ch := channelUUID
	if ch == "" {
		ch = channelName
	}
	return "channels/" + ch + "/messages/" + idString(messageID)
}

// messagePostedOptions carries MessagePosted fields MessageEvent lacks.
type messagePostedOptions struct {
	SenderID         string
	MentionsExplicit bool
	Labels           map[string]string
}

// buildMessagePosted converts a message event to workfort.sharkfin.v1.MessagePosted.
func buildMessagePosted(ev domain.MessageEvent, opts messagePostedOptions) (*sharkfinv1.MessagePosted, error) {
	md, surfaces, err := splitMessageMetadata(ev.Metadata)
	if err != nil {
		return nil, err
	}
	m := &sharkfinv1.MessagePosted{
		Meta: &commonv1.EventMeta{
			Source:  protoEventSource,
			Subject: messageSubject(ev.ChannelUUID, ev.ChannelName, ev.MessageID),
		},
		MessageId:     idString(ev.MessageID),
		Seq:           ev.MessageSeq,
		Channel:       ev.ChannelName,
		ChannelUuid:   ev.ChannelUUID,
		ChannelType:   ev.ChannelType,
		ChannelPublic: ev.ChannelAccess.Public,
		Sender: &commonv1.ActorRef{
			Id:       opts.SenderID,
			Username: ev.From,
			Kind:     ev.FromType,
		},
		Body:               ev.Body,
		Mentions:           ev.Mentions,
		MentionIdentityIds: ev.MentionIdentityIDs,
		MentionsExplicit:   opts.MentionsExplicit,
		Attachments:        protoAttachmentBriefs(ev.Attachments),
		SentAt:             optionalTimestamp(ev.SentAt),
		Metadata:           md,
		A2UiSurfaces:       surfaces,
		Labels:             opts.Labels,
	}
	if ev.ThreadID != nil {
		m.ThreadId = proto.String(idString(*ev.ThreadID))
	}
	return m, nil
}

// handleChangedInput carries a handle change plus the context the WebSocket
// frame does not include. It is the EventBus payload of handle.changed.
type handleChangedInput struct {
	Change     HandleChange
	Mode       string // e.g. "single" or "team"
	Action     string // e.g. "claim", "release", "rotate"
	Actor      *commonv1.ActorRef
	OccurredAt time.Time
	Metadata   map[string]any
}

// buildHandleChanged converts a handle change to workfort.sharkfin.v1.HandleChanged.
func buildHandleChanged(in handleChangedInput) (*sharkfinv1.HandleChanged, error) {
	md, err := optionalStruct(in.Metadata)
	if err != nil {
		return nil, fmt.Errorf("handle metadata: %w", err)
	}
	return &sharkfinv1.HandleChanged{
		Meta: &commonv1.EventMeta{
			Source:  protoEventSource,
			Subject: "handles/" + in.Change.Slug,
		},
		Slug:           in.Change.Slug,
		Mode:           in.Mode,
		Holder:         in.Change.Holder,
		PreviousHolder: in.Change.PreviousHolder,
		Changed:        in.Change.Changed,
		Action:         in.Action,
		Actor:          in.Actor,
		OccurredAt:     optionalTimestamp(in.OccurredAt),
		Metadata:       md,
	}, nil
}

// a2uiRespondedInput carries the A2UIResponded fields the prompt event lacks.
type a2uiRespondedInput struct {
	// Responder, when nil, falls back to the response's username.
	Responder *commonv1.ActorRef
	// QuestionMetadata is the question message's metadata JSON; its A2UI
	// surfaces, if any, populate a2ui_surfaces.
	QuestionMetadata *string
	Metadata         map[string]any
}

// buildA2UIResponded converts a prompt response to workfort.sharkfin.v1.A2UIResponded.
func buildA2UIResponded(ev domain.PromptRespondedEvent, in a2uiRespondedInput) (*sharkfinv1.A2UIResponded, error) {
	_, surfaces, err := splitMessageMetadata(in.QuestionMetadata)
	if err != nil {
		return nil, fmt.Errorf("question %w", err)
	}
	md, err := optionalStruct(in.Metadata)
	if err != nil {
		return nil, fmt.Errorf("a2ui response metadata: %w", err)
	}
	resp := ev.Response
	responder := in.Responder
	if responder == nil {
		responder = &commonv1.ActorRef{Username: resp.Responder}
	}
	r := &sharkfinv1.A2UIResponded{
		Meta: &commonv1.EventMeta{
			Source:  protoEventSource,
			Subject: messageSubject(ev.ChannelUUID, ev.ChannelName, ev.MessageID),
		},
		Channel:       ev.ChannelName,
		ChannelUuid:   ev.ChannelUUID,
		ChannelType:   ev.ChannelType,
		ChannelPublic: ev.ChannelAccess.Public,
		MessageId:     idString(ev.MessageID),
		Seq:           ev.MessageSeq,
		Responder:     responder,
		Choices:       resp.Choices,
		OtherText:     resp.OtherText,
		Summary:       ev.Summary,
		ReplySeq:      resp.ReplySeq,
		RespondedAt:   optionalTimestamp(resp.RespondedAt),
		A2UiSurfaces:  surfaces,
		Metadata:      md,
		Note:          resp.Note,
		ResponseId:    resp.ID,
	}
	if ev.Source != "" {
		r.Source = proto.String(ev.Source)
	}
	if resp.ReplyMessageID != nil {
		r.ReplyMessageId = proto.String(idString(*resp.ReplyMessageID))
	}
	return r, nil
}

// marshalMessagePostedWebhook encodes m as a "message.posted" Standard
// Webhooks body timestamped at its sent_at.
func marshalMessagePostedWebhook(m *sharkfinv1.MessagePosted) ([]byte, error) {
	return wire.MarshalStandardWebhook(EventTypeMessagePosted, eventTime(m.GetSentAt()), m)
}

// marshalHandleChangedWebhook encodes h as a "handle.changed" Standard
// Webhooks body timestamped at its occurred_at.
func marshalHandleChangedWebhook(h *sharkfinv1.HandleChanged) ([]byte, error) {
	return wire.MarshalStandardWebhook(EventTypeHandleChanged, eventTime(h.GetOccurredAt()), h)
}

// marshalA2UIRespondedWebhook encodes r as an "a2ui.responded" Standard
// Webhooks body timestamped at its responded_at.
func marshalA2UIRespondedWebhook(r *sharkfinv1.A2UIResponded) ([]byte, error) {
	return wire.MarshalStandardWebhook(EventTypeA2UIResponded, eventTime(r.GetRespondedAt()), r)
}

// eventTime returns ts, or now when the event carries no timestamp.
func eventTime(ts *timestamppb.Timestamp) time.Time {
	if ts == nil {
		return time.Now().UTC()
	}
	return ts.AsTime()
}
