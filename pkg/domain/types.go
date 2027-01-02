// SPDX-License-Identifier: Apache-2.0
package domain

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

var (
	// ErrSessionNotFound is returned when a session token hash does not exist.
	ErrSessionNotFound = errors.New("session not found")
	// ErrSettingNotFound is returned when a setting has never been set.
	ErrSettingNotFound = errors.New("setting not found")
	// ErrChannelNotFound is returned when a requested channel does not exist.
	ErrChannelNotFound = errors.New("channel not found")
	// ErrNotChannelMember is returned when a setting needs a membership that does not exist.
	ErrNotChannelMember = errors.New("not a member of this channel")
	// ErrMentionGroupNotExclusive is returned when claim/release targets a broadcast mention group.
	ErrMentionGroupNotExclusive = errors.New("mention group is not a claimable (exclusive) handle")
	// ErrHandleNotFound is returned when deleting a handle that does not exist.
	ErrHandleNotFound = errors.New("handle not found")
	// ErrHandleHeld is returned when deleting a handle that somebody holds.
	ErrHandleHeld = errors.New("handle is held: its holder or an admin must release it first")
	// ErrIdentityConflict is returned when a sign-in names a username that
	// belongs to an identity it may not use.
	ErrIdentityConflict = errors.New("username is already in use by another account")
	// ErrNameCheckUnavailable is returned when an external caller's new username
	// can't be checked, because there is no current team list from Hive.
	ErrNameCheckUnavailable = errors.New("new accounts can't be created right now, try again later")
	// ErrChannelExists is returned when a target channel name is already taken.
	ErrChannelExists = errors.New("channel name already exists")

	// ErrChannelAliasNotFound is returned when a channel alias does not exist.
	ErrChannelAliasNotFound = errors.New("channel alias not found")
	// ErrCannotRenameDM is returned when attempting to rename a direct message channel.
	ErrCannotRenameDM = errors.New("cannot rename a direct message")
	// ErrCannotArchiveDM is returned when attempting to archive a direct message channel.
	ErrCannotArchiveDM = errors.New("cannot archive a direct message")
	// ErrCannotArchiveGeneral is returned when attempting to archive #general.
	ErrCannotArchiveGeneral = errors.New("cannot archive #general")
	// ErrChannelArchived is returned when mutating or posting into an archived channel.
	ErrChannelArchived = errors.New("channel is archived")
	// ErrAttachmentUnavailable means an attachment id is unknown, already sent,
	// owned by someone else, or belongs to a different channel.
	ErrDirectUploadNotFound  = errors.New("upload not found or expired")
	ErrDirectUploadCommitted = errors.New("upload already committed")
	ErrAttachmentUnavailable = errors.New("attachment not found or not available")
	// ErrMediaShareExists means the attachment already has an active share link.
	ErrMediaShareExists = errors.New("attachment already has an active public link")
	// ErrMediaShareNotFound means no such (active) share link exists.
	ErrMediaShareNotFound = errors.New("public link not found")
	// ErrSubChannelDisplayName is returned when setting a sub-channel's display name.
	ErrSubChannelDisplayName = errors.New("display_name is for top-level channels: a sub-channel's comes from its name")
	// ErrMaxChannelDepth is returned when nesting a sub-channel below depth 2.
	ErrMaxChannelDepth = errors.New("sub-channels cannot be nested more than 2 levels deep")
	// ErrInvalidParentChannel is returned when creating a sub-channel under a DM or non-channel.
	ErrInvalidParentChannel = errors.New("parent must be a top-level non-DM channel")
	// ErrChannelHasSubChannels is returned when moving a channel that has
	// sub-channels under a parent.
	ErrChannelHasSubChannels = errors.New("a channel that has sub-channels cannot become a sub-channel")
	// ErrParentIsSelf is returned when moving a channel under itself.
	ErrParentIsSelf = errors.New("a channel cannot be moved under itself")
	// ErrPublicSubChannel is returned when a public channel would get a private parent.
	ErrPublicSubChannel = errors.New("sub-channel of a private channel cannot be public")
	// ErrMoveChangesTeam is returned when a move would change a channel's team and
	// the caller did not allow that.
	ErrMoveChangesTeam = errors.New("the move would change the channel's team")
	// ErrCannotMoveDM is returned when attempting to move a direct message channel.
	ErrCannotMoveDM = errors.New("cannot move a direct message")
	// ErrIdempotencyKeyConflict is returned when a sender reuses an idempotency
	// key in a different channel.
	ErrIdempotencyKeyConflict = errors.New("idempotency key already used in another channel")
	// ErrMessageNotFound is returned when a requested message does not exist.
	ErrMessageNotFound = errors.New("message not found")
	// ErrInvalidReactionEmoji is returned when a reaction emoji is empty or invalid.
	ErrInvalidReactionEmoji = errors.New("invalid reaction emoji")
)

