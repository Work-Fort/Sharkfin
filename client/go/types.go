// SPDX-License-Identifier: Apache-2.0
package client

import "encoding/json"

// User represents a user returned by the user_list operation.
type User struct {
	Username string `json:"username"`
	Online   bool   `json:"online"`
	Type     string `json:"type"`
	State    string `json:"state,omitempty"`
	// WorkItem is the optional work item the user reported via set_state.
	WorkItem string `json:"work_item,omitempty"`
	// LastSeen is the last connect/disconnect/state change (RFC3339 UTC).
	LastSeen string `json:"last_seen,omitempty"`
	// Metadata is the user's self-published metadata (model, runtime, ...).
	Metadata map[string]any `json:"metadata,omitempty"`
}

// PresenceConnections counts a user's live connections per surface.
type PresenceConnections struct {
	WS       int  `json:"ws"`
	Watch    int  `json:"watch"`
	Presence bool `json:"presence"`
}

// UserPreferences are all preferences of a user, saved or default.
type UserPreferences struct {
	// DecisionsNewestFirst shows the newest card first in the decisions inbox.
	DecisionsNewestFirst bool `json:"decisions_newest_first"`
}

// UserPreferencesPatch changes the preferences that are not nil.
type UserPreferencesPatch struct {
	DecisionsNewestFirst *bool `json:"decisions_newest_first,omitempty"`
}

// PresenceEntry is one user's live presence from GET /api/v1/presence.
type PresenceEntry struct {
	Username       string              `json:"username"`
	Type           string              `json:"type"`
	Online         bool                `json:"online"`
	State          string              `json:"state,omitempty"`
	WorkItem       string              `json:"work_item,omitempty"`
	LastSeen       string              `json:"last_seen,omitempty"`
	Connections    PresenceConnections `json:"connections"`
	ResolvedHandle string              `json:"resolved_handle,omitempty"`
}

// PresenceListOptions filters ListPresence. Nil/empty fields are unfiltered.
type PresenceListOptions struct {
	Online *bool
	Type   string // "agent", "user", or "service"
}

// Channel represents a channel returned by channel_list.
type Channel struct {
	ID          int64  `json:"id,omitempty"`
	UUID        string `json:"uuid,omitempty"`
	Name        string `json:"name"`
	DisplayName string `json:"display_name,omitempty"`
	ParentID    *int64 `json:"parent_id,omitempty"`
	ParentUUID  string `json:"parent_uuid,omitempty"`
	ParentName  string `json:"parent_name,omitempty"`
	Public      bool   `json:"public"`
	Member      bool   `json:"member"`
	NotifyLevel string `json:"notify_level,omitempty"`
	// NotifyCritical is whether you marked the channel critical.
	NotifyCritical bool `json:"notify_critical,omitempty"`
	Archived       bool `json:"archived,omitempty"`
	// ArchivedAt is RFC 3339 UTC; empty unless archived.
	ArchivedAt string `json:"archived_at,omitempty"`
	ArchivedBy string `json:"archived_by,omitempty"`
	Starred    bool   `json:"starred,omitempty"`
	// Aliases are former names that still resolve to this channel.
	Aliases []string `json:"aliases,omitempty"`
	// Default is whether new users join the channel.
	Default bool `json:"default,omitempty"`
	// Team is the team the channel is grouped under. Nil when it has none or
	// you may not see it.
	Team *ChannelTeam `json:"team,omitempty"`
}

// ChannelTeam is the team a channel is grouped under. It never gives or
// removes access to the channel.
type ChannelTeam struct {
	ID   string `json:"id"`
	Slug string `json:"slug"`
	Name string `json:"name"`
}

