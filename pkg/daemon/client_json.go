// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// clientJSON writes a generated message as the JSON that Sharkfin's clients
// read. The wire helpers can't: they write int64 as a string, and leave out
// false, 0, "" and empty lists, which clients expect for the fields in
// alwaysSent.
type clientJSON struct {
	msg proto.Message
	// always are fields that this answer sends also when they are empty, on top
	// of alwaysSent.
	always []string
	// raw replaces fields: open documents, which must keep their exact JSON.
	raw map[string]any
}

func (c clientJSON) MarshalJSON() ([]byte, error) {
	return appendClientMessage(nil, c.msg.ProtoReflect(), c.always, c.raw)
}

// clientValue returns v, or its clientJSON when it is a generated message.
func clientValue(v any) any {
	if _, ok := v.(json.Marshaler); ok {
		return v
	}
	if m, ok := v.(proto.Message); ok {
		return clientJSON{msg: m}
	}
	return v
}

// clientList is a bare array of generated messages, [] when there are none.
func clientList[T proto.Message](list []T, always ...string) []clientJSON {
	out := make([]clientJSON, len(list))
	for i, m := range list {
		out[i] = clientJSON{msg: m, always: always}
	}
	return out
}

func marshalClient(v any) ([]byte, error) { return json.Marshal(clientValue(v)) }

