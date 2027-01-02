// SPDX-License-Identifier: Apache-2.0
package domain

import (
	"context"
	"time"
)

// BackupStore extends Store with backup-specific operations.
// These methods are only needed in backup restore paths and are intentionally
// excluded from the composite Store to honour the Interface Segregation
// Principle — daemon handlers must not accidentally call WipeAll or
// ImportMessage. A concrete adapter satisfies BackupStore if and only if
// it implements Store plus the methods below.
type BackupStore interface {
	Store
	// ImportMessage preserves seq when > 0 (advancing channels.last_seq) and
	// allocates the next seq for legacy backups that carry none (seq == 0).
	ImportMessage(channelID int64, identityID string, body string, threadID *int64, mentionIdentityIDs []string, createdAt time.Time, seq int64, mentionsExplicit bool) (int64, error)
	// ImportChannelParent makes a channel a sub-channel with the given label.
	// Unlike MoveChannel it accepts a public channel under a private parent,
	// which exists when a parent was made private later.
	ImportChannelParent(id, parentID int64, displayName string) error
	// ImportChannelArchived archives a non-DM channel with the time and name
	// from the backup, where SetChannelArchived would record the restore's time.
	ImportChannelArchived(id int64, archivedAt time.Time, archivedBy string) error
	// ImportAttachment inserts a sent attachment as it was, keeping its ID.
	ImportAttachment(a Attachment) error
	// ImportMediaShareLink inserts a share link as it was, active or not.
	ImportMediaShareLink(l MediaShareLink) error
	// ImportMessageReferences stores links as they were resolved. ImportMessage
	// resolves none.
	ImportMessageReferences(refs []StoredReference) error
	// BackfillMessageReferences resolves the links of all messages whose channel is
	// beyond doubt, for backups from before links were stored.
	BackfillMessageReferences() error
	// ImportSidebarOrder inserts an order as it was, keeping its revision.
	ImportSidebarOrder(o SidebarOrder) error
	// ImportSetupGrants inserts rules and grants as they were.
	ImportSetupGrants(rules []SetupGrantRule, grants []SetupGrant, revision int64) error
	IsEmpty() (bool, error)
	WipeAll() error
}

type IdentityStore interface {
	// UpsertIdentity finds or creates the identity for authID. It returns
	// ErrIdentityConflict, changing nothing, when username belongs to an
	// identity that does not allow this sign-in (see Identity.AllowsSignIn).
	UpsertIdentity(authID, username, displayName, identityType, role string) (*Identity, error)
	// UpsertExternalIdentity is UpsertIdentity for a caller of an additional
	// OIDC issuer. It marks the identity external, which UpsertIdentity undoes,
	// and creates it with exactly the given role, even as the first one.
	UpsertExternalIdentity(authID, username, displayName, identityType, role string) (*Identity, error)
	// MarkExternalIdentities marks the identities whose auth ID matches as
	// external and returns how many it changed. It never unmarks one.
	MarkExternalIdentities(match func(authID string) bool) (int, error)
	// RebindIdentity links an identity to a new auth ID and returns the old
	// one. It is for admin use only, never for a sign-in.
	RebindIdentity(username, authID string) (string, error)
	GetIdentityByID(id string) (*Identity, error)
	GetIdentityByUsername(username string) (*Identity, error)
	ListIdentities() ([]Identity, error)
	SetIdentityDeactivated(username string, deactivated bool) (*Identity, error)
	// RecordExternalSignIn stores a sign-in through an additional OIDC issuer.
	// It is idempotent.
	RecordExternalSignIn(signIn ExternalSignIn) error
	ListExternalSignIns() ([]ExternalSignIn, error)
	// DeactivateExternalIdentity deactivates the identity that has the auth ID of
	// who, whose IdentityID is ignored, revokes its sessions and removes its push
	// registrations, all or nothing. An already deactivated one keeps its time.
	// It returns ErrExternalIdentityNotFound, ErrNotExternalUser, or
	// ErrExternalIdentityAmbiguous unless the recorded sign-ins link who to that
	// identity only. check, when not nil, is called with the identity inside the
	// transaction; its error undoes everything and is returned. It must not use
	// the store.
	DeactivateExternalIdentity(who ExternalSignIn, check func(Identity) error) (*Identity, error)
	// SetIdentityMetadata stores already validated metadata JSON; nil clears it.
	SetIdentityMetadata(id string, metadata *string) error
	// CreateIdentityIfAbsent inserts an identity with exactly the given role
	// (no first-user promotion). An existing identity with that username is
	// returned unchanged.
	CreateIdentityIfAbsent(authID, username, displayName, identityType, role string) (*Identity, error)
}