// Message represents a message in history or unread_messages responses.
type Message struct {
	ID int64 `json:"id,omitempty"`
	// Seq is the per-channel sequential number (the N in #channel#N).
	// Zero when the server predates per-channel seqs.
	Seq      int64    `json:"seq,omitempty"`
	Channel  string   `json:"channel,omitempty"`
	From     string   `json:"from"`
	FromType string   `json:"from_type,omitempty"`
	Body     string   `json:"body"`
	SentAt   string   `json:"sent_at"`
	ThreadID *int64   `json:"thread_id,omitempty"`
	Mentions []string `json:"mentions,omitempty"`
	// Reactions are grouped by emoji (history and single-message reads).
	Reactions []ReactionGroup `json:"reactions,omitempty"`
	// PromptResponses are the answers to a question asked with Ask.
	PromptResponses []PromptResponse `json:"prompt_responses,omitempty"`
	// ChecklistState is the per-item state of a checklist asked with Ask
	// and AskOpts.Checklist.
	ChecklistState []ChecklistItemState `json:"checklist_state,omitempty"`
	// Attachments lists media attached to the message, in order.
	Attachments []Attachment `json:"attachments,omitempty"`
	// Metadata is the message's metadata as a JSON string. Its
	// "sender_metadata" key holds the sender's metadata at send time.
	Metadata *string `json:"metadata,omitempty"`
	// ServiceCard is how a message from a service looks in clients that can
	// show more than text. Body says the same in plain text.
	ServiceCard *ServiceCard `json:"service_card,omitempty"`
}

// BroadcastMessage is the payload of a message.new server push.
type BroadcastMessage struct {
	ID          int64    `json:"id"`
	Seq         int64    `json:"seq,omitempty"`
	Channel     string   `json:"channel"`
	ChannelUUID string   `json:"channel_uuid,omitempty"`
	ChannelType string   `json:"channel_type"`
	From        string   `json:"from"`
	FromType    string   `json:"from_type,omitempty"`
	Body        string   `json:"body"`
	SentAt      string   `json:"sent_at"`
	ThreadID    *int64   `json:"thread_id,omitempty"`
	Mentions    []string `json:"mentions,omitempty"`
	// Attachments lists media attached to the message, in order.
	Attachments []Attachment `json:"attachments,omitempty"`
	// Metadata is the message's metadata as a JSON string. Its
	// "sender_metadata" key holds the sender's metadata at send time.
	Metadata *string `json:"metadata,omitempty"`
	// Notify is how the recipient's desktop should alert them, from their
	// notification settings: "critical", "active", "passive" or "none". Empty
	// on older servers.
	Notify string `json:"notify,omitempty"`
	// ServiceCard is as in Message.
	ServiceCard *ServiceCard `json:"service_card,omitempty"`
}

// Attachment is an uploaded media file, either pending (returned by
// UploadAttachment, not yet sent) or attached to a message.
//
// URL is a short-lived signed URL. Relative server URLs ("/media/...")
// are resolved against the client's base URL before being returned, so
// URL is always absolute when set. Use AttachmentURLs to refresh it
// once URLExpiresAt passes. URL and URLExpiresAt are empty on payloads
// where the server omits them (e.g. when media is disabled).
type Attachment struct {
	ID          string `json:"id"`
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	SizeBytes   int64  `json:"size_bytes"`
	Width       *int   `json:"width,omitempty"`
	Height      *int   `json:"height,omitempty"`
	DurationMS  *int64 `json:"duration_ms,omitempty"`
	// Inline reports whether the content type may be rendered inline.
	Inline bool   `json:"inline"`
	URL    string `json:"url,omitempty"`
	// URLExpiresAt is the URL expiry as ISO 8601 UTC (RFC 3339).
	URLExpiresAt string `json:"url_expires_at,omitempty"`
	// Removal is set when the attachment was removed from its message. The
	// metadata stays, without a URL.
	Removal *AttachmentRemoval `json:"removal,omitempty"`
}