// alwaysSent lists, by message of workfort.sharkfin.v1, the fields that clients
// get also when they are empty. Other empty fields are left out; an optional
// field is sent whenever it is set.
var alwaysSent = func() map[protoreflect.Name][]string {
	out := map[protoreflect.Name][]string{}
	for name, fields := range map[protoreflect.Name]string{
		"A2UICardAction":                      "action_id message_id name revision seq text",
		"ActOnCardResponse":                   "action_id message_id seq channel revision",
		"AddReactionResponse":                 "message_id seq channel emoji added changed reactions",
		"AnswerQuestionResponse":              "message_id seq channel summary",
		"ArchiveChannelResponse":              "id uuid name public archived",
		"AskQuestionResponse":                 "id seq channel body",
		"Attachment":                          "id filename content_type size_bytes inline",
		"AttachmentDetails":                   "id filename content_type size_bytes inline status",
		"AttachmentShareExistsError":          "error active token url expires_at created_at",
		"AttachmentShareLink":                 "token url expires_at created_at",
		"AttachmentUrl":                       "url url_expires_at",
		"BatchListReactionsResponse":          "messages",
		"CardConfirmationRequired":            "error",
		"CardProblem":                         "code path message",
		"CardRevision":                        "message_id seq channel revision latest_revision",
		"CardUpdated":                         "channel channel_type message_id revision seq updated_at",
		"ChannelAlias":                        "alias channel_id channel_uuid channel_name created_at",
		"ChannelAliasesChanged":               "id uuid name aliases",
		"ChannelArchived":                     "id uuid name archived_by",
		"ChannelMessage":                      "id seq from from_type body sent_at",
		"ChannelRecord":                       "uuid name public member",
		"ChannelRenamed":                      "id uuid old_name new_name aliases",
		"ChannelStar":                         "channel uuid type starred",
		"ChannelTeam":                         "id slug name",
		"ChannelUpdated":                      "id uuid name",
		"ChannelWatch":                        "channel notify_level",
		"ChatIdentity":                        "id username type role deactivated",
		"ChatIdentityActivation":              "username deactivated",
		"ChatRole":                            "name built_in permissions",
		"ChatUser":                            "username online type",
		"ChecklistItemState":                  "item_id checked checked_by",
		"ChecklistUpdated":                    "channel channel_type message_id seq item_id checked by done total completed checklist_state",
		"ClientCapabilities":                  "permissions",
		"CreateAttachmentUrlsResponse":        "urls",
		"CreateChannelResponse":               "id uuid name public",
		"CreateMentionGroupResponse":          "id slug",
		"DirectMessage":                       "channel participant notify_level",
		"GetAttachmentShareResponse":          "active can_share",
		"GetMessageStatsResponse":             "days time_zone daily hourly channels",
		"GetServerSettingsResponse":           "settings",
		"GetSharkfinPolicyResponse":           "source version policy_raw",
		"Handle":                              "slug mode",
		"HandleHolderChange":                  "slug changed",
		"ImportSharkfinPolicyResponse":        "source active_in_memory version updated_by note created_at",
		"InvalidCardError":                    "error errors",
		"ListCardErrorsResponse":              "message_id seq channel revision latest_revision errors",
		"ListChannelsResponse":                "channels",
		"ListChatIdentitiesResponse":          "identities",
		"ListChatRolesResponse":               "roles",
		"ListChatUsersResponse":               "users",
		"ListDirectMessagesResponse":          "dms",
		"ListFeedResponse":                    "messages has_more",
		"ListHandlesResponse":                 "handles",
		"ListMentionGroupsResponse":           "groups",
		"ListMessagesResponse":                "channel messages",
		"ListReactionsResponse":               "message_id seq channel reactions",
		"ListReadCursorsResponse":             "channel latest_message_id cursors",
		"ListSharkfinPolicyRevisionsResponse": "revisions",
		"ListUnreadCountsResponse":            "counts",
		"ListUnreadMessagesResponse":          "messages",
		"ListUserPresenceResponse":            "users",
		"LinkPreview":                         "url title card_type",
		"MessageLinkPreviewsUpdated":          "channel message_id seq link_previews link_previews_pending link_previews_removed",
		"MentionGroup":                        "id slug mode",
		"MessageSeqMap":                       "cutoff_max_id channels",
		"MessageStatsChannel":                 "uuid name count",
		"MessageStatsDay":                     "date count total",
		"MessageStatsSenders":                 "people agents services",
		"MessageStatsTotal":                   "count previous",
		"MessageWebhook":                      "id url active format",
		"MoveChannelResponse":                 "id uuid name public",
		"MyMetadataResponse":                  "username",
		"NewMessage":                          "id seq channel channel_type from from_type body sent_at notify",
		"NotificationModes":                   "desktop_mode mobile_mode default_channel_notify_level",
		"OpenDirectMessageResponse":           "channel participant created",
		"PresenceChanged":                     "username status",
		"PresenceConnections":                 "ws watch presence",
		"PresenceMessageNotice":               "channel channel_type from message_id",
		"PromptHeader":                        "title",
		"PromptOutcomeUpdated":                "channel channel_type message_id seq",
		"PromptStep":                          "label state",
		"QuestionAnswer":                      "message_id responder choices",
		"QuestionClosed":                      "channel channel_type message_id seq",
		"QuestionOption":                      "id label",
		"QuestionPrompt":                      "kind mode question options",
		"ReactionChanged":                     "channel channel_type message_id seq emoji username reactions",
		"ReactionGroup":                       "emoji count users",
		"ReactionWakeModes":                   "mode channels",
		"ReadCursor":                          "username type last_read_message_id",
		"ReadCursorMoved":                     "channel username last_read_message_id",
		"RenameChannelResponse":               "id uuid old_name new_name public",
		"RenamedSubChannel":                   "id uuid old_name new_name",
		"ResolveQuestionResponse":             "message_id seq channel summary resolved_by silent",
		"RewriteMessageRefsResponse":          "cutoff_max_id dry_run applied scanned changed_messages replacements samples",
		"RewrittenMessageSample":              "id before after",
		"SendMessageResponse":                 "id seq channel",
		"SetChannelDefaultResponse":           "id uuid name",
		"SetChannelDisplayNameResponse":       "id uuid name display_name",
		"SetChannelNotifyResponse":            "channel notify_level notify_critical",
		"SetChannelTeamResponse":              "id uuid name",
		"SetChannelVisibilityResponse":        "id uuid name public",
		"SetChatIdentityRoleResponse":         "username role",
		"SetChatIdentityTypeResponse":         "username type",
		"SetServerSettingResponse":            "key value",
		"SetSharkfinPolicyResponse":           "source version updated_by note created_at",
		"SharkfinApiKey":                      "id name principal key_prefix scopes created_at",
		"SharkfinHealth":                      "status checks",
		"SharkfinHealthCheck":                 "status",
		"SharkfinPolicy":                      "groups channels",
		"SharkfinPolicyChannelRule":           "channel",
		"SharkfinPolicyDirectMessageRule":     "from to",
		"SharkfinPolicyHandleRule":            "handle",
		"SharkfinPolicyRevision":              "version updated_by created_at",
		"SharkfinPolicyTestResult":            "name passed got want",
		"SocketError":                         "message",
		"SocketVersion":                       "version",
		"StaleCardError":                      "error latest_revision",
		"StoredCardAction":                    "id message_id seq channel revision actor name source_component_id",
		"ToggleChecklistItemResponse":         "message_id seq channel item_id checked changed done total completed checklist_state",
		"UnreadCount":                         "channel type unread_count mention_count",
		"UpdateCardResponse":                  "message_id seq channel revision",
		"UpdatePromptOutcomeResponse":         "message_id seq channel",
		"UserPreferences":                     "decisions_newest_first",
		"UserPresence":                        "username type online",
		"UserUpdated":                         "username",
		"ValidateSharkfinPolicyResponse":      "valid",
	} {
		out[name] = strings.Fields(fields)
	}
	return out
}()