type ChannelStore interface {
	CreateChannel(name string, public bool, memberIDs []string, channelType string) (int64, error)
	CreateSubChannel(parentID int64, name string, displayName string, public bool, creatorID string, memberIDs []string) (int64, error)
	GetChannelByID(id int64) (*Channel, error)
	GetChannelByUUID(uuid string) (*Channel, error)
	GetChannelByName(name string) (*Channel, error)
	GetChannelByRef(ref string) (*Channel, error)
	// RenameChannel is RenameChannelFamily without the list of changes.
	RenameChannel(id int64, newName string) error
	// RenameChannelFamily renames a non-DM channel and every sub-channel named
	// "<old name>-...", all or nothing. Old names become aliases; top-level
	// channels, and sub-channels renamed with their parent, keep their display
	// names. It returns the renamed channel first, then its
	// sub-channels, or nothing when the name is unchanged. check, when not nil, is
	// called for each of them inside the transaction; its error undoes the whole
	// rename and is returned. It must not use the store.
	RenameChannelFamily(id int64, newName string, check func(ChannelRename) error) ([]ChannelRename, error)
	// MoveChannel makes a channel a sub-channel of parentID, or a top-level
	// channel when parentID is nil. The channel keeps its name and everything
	// attached to it. A channel moved to the top level keeps the team it had
	// through its parent. Under a parent it takes the parent's team; when that is
	// a change, the move needs allowTeamChange, or returns ErrMoveChangesTeam.
	MoveChannel(id int64, parentID *int64, allowTeamChange bool) error
	// AddChannelAlias records alias as a name that resolves to channelID.
	// It is idempotent for the same channel and returns ErrChannelExists when
	// alias is a live channel name or another channel's alias.
	AddChannelAlias(channelID int64, alias string) error
	// RemoveChannelAlias deletes an alias, freeing the name for reuse.
	RemoveChannelAlias(alias string) error
	// ListChannelAliases returns all aliases ordered by channel name, then alias.
	ListChannelAliases() ([]ChannelAlias, error)
	// SetChannelPublic makes a non-DM channel public or private.
	SetChannelPublic(id int64, public bool) error
	// SetChannelDisplayName sets a top-level channel's display name; "" clears
	// it. A sub-channel's follows its name, so that returns
	// ErrSubChannelDisplayName.
	SetChannelDisplayName(id int64, displayName string) error
	// SetChannelTeam sets a top-level channel's Hive team ID; "" clears it.
	SetChannelTeam(id int64, teamID string) error
	// SetChannelDefault makes new users join a non-DM channel at the given
	// notification level; "" stops that.
	SetChannelDefault(id int64, level string) error
	// ReplaceDefaultChannels makes exactly these channels (ID to notification
	// level) the default channels and records, in the same transaction, that
	// the flags are migrated (SettingDefaultChannelsMigrated).
	ReplaceDefaultChannels(levels map[int64]string) error
	// HasJoinedDefaults reports whether the identity already got the default
	// channels, and MarkDefaultsJoined records it.
	HasJoinedDefaults(identityID string) (bool, error)
	MarkDefaultsJoined(identityID string) error
	SetChannelArchived(id int64, archived bool, archivedBy string) (*Channel, error)
	SetChannelUUID(id int64, uuid string) error
	ListChannelsForUser(identityID string) ([]ChannelWithMembership, error)
	ListAllChannelsWithMembership(identityID string) ([]ChannelWithMembership, error)
	// ListChannelsByHoldTarget returns the channels and DMs, without their
	// aliases, that have a message whose sender metadata names target
	// ("worker:<id>" or "agent:<id>") as its hold_target.
	ListChannelsByHoldTarget(target string) ([]Channel, error)
	AddChannelMember(channelID int64, identityID string) error
	ChannelMemberUsernames(channelID int64) ([]string, error)
	ChannelMemberIdentities(channelID int64) ([]Identity, error)
	IsChannelMember(channelID int64, identityID string) (bool, error)
	SetChannelNotifyLevel(channelID int64, identityID string, level string) error
	GetChannelNotifyLevel(channelID int64, identityID string) (isMember bool, level string, err error)
	// GetChannelNotify is GetChannelNotifyLevel with the critical flag; the
	// zero value means the identity is not a member.
	GetChannelNotify(channelID int64, identityID string) (ChannelNotify, error)
	// SetChannelNotifyCritical marks a channel or DM critical for a member, or
	// returns ErrNotChannelMember. The notify level is not changed.
	SetChannelNotifyCritical(channelID int64, identityID string, critical bool) error
	ListCriticalMembers(channelID int64) ([]CriticalMember, error)
	ListChannelWatches(identityID string) ([]ChannelWatch, error)
	SetTemporaryChannelNotifyLevel(channelID int64, identityID string, level string, expiresAt time.Time) error
	ExpireChannelWatches(now time.Time) (int64, error)
	SetChannelStarred(channelID int64, identityID string, starred bool) error
	IsChannelStarred(channelID int64, identityID string) (bool, error)
	GetServiceMemberUsernames(channelID int64) ([]string, error)
	ListDMsForUser(identityID string) ([]DMInfo, error)
	ListAllDMs() ([]AllDMInfo, error)
	OpenDM(identityID string, otherIdentityID string, otherUsername string) (string, bool, error)
}