var channelNameRe = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

var reactionShortcodes = map[string]string{
	"+1":               "👍",
	"thumbsup":         "👍",
	"thumbs_up":        "👍",
	"-1":               "👎",
	"thumbsdown":       "👎",
	"thumbs_down":      "👎",
	"heart":            "❤️",
	"check":            "✅",
	"white_check_mark": "✅",
	"eyes":             "👀",
	"rocket":           "🚀",
	"fire":             "🔥",
	"tada":             "🎉",
	"party":            "🎉",
}

// NormalizeReactionEmoji validates and normalizes an emoji or ASCII shortcode
// into a canonical emoji string.
func NormalizeReactionEmoji(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", ErrInvalidReactionEmoji
	}
	alias := strings.ToLower(strings.Trim(s, ":"))
	if mapped, ok := reactionShortcodes[alias]; ok {
		s = mapped
	}
	if !utf8.ValidString(s) || len(s) > 64 || utf8.RuneCountInString(s) > 16 {
		return "", ErrInvalidReactionEmoji
	}
	for _, r := range s {
		if r == ' ' || r == '\t' || r == '\r' || r == '\n' || r < 0x20 || r == 0x7f {
			return "", ErrInvalidReactionEmoji
		}
	}
	return s, nil
}

// ValidateChannelName checks that name is 1-64 characters of [a-zA-Z0-9_-].
func ValidateChannelName(name string) error {
	if !channelNameRe.MatchString(name) {
		return fmt.Errorf("invalid channel name %q: must be 1-64 characters of [a-zA-Z0-9_-]", name)
	}
	return nil
}

// CleanChannelDisplayName trims a top-level channel's display name and checks
// it: any Unicode text of 1-64 characters on one line. Text that is empty after
// trimming means no display name.
func CleanChannelDisplayName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", nil
	}
	if utf8.RuneCountInString(name) > 64 {
		return "", errors.New("display_name must be 1-64 characters")
	}
	visible := false
	for _, r := range name {
		// Bidirectional controls would also reorder the text around the name.
		if unicode.IsControl(r) || unicode.In(r, unicode.Zl, unicode.Zp, unicode.Bidi_Control) {
			return "", errors.New("display_name must not contain control characters or newlines")
		}
		visible = visible || (unicode.IsGraphic(r) && !unicode.IsSpace(r))
	}
	if !visible {
		return "", errors.New("display_name must contain a visible character")
	}
	return name, nil
}

// ChannelRename is one channel that a rename changed.
type ChannelRename struct {
	ID      int64
	UUID    string
	Public  bool
	OldName string
	NewName string
}

// SubChannelDisplayName is the short label of a sub-channel: its name without
// the "<parent>-" prefix, or the whole name when it has no such prefix.
func SubChannelDisplayName(parentName, name string) string {
	if short, ok := strings.CutPrefix(name, parentName+"-"); ok && short != "" {
		return short
	}
	return name
}

// RenamedSubChannel returns a sub-channel's name after its parent is renamed.
// ok is false when the sub-channel does not carry the parent's prefix, so that
// its name stays.
func RenamedSubChannel(oldParent, newParent, name string) (newName string, ok bool) {
	short, ok := strings.CutPrefix(name, oldParent+"-")
	if !ok || short == "" {
		return name, false
	}
	return newParent + "-" + short, true
}