// writesJSONNames are the messages whose keys clients know by json_name: Sharkfin
// wrote them before as Go field names ("Passed").
var writesJSONNames = map[protoreflect.Name]bool{"SharkfinPolicyTestResult": true}

func appendClientMessage(b []byte, m protoreflect.Message, always []string, raw map[string]any) ([]byte, error) {
	switch v := m.Interface().(type) {
	case *timestamppb.Timestamp:
		return appendJSON(b, v.AsTime())
	case *structpb.Struct, *structpb.Value, *structpb.ListValue:
		return appendJSON(b, v)
	}
	desc := m.Descriptor()
	sent := alwaysSent[desc.Name()]
	used := 0
	b = append(b, '{')
	first := true
	for i := range desc.Fields().Len() {
		fd := desc.Fields().Get(i)
		name := string(fd.Name())
		doc, replaced := raw[name]
		if replaced {
			used++
		} else if !m.Has(fd) && (fd.HasPresence() || (!slices.Contains(sent, name) && !slices.Contains(always, name))) {
			continue
		}
		if !first {
			b = append(b, ',')
		}
		first = false
		key := name
		if writesJSONNames[desc.Name()] {
			key = fd.JSONName()
		}
		b = append(append(append(b, '"'), key...), '"', ':')
		var err error
		if replaced {
			b, err = appendJSON(b, doc)
		} else {
			b, err = appendClientField(b, fd, m.Get(fd))
		}
		if err != nil {
			return nil, fmt.Errorf("%s.%s: %w", desc.Name(), name, err)
		}
	}
	if used != len(raw) {
		return nil, fmt.Errorf("%s: raw names a field it doesn't have", desc.Name())
	}
	return append(b, '}'), nil
}

func appendClientField(b []byte, fd protoreflect.FieldDescriptor, v protoreflect.Value) ([]byte, error) {
	var err error
	switch {
	case fd.IsMap():
		entries := map[string]json.RawMessage{} // encoding/json sorts the keys
		v.Map().Range(func(k protoreflect.MapKey, v protoreflect.Value) bool {
			var e []byte
			e, err = appendClientScalar(nil, fd.MapValue(), v)
			entries[k.String()] = e
			return err == nil
		})
		if err != nil {
			return nil, err
		}
		return appendJSON(b, entries)
	case fd.IsList():
		b = append(b, '[')
		for i := range v.List().Len() {
			if i > 0 {
				b = append(b, ',')
			}
			if b, err = appendClientScalar(b, fd, v.List().Get(i)); err != nil {
				return nil, err
			}
		}
		return append(b, ']'), nil
	default:
		return appendClientScalar(b, fd, v)
	}
}

func appendClientScalar(b []byte, fd protoreflect.FieldDescriptor, v protoreflect.Value) ([]byte, error) {
	if fd.Message() != nil {
		return appendClientMessage(b, v.Message(), nil, nil)
	}
	if e := fd.Enum(); e != nil {
		if value := e.Values().ByNumber(v.Enum()); value != nil {
			return appendJSON(b, string(value.Name()))
		}
	}
	return appendJSON(b, v.Interface())
}

func appendJSON(b []byte, v any) ([]byte, error) {
	enc, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return append(b, bytes.TrimSpace(enc)...), nil
}