type MessageStore interface {
	// SendMessage returns the new message's global id and its per-channel seq.
	SendMessage(channelID int64, identityID string, body string, threadID *int64, mentionIdentityIDs []string, metadata *string) (id int64, seq int64, err error)
	// SendMessageOnce is SendMessageWithAttachments with an optional
	// idempotency key. When the sender already used the key in the same
	// channel, nothing is stored and the earlier message is returned with
	// Duplicate set; in another channel it fails with ErrIdempotencyKeyConflict.
	// Concurrent sends with one key store exactly one message.
	SendMessageOnce(m NewMessage) (SendResult, error)
	GetMessageByID(messageID int64) (*Message, error)
	// GetMessageBySeq returns the message with the given per-channel seq.
	GetMessageBySeq(channelID int64, seq int64) (*Message, error)
	// GetMessagesBySeq is GetMessages paginated by per-channel seq.
	GetMessagesBySeq(channelID int64, beforeSeq *int64, afterSeq *int64, limit int, threadID *int64) ([]Message, error)
	// ExportSeqMap returns (channel, id, seq) for every message, limited to
	// id <= *maxID when maxID is set, ordered by id.
	ExportSeqMap(maxID *int64) ([]SeqMapEntry, error)
	// ListMessagesUpToID returns (id, body) for every message with id <= maxID.
	ListMessagesUpToID(maxID int64) ([]MessageBody, error)
	// UpdateMessageBodies rewrites message bodies by id in one transaction. Links
	// to messages that stay in a body keep what they were resolved to.
	UpdateMessageBodies(bodies map[int64]string) error
	AddReaction(messageID int64, identityID string, emoji string) (bool, error)
	RemoveReaction(messageID int64, identityID string, emoji string) (bool, error)
	ListReactions(messageID int64) ([]ReactionGroup, error)
	// AnswerPrompt stores an answer to a question and its answer message in
	// one transaction. It returns ErrPromptAnswered, storing nothing, when
	// the question already has an answer (kind "question") or the responder
	// already answered (other kinds).
	AnswerPrompt(a NewPromptAnswer, reply NewMessage) (PromptResponse, SendResult, error)
	// ResolvePrompt stores a resolution of a question (made outside chat,
	// e.g. by Flow) in one transaction. With reply nil no message is posted
	// and reply_message_id stays NULL (the returned SendResult is nil);
	// otherwise the reply message is inserted and linked. An already
	// answered single-answer question returns ErrPromptAnswered.
	ResolvePrompt(a NewPromptAnswer, reply *NewMessage) (PromptResponse, *SendResult, error)
	// UpdatePromptOutcome replaces the outcome of a question's answer and
	// nothing else. responseID 0 means whichever answer it has; another one
	// than the question's returns ErrPromptResponseChanged, and a question
	// without an answer (or withdrawn) ErrPromptNotAnswered. It reports
	// whether the stored outcome changed.
	UpdatePromptOutcome(messageID, responseID int64, o PromptOutcome) (PromptResponse, bool, error)
	// ToggleChecklistItem ticks or unticks a checklist item, posts the wake
	// message t.Build returns and, when Build returns an answer, locks the
	// checklist, all in one transaction. It returns ErrPromptAnswered,
	// storing nothing, when the checklist is already locked.
	ToggleChecklistItem(t ChecklistToggle) (ChecklistToggleResult, error)
	// GetCardRevision returns a revision of a message's card (0 is the
	// latest), or ErrCardRevisionNotFound.
	GetCardRevision(messageID int64, revision int) (*CardRevision, error)
	// EnsureCardRevision stores revision 1 (and the readers) of a card sent
	// before revisions were stored. It does nothing when the card has a
	// revision already.
	EnsureCardRevision(messageID int64, card string, readerIDs []string) error
	// AppendCardRevision stores card as the next revision and makes it the
	// message's a2ui_card. expected, when > 0, must be the latest revision
	// (else ErrCardRevisionStale). closed marks a deleteSurface; only a
	// closing revision is accepted at MaxCardRevisions. It returns the new
	// revision.
	AppendCardRevision(messageID int64, expected int, card string, closed bool) (int, error)
	// RecordCardAction stores an action and posts its reply in one
	// transaction. A repeat of (message, actor, click ID) is answered first
	// with the stored action; otherwise a revision other than the latest
	// returns a *StaleCardError and a closed card ErrCardClosed.
	RecordCardAction(in CardActionInput) (CardActionResult, error)
	// AddCardError keeps e for a revision of a card: one row per revision, code,
	// component and path, at most MaxCardErrorsPerRevision a revision. It
	// reports whether a new row was stored.
	AddCardError(messageID int64, revision int, e CardError) (bool, error)
	// ListCardErrors returns the errors kept for a revision.
	ListCardErrors(messageID int64, revision int) ([]CardError, error)
	// GetCardAction returns the stored action, with its private payload.
	GetCardAction(id int64) (*CardAction, error)
	// GetCardActionByClick returns an actor's earlier action with clickID.
	GetCardActionByClick(messageID int64, actorID, clickID string) (*CardAction, error)
	// IsCardReader reports whether identityID was saved as a reader of the
	// card's action payloads when it was sent.
	IsCardReader(messageID int64, identityID string) (bool, error)
	// ListChecklistState returns the item states of a checklist message.
	ListChecklistState(messageID int64) ([]ChecklistItemState, error)
	// ListPromptResponses returns the answers to a message, oldest first.
	ListPromptResponses(messageID int64) ([]PromptResponse, error)
	// ListPromptTargets returns whom a question or checklist card is for, in the
	// order of its for list; none when it names nobody.
	ListPromptTargets(messageID int64) ([]PromptTarget, error)
	// ListDecisions returns a page of the open cards in q.Scope. The page and its
	// count are of the same moment. It marks nothing as read.
	ListDecisions(q DecisionQuery) (DecisionPage, error)
	// ListMessageReferences returns a page of the later messages that link to a
	// message, or ErrMessageNotFound when that doesn't exist. Whether the identity
	// may read the target is for the caller to check. It marks nothing as read.
	ListMessageReferences(q MessageReferenceQuery) (MessageReferencePage, error)
	// ListStoredReferences returns every resolved link, for a backup.
	ListStoredReferences() ([]StoredReference, error)
	// SearchMessages returns a page of the messages that match q. It marks nothing
	// as read.
	SearchMessages(ctx context.Context, q MessageSearchQuery) (MessageSearchPage, error)
	// IndexMessages does a part of the work that keeps SearchMessages fast, and
	// reports whether there is more. Results are complete without it.
	IndexMessages(ctx context.Context) (more bool, err error)
	GetMessages(channelID int64, before *int64, after *int64, limit int, threadID *int64) ([]Message, error)
	GetMessagesSince(identityID string, sinceID int64, limit int) ([]NotificationMessage, error)
	// GetMessagesBetween is GetMessagesSince up to and including upToID.
	GetMessagesBetween(identityID string, sinceID, upToID int64, limit int) ([]NotificationMessage, error)
	// GetWatchMessages is GetMessagesBetween, and also returns the posts that woke
	// identityID while it was offline, whatever its notification levels say. With
	// wakesOnly it returns nothing else.
	GetWatchMessages(identityID string, sinceID, upToID int64, wakesOnly bool, limit int) ([]NotificationMessage, error)
	// NotificationHead returns the latest message ID, and the last one up to
	// which no message can still appear. A reader that keeps a cursor must not
	// move it past settled.
	NotificationHead() (settled, latest int64, err error)
	GetUnreadMessages(identityID string, channelID *int64, mentionsOnly bool, threadID *int64) ([]Message, error)
	// GetFeedMessages returns the newest `limit` messages (id < *beforeID when
	// set) across joined, non-archived, non-DM channels of identityID, in
	// ascending id order. mentionsOnly restricts to messages mentioning
	// identityID. Read-only: never touches read cursors.
	GetFeedMessages(identityID string, beforeID *int64, limit int, mentionsOnly bool) ([]FeedMessage, error)
	GetUnreadCounts(identityID string) ([]UnreadCount, error)
	MarkRead(identityID string, channelID int64, messageID *int64) error
	GetReadCursor(identityID string, channelID int64) (*ReadCursor, error)
	GetChannelReadCursors(channelID int64) ([]ReadCursor, error)
	ListReadCursorsByIdentity(identityID string) ([]IdentityReadCursor, error)
	GetLatestMessageID(channelID int64) (int64, error)
	// CountMessages counts the messages of every channel and DM sent from
	// `from` up to, not including, `to`. A zero time leaves that end open.
	CountMessages(from, to time.Time) (int64, error)
	// MessageBuckets counts the messages of every channel and DM sent since a
	// moment, per quarter of an hour and type of sender. Every time zone's
	// offset is a multiple of that, so callers can group them into local days
	// and hours. Quarters without messages are left out.
	MessageBuckets(since time.Time) ([]MessageBucket, error)
	// CountMessagesByChannel counts the messages sent since a moment per
	// channel ID, without DMs and channels that have none.
	CountMessagesByChannel(since time.Time) (map[int64]int64, error)
}