// RewriteAutoJoinChannel rewrites any oldName[:level] entry in a comma-separated
// auto_join_channels setting to newName[:level], deduplicating if newName already
// exists. It returns the updated string and whether any entry changed.
func RewriteAutoJoinChannel(raw, oldName, newName string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || oldName == "" || newName == "" || oldName == newName {
		return raw, false
	}
	type item struct {
		name     string
		level    string
		hasColon bool
	}
	var parsed []item
	changed := false
	for _, part := range strings.Split(trimmed, ",") {
		entry := strings.TrimSpace(part)
		if entry == "" {
			continue
		}
		left, right, hasColon := strings.Cut(entry, ":")
		chName := strings.TrimPrefix(strings.TrimSpace(left), "#")
		if chName == "" {
			continue
		}
		if chName == oldName {
			chName = newName
			changed = true
		}
		parsed = append(parsed, item{name: chName, level: strings.TrimSpace(right), hasColon: hasColon})
	}
	if !changed {
		return raw, false
	}
	seen := make(map[string]bool, len(parsed))
	out := make([]string, 0, len(parsed))
	for _, it := range parsed {
		if seen[it.name] {
			continue
		}
		seen[it.name] = true
		if it.hasColon && it.level != "" {
			out = append(out, it.name+":"+it.level)
		} else {
			out = append(out, it.name)
		}
	}
	return strings.Join(out, ","), true
}

type Identity struct {
	ID            string // Internal stable UUID (never changes after creation)
	AuthID        string // External subject UUID (may change if user is recreated)
	Username      string
	DisplayName   string
	Type          string // "user", "agent", "service"
	Role          string
	CreatedAt     time.Time
	DeactivatedAt *time.Time
	Metadata      *string // Self-published IdentityMetadata JSON, nil when unset
	// External marks an account of an additional OIDC issuer. That issuer picks
	// its username, which therefore never gives it any right.
	External bool
}

// GrantName returns the username as far as it can give the identity any right:
// empty for external accounts.
func (i *Identity) GrantName() string {
	if i.External {
		return ""
	}
	return i.Username
}

// IsDeactivated reports whether the identity has been deactivated by an admin.
func (i *Identity) IsDeactivated() bool {
	return i != nil && i.DeactivatedAt != nil
}

// Identity types an admin may assign. "service" marks a bot: an integration
// that posts on its own, as opposed to an LLM-controlled agent.
const (
	IdentityTypeUser    = "user"
	IdentityTypeAgent   = "agent"
	IdentityTypeService = "service"
)

// ValidateIdentityType rejects types an admin may not assign.
func ValidateIdentityType(t string) error {
	switch t {
	case IdentityTypeUser, IdentityTypeAgent, IdentityTypeService:
		return nil
	}
	return fmt.Errorf("invalid type %q (want user, agent, or service)", t)
}

// Built-in RBAC role names.
const (
	RoleSuperAdmin = "super_admin"
	RoleAdmin      = "admin"
	RoleUser       = "user"
	RoleAgent      = "agent"
	RoleBot        = "bot"
)

// RoleForIdentityType returns the default role of a signed-in identity type.
// Sign-in providers assert the type, so it never yields an admin role.
func RoleForIdentityType(t string) string {
	switch t {
	case IdentityTypeAgent:
		return RoleAgent
	case IdentityTypeService:
		return RoleBot
	default:
		return RoleUser
	}
}

// Channel notification watch levels stored per channel member.
const (
	NotifyAll      = "all"
	NotifyMentions = "mentions"
	NotifyNone     = "none"
)

// Notification urgencies. UrgencyCritical is only used where the recipient
// marked the channel or DM critical: clients that don't know it may drop it.
const (
	UrgencyPassive  = "passive"
	UrgencyActive   = "active"
	UrgencyCritical = "critical"
)

// Notification sounds: keys of ServiceManifest.notification_sounds.
const (
	SoundDefault  = "default"
	SoundUrgent   = "urgent"
	SoundCritical = "critical"
)

// ChannelNotify is a member's notification settings for a channel or DM.
type ChannelNotify struct {
	Member bool
	Level  string
	// Critical makes everything Level lets through critical.
	Critical bool
}

// CriticalMember is a member who marked a channel or DM critical.
type CriticalMember struct {
	Username string
	// Level is the standing level, ignoring a temporary watch.
	Level string
}