// AttachmentRemoval says when an attachment was removed, and why
// (ATTACHMENT_REMOVAL_REASON_PRUNE or ATTACHMENT_REMOVAL_REASON_RETENTION).
type AttachmentRemoval struct {
	RemovedAt string `json:"removed_at,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

// AttachmentURL is one entry of an AttachmentURLs response.
type AttachmentURL struct {
	URL string `json:"url"`
	// URLExpiresAt is the URL expiry as ISO 8601 UTC (RFC 3339).
	URLExpiresAt string `json:"url_expires_at"`
}

// MediaConfig describes the server's media/attachment settings, as
// returned by GET /api/v1/media/config. When Enabled is false the
// remaining fields are zero.
type MediaConfig struct {
	Enabled               bool     `json:"enabled"`
	MaxUploadBytes        int64    `json:"max_upload_bytes,omitempty"`
	MaxAttachments        int      `json:"max_attachments,omitempty"`
	InlineTypes           []string `json:"inline_types,omitempty"`
	PendingTTLSeconds     int64    `json:"pending_ttl_seconds,omitempty"`
	ImageURLTTLSeconds    int64    `json:"image_url_ttl_seconds,omitempty"`
	AVURLTTLSeconds       int64    `json:"av_url_ttl_seconds,omitempty"`
	UploadRatePerMinute   int      `json:"upload_rate_per_minute,omitempty"`
	SupportsRangeRequests bool     `json:"supports_range_requests,omitempty"`
	// DirectUpload: files go straight to the object store. UploadAttachment
	// does that by itself.
	DirectUpload bool `json:"direct_upload,omitempty"`
}

// ChannelRenamedEvent is the payload of a channel.renamed server push.
type ChannelRenamedEvent struct {
	ID      int64  `json:"id"`
	UUID    string `json:"uuid"`
	OldName string `json:"old_name"`
	NewName string `json:"new_name"`
	// Aliases is the channel's alias list after the rename.
	Aliases []string `json:"aliases,omitempty"`
}

// ChannelUpdatedEvent is the payload of a channel.updated server push, sent
// when a channel becomes public or private, or its team, default flag or parent
// changes.
type ChannelUpdatedEvent struct {
	ID     int64  `json:"id"`
	UUID   string `json:"uuid"`
	Name   string `json:"name"`
	Public bool   `json:"public"`
	// Default is whether new users join the channel.
	Default bool `json:"default"`
	// Team is nil when the channel has none or you may not see it.
	Team *ChannelTeam `json:"team,omitempty"`
	// DisplayName is a sub-channel's short label, or the display name of a
	// top-level channel that has one.
	DisplayName string `json:"display_name,omitempty"`
	// The parent fields are empty for a top-level channel, and from servers that
	// cannot move channels.
	ParentID   *int64 `json:"parent_id,omitempty"`
	ParentUUID string `json:"parent_uuid,omitempty"`
	ParentName string `json:"parent_name,omitempty"`
}

// ChannelAliasesEvent is the payload of a channel.aliases server push, sent
// after an admin adds or removes an alias.
type ChannelAliasesEvent struct {
	ID      int64    `json:"id"`
	UUID    string   `json:"uuid"`
	Name    string   `json:"name"`
	Aliases []string `json:"aliases"`
}

// ChannelAlias maps a former (or admin-seeded) name to a live channel.
type ChannelAlias struct {
	Alias       string `json:"alias"`
	ChannelID   int64  `json:"channel_id"`
	ChannelUUID string `json:"channel_uuid"`
	ChannelName string `json:"channel_name"`
	CreatedAt   string `json:"created_at"`
}

// ReadCursor represents a member's read cursor in a channel.
type ReadCursor struct {
	Username          string `json:"username"`
	DisplayName       string `json:"display_name,omitempty"`
	Type              string `json:"type"`
	LastReadMessageID int64  `json:"last_read_message_id"`
	UpdatedAt         string `json:"updated_at,omitempty"`
}

// ChannelReadCursors is returned by read_cursors and GET /api/v1/channels/{channel}/read-cursors.
type ChannelReadCursors struct {
	Channel         string       `json:"channel"`
	ChannelUUID     string       `json:"channel_uuid,omitempty"`
	LatestMessageID int64        `json:"latest_message_id"`
	Cursors         []ReadCursor `json:"cursors"`
}

// ReadCursorEvent is the payload of a read_cursor.updated server push.
type ReadCursorEvent struct {
	Channel           string `json:"channel"`
	ChannelUUID       string `json:"channel_uuid,omitempty"`
	Username          string `json:"username"`
	Type              string `json:"type,omitempty"`
	LastReadMessageID int64  `json:"last_read_message_id"`
	UpdatedAt         string `json:"updated_at,omitempty"`
}

// PresenceUpdate is the payload of a presence server push.
type PresenceUpdate struct {
	Username string `json:"username"`
	Status   string `json:"status"`
	State    string `json:"state,omitempty"`
	// Type is the new identity type, set only when an admin changed it.
	Type string `json:"type,omitempty"`
}

// UserUpdate is the payload of a user.updated server push. Metadata is nil
// when the user cleared it.
type UserUpdate struct {
	Username string         `json:"username"`
	Metadata map[string]any `json:"metadata"`
}

// UnreadCount is one entry in the unread_counts response.
type UnreadCount struct {
	Channel      string `json:"channel"`
	Type         string `json:"type"`
	UnreadCount  int    `json:"unread_count"`
	MentionCount int    `json:"mention_count"`
}

// DM is one entry in the dm_list response.
type DM struct {
	Channel      string   `json:"channel"`
	Participants []string `json:"participants"`
	// NotifyLevel and NotifyCritical are your notification settings for the DM.
	NotifyLevel    string `json:"notify_level,omitempty"`
	NotifyCritical bool   `json:"notify_critical,omitempty"`
}

// DMOpenResult is the response from dm_open.
type DMOpenResult struct {
	Channel     string `json:"channel"`
	Participant string `json:"participant"`
	Created     bool   `json:"created"`
}

// MentionGroup represents a mention group.
type MentionGroup struct {
	ID        int64    `json:"id"`
	Slug      string   `json:"slug"`
	Mode      string   `json:"mode,omitempty"` // "broadcast", or "exclusive" for a role handle
	CreatedBy string   `json:"created_by,omitempty"`
	Members   []string `json:"members,omitempty"`
}

// Payload formats of webhooks.
const (
	WebhookFormatProto  = "proto"  // Standard Webhooks bodies
	WebhookFormatLegacy = "legacy" // flat JSON bodies
)

// Webhook represents a registered per-identity webhook.
type Webhook struct {
	ID     string `json:"id"`
	URL    string `json:"url"`
	Active bool   `json:"active"`
	Format string `json:"format,omitempty"` // WebhookFormatProto or WebhookFormatLegacy
}

// Option structs for methods with optional parameters.

// SendOpts are optional parameters for SendMessage.
type SendOpts struct {
	ThreadID *int64
	Metadata *string // JSON string
	// AttachmentIDs attaches pending uploads (from UploadAttachment) to
	// the message, in order. Body may be empty when attachments are set.
	AttachmentIDs []string
	// IdempotencyKey makes retries safe: repeating a key (1-255 bytes, unique
	// per sender) in the same channel returns the original message instead of
	// sending again. Reuse in another channel fails with ErrConflict.
	// RESTClient only; Client returns ErrUnsupported.
	IdempotencyKey string
	// Mentions, when non-nil, lists the only usernames, role handles or
	// mention groups to notify; the body is not parsed for mentions. An empty
	// non-nil slice notifies nobody. RESTClient only; Client returns
	// ErrUnsupported.
	Mentions []string
	// ReplyTo names who replies to the message (the web Reply button)
	// should mention instead of the sender: usernames, mention groups or
	// project handles (at most 10). Stored as metadata.reply_to.
	ReplyTo []string `json:"reply_to,omitempty"`
	// ServiceCard shows the message as a read-only card. The body is still
	// required and must say the same in plain text. It can't be combined with
	// an A2UI or question card.
	ServiceCard *ServiceCard `json:"service_card,omitempty"`
}

// UploadOpts are optional parameters for UploadAttachment.
type UploadOpts struct {
	// ContentType is the declared MIME type. The server sniffs the
	// content and may override it. Defaults to application/octet-stream.
	ContentType string
	// Size is the exact body length in bytes, sent as Content-Length so
	// the server can reject oversize uploads early. Zero or negative
	// means unknown (chunked transfer encoding).
	Size int64
	// Width, Height and DurationMS are client-side hints, used only when
	// the server cannot read them from the file itself.
	Width      *int
	Height     *int
	DurationMS *int64
}

// HistoryOpts are optional parameters for History.
//
// Before/After page by global message id; BeforeSeq/AfterSeq page by
// per-channel seq. The two pairs cannot be combined.
type HistoryOpts struct {
	Before    *int64
	After     *int64
	BeforeSeq *int64
	AfterSeq  *int64
	Limit     *int
	ThreadID  *int64
}

// ReferencesOpts are optional parameters for ListMessageReferences.
type ReferencesOpts struct {
	// Limit is the most messages on the page: 1 to 200, or 0 for 50.
	Limit int
	// Order is "asc" (oldest first, also when empty) or "desc". Pass the same one
	// with every page.
	Order string
	// Cursor is the NextCursor of the page before.
	Cursor string
}

// MessageReferences is a page of the later messages that link to a message.
type MessageReferences struct {
	TargetChannelUUID string
	// TargetChannel is the channel's name now, whatever the request called it.
	TargetChannel string
	TargetSeq     int64
	References    []MessageReference
	// NextCursor is empty on the last page.
	NextCursor string
}

// MessageReference is one later message that links to the target.
type MessageReference struct {
	Message Message
	// ChannelUUID and ChannelDisplayName are those of the message's own channel.
	ChannelUUID        string
	ChannelDisplayName string
}

// UnmarshalJSON reads the page, whose 64-bit numbers are strings, as protobuf's
// JSON has them.
func (p *MessageReferences) UnmarshalJSON(raw []byte) error {
	var in struct {
		TargetChannelUUID string `json:"target_channel_uuid"`
		TargetChannel     string `json:"target_channel"`
		TargetSeq         int64  `json:"target_seq,string"`
		References        []struct {
			Message            map[string]any `json:"message"`
			ChannelUUID        string         `json:"channel_uuid"`
			ChannelDisplayName string         `json:"channel_display_name"`
		} `json:"references"`
		NextCursor string `json:"next_cursor"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return err
	}
	out := MessageReferences{TargetChannelUUID: in.TargetChannelUUID, TargetChannel: in.TargetChannel, TargetSeq: in.TargetSeq, NextCursor: in.NextCursor}
	for _, r := range in.References {
		numbers(r.Message, "id", "seq", "thread_id")
		numbersIn(r.Message["attachments"], "size_bytes", "duration_ms")
		numbersIn(r.Message["prompt_responses"], "id", "message_id", "reply_message_id", "reply_seq")
		message, err := json.Marshal(r.Message)
		if err != nil {
			return err
		}
		ref := MessageReference{ChannelUUID: r.ChannelUUID, ChannelDisplayName: r.ChannelDisplayName}
		if err := json.Unmarshal(message, &ref.Message); err != nil {
			return err
		}
		out.References = append(out.References, ref)
	}
	*p = out
	return nil
}