// UsageStore counts how many accounts use the chat.
type UsageStore interface {
	// CountSenders counts the accounts that sent a message in any channel or DM
	// from `from` up to, not including, `to`.
	CountSenders(ctx context.Context, from, to time.Time) (SenderCounts, error)
}

type SessionStore interface {
	// CreateSession stores a new session. The store sets its CreatedAt and
	// LastUsedAt.
	CreateSession(sess Session) error
	GetSession(tokenHash string) (*Session, error)
	RevokeSession(tokenHash string) error
	RevokeSessionsForIdentity(identityID string) error
	PruneExpiredSessions(now time.Time) error
	// CredentialStates returns the state of each ref, in the same order.
	CredentialStates(ctx context.Context, refs []CredentialRef) ([]CredentialState, error)
	// ListSessionGroups returns the groups of every session and key active at
	// now, by identity ID.
	ListSessionGroups(now time.Time) (map[string][]string, error)
	// TouchSession records that a session or key was used at now.
	TouchSession(tokenHash string, now time.Time) error
	CreateAPIKey(key APIKey) error
	// ListAPIKeys returns keys oldest first, for one principal or all when "".
	ListAPIKeys(principal string) ([]APIKey, error)
	// GetAPIKey returns ErrAPIKeyNotFound for an unknown ID.
	GetAPIKey(id string) (*APIKey, error)
	// RevokeAPIKey is a no-op for an already revoked key.
	RevokeAPIKey(id string) error
}