// Server setting keys persisted in SettingsStore.
const (
	SettingAutoJoinChannels    = "auto_join_channels"
	SettingSessionTTL          = "session_ttl"
	SettingPresenceTimeout     = "presence_timeout"
	SettingAlertmanagerChannel = "alertmanager_channel"
	SettingMediaMaxUpload      = "media_max_upload"
	SettingPublicShareURL      = "public_share_url"
	// SettingChannelWakeReplay is how long a post that woke an offline agent
	// waits for it to connect (see ChannelWakeStore).
	SettingChannelWakeReplay = "channel_wake_replay"
	// SettingDefaultChannelsMigrated records that the default channel flags were
	// filled from auto_join_channels and --seed-channels. Since then the flags
	// decide, and the stored auto_join_channels value is not read any more.
	SettingDefaultChannelsMigrated = "default_channels_migrated"
)

// Media URL signing keys. They are generated by the daemon, never returned by
// the admin settings API, never writable through it, and never exported in
// backups (a restored server generates a fresh key; old URLs simply expire).
const (
	MediaSigningKeySettingPrefix   = "media_signing_key"
	SettingMediaSigningKey         = MediaSigningKeySettingPrefix
	SettingMediaSigningKeyPrevious = MediaSigningKeySettingPrefix + "_previous"
)

// SettingWakeProofKey is the key behind WakeEvent.target_proof. Like the media
// signing keys, only the daemon reads and writes it.
const (
	WakeProofKeySettingPrefix = "wake_proof_key"
	SettingWakeProofKey       = WakeProofKeySettingPrefix
)

// SettingReferenceCursorKey is the key that authenticates the cursors of the
// references of a message. Like the media signing keys, only the daemon reads and
// writes it.
const (
	ReferenceCursorKeySettingPrefix = "reference_cursor_key"
	SettingReferenceCursorKey       = ReferenceCursorKeySettingPrefix
)

// SettingSearchCursorKey is the key that authenticates the cursors of message
// search. Like the media signing keys, only the daemon reads and writes it.
const (
	SearchCursorKeySettingPrefix = "message_search_cursor_key"
	SettingSearchCursorKey       = SearchCursorKeySettingPrefix
)

// IsSecretSetting reports whether a setting must never leave the server.
func IsSecretSetting(key string) bool {
	return strings.HasPrefix(key, MediaSigningKeySettingPrefix) || strings.HasPrefix(key, WakeProofKeySettingPrefix) ||
		strings.HasPrefix(key, ReferenceCursorKeySettingPrefix) ||
		strings.HasPrefix(key, SearchCursorKeySettingPrefix)
}

// ValidNotifyLevel reports whether level is one of all, mentions, or none.
func ValidNotifyLevel(level string) bool {
	switch level {
	case NotifyAll, NotifyMentions, NotifyNone:
		return true
	default:
		return false
	}
}

type Channel struct {
	ID          int64
	UUID        string
	Name        string
	DisplayName string
	ParentID    *int64
	ParentUUID  string
	ParentName  string
	Public      bool
	// Audience says who may use the channel, or is "" when only Public and the
	// policy do. AudienceTeamID is the Hive team ID of AudienceTeam.
	Audience       string
	AudienceTeamID string
	// ProjectID is the Hive project the channel belongs to, or "".
	ProjectID string
	// Revision goes up with every change of the channel's settings, names,
	// aliases or archive state, but not with its messages or members.
	Revision   int64
	Type       string // "channel" or "dm"
	CreatedAt  time.Time
	ArchivedAt *time.Time
	ArchivedBy string
	// TeamID is the Hive team the channel is grouped under, or "". Sub-channels
	// have their parent's. It never decides who may use the channel.
	TeamID string
	// DefaultLevel is the notification level new users join the channel with,
	// or "" when it is not a default channel.
	DefaultLevel string
	// Aliases are prior names (lowercase, sorted) that still resolve to this
	// channel so historical #name and #name#seq links keep working.
	Aliases []string
}

// MessageBucket is how many messages one type of sender sent in the quarter of
// an hour from Start.
type MessageBucket struct {
	Start      time.Time
	SenderType string // "user", "agent", "service"
	Count      int64
}

// SenderCounts is how many different accounts sent messages. Service accounts
// are in neither count.
type SenderCounts struct {
	People int64 // external ones too
	Agents int64
}

// ChannelAlias maps a former (or admin-seeded) channel name to a live channel.
type ChannelAlias struct {
	Alias       string
	ChannelID   int64
	ChannelUUID string
	ChannelName string
	CreatedAt   time.Time
}