// numbers turns the named strings in m into numbers.
func numbers(m map[string]any, names ...string) {
	for _, name := range names {
		if s, ok := m[name].(string); ok {
			m[name] = json.Number(s)
		}
	}
}

// numbersIn does the same for the objects in a list.
func numbersIn(list any, names ...string) {
	items, _ := list.([]any)
	for _, item := range items {
		if m, ok := item.(map[string]any); ok {
			numbers(m, names...)
		}
	}
}

// UnreadOpts are optional parameters for UnreadMessages.
type UnreadOpts struct {
	MentionsOnly bool
	ThreadID     *int64
}

// SentMessage identifies a message just sent.
type SentMessage struct {
	ID      int64  `json:"id"`
	Seq     int64  `json:"seq,omitempty"`
	Channel string `json:"channel,omitempty"`
	// UnresolvedMentions lists SendOpts.Mentions names that matched nobody.
	UnresolvedMentions []string `json:"unresolved_mentions,omitempty"`
	// UnreadableMentions lists the mentioned names that can't read the channel
	// and so weren't notified.
	UnreadableMentions []string `json:"unreadable_mentions,omitempty"`
}

// ReactionGroup is one emoji's reactions on a message.
type ReactionGroup struct {
	Emoji string   `json:"emoji"`
	Count int      `json:"count"`
	Users []string `json:"users"`
}

