// SPDX-License-Identifier: Apache-2.0
package backup

import (
	"time"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// BackupStore is an alias for domain.BackupStore, re-exported from this package
// for backward compatibility with existing callers (cmd/backup, tests).
// The canonical definition lives in pkg/domain/ports.go so that any reader of
// the central ports file sees the full production storage contract.
type BackupStore = domain.BackupStore

// Backup is the top-level JSON-serializable backup format.
type Backup struct {
	Version        int                 `json:"version"`
	ExportedAt     time.Time           `json:"exported_at"`
	Users          []BackupUser        `json:"users"`
	Channels       []BackupChannel     `json:"channels"`
	ChannelMembers map[string][]string `json:"channel_members"`
	// CriticalMembers are the members who marked a channel or DM critical, by
	// channel name. Older backups lack it, and restore no one as critical.
	CriticalMembers map[string][]BackupCriticalMember `json:"critical_members,omitempty"`
	Messages        []BackupMessage                   `json:"messages"`
	Roles           []BackupRole                      `json:"roles"`
	RolePermissions map[string][]string               `json:"role_permissions"`
	Settings        map[string]string                 `json:"settings"`
	DMs             []BackupDM                        `json:"dms"`
	// MediaShareLinks are the public links to attachments, active or not.
	// Older backups lack them, and restore none.
	MediaShareLinks []BackupMediaShareLink `json:"media_share_links,omitempty"`
	// MessageReferences are the links to other messages, as they were resolved.
	// Older backups lack it (nil): then only links beyond doubt are resolved.
	MessageReferences []BackupMessageReference `json:"message_references"`
	// SidebarOrders are the users' orders of sub-channels. Older backups lack
	// them, and restore every sub-channel in alphabetical order.
	SidebarOrders []BackupSidebarOrder `json:"sidebar_orders,omitempty"`
	// SetupGrants are the opt-in rules for newly created teams and the grants they
	// issued. Older backups lack them, and restore none.
	SetupGrants *BackupSetupGrants `json:"setup_grants,omitempty"`
}

// BackupSetupGrants has every rule and grant, revoked ones too, so that a restore
// doesn't bring a revoked grant back.
type BackupSetupGrants struct {
	Revision int64              `json:"revision"`
	Rules    []BackupSetupRule  `json:"rules,omitempty"`
	Grants   []BackupSetupGrant `json:"grants,omitempty"`
}

// BackupSetupRule is a domain.SetupGrantRule.
type BackupSetupRule struct {
	ServicePrincipal string    `json:"service_principal"`
	Operation        string    `json:"operation"`
	State            string    `json:"state"`
	DirectoryEpoch   string    `json:"directory_epoch"`
	OptInAfterSeq    int64     `json:"opt_in_after_seq"`
	CutoffDigest     string    `json:"cutoff_digest"`
	SuspensionReason string    `json:"suspension_reason,omitempty"`
	Revision         int64     `json:"revision"`
	UpdatedBy        string    `json:"updated_by,omitempty"`
	UpdatedByKind    string    `json:"updated_by_kind,omitempty"`
	UpdatedAt        time.Time `json:"updated_at"`
}

// BackupSetupGrant is a domain.SetupGrant.
type BackupSetupGrant struct {
	ServicePrincipal string     `json:"service_principal"`
	Operation        string     `json:"operation"`
	TeamID           string     `json:"team_id"`
	State            string     `json:"state"`
	RuleRevision     int64      `json:"rule_revision"`
	IssuedAt         time.Time  `json:"issued_at"`
	RevokedAt        *time.Time `json:"revoked_at,omitempty"`
	RevokedBy        string     `json:"revoked_by,omitempty"`
	RevokedByKind    string     `json:"revoked_by_kind,omitempty"`
}

// BackupMessageReference is a domain.StoredReference.
type BackupMessageReference struct {
	// MessageID is the ID of the message with the link in this backup.
	MessageID int `json:"message_id"`
	// ChannelUUID and Seq are those of the message it leads to.
	ChannelUUID string `json:"channel_uuid"`
	Seq         int64  `json:"seq"`
}

// BackupSidebarOrder is how a user has sorted the sub-channels of a channel. It
// names the channels.
type BackupSidebarOrder struct {
	Username string   `json:"username"`
	Parent   string   `json:"parent"`
	Children []string `json:"children"`
	Revision int64    `json:"revision"`
}

// BackupMediaShareLink is a public share link. Other attachments are not in the
// backup, so each link carries the metadata of its file; the file itself stays
// in the media store.
type BackupMediaShareLink struct {
	Token      string           `json:"token"`
	Attachment BackupAttachment `json:"attachment"`
	CreatedBy  string           `json:"created_by"`
	CreatedAt  time.Time        `json:"created_at"`
	ExpiresAt  time.Time        `json:"expires_at"`
	RevokedAt  *time.Time       `json:"revoked_at,omitempty"`
	RevokedBy  string           `json:"revoked_by,omitempty"`
}

// BackupAttachment is the metadata of a shared attachment.
type BackupAttachment struct {
	ID       string `json:"id"`
	Uploader string `json:"uploader"`
	Channel  string `json:"channel"`
	// MessageID is the ID of its message in this backup.
	MessageID   int        `json:"message_id,omitempty"`
	Position    int        `json:"position"`
	Backend     string     `json:"backend"`
	ObjectKey   string     `json:"object_key"`
	Filename    string     `json:"filename"`
	ContentType string     `json:"content_type"`
	SizeBytes   int64      `json:"size_bytes"`
	SHA256      string     `json:"sha256"`
	Width       *int       `json:"width,omitempty"`
	Height      *int       `json:"height,omitempty"`
	DurationMS  *int64     `json:"duration_ms,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	AttachedAt  *time.Time `json:"attached_at,omitempty"`
	// RemovedAt and RemovalReason are set when it was removed from its message.
	RemovedAt     *time.Time `json:"removed_at,omitempty"`
	RemovalReason string     `json:"removal_reason,omitempty"`
}

// BackupUser represents a user in the backup.
type BackupUser struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Role     string `json:"role"`
	Type     string `json:"type"`
	// AuthID links the identity to its sign-in. Older backups lack it.
	AuthID string `json:"auth_id,omitempty"`
	// External marks an account of an additional OIDC issuer.
	External bool `json:"external,omitempty"`
	// SignIns are the recorded sign-ins through additional OIDC issuers.
	SignIns []BackupSignIn `json:"sign_ins,omitempty"`
}

// BackupSignIn is a domain.ExternalSignIn of the user it is listed under.
type BackupSignIn struct {
	AuthID  string `json:"auth_id"`
	Issuer  string `json:"issuer"`
	Subject string `json:"subject"`
}

// BackupChannel represents a non-DM channel in the backup.
type BackupChannel struct {
	UUID   string `json:"uuid,omitempty"`
	Name   string `json:"name"`
	Public bool   `json:"public"`
	Type   string `json:"type"`
	// Parent is the name of a sub-channel's parent. Backups from before it was
	// exported lack it, and restore every channel at the top level.
	Parent string `json:"parent,omitempty"`
	// DisplayName is a top-level channel's display name or a sub-channel's label.
	DisplayName string `json:"display_name,omitempty"`
	// TeamID is the Hive team the channel is grouped under. A sub-channel's is
	// its parent's, and is not restored separately.
	TeamID string `json:"team_id,omitempty"`
	// DefaultLevel is the level new users join with, or "" if not a default channel.
	DefaultLevel string `json:"default_level,omitempty"`
	// Aliases are former names that still resolve to this channel. Absent in
	// backups taken before channel aliases existed.
	Aliases []string `json:"aliases,omitempty"`
	// ArchivedAt is when the channel was archived, or nil if it is open, and
	// ArchivedBy who did it. Backups from before they were exported lack both,
	// and restore every channel open.
	ArchivedAt *time.Time `json:"archived_at,omitempty"`
	ArchivedBy string     `json:"archived_by,omitempty"`
	// Audience, AudienceTeamID and ProjectID are those of domain.Channel.
	Audience       string `json:"audience,omitempty"`
	AudienceTeamID string `json:"audience_team_id,omitempty"`
	ProjectID      string `json:"project_id,omitempty"`
}

// BackupCriticalMember is a member who marked a channel or DM critical. It
// carries the notify level so that a muted channel is not restored as one with
// critical alerts; other members' levels are not in the backup.
type BackupCriticalMember struct {
	Username    string `json:"username"`
	NotifyLevel string `json:"notify_level"`
}

// BackupMessage represents a message in the backup.
type BackupMessage struct {
	ID int `json:"id"`
	// Seq is the per-channel sequential number. Omitted by legacy backups;
	// import then allocates the next seq for the channel.
	Seq      int64    `json:"seq,omitempty"`
	Channel  string   `json:"channel"`
	From     string   `json:"from"`
	Body     string   `json:"body"`
	ThreadID *int     `json:"thread_id"`
	Mentions []string `json:"mentions"`
	// MentionsExplicit means Mentions came from the sender, not the body.
	MentionsExplicit bool      `json:"mentions_explicit,omitempty"`
	CreatedAt        time.Time `json:"created_at"`
}

// BackupRole represents a role in the backup.
type BackupRole struct {
	Name    string `json:"name"`
	BuiltIn bool   `json:"built_in"`
}

// BackupDM represents a direct message channel in the backup.
type BackupDM struct {
	// UUID is missing in older backups; then the restored DM gets a new one.
	UUID        string `json:"uuid,omitempty"`
	User1       string `json:"user1"`
	User2       string `json:"user2"`
	ChannelName string `json:"channel_name"`
}