// SeedStore imports a local-mode bootstrap seed.
type SeedStore interface {
	// ImportSeed applies the whole seed in one transaction. It returns
	// ErrSeedAlreadyInitialized, writing nothing, if a policy revision exists.
	ImportSeed(seed SeedImport) error
}

type RoleStore interface {
	CreateRole(name string) error
	DeleteRole(name string) error
	ListRoles() ([]Role, error)
	GrantPermission(role, permission string) error
	RevokePermission(role, permission string) error
	GetRolePermissions(role string) ([]string, error)
	GetUserPermissions(username string) ([]string, error)
	HasPermission(username, permission string) (bool, error)
	SetUserRole(username, role string) error
	SetUserType(username, userType string) error
	CountIdentitiesByRole(role string) (int, error)
}

type MentionGroupStore interface {
	CreateMentionGroup(slug string, createdByID string) (int64, error)
	CreateMentionGroupWithMode(slug, createdByID, mode string) (int64, error)
	ClaimHandle(slug, identityID string) (previousHolder string, changed bool, err error)
	ReleaseHandle(slug string) (previousHolder string, err error)
	// ReassignHandle makes identityID the holder of an exclusive handle, or
	// releases it when identityID is "". It changes nothing and returns false
	// if the handle was claimed, released or reassigned since claimSeq was read.
	ReassignHandle(groupID, claimSeq int64, identityID string) (bool, error)
	// DeleteUnheldHandle deletes an exclusive handle that nobody holds and
	// returns its last holder's username ("" if never held). It returns
	// ErrHandleNotFound, ErrMentionGroupNotExclusive or ErrHandleHeld, deleting
	// nothing. A concurrent claim either prevents it or creates the handle anew.
	DeleteUnheldHandle(slug string) (lastHolder string, err error)
	DeleteMentionGroup(id int64) error
	GetMentionGroup(slug string) (*MentionGroup, error)
	ListMentionGroups() ([]MentionGroup, error)
	AddMentionGroupMember(groupID int64, identityID string) error
	RemoveMentionGroupMember(groupID int64, identityID string) error
	GetMentionGroupMembers(groupID int64) ([]string, error)
	ExpandMentionGroups(slugs []string) (map[string][]string, error)
	// ListHeldHandles returns the slugs of the exclusive handles identityID holds.
	ListHeldHandles(identityID string) ([]string, error)
}