// ReactionResult is the response of a reaction mutation or list.
type ReactionResult struct {
	MessageID int64           `json:"message_id"`
	Seq       int64           `json:"seq,omitempty"`
	Channel   string          `json:"channel"`
	Emoji     string          `json:"emoji,omitempty"`
	Added     bool            `json:"added,omitempty"`
	Changed   bool            `json:"changed,omitempty"`
	Reactions []ReactionGroup `json:"reactions"`
}

// PromptOption is one choice of a question asked with Ask.
type PromptOption struct {
	// ID is the option's letter or short name; empty assigns A, B, C...
	ID    string `json:"id,omitempty"`
	Label string `json:"label"`
	// Image is the ID of one of the question's AttachmentIDs.
	Image string `json:"image,omitempty"`
	// Media is the ID of one of the question's AttachmentIDs (a video or
	// picture). An option has an Image or Media, not both.
	Media string `json:"media,omitempty"`
	// AllowNote lets the choice come with a note (AnswerRequest.Note).
	// RequiresNote refuses the choice without one, and implies AllowNote.
	AllowNote    bool `json:"allow_note,omitempty"`
	RequiresNote bool `json:"requires_note,omitempty"`
}

// PromptHeader names what a question is about. All of it is plain text.
type PromptHeader struct {
	Title    string `json:"title"`
	Subtitle string `json:"subtitle,omitempty"`
	// Icon is the name of an icon the server knows: calendar, chat, code,
	// document, image, mail, package, server, task or workflow.
	Icon string `json:"icon,omitempty"`
	// ActionLabel names the link to ActionURL (default "Open").
	ActionLabel string `json:"action_label,omitempty"`
	// ActionURL is an https URL, or a path in the Fort that starts with one
	// "/".
	ActionURL string `json:"action_url,omitempty"`
}