// NormalizeChannelAlias returns the canonical stored form of an alias.
func NormalizeChannelAlias(name string) string {
	return strings.ToLower(strings.TrimPrefix(strings.TrimSpace(name), "#"))
}

// Label returns what people see as the channel's name: a top-level channel's
// display name when it has one, otherwise Name. A sub-channel's display name
// only makes sense under its parent, so its label is the full name.
func (c *Channel) Label() string {
	if c.ParentID == nil && c.DisplayName != "" {
		return c.DisplayName
	}
	return c.Name
}

// ShortName returns the sub-channel display label when available, otherwise Name.
func (c *Channel) ShortName() string {
	if c == nil {
		return ""
	}
	if c.DisplayName != "" {
		return c.DisplayName
	}
	if c.ParentName != "" && strings.HasPrefix(c.Name, c.ParentName+"-") && len(c.Name) > len(c.ParentName)+1 {
		return strings.TrimPrefix(c.Name, c.ParentName+"-")
	}
	return c.Name
}

// IsArchived reports whether the channel has been archived.
func (c *Channel) IsArchived() bool {
	return c != nil && c.ArchivedAt != nil
}

type ChannelWithMembership struct {
	Channel
	Member         bool
	NotifyLevel    string
	NotifyCritical bool
	Starred        bool
}

// ChannelWatch represents an identity's configured watch level for a channel.
type ChannelWatch struct {
	ChannelID      int64
	ChannelUUID    string
	Channel        string
	ChannelType    string
	Public         bool
	Audience       string
	AudienceTeamID string
	NotifyLevel    string
	NotifyCritical bool
	ExpiresAt      *time.Time // nil for a standing watch
}

// ReactionGroup aggregates reactions of one emoji on a message.
type ReactionGroup struct {
	Emoji string   `json:"emoji"`
	Count int      `json:"count"`
	Users []string `json:"users"`
	// Custom is the custom emoji, whose current name Emoji has; nil for others.
	Custom *CustomMedia `json:"-"`
}

type Message struct {
	ID int64
	// Seq is the per-channel sequential number (1..N, DMs included). Global
	// ID remains the key for FKs, read cursors and watch resume cursors.
	Seq        int64
	ChannelID  int64
	IdentityID string // was UserID int64
	From       string
	FromType   string
	Body       string
	ThreadID   *int64
	Mentions   []string
	// MentionsExplicit means the sender supplied the mention list, so text in
	// Body that looks like a mention is not one.
	MentionsExplicit bool
	// FromSubject and FromGranted are the authenticated sender's subject and
	// the groups Sharkfin vouches for (not login-token groups) at send time (live sends only; never stored).
	FromSubject string   `json:"-"`
	FromGranted []string `json:"-"`
	Reactions   []ReactionGroup
	Metadata    *string // JSON string, nullable
	// PromptResponses are the answers to a question message (hydrated on
	// read paths; empty for other messages).
	PromptResponses []PromptResponse
	// ChecklistState is the per-item state of a checklist card (hydrated on
	// read paths; empty for other messages and untouched checklists).
	ChecklistState []ChecklistItemState
	// Attachments are hydrated by the store on read paths (ordered by position).
	Attachments []Attachment
	// CustomContent is hydrated with the attachments.
	CustomContent
	// LinkPreviews is hydrated with the attachments.
	LinkPreviews LinkPreviews
	CreatedAt    time.Time
}

// NewMessage is a message to store with SendMessageOnce.
type NewMessage struct {
	ChannelID          int64
	IdentityID         string
	Body               string
	ThreadID           *int64
	MentionIdentityIDs []string
	MentionsExplicit   bool
	Metadata           *string
	AttachmentIDs      []string
	// IdempotencyKey is unique per IdentityID; nil disables deduplication.
	IdempotencyKey *string
	// Card, when set, stores revision 1 of the message's card and its
	// readers in the same transaction.
	Card *NewCard
	// EmojiSpans name the custom emojis in Body, StickerID the sticker that the
	// message is.
	EmojiSpans []CustomEmojiSpan
	StickerID  string
}

// SendResult identifies the stored message. Duplicate means it already existed.
type SendResult struct {
	ID        int64
	Seq       int64
	Duplicate bool
}