// AttachmentStore persists media attachment metadata. Blobs live in a
// separate media backend.
type AttachmentStore interface {
	CreateAttachment(a *Attachment) error
	GetAttachment(id string) (*Attachment, error)
	// GetAttachments returns the rows for ids that exist (missing ids are omitted).
	GetAttachments(ids []string) ([]Attachment, error)
	// DeletePendingAttachment deletes a pending row owned by uploaderID in
	// channelID. It reports whether a row was deleted and returns it.
	DeletePendingAttachment(id, uploaderID string, channelID int64) (*Attachment, error)
	// SendMessageWithAttachments inserts a message and atomically binds the
	// given pending attachments (same uploader and channel) to it. Any id that
	// cannot be bound fails the whole send with ErrAttachmentUnavailable.
	SendMessageWithAttachments(channelID int64, identityID string, body string, threadID *int64, mentionIdentityIDs []string, metadata *string, attachmentIDs []string) (id int64, seq int64, err error)
	// ListStalePendingAttachments returns pending rows created before cutoff.
	ListStalePendingAttachments(cutoff time.Time, limit int) ([]Attachment, error)
	// DeleteAttachmentRow removes a pending row by id (used by the sweeper,
	// which deletes the row before its blob). It never removes attached rows
	// and returns ErrAttachmentUnavailable when no pending row was removed.
	DeleteAttachmentRow(id string) error
}

// DirectUploadStore keeps uploads that go straight to the object store, and the
// objects to delete once the rows that named them are gone.
type DirectUploadStore interface {
	CreateDirectUpload(ctx context.Context, u DirectUpload) error
	// GetDirectUpload returns ErrDirectUploadNotFound for an unknown upload.
	GetDirectUpload(ctx context.Context, id string) (*DirectUpload, error)
	// CommitDirectUpload marks the upload committed and adds its attachment, in one
	// transaction. ErrDirectUploadCommitted means that another commit did, and
	// ErrDirectUploadNotFound that the upload is gone or expired.
	CommitDirectUpload(ctx context.Context, id string, a *Attachment, now time.Time) error
	// SettleDirectUpload records that the quota knows of the commit.
	SettleDirectUpload(ctx context.Context, id string) error
	// ListUnsettledDirectUploads returns committed uploads that aren't settled.
	ListUnsettledDirectUploads(ctx context.Context, limit int) ([]DirectUpload, error)
	// DeleteDirectUpload forgets an upload that isn't committed.
	DeleteDirectUpload(ctx context.Context, id string) error
	// ExpireDirectUploads forgets up to limit uploads that expired, except committed
	// ones that aren't settled, and returns how many.
	ExpireDirectUploads(ctx context.Context, now time.Time, limit int) (int, error)

	// DueObjectDeletions returns objects of the backend to delete, by ID and after
	// afterID. It forgets those that something refers to. Deleting the row of an
	// attachment or a direct upload, also by a cascade, queues its objects.
	DueObjectDeletions(ctx context.Context, backend string, now time.Time, afterID int64, limit int) ([]ObjectDeletion, error)
	// ForgetObjectDeletions takes an object that was deleted at now off the queue.
	ForgetObjectDeletions(ctx context.Context, backend, objectKey string, now time.Time) error
}

// StorageUsageStore accounts for stored files.
type StorageUsageStore interface {
	// AttachmentStorage returns every attachment that isn't removed, from one
	// consistent read. now
	// decides which share links are active.
	AttachmentStorage(ctx context.Context, now time.Time) ([]StoredAttachment, error)
	// CustomMediaStorage returns the bytes of the custom emojis and stickers, and
	// how many of their files have an unknown size.
	CustomMediaStorage(ctx context.Context) (bytes int64, unmeasured int, err error)
	// ListUnmeasuredFiles returns extra files (posters of the backend's
	// attachments, stills of custom media) whose size isn't recorded.
	ListUnmeasuredFiles(ctx context.Context, backend string, limit int) ([]UnmeasuredFile, error)
	// SetFileBytes records the size of such a file, 0 if there is none.
	SetFileBytes(ctx context.Context, kind, id string, n int64) error
}