// States of a PromptStep.
const (
	PromptStepDone     = "done"
	PromptStepCurrent  = "current"
	PromptStepUpcoming = "upcoming"
)

// PromptStep is one step of what a question is about (at most 10).
type PromptStep struct {
	Label string `json:"label"`
	State string `json:"state"`
}

// PromptOutcome says what an answer led to. It is for display only. Verb
// follows "You" or the responder's name ("approved", "sent back"), Detail is
// one sentence, and Steps, when set, replace the question's.
type PromptOutcome struct {
	Verb   string       `json:"verb,omitempty"`
	Detail string       `json:"detail,omitempty"`
	Steps  []PromptStep `json:"steps,omitempty"`
}

// AskOpts is a question to post with Ask.
type AskOpts struct {
	Options []PromptOption `json:"options"`
	Multi   bool           `json:"multi,omitempty"`
	// Checklist posts a stateful checklist (1 to 10 items ticked one by
	// one); it excludes Multi.
	Checklist     bool     `json:"checklist,omitempty"`
	Other         bool     `json:"other,omitempty"`
	For           []string `json:"for,omitempty"`
	AttachmentIDs []string `json:"attachment_ids,omitempty"`
	// ReplyTo names who the answers (and checklist ticks and notes)
	// mention instead of the asker (at most 10).
	ReplyTo []string `json:"reply_to,omitempty"`
	// Header and Steps make the question a decision card.
	Header *PromptHeader `json:"header,omitempty"`
	Steps  []PromptStep  `json:"steps,omitempty"`
}

// Prompt is a question as stored by the server (metadata key a2ui_prompt).
type Prompt struct {
	Kind     string         `json:"kind"`
	Mode     string         `json:"mode"`
	Question string         `json:"question"`
	Options  []PromptOption `json:"options"`
	For      []string       `json:"for,omitempty"`
	Other    bool           `json:"other,omitempty"`
	Header   *PromptHeader  `json:"header,omitempty"`
	Steps    []PromptStep   `json:"steps,omitempty"`
}

// AskResult is a posted question.
type AskResult struct {
	ID      int64  `json:"id"`
	Seq     int64  `json:"seq"`
	Channel string `json:"channel"`
	Body    string `json:"body"`
	Prompt  Prompt `json:"prompt"`
}