// Attachment statuses.
const (
	AttachmentPending  = "pending"
	AttachmentAttached = "attached"
	// AttachmentRemoved is a tombstone: sent, and removed from its message since.
	AttachmentRemoved = "removed"
)

// Reasons of an AttachmentRemoval.
const (
	RemovalPrune     = "prune"
	RemovalRetention = "retention"
)

// AttachmentRemoval says when and why an attachment was removed.
type AttachmentRemoval struct {
	At     time.Time
	Reason string
}

// MaxAttachmentsPerMessage caps how many attachments one message may carry.
const MaxAttachmentsPerMessage = 10

// Attachment is an uploaded media blob. It is created pending (bound to its
// uploader and channel) and becomes attached when a message claims it.
type Attachment struct {
	ID                 string
	UploaderIdentityID string
	ChannelID          int64
	MessageID          *int64
	Position           int
	Backend            string
	ObjectKey          string
	Filename           string
	ContentType        string
	SizeBytes          int64
	// SHA256 is empty for a direct upload: Sharkfin never read the whole file, so
	// its type is only verified for the pictures it looked at.
	SHA256     string
	Width      *int
	Height     *int
	DurationMS *int64
	Status     string
	CreatedAt  time.Time
	AttachedAt *time.Time
	// Removal is set exactly when Status is AttachmentRemoved.
	Removal *AttachmentRemoval
}

// DirectUpload is a file that a client sends straight to the object store, under
// StagingKey. The commit moves it to ObjectKey, which never changes again.
type DirectUpload struct {
	ID                 string
	AttachmentID       string
	UploaderIdentityID string
	ChannelID          int64
	Backend            string
	StagingKey         string
	ObjectKey          string
	Filename           string
	DeclaredType       string
	SizeBytes          int64
	Width              *int
	Height             *int
	DurationMS         *int64
	CreatedAt          time.Time
	// ExpiresAt is when the upload and its staged file are given up. LateAt is when
	// the staging key is cleaned once more, for a file that arrived after that.
	ExpiresAt   time.Time
	LateAt      time.Time
	CommittedAt *time.Time
	Settled     bool
}

// ObjectDeletion is an object that waits to be deleted.
type ObjectDeletion struct {
	ID        int64
	ObjectKey string
	Poster    bool // delete the poster beside it too
}

// Bounds on how long a public share link can live.
const (
	MinMediaShareTTL = 5 * time.Minute
	MaxMediaShareTTL = 90 * 24 * time.Hour
)

// MediaShareLink is a public, expiring link to an attachment. The row stays
// after the link expired or was revoked, as a record of who shared what.
type MediaShareLink struct {
	Token        string
	AttachmentID string
	ChannelID    int64
	CreatedBy    string // identity ID
	CreatedAt    time.Time
	ExpiresAt    time.Time
	RevokedAt    *time.Time
	RevokedBy    string // identity ID, "" while not revoked
}

// ActiveAt reports whether the link works at now.
func (l *MediaShareLink) ActiveAt(now time.Time) bool {
	return l.RevokedAt == nil && l.ExpiresAt.After(now)
}

// NotificationMessage is a message with channel metadata for notification replay.
// FeedMessage is a Message with its source channel name, returned by the
// cross-channel Latest feed.
type FeedMessage struct {
	Message
	ChannelName string
}

type NotificationMessage struct {
	Message
	ChannelUUID   string
	ChannelName   string
	ChannelType   string
	ChannelAccess ChannelAccess
	Mentioned     bool
	// ChannelWake is set by GetWatchMessages: the post woke the identity while
	// it was offline (see ChannelWakeStore).
	ChannelWake bool
}

// Session represents a revocable long-lived authentication session.
type Session struct {
	TokenHash  string
	IdentityID string
	AuthMethod string
	Issuer     string // OIDC issuer that signed it in, as configured; may be empty
	// OIDCIssuer and OIDCSubject are the exact "iss" and "sub" of the verified
	// token that made the session. Both are empty for any other sign-in and for
	// sessions from before they were recorded.
	OIDCIssuer  string
	OIDCSubject string
	Person      bool // a person signed in, not an API key, certificate or untyped token
	Groups      []string
	CreatedAt   time.Time
	ExpiresAt   time.Time
	LastUsedAt  time.Time
	RevokedAt   *time.Time
}