// AttachmentCleanupStore removes attachments from their messages and collects the
// files that nothing refers to any more.
type AttachmentCleanupStore interface {
	SavePrunePreview(ctx context.Context, p PrunePreview, now time.Time) error
	// GetPrunePreview returns nil, nil for an unknown token or another identity's.
	GetPrunePreview(ctx context.Context, tokenHash, identityID string) (*PrunePreview, error)
	// GetPruneRun returns what an identity's idempotency key was used for, or nil, nil.
	GetPruneRun(ctx context.Context, identityID, idempotencyKey string) (*PruneRun, error)
	// PruneAccess describes everything stored that decides what an identity may do
	// in the channels. It changes when any of that does.
	PruneAccess(ctx context.Context, identityID string, channelUUIDs []string) (string, error)
	// RemoveAttachments turns exactly the attachments of the plan into tombstones,
	// queues the files without references, and with a key records the answer, all in
	// one transaction. ErrPruneStale or ErrPruneRetry means that nothing changed.
	RemoveAttachments(ctx context.Context, plan RemovalPlan, reason string, key *PruneKey, now time.Time) (*PruneRun, error)
	// ForgetPrunes deletes the previews that expired and the runs made before then.
	ForgetPrunes(ctx context.Context, before time.Time) error

	// SetAttachmentProtection pins or holds an attachment against removal.
	SetAttachmentProtection(ctx context.Context, id string, pinned, held bool) error

	ListRetentionPolicies(ctx context.Context) (RetentionPolicies, error)
	// SetRetentionPolicy replaces a policy if it is at the expected revision, and
	// the Fort's too when expectedFort is set; else ErrRetentionConflict. It returns
	// the policies after the write.
	SetRetentionPolicy(ctx context.Context, p RetentionPolicy, expected int64, expectedFort *int64) (RetentionPolicies, error)

	// QueueUnusedFile queues a file whose deletion failed.
	QueueUnusedFile(ctx context.Context, f UnusedFile, now time.Time) error
	// ClaimUnusedFiles returns queued files of the backend to delete, by key and
	// after afterKey. It checks the references again and forgets files that are
	// used by then.
	ClaimUnusedFiles(ctx context.Context, backend, afterKey string, limit int) ([]UnusedFile, error)
	// ForgetUnusedFile takes a deleted file off the queue.
	ForgetUnusedFile(ctx context.Context, backend, objectKey string) error
	// UnusedFileBytes returns the size of all files waiting to be deleted, those of
	// DueObjectDeletions included.
	UnusedFileBytes(ctx context.Context) (int64, error)
}

// MediaShareStore keeps the public share links of attachments. Rows are never
// deleted on expiry or revocation.
type MediaShareStore interface {
	// CreateMediaShareLink adds a link. An attachment has at most one active
	// link: if there is one at l.CreatedAt, it is returned with
	// ErrMediaShareExists, or with replace revoked by l.CreatedBy in the same
	// transaction. ErrAttachmentUnavailable means no such sent attachment.
	CreateMediaShareLink(l MediaShareLink, replace bool) (existing *MediaShareLink, err error)
	// ActiveMediaShareLink returns the attachment's link that is active at now,
	// or ErrMediaShareNotFound.
	ActiveMediaShareLink(attachmentID string, now time.Time) (*MediaShareLink, error)
	// GetMediaShareLink returns a link by token, active or not, or
	// ErrMediaShareNotFound.
	GetMediaShareLink(token string) (*MediaShareLink, error)
	// RevokeMediaShareLink revokes the attachment's active link, or returns
	// ErrMediaShareNotFound.
	RevokeMediaShareLink(attachmentID, revokedBy string, now time.Time) error
	// ListMediaShareLinks returns every link, oldest first.
	ListMediaShareLinks() ([]MediaShareLink, error)
}

type SettingsStore interface {
	// GetSetting returns ErrSettingNotFound for a key that was never set.
	GetSetting(key string) (string, error)
	SetSetting(key, value string) error
	// InitSetting sets key unless it is already set, and returns what is stored.
	InitSetting(key, value string) (string, error)
	ListSettings() (map[string]string, error)
}

type WebhookStore interface {
	// RegisterWebhook registers url for the identity, or returns the webhook
	// it already has for it. An empty format means legacy for a new webhook
	// and leaves an existing one's format alone.
	RegisterWebhook(identityID, url, format string) (*IdentityWebhook, error)
	// SetWebhookFormat changes the format of one of the identity's webhooks.
	// It returns ErrWebhookNotFound for an unknown ID or someone else's.
	SetWebhookFormat(identityID, webhookID, format string) (*IdentityWebhook, error)
	UnregisterWebhook(identityID, webhookID string) error
	GetActiveWebhooksForIdentity(identityID string) ([]IdentityWebhook, error)
	// GetWebhooksForChannel returns active webhooks for all service members of a channel.
	GetWebhooksForChannel(channelID int64) ([]IdentityWebhook, error)
	// GetActiveWebhooksByFormat returns every identity's active webhooks with
	// the format.
	GetActiveWebhooksByFormat(format string) ([]IdentityWebhook, error)
}