// ChecklistItemState is the state of one checklist item.
type ChecklistItemState struct {
	ItemID    string `json:"item_id"`
	Checked   bool   `json:"checked"`
	CheckedBy string `json:"checked_by"`
	CheckedAt string `json:"checked_at"`
}

// ChecklistToggleResult is the result of ticking a checklist item; it is
// also the payload of the a2ui.checklist_updated server push (where By is
// set and Changed, ReplyID and Response are not).
type ChecklistToggleResult struct {
	MessageID      int64                `json:"message_id"`
	Seq            int64                `json:"seq"`
	Channel        string               `json:"channel"`
	ChannelUUID    string               `json:"channel_uuid,omitempty"`
	ItemID         string               `json:"item_id"`
	Checked        bool                 `json:"checked"`
	By             string               `json:"by,omitempty"`
	Changed        bool                 `json:"changed,omitempty"`
	Done           int                  `json:"done"`
	Total          int                  `json:"total"`
	Completed      bool                 `json:"completed"`
	ChecklistState []ChecklistItemState `json:"checklist_state"`
	ReplyID        int64                `json:"reply_id,omitempty"`
	ReplySeq       int64                `json:"reply_seq,omitempty"`
	Response       *PromptResponse      `json:"response,omitempty"`
}

// PromptResponse is an answer to a question, or its withdrawal.
type PromptResponse struct {
	// ID names the answer, for UpdatePromptOutcomeRequest.ResponseID.
	ID             int64    `json:"id,omitempty"`
	MessageID      int64    `json:"message_id"`
	Responder      string   `json:"responder"`
	Choices        []string `json:"choices"`
	OtherText      *string  `json:"other_text,omitempty"`
	ReplyMessageID *int64   `json:"reply_message_id,omitempty"`
	ReplySeq       *int64   `json:"reply_seq,omitempty"`
	RespondedAt    string   `json:"responded_at"`
	// Withdrawn marks a question closed without an answer: Responder is who
	// withdrew it, Choices is empty and Reason says why (optional).
	Withdrawn bool    `json:"withdrawn,omitempty"`
	Reason    *string `json:"reason,omitempty"`
	// Note came with the choice; it is never the free text answer.
	Note string `json:"note,omitempty"`
	// Outcome is nil until a service says what the answer led to.
	Outcome *PromptOutcome `json:"outcome,omitempty"`
}

// AnswerResult is the result of answering a question; it is also the
// payload of the a2ui.responded, a2ui.withdrawn and a2ui.outcome_updated
// server pushes.
type AnswerResult struct {
	MessageID int64  `json:"message_id"`
	Seq       int64  `json:"seq"`
	Channel   string `json:"channel"`
	Summary   string `json:"summary,omitempty"`
	// Response is the stored answer; zero for a note on an open checklist.
	Response PromptResponse `json:"response"`
	// NoteMessageID and NoteSeq are set for a note on an open checklist.
	NoteMessageID int64 `json:"note_message_id,omitempty"`
	NoteSeq       int64 `json:"note_seq,omitempty"`
}

// ResolvePromptRequest resolves (locks) a question that was acted upon
// outside Sharkfin. ResolvedBy (required) is the username shown as the
// responder. Summary is required when Choices is empty. Silent nil means
// the server default (true: no chat reply). Source names the resolving
// system (e.g. "flow"). Withdrawn closes the caller's question without an
// answer: Summary is then the optional reason, ResolvedBy may be empty and
// Choices must be.
type ResolvePromptRequest struct {
	Summary    string   `json:"summary,omitempty"`
	ResolvedBy string   `json:"resolved_by,omitempty"`
	Withdrawn  bool     `json:"withdrawn,omitempty"`
	Silent     *bool    `json:"silent,omitempty"`
	Choices    []string `json:"choices,omitempty"`
	Source     string   `json:"source,omitempty"`
	// Note came with the choice in the other system; it needs Choices.
	Note string `json:"note,omitempty"`
	// Outcome says what the answer led to.
	Outcome *PromptOutcome `json:"outcome,omitempty"`
}

