// SPDX-License-Identifier: Apache-2.0
package client

// User represents a user returned by the user_list operation.
type User struct {
	Username string `json:"username"`
	Online   bool   `json:"online"`
	Type     string `json:"type"`
	State    string `json:"state,omitempty"`
}

// Channel represents a channel returned by channel_list.
type Channel struct {
	UUID   string `json:"uuid,omitempty"`
	Name   string `json:"name"`
	Public bool   `json:"public"`
	Member bool   `json:"member"`
}

// Message represents a message in history or unread_messages responses.
type Message struct {
	ID       int64    `json:"id,omitempty"`
	Channel  string   `json:"channel,omitempty"`
	From     string   `json:"from"`
	FromType string   `json:"from_type,omitempty"`
	Body     string   `json:"body"`
	SentAt   string   `json:"sent_at"`
	ThreadID *int64   `json:"thread_id,omitempty"`
	Mentions []string `json:"mentions,omitempty"`
}

// BroadcastMessage is the payload of a message.new server push.
type BroadcastMessage struct {
	ID          int64    `json:"id"`
	Channel     string   `json:"channel"`
	ChannelUUID string   `json:"channel_uuid,omitempty"`
	ChannelType string   `json:"channel_type"`
	From        string   `json:"from"`
	FromType    string   `json:"from_type,omitempty"`
	Body        string   `json:"body"`
	SentAt      string   `json:"sent_at"`
	ThreadID    *int64   `json:"thread_id,omitempty"`
	Mentions    []string `json:"mentions,omitempty"`
}

// ChannelRenamedEvent is the payload of a channel.renamed server push.
type ChannelRenamedEvent struct {
	ID      int64  `json:"id"`
	UUID    string `json:"uuid"`
	OldName string `json:"old_name"`
	NewName string `json:"new_name"`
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
	CreatedBy string   `json:"created_by,omitempty"`
	Members   []string `json:"members,omitempty"`
}

// Webhook represents a registered per-identity webhook.
type Webhook struct {
	ID     string `json:"id"`
	URL    string `json:"url"`
	Active bool   `json:"active"`
}

// Option structs for methods with optional parameters.

// SendOpts are optional parameters for SendMessage.
type SendOpts struct {
	ThreadID *int64
	Metadata *string // JSON string
}

// HistoryOpts are optional parameters for History.
type HistoryOpts struct {
	Before   *int64
	After    *int64
	Limit    *int
	ThreadID *int64
}

// UnreadOpts are optional parameters for UnreadMessages.
type UnreadOpts struct {
	MentionsOnly bool
	ThreadID     *int64
}