type PolicyStore interface {
	SavePolicyRevision(policyJSON, updatedBy, note string) (*PolicyRevision, error)
	GetLatestPolicyRevision() (*PolicyRevision, error)
	ListPolicyRevisions(limit int) ([]PolicyRevision, error)
	// ListPolicyRevisionsBefore lists versions below before, newest first; 0
	// starts at the latest.
	ListPolicyRevisionsBefore(before int64, limit int) ([]PolicyRevision, error)
	// GetPolicyRevision returns nil, nil for an unknown version.
	GetPolicyRevision(version int64) (*PolicyRevision, error)
	// SavePolicyRevisionAt saves a revision if r.Latest is still the latest, or
	// returns ErrPolicyRevisionStale and saves nothing.
	SavePolicyRevisionAt(r NewPolicyRevision) (*PolicyRevision, error)
}

// TeamDirectoryStore keeps the latest team snapshot received from Hive.
type TeamDirectoryStore interface {
	SaveTeamSnapshot(snap TeamSnapshot) error
	// GetTeamSnapshot returns nil, nil when none was saved.
	GetTeamSnapshot() (*TeamSnapshot, error)
}

// Store is the composite interface for convenient wiring.
// SetupGrantStore keeps the opt-in rules for newly created teams and the grants
// they issued. Every change excludes the others.
type SetupGrantStore interface {
	// ListSetupGrantRules returns every rule, by service and operation, and the
	// current revision, 0 when nothing was ever saved.
	ListSetupGrantRules() ([]SetupGrantRule, int64, error)
	// GetSetupGrantReplay returns the answer saved under an administrator's key,
	// "" when there is none, or ErrSetupKeyConflict for another request.
	GetSetupGrantReplay(adminID, key, requestHash string) (string, error)
	// ChangeSetupGrantRules saves a change and returns its answer, or the saved
	// one of a repeated request. It returns ErrSetupKeyConflict or
	// ErrSetupRevisionStale and saves nothing when it can't.
	ChangeSetupGrantRules(c SetupGrantChange) (string, error)
	GetSetupGrantAccess(k SetupGrantKey) (*SetupGrantAccess, error)
	// IssueSetupGrant issues a grant if the rule is still enabled with the cutoff
	// that was checked. It reports whether the grant is active now; one that was
	// revoked stays revoked.
	IssueSetupGrant(k SetupGrantKey, checked SetupGrantCutoff, at time.Time) (bool, error)
	// SuspendSetupGrantRule suspends the rule if it is still enabled with the
	// cutoff that was checked, and reports whether it did.
	SuspendSetupGrantRule(servicePrincipal, operation string, checked SetupGrantCutoff, reason string, at time.Time) (bool, error)
	// ListSetupGrants returns grants by service, operation and team.
	ListSetupGrants(f SetupGrantFilter) ([]SetupGrant, error)
	// RevokeSetupGrant returns the revoked grant, also when it was revoked
	// before, or ErrSetupGrantNotFound.
	RevokeSetupGrant(k SetupGrantKey, by SetupGrantActor, at time.Time) (*SetupGrant, error)
	// RevokeSetupGrants returns how many grants it revoked.
	RevokeSetupGrants(r SetupGrantRevocation) (int, error)
}

type Store interface {
	ProvisioningStore
	SetupGrantStore
	IdentityStore
	ChannelStore
	MessageStore
	UsageStore
	RoleStore
	MentionGroupStore
	SettingsStore
	AttachmentStore
	DirectUploadStore
	StorageUsageStore
	AttachmentCleanupStore
	LiveDesignStore
	LinkPreviewStore
	MediaShareStore
	WebhookStore
	SessionStore
	PolicyStore
	SeedStore
	TeamDirectoryStore
	NotificationPreferenceStore
	PushStore
	ReactionWakeStore
	ChannelWakeStore
	SidebarOrderStore
	CustomMediaStore
	UserProfileStore
	UserPreferenceStore
	// Ping checks that the database answers a trivial query; used by the
	// readiness check and metrics. Callers bound it with a context deadline.
	Ping(ctx context.Context) error
	Close() error
}

// Event is a typed message published to the event bus.
type Event struct {
	Type    string
	Payload any
}

// Subscription receives events from the bus.
type Subscription interface {
	Events() <-chan Event
	Close()
}

// EventBus is an in-process pub/sub system for domain events.
type EventBus interface {
	Publish(event Event)
	Subscribe(eventTypes ...string) Subscription
}