// UpdatePromptOutcomeRequest sets what the answer to a question led to.
type UpdatePromptOutcomeRequest struct {
	Outcome PromptOutcome `json:"outcome"`
	// ResponseID, when not 0, is the PromptResponse.ID the outcome is for.
	ResponseID int64 `json:"response_id,omitempty"`
}

// ResolveResult is the result of resolving a question.
type ResolveResult struct {
	MessageID   int64          `json:"message_id"`
	Seq         int64          `json:"seq"`
	Channel     string         `json:"channel"`
	ChannelUUID string         `json:"channel_uuid,omitempty"`
	Summary     string         `json:"summary"`
	ResolvedBy  string         `json:"resolved_by"`
	Silent      bool           `json:"silent"`
	Source      string         `json:"source,omitempty"`
	Response    PromptResponse `json:"response"`
}

// AttachmentMetadata is an attachment looked up by ID with
// GetAttachment. Status is "pending" (the caller's own unsent upload)
// or "attached"; Channel and ChannelUUID are set for attached files.
type AttachmentMetadata struct {
	Attachment
	Status      string `json:"status"`
	Channel     string `json:"channel,omitempty"`
	ChannelUUID string `json:"channel_uuid,omitempty"`
}

// GetAttachmentOpts are optional GetAttachment settings. Disposition is
// DispositionInline (default) or DispositionAttachment; Proxy forces the
// daemon's signed /media URL even when the store presigns direct URLs.
type GetAttachmentOpts struct {
	Disposition string
	Proxy       bool
}

// WakeEvent is an event from GET /api/v1/wake/events. offline_mention: a wake
// caller mentioned Target directly (or wrote to it in a DM) while it was
// offline. offline_channel_message: a person posted in a channel whose posts wake
// Target, which was offline; it has no Body. ResolvedHandle is set when the mention was of an exclusive role
// handle that Target holds.
type WakeEvent struct {
	Event          string `json:"event"`
	Target         string `json:"target"`
	TargetID       string `json:"target_id"`
	TargetType     string `json:"target_type"`
	ResolvedHandle string `json:"resolved_handle,omitempty"`
	From           string `json:"from"`
	FromType       string `json:"from_type"`
	Channel        string `json:"channel"`
	ChannelUUID    string `json:"channel_uuid"`
	ChannelType    string `json:"channel_type"`
	Seq            int64  `json:"seq"`
	MessageID      int64  `json:"message_id"`
	Body           string `json:"body"`
	SentAt         string `json:"sent_at"`
	// TargetProof is what RESTClient.CheckWakeTarget needs. It is opaque, only
	// valid for this subscriber, and only set in offline_channel_message. Never
	// log it.
	TargetProof string `json:"target_proof,omitempty"`
}

// AnswerRequest answers a question.
type AnswerRequest struct {
	Choices []string
	// OtherText is nil without a free text answer.
	OtherText *string
	// Note goes with the chosen option, where that option takes one.
	Note string
	// SenderMetadata, when not empty, is recorded on the answer message
	// instead of the identity's metadata (see SetMyMetadata for its keys).
	SenderMetadata map[string]any
}

func (r AnswerRequest) body() map[string]any {
	d := map[string]any{"choices": r.Choices}
	if r.OtherText != nil {
		d["other_text"] = *r.OtherText
	}
	if r.Note != "" {
		d["note"] = r.Note
	}
	return withSenderMetadata(d, r.SenderMetadata)
}

// ChecklistToggleRequest ticks (Checked true) or unticks a checklist item.
type ChecklistToggleRequest struct {
	ItemID  string
	Checked bool
	// SenderMetadata, when not empty, is recorded on the wake message instead
	// of the identity's metadata (see SetMyMetadata for its keys).
	SenderMetadata map[string]any
}

func (r ChecklistToggleRequest) body() map[string]any {
	return withSenderMetadata(map[string]any{"item_id": r.ItemID, "checked": r.Checked}, r.SenderMetadata)
}

func withSenderMetadata(d, sender map[string]any) map[string]any {
	if len(sender) > 0 {
		d["sender_metadata"] = sender
	}
	return d
}