// Webhook body formats.
const (
	// WebhookFormatLegacy is Sharkfin's own flat JSON (default).
	WebhookFormatLegacy = "legacy"
	// WebhookFormatProto is Standard Webhooks with workfort.sharkfin.v1 data,
	// for the events that have such a type; the others stay flat.
	WebhookFormatProto = "proto"
)

// ErrWebhookNotFound means the identity has no webhook with that ID.
var ErrWebhookNotFound = errors.New("webhook not found")

// ValidWebhookFormat reports whether format is a known webhook body format.
func ValidWebhookFormat(format string) bool {
	return format == WebhookFormatLegacy || format == WebhookFormatProto
}

type IdentityWebhook struct {
	ID         string
	IdentityID string
	URL        string
	Active     bool
	Format     string // WebhookFormatLegacy or WebhookFormatProto
}

type UnreadCount struct {
	ChannelID    int64
	Channel      string
	UnreadCount  int
	MentionCount int
	Type         string
}

// ReadCursor tracks an identity's highest read message ID in a channel.
type ReadCursor struct {
	ChannelID         int64
	IdentityID        string
	Username          string
	DisplayName       string
	Type              string
	LastReadMessageID int64
	UpdatedAt         time.Time
}

// IdentityReadCursor is one of an identity's read cursors joined with the
// channel details needed to route notification dismiss frames.
type IdentityReadCursor struct {
	ChannelID         int64
	ChannelUUID       string
	ChannelName       string
	ChannelAccess     ChannelAccess
	ChannelType       string
	LastReadMessageID int64
}

// ReadCursorEvent is the EventBus payload emitted when an identity advances its read cursor.
type ReadCursorEvent struct {
	ChannelID         int64
	ChannelUUID       string
	ChannelName       string
	IdentityID        string
	Username          string
	LastReadMessageID int64
	UpdatedAt         time.Time
}

type DMInfo struct {
	ChannelID     int64
	ChannelUUID   string
	ChannelName   string
	OtherUsername string // removed OtherUserID — not needed
	Starred       bool
	// NotifyLevel and NotifyCritical are the identity's own settings.
	NotifyLevel    string
	NotifyCritical bool
}

type AllDMInfo struct {
	ChannelID     int64
	ChannelUUID   string
	ChannelName   string
	User1Username string // removed User1ID, User2ID — not needed
	User2Username string
}

type Role struct {
	Name    string
	BuiltIn bool
}

