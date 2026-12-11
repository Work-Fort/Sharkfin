// SPDX-License-Identifier: Apache-2.0
package domain

import (
	"errors"
	"time"
)

// ErrSessionNotFound is returned when a session token hash does not exist.
var ErrSessionNotFound = errors.New("session not found")

type Identity struct {
	ID          string // Internal stable UUID (never changes after creation)
	AuthID      string // External subject UUID (may change if user is recreated)
	Username    string
	DisplayName string
	Type        string // "user", "agent", "service"
	Role        string
	CreatedAt   time.Time
}

type Channel struct {
	ID        int64
	Name      string
	Public    bool
	Type      string // "channel" or "dm"
	CreatedAt time.Time
}

type ChannelWithMembership struct {
	Channel
	Member bool
}

type Message struct {
	ID         int64
	ChannelID  int64
	IdentityID string // was UserID int64
	From       string
	FromType   string
	Body       string
	ThreadID   *int64
	Mentions   []string
	Metadata   *string // JSON string, nullable
	CreatedAt  time.Time
}

// NotificationMessage is a message with channel metadata for notification replay.
type NotificationMessage struct {
	Message
	ChannelName string
	ChannelType string
}

// Session represents a revocable long-lived authentication session.
type Session struct {
	TokenHash  string
	IdentityID string
	AuthMethod string
	Groups     []string
	CreatedAt  time.Time
	ExpiresAt  time.Time
	LastUsedAt time.Time
	RevokedAt  *time.Time
}

type IdentityWebhook struct {
	ID         string
	IdentityID string
	URL        string
	Active     bool
}

type UnreadCount struct {
	ChannelID    int64
	Channel      string
	UnreadCount  int
	MentionCount int
	Type         string
}

type DMInfo struct {
	ChannelID     int64
	ChannelName   string
	OtherUsername string // removed OtherUserID — not needed
}

type AllDMInfo struct {
	ChannelID     int64
	ChannelName   string
	User1Username string // removed User1ID, User2ID — not needed
	User2Username string
}

type Role struct {
	Name    string
	BuiltIn bool
}

type MentionGroup struct {
	ID        int64     `json:"id"`
	Slug      string    `json:"slug"`
	CreatedBy string    `json:"created_by,omitempty"`
	Members   []string  `json:"members,omitempty"`
	CreatedAt time.Time `json:"created_at,omitempty"`
}

// Event type constants.
const (
	EventMessageNew     = "message.new"
	EventPresenceUpdate = "presence.update"
)

// MessageEvent is the payload for EventMessageNew.
type MessageEvent struct {
	ChannelName string
	ChannelType string // "channel" or "dm"
	From        string
	FromType    string // "user", "agent", or "service"
	Body        string
	MessageID   int64
	SentAt      time.Time
	Mentions    []string
	ThreadID    *int64
	Metadata    *string // JSON string, opaque
}