// PolicyRevision stores a validated snapshot of a DB-managed HuJSON policy.
type PolicyRevision struct {
	Version    int64     `json:"version"`
	PolicyJSON string    `json:"policy_raw"`
	UpdatedBy  string    `json:"updated_by"`
	Note       string    `json:"note,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
	// RolledBackFrom is the revision whose content this one brought back.
	RolledBackFrom *int64 `json:"rolled_back_from,omitempty"`
}

// NewPolicyRevision is a revision to save.
type NewPolicyRevision struct {
	PolicyJSON, UpdatedBy, Note string
	// Latest is the version that must still be the latest, 0 for none.
	Latest         int64
	RolledBackFrom *int64
}

// ErrPolicyRevisionStale means that another revision was saved meanwhile.
var ErrPolicyRevisionStale = errors.New("the policy has changed since")

// SettingPolicyUnified is "true" once an admin activated the policy's
// rules instead of the database roles. Only activation writes it.
const SettingPolicyUnified = "policy_unified"

// Mention group modes.
const (
	// MentionGroupModeBroadcast notifies every member (default).
	MentionGroupModeBroadcast = "broadcast"
	// MentionGroupModeExclusive is a claimable role handle with at most one
	// holder (for example @sharkfin held by whichever agent is primary).
	MentionGroupModeExclusive = "exclusive"
)

type MentionGroup struct {
	ID        int64     `json:"id"`
	Slug      string    `json:"slug"`
	Mode      string    `json:"mode"`
	CreatedBy string    `json:"created_by,omitempty"`
	Members   []string  `json:"members,omitempty"`
	CreatedAt time.Time `json:"created_at,omitempty"`

	// LastHolder is who held an exclusive handle before its last release.
	// ClaimSeq changes on every claim, release and reassignment, and guards
	// ReassignHandle. Only GetMentionGroup sets them.
	LastHolder string `json:"-"`
	ClaimSeq   int64  `json:"-"`
}

// Event type constants.
const (
	EventMessageNew     = "message.new"
	EventPresenceUpdate = "presence.update"
	EventChannelRenamed = "channel.renamed"
	// EventChannelAliases carries a channel's full alias list after an admin
	// adds or removes an alias.
	EventChannelAliases    = "channel.aliases"
	EventChannelArchived   = "channel.archived"
	EventChannelUpdated    = "channel.updated"
	EventReadCursorUpdated = "read_cursor.updated"
	EventReactionAdded     = "reaction.added"
	EventReactionRemoved   = "reaction.removed"
	EventPromptResponded   = "a2ui.responded"
	EventPromptWithdrawn   = "a2ui.withdrawn"
	EventPromptOutcome     = "a2ui.outcome_updated"
	EventDecisionsChanged  = "decisions.changed"
	EventHandleChanged     = "handle.changed"
)

// PromptRespondedEvent is the EventBus payload emitted when a question is answered.
type PromptRespondedEvent struct {
	ChannelID     int64
	ChannelUUID   string
	ChannelName   string
	ChannelType   string
	ChannelAccess ChannelAccess
	MessageID     int64
	MessageSeq    int64
	Response      PromptResponse
	// Summary is the readable answer.
	Summary string
	// QuestionIdentityID is the identity that asked the question.
	QuestionIdentityID string
	// ResponderType is the identity type of whoever answered.
	ResponderType string
	// Source names the external system that resolved the question via
	// a2ui-resolve (e.g. "flow"); empty for answers made in Sharkfin.
	Source string
	// ResolverIdentityID is the identity that called a2ui-resolve; its own
	// webhooks are not told about the resolution (no echo loops).
	ResolverIdentityID string
}

// PromptWithdrawnEvent is the EventBus payload emitted when a question is
// withdrawn. It is a type and an event of its own so that no subscriber of
// a2ui.responded takes a withdrawal for an answer.
type PromptWithdrawnEvent PromptRespondedEvent

// PromptOutcomeEvent says that the asker set what an answer led to. Only
// connected clients get it; it is never published on the EventBus.
type PromptOutcomeEvent struct {
	ChannelID     int64
	ChannelUUID   string
	ChannelName   string
	ChannelType   string
	ChannelAccess ChannelAccess
	MessageID     int64
	MessageSeq    int64
	Response      PromptResponse
}

// ReactionEvent is the EventBus payload emitted when a reaction is added or removed.
type ReactionEvent struct {
	ChannelID   int64
	ChannelUUID string
	ChannelName string
	ChannelType string
	MessageID   int64
	MessageSeq  int64
	Emoji       string
	Username    string
	IdentityID  string
	Added       bool
	Reactions   []ReactionGroup
	// Custom is the custom emoji; nil for others.
	Custom *CustomMedia
}

// MessageEvent is the payload for EventMessageNew.
type MessageEvent struct {
	ChannelUUID        string
	ChannelName        string
	ChannelType        string // "channel" or "dm"
	ChannelAccess      ChannelAccess
	From               string
	FromType           string // "user", "agent", or "service"
	Body               string
	MessageID          int64
	MessageSeq         int64
	SentAt             time.Time
	Mentions           []string
	MentionIdentityIDs []string
	// MentionsExplicit means Mentions is the sender's explicit list, so text
	// in Body that looks like a mention is not one.
	MentionsExplicit bool
	// FromSubject is the authenticated sender's subject when known.
	FromSubject string
	// FromGranted are the groups Sharkfin vouches for (not login-token groups)
	// of the authenticated sender when known.
	FromGranted []string
	ThreadID    *int64
	Metadata    *string // JSON string, opaque
	Attachments []Attachment
	// ChannelWakes are the agents this post wakes because they opted in for the
	// channel. It is decided once, before the event is published.
	ChannelWakes []ChannelWake
	CustomContent
}

// SeqMapEntry maps a message's global id to its per-channel seq.
type SeqMapEntry struct {
	Channel string
	ID      int64
	Seq     int64
}

// MessageBody is a (global id, body) pair used by the seq cutover rewrite.
type MessageBody struct {
	ID   int64
	Body string
}
