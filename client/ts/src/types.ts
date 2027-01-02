// SPDX-License-Identifier: Apache-2.0
import type {
  ActorRef as ProtoActorRef,
  AttachmentMediaKind as ProtoAttachmentMediaKind,
  AttachmentRemovalReason as ProtoAttachmentRemovalReason,
  AttachmentRetentionMode as ProtoAttachmentRetentionMode,
  AttachmentStorageErrorCode as ProtoAttachmentStorageErrorCode,
  ChannelTeam as ProtoChannelTeam,
  ChannelUpdated as ProtoChannelUpdated,
  Hold as ProtoHold,
  HoldDelivery as ProtoHoldDelivery,
  HoldTarget as ProtoHoldTarget,
  MessageWebhook,
  PolicyRevision as ProtoPolicyRevision,
  SetChannelDefaultRequest as ProtoSetChannelDefaultRequest,
  SetChannelDefaultResponse,
  ServiceCard as ProtoServiceCard,
  ServiceCardActor as ProtoServiceCardActor,
  ServiceCardItem as ProtoServiceCardItem,
  ServiceCardLink as ProtoServiceCardLink,
  ServiceCardNotice as ProtoServiceCardNotice,
  SetChannelTeamResponse,
  SlashCommandGroup as ProtoSlashCommandGroup,
  SlashCommandMeter as ProtoSlashCommandMeter,
  SlashCommandSummary as ProtoSlashCommandSummary,
} from "@workfort/proto";

/** A generated message as the plain object this client returns, without Protobuf's own `$` fields. */
export type Fields<M> = Omit<M, "$typeName" | "$unknown">;

/** Who asked for, passed on or ended a hold. Fields Flow left empty are absent. */
export type HoldActor = Partial<Fields<ProtoActorRef>>;

/** What one receiver of a hold (the runner or the VM's host) reported. */
export type HoldDelivery = Pick<ProtoHoldDelivery, "status"> &
  Partial<Pick<ProtoHoldDelivery, "detail" | "vmHoldGeneration">> & { updatedAt?: string };

/**
 * A hold on an agent or worker, as Flow recorded it. `state` is an open list
 * (`accepted`, `holding`, `quiesced`, `partial`, `paused_unconfirmed`,
 * `released`, ...); every state but `released` is an open hold. Times are ISO 8601.
 */
export type Hold = Pick<ProtoHold, "holdId" | "generation" | "state" | "reason"> &
  Partial<Pick<ProtoHold, "origin">> & {
    target: Fields<ProtoHoldTarget>;
    actor?: HoldActor;
    /** The service that passed the request on for the actor. */
    delegate?: HoldActor;
    createdAt?: string;
    updatedAt?: string;
    releasedAt?: string;
    releasedBy?: HoldActor;
    runner?: HoldDelivery;
    vm?: HoldDelivery;
  };

export interface HoldAgentResult {
  hold: Hold;
  /** False when the target already had an open hold, which `hold` then is. */
  created: boolean;
}

/** Presence state reported via set_state. */
export type PresenceState = "active" | "idle" | "waking" | "working" | (string & {});

/**
 * Metadata an identity publishes about itself. Keys keep their wire names.
 * The server accepts only the named keys; readers should tolerate others.
 */
export interface UserMetadata {
  /** What the session reports; may be an alias such as `opus`. */
  model?: string;
  /** The full model the agent was launched with, e.g. `claude-opus-5-5`. */
  requested_model?: string;
  /** The versioned model ID the provider reported, set only when it did. */
  resolved_model?: string;
  provider?: string;
  /**
   * Hive's name for the provider account in use, e.g. `claude-work`; never an
   * email address, key or token. On a message it is set only when the send
   * carried it, and everyone who can read the message can see it.
   */
  account?: string;
  /** Revision of the applied Hive profile, as a decimal string (`"13"`). Recorded like `account`. */
  profile_revision?: string;
  harness?: string;
  harness_version?: string;
  runtime?: string;
  adjutant_version?: string;
  /**
   * What Flow holds to pause the sender: `agent:<id>` or `worker:<id>`.
   * Recorded like `account`.
   */
  hold_target?: string;
  label?: string;
  [key: string]: unknown;
}

/** Message metadata, decoded from its JSON string. Keys keep their wire names. */
export interface MessageMetadata {
  /** The sender's metadata as it was when the message was sent. */
  sender_metadata?: UserMetadata;
  /** A slash command result shared to the channel (e.g. /quotas --share). */
  command_card?: CommandCardMetadata;
  [key: string]: unknown;
}

/** One bar of a slash command's summary. Fields the service left empty may be absent; times are ISO 8601. */
export type SlashCommandMeter = Pick<ProtoSlashCommandMeter, "label"> &
  Partial<Pick<ProtoSlashCommandMeter, "percent" | "targetPercent" | "detail" | "tone">> & {
    resetsAt?: string;
    /** The state in words, such as `Under pace`. */
    state?: string;
    /** What the target mark means, such as `14 points over pace`. */
    targetHint?: string;
  };

/** A titled group of meters. */
export type SlashCommandGroup = Pick<ProtoSlashCommandGroup, "title"> &
  Partial<Pick<ProtoSlashCommandGroup, "subtitle" | "stale">> & { meters: SlashCommandMeter[] };

/** A slash command's Markdown answer as meters. `route` is a full path on the page's origin. */
export type SlashCommandSummary = Partial<Pick<ProtoSlashCommandSummary, "route">> & {
  groups: SlashCommandGroup[];
  observedAt?: string;
};

/** Snapshot of a slash command result, posted in message metadata (`command_card`). */
export interface CommandCardMetadata {
  version: number;
  /** Command name without the slash (e.g. "quotas", "allot:quotas"). */
  command: string;
  /** Result kind ("quotas" | "markdown"). */
  kind: string;
  title?: string;
  route?: string;
  /** Icon of the app that answered: an http(s) URL or a path on the page's origin. */
  serviceIcon?: string;
  /** Name of the app that answered. */
  serviceLabel?: string;
  /** When the result was fetched, ISO 8601. */
  fetched_at?: string;
  /** Kind-specific payload (e.g. Allot GET /v1/pools for "quotas"). */
  data?: unknown;
  /** Markdown body (the markdown result, or the plain-text summary). */
  body?: string;
  /** The body of a "markdown" result as meters. Readers that can't draw it, or find it invalid, show `body`. */
  summary?: SlashCommandSummary;
  [key: string]: unknown;
}

/** User from user_list response. */
export interface User {
  username: string;
  /** The name to show for the user (`display_name`); absent when the server doesn't send one. */
  displayName?: string;
  online: boolean;
  type: string;
  state?: PresenceState;
  /** Work item the user reported via set_state (`work_item`). */
  workItem?: string;
  /** Last connect/disconnect/state change, RFC 3339 UTC (`last_seen`). */
  lastSeen?: string;
  /** Current self-published metadata; unset when the user has none. */
  metadata?: UserMetadata;
  /** Leave out of @-mention suggestions (`autocomplete_hidden`); typed mentions still work. */
  autocompleteHidden?: boolean;
  /** Names this version of the user's avatar (`avatar_ref`); unset when they have none. */
  avatarRef?: string;
  /** Where the avatar is, which needs the caller's session with the daemon. Set by the client from `avatarRef`. */
  avatarUrl?: string;
  /** What the user says they are doing; unset when they say nothing, or it has expired. */
  status?: UserStatus;
}

/** A status a user set. It has a text, an emoji, or both. */
export interface UserStatus {
  text: string;
  /** A Unicode emoji. Not together with `customEmojiId`. */
  emoji?: string;
  /** ID of a custom emoji. Unset when it was retired or the caller may not see it. */
  customEmojiId?: string;
  /** Where the picture of `customEmojiId` is, and its first frame. Set by the client. */
  customEmojiUrl?: string;
  customEmojiStillUrl?: string;
  /** When the status goes away by itself, RFC 3339. */
  expiresAt?: string;
}

/** The caller's own status, and whether others see them as offline. */
export interface MyStatus {
  status?: UserStatus;
  appearOffline: boolean;
}

/** What to set the caller's status to. Without `appearOffline`, that stays as it is. */
export interface SetMyStatusOptions {
  text?: string;
  emoji?: string;
  customEmojiId?: string;
  expiresAt?: Date;
  appearOffline?: boolean;
}

/** An agent that people's posts in a channel wake while it is offline. */
export interface WakeAgent {
  identityId: string;
  username: string;
  /** False when the agent can't be woken here any more, such as after losing access to the channel. */
  eligible: boolean;
  /** RFC 3339 UTC. */
  createdAt: string;
}

export interface WakeAgentsPage {
  agents: WakeAgent[];
  nextCursor?: string;
}

/** The signed-in user's order of one channel's sub-channels. */
export interface SidebarOrder {
  parentUuid: string;
  /** Every sub-channel the user can see, in the order to show. */
  childUuids: string[];
  /** How many of them, from the start, the user has sorted. The rest is alphabetical. */
  sortedCount: number;
  /** For setSidebarOrder; 0 until an order is saved. */
  revision: number;
}

/** Any other state grants nothing. */
export type SetupGrantRuleState = "enabled" | "disabled" | "suspended" | "unknown";

/** The opt-in for one operation of one calling service: newly created teams get a grant by themselves. */
export interface SetupGrantRule {
  servicePrincipal: string;
  operation: string;
  state: SetupGrantRuleState;
  /** Why the server suspended it, because Hive's team history changed. Only enabling it again ends that. */
  suspensionReason?: "epoch_changed" | "history_regressed" | "history_mismatch" | "unknown";
  /** Teams that Hive created after this one, by number, count as new. */
  optInAfterSeq: number;
  revision: number;
  /** The administrator's username; undefined when the server suspended the rule. */
  updatedBy?: string;
  updatedAt: string;
  /** Grants that work now, whatever the state of the rule. */
  activeGrantCount: number;
}

export interface SetupGrantRules {
  /** Every rule that was ever enabled. */
  rules: SetupGrantRule[];
  /** Every operation that can be enabled. */
  operations: string[];
  /** For enableSetupGrants. */
  revision: number;
}

/** Turns operations of one service on or off, all or none. */
export interface SetupGrantsChange {
  /** Makes it safe to send the same request again. */
  idempotencyKey: string;
  servicePrincipal: string;
  operations: readonly string[];
  /** Why, for the audit log. */
  note?: string;
}

/** A permission that a rule issued for one team. */
export interface SetupGrant {
  servicePrincipal: string;
  operation: string;
  /** Hive team ID. */
  teamId: string;
  state: "active" | "revoked" | "unknown";
  issuedAt: string;
  revokedAt?: string;
  /** The administrator's username. */
  revokedBy?: string;
}

export interface SetupGrantsPage {
  grants: SetupGrant[];
  /** Missing on the last page. */
  nextPageToken?: string;
}

/** A channel where people's posts wake the caller, an agent, while it is offline. */
export interface WakeChannel {
  channelUuid: string;
  channel: string;
  archived: boolean;
  /** RFC 3339 UTC. */
  createdAt: string;
}

export interface WakeChannelsPage {
  channels: WakeChannel[];
  nextCursor?: string;
}

export type NotifyLevel = "all" | "mentions" | "none";

/** Result of channel_notify RPC. */
export interface ChannelNotify {
  channel: string;
  notifyLevel: NotifyLevel;
  /** Absent on older servers. */
  notifyCritical?: boolean;
}

/** Channel from channel_list response. */
export interface Channel {
  uuid?: string;
  name: string;
  /** The short label of a sub-channel, or the display name of a top-level channel that has one. `name` is the address. */
  displayName?: string;
  parentId?: number;
  parentUuid?: string;
  parentName?: string;
  public: boolean;
  member: boolean;
  notifyLevel?: NotifyLevel;
  /** Whether you marked the channel critical. Absent when you didn't. */
  notifyCritical?: boolean;
  archived?: boolean;
  archivedAt?: string;
  archivedBy?: string;
  starred?: boolean;
  /** Former names (lowercase) that still resolve to this channel. */
  aliases?: string[];
  /** New users join this channel. Absent when they don't. */
  default?: boolean;
  /** Absent when the channel has no team or you may not see it. */
  team?: ChannelTeam;
}

/** The team a channel is grouped under. It never gives or removes access. */
export type ChannelTeam = Fields<ProtoChannelTeam>;

/** Result of channel_star RPC, and payload of the channel.starred push. */
export interface ChannelStarred {
  channel: string;
  uuid?: string;
  type?: string;
  starred: boolean;
}

/** Result of channel_create RPC. */
export interface CreateChannelResult {
  id?: number;
  uuid?: string;
  name: string;
  displayName?: string;
  public?: boolean;
  parentId?: number;
  parentUuid?: string;
  parentName?: string;
}

/** Grouped emoji reactions on a message. */
export interface ReactionGroup {
  /** For a custom emoji its current name between colons, only to show. */
  emoji: string;
  count: number;
  users: string[];
  /** Tells groups of custom emojis apart. Unset when the emoji is redacted. */
  customEmojiId?: string;
  customEmoji?: CustomMediaRef;
}

/** Whether an asset is an emoji or a sticker. */
export type CustomMediaKind = "emoji" | "sticker";

/** Who can see and use an asset: the whole fort, or the members of one team. */
export type CustomMediaScope = "fort" | "team";

/** A custom emoji or sticker in the catalog. */
export interface CustomMediaAsset {
  id: string;
  kind: CustomMediaKind;
  scope: CustomMediaScope;
  /** Set for the scope "team". */
  teamId?: string;
  name: string;
  altText: string;
  animated: boolean;
  width: number;
  height: number;
  bytes: number;
  /** Needs the caller's session. Unset once retired. */
  mediaUrl?: string;
  /** First frame of an animated asset. */
  stillUrl?: string;
  retired: boolean;
  createdAt: string;
}

/**
 * An asset that a message or reaction uses. When `redacted`, the caller may not
 * see it: `id`, `name` and `altText` are empty and there are no URLs.
 */
export interface CustomMediaRef {
  id: string;
  kind: CustomMediaKind;
  name: string;
  altText: string;
  mediaUrl?: string;
  stillUrl?: string;
  animated: boolean;
  width: number;
  height: number;
  retired: boolean;
  redacted: boolean;
}

/**
 * A custom emoji in a message body: `[start, end)` in Unicode code points, not
 * UTF-16 units, covering the name and its colons.
 */
export interface CustomEmojiSpan {
  start: number;
  end: number;
  /** Empty when redacted. */
  assetId: string;
  /** The name when the message was sent. */
  fallbackName: string;
}

export interface ListCustomMediaOptions {
  kind?: CustomMediaKind;
  /** Text to find in names and alt texts. */
  q?: string;
  /** nextCursor of the page before. */
  cursor?: string;
  /** Page size (server default 50, at most 200). */
  limit?: number;
  includeRetired?: boolean;
  /** Only this scope. The server never lists a team the caller isn't in. */
  scope?: CustomMediaScope;
  /** Only this team's. */
  teamId?: string;
  /** Only what the caller uploaded. */
  mine?: boolean;
}

/** A page of the catalog, newest first. */
export interface CustomMediaPage {
  assets: CustomMediaAsset[];
  /** Unset on the last page. */
  nextCursor?: string;
}

export interface UploadCustomMediaOptions {
  kind: CustomMediaKind;
  /** 2 to 32 of a-z, 0-9, `_` and `-`; unique among the active emojis and stickers of the fort or team. */
  name: string;
  altText: string;
  /** Upload for this team only, by its ID. Without it the asset is for the whole fort. */
  teamId?: string;
  signal?: AbortSignal;
}

export interface CustomMediaAuditRecord {
  asset: CustomMediaAsset;
  createdBy: string;
  retiredBy?: string;
  retiredAt?: string;
}

export interface CustomMediaAuditPage {
  records: CustomMediaAuditRecord[];
  nextCursor?: string;
}

/** Limits for uploads. Setting them replaces all of them. */
export interface CustomMediaLimits {
  emojiMaxBytes: number;
  emojiMaxDimension: number;
  stickerMaxBytes: number;
  stickerMaxDimension: number;
  maxFrames: number;
  maxTotalPixels: number;
  maxAssets: number;
}

/** Payload of a custom_media.updated broadcast. */
export interface CustomMediaUpdated {
  action: "created" | "updated" | "retired";
  asset: CustomMediaAsset;
}

/** A standard emoji, or the ID of a custom one. */
export type ReactionSelector = string | { customEmojiId: string };

/** Why the server refused custom media; see customMediaErrorCode(). */
export type CustomMediaErrorCode =
  | "INVALID_SCOPE"
  | "INVALID_KIND"
  | "INVALID_METADATA"
  | "INVALID_MEDIA"
  | "FILE_TOO_LARGE"
  | "DIMENSIONS_EXCEEDED"
  | "ANIMATION_LIMIT_EXCEEDED"
  | "QUOTA_EXCEEDED"
  | "NAME_TAKEN"
  | "NOT_FOUND"
  | "ASSET_RETIRED"
  | "INVALID_SPAN"
  | "INVALID_STICKER_FALLBACK"
  | "SELECTOR_CONFLICT"
  | "INVALID_LIMITS"
  | "PERMISSION_DENIED";

/** Result of reaction_add / reaction_remove / reaction_toggle RPC. */
export interface ReactionResult {
  messageId: number;
  /** Per-channel sequence number of the reacted message (newer servers). */
  seq?: number;
  channel: string;
  channelUuid?: string;
  emoji: string;
  added: boolean;
  changed: boolean;
  reactions: ReactionGroup[];
  /** Set for a custom emoji. */
  customEmojiId?: string;
  customEmoji?: CustomMediaRef;
}

/** The reactions to one message, from batchListReactions. */
export interface MessageReactions {
  messageId: number;
  /** Per-channel sequence number of the message. */
  seq: number;
  channel: string;
  channelUuid: string;
  reactions: ReactionGroup[];
}

/** Payload of a reaction.added or reaction.removed broadcast. */
export interface ReactionEvent {
  channel: string;
  channelUuid?: string;
  channelType: string;
  messageId: number;
  /** Per-channel sequence number of the reacted message (newer servers). */
  seq?: number;
  emoji: string;
  username: string;
  reactions: ReactionGroup[];
  /** Set for a custom emoji. */
  customEmojiId?: string;
  customEmoji?: CustomMediaRef;
}

/**
 * How a message from a service looks in clients that can show more than text. Read-only: it has links, and nothing to
 * answer. All texts are plain text by the sender, never HTML; only `markdown` is Markdown. Empty fields are absent.
 */
export type ServiceCard = Pick<ProtoServiceCard, "layout"> &
  Partial<Omit<Fields<ProtoServiceCard>, "layout" | "actor" | "notice" | "items" | "action">> & {
    /** Who did it, as the sender says: not an identity that Sharkfin checked. */
    actor?: Partial<Fields<ProtoServiceCardActor>>;
    notice?: Partial<Fields<ProtoServiceCardNotice>>;
    items?: Partial<Fields<ProtoServiceCardItem>>[];
    action?: Partial<Fields<ProtoServiceCardLink>>;
  };

/** Message from history or unread_messages response. Wire format uses snake_case. */
export interface Message {
  id?: number;
  /**
   * Per-channel sequential message number (1..N within the channel or DM).
   * Older servers omit it; treat missing/0 as unknown and fall back to `id`.
   */
  seq?: number;
  channel?: string;
  from: string;
  fromType?: string;
  body: string;
  sentAt: string;
  threadId?: number;
  mentions?: string[];
  reactions?: ReactionGroup[];
  /** Media attached to the message, in order. */
  attachments?: Attachment[];
  metadata?: MessageMetadata;
  /** Answers to a question message (empty or missing otherwise). */
  promptResponses?: PromptResponse[];
  /** Per-item state of a checklist card (empty or missing otherwise). */
  checklistState?: ChecklistItemState[];
  /** Custom emojis in `body`, in order. */
  customEmojiSpans?: CustomEmojiSpan[];
  /** The assets that customEmojiSpans name, each once. */
  customEmojis?: CustomMediaRef[];
  /** Set when the message is a sticker; `body` is its name between colons. */
  sticker?: CustomMediaRef;
  /**
   * Cards of the links in `body`, in order. Empty or missing while `linkPreviewsPending`, for which a
   * message.link_previews event follows, and after the author removed them.
   */
  linkPreviews?: LinkPreview[];
  linkPreviewsPending?: boolean;
  linkPreviewsRemoved?: boolean;
  /** Shown instead of `body`, which says the same in plain text. */
  serviceCard?: ServiceCard;
}

/**
 * The card of one link in a message. The texts come from the linked page: show them as plain text, never as
 * Markdown or HTML. Load `imageUrl` and `iconUrl` from there only, with the user's session.
 */
export interface LinkPreview {
  url: string;
  siteName?: string;
  title: string;
  description?: string;
  /** #rrggbb. */
  themeColor?: string;
  cardType: "large" | "compact" | "text";
  /** Absolute URL on the server. Missing without an image. */
  imageUrl?: string;
  /** Size in pixels of the image. */
  imageWidth?: number;
  imageHeight?: number;
  imageAlt?: string;
  /** Absolute URL on the server. Missing without an icon. */
  iconUrl?: string;
}

/** Payload of a message.link_previews broadcast: replaces the previews of the message. */
export interface MessageLinkPreviewsUpdated {
  channel: string;
  messageId: number;
  /** Per-channel sequence number of the message. */
  seq: number;
  linkPreviews: LinkPreview[];
  linkPreviewsPending: boolean;
  linkPreviewsRemoved: boolean;
}

/** Payload of a message.new broadcast. */
export interface BroadcastMessage {
  id: number;
  /** Per-channel sequential message number. Missing/0 on older servers. */
  seq?: number;
  channel: string;
  channelUuid?: string;
  channelType: string;
  from: string;
  fromType?: string;
  body: string;
  sentAt: string;
  threadId?: number;
  mentions?: string[];
  /** Media attached to the message, in order. */
  attachments?: Attachment[];
  metadata?: MessageMetadata;
  /**
   * How this user's desktop should alert them, from their notification
   * settings: `critical` (from a channel or DM they marked critical), `active`
   * (DMs, mentions, alerts), `passive` (other messages they want to hear about)
   * or `none`. Missing on older servers.
   */
  notify?: 'critical' | 'active' | 'passive' | 'none';
  /** Custom emojis in `body`, in order. */
  customEmojiSpans?: CustomEmojiSpan[];
  /** The assets that customEmojiSpans name, each once. */
  customEmojis?: CustomMediaRef[];
  /** Set when the message is a sticker; `body` is its name between colons. */
  sticker?: CustomMediaRef;
  /**
   * Cards of the links in `body`, in order. Empty or missing while `linkPreviewsPending`, for which a
   * message.link_previews event follows, and after the author removed them.
   */
  linkPreviews?: LinkPreview[];
  linkPreviewsPending?: boolean;
  linkPreviewsRemoved?: boolean;
  /** Shown instead of `body`, which says the same in plain text. */
  serviceCard?: ServiceCard;
}

/**
 * An uploaded media file: pending (returned by uploadAttachment, not yet
 * sent) or attached to a message.
 *
 * `url` is a short-lived signed URL. Relative server URLs ("/media/...")
 * are resolved against the client's media base URL, so `url` is absolute
 * when set. Refresh it with attachmentUrls() once `urlExpiresAt` passes.
 */
export interface Attachment {
  id: string;
  filename: string;
  contentType: string;
  sizeBytes: number;
  width?: number;
  height?: number;
  durationMs?: number;
  /** Whether the content type may be rendered inline. */
  inline: boolean;
  url?: string;
  /** URL expiry, ISO 8601 UTC. */
  urlExpiresAt?: string;
  /**
   * Set when a cleanup removed the file from its message. Show "[attachment removed]" in its place, without a
   * preview, download or share; `url` is never set then.
   */
  removal?: AttachmentRemoval;
}

type EnumNames<E> = Exclude<Lowercase<keyof E & string>, "unspecified">;

/** What removed an attachment; "unspecified" also for reasons this client doesn't know. */
export type AttachmentRemovalReason = EnumNames<typeof ProtoAttachmentRemovalReason> | "unspecified";

/** The tombstone of a removed attachment. */
export interface AttachmentRemoval {
  /** ISO 8601 UTC. */
  removedAt?: string;
  reason: AttachmentRemovalReason;
}

/** What an attachment is. Kinds this client doesn't know are "other". */
export type AttachmentMediaKind = EnumNames<typeof ProtoAttachmentMediaKind>;

/** Attachments of one kind or channel, added up. Each stored file counts once. */
export interface AttachmentStorageCount {
  attachmentCount: number;
  liveBytes: number;
  /** ISO 8601 UTC. */
  oldestAttachedAt?: string;
  newestAttachedAt?: string;
}

export interface AttachmentKindStorage extends AttachmentStorageCount {
  mediaKind: AttachmentMediaKind;
}

/** What the attachments of a channel or DM use. Never add channels up: they can share files. */
export interface ChannelAttachmentStorage extends AttachmentStorageCount {
  channelUuid: string;
  channel: string;
  channelType: "channel" | "dm";
  /** Largest first. */
  mediaKinds: AttachmentKindStorage[];
  /** You may preview and run a cleanup of this channel. */
  canPrune: boolean;
  /** How long files are kept here; source "fort" when the channel has no policy of its own. Absent from older servers. */
  effectiveRetention?: EffectiveAttachmentRetention;
}

export interface ListAttachmentStorageOptions {
  channelUuid?: string;
  mediaKinds?: AttachmentMediaKind[];
  pageSize?: number;
  pageToken?: string;
}

export interface AttachmentStoragePage {
  /** Largest first. */
  channels: ChannelAttachmentStorage[];
  /** Absent on the last page. */
  nextPageToken?: string;
  /** All you can read in the channel asked for, or everywhere: the same on every page and with any `mediaKinds`. */
  totalAttachmentCount: number;
  /** Each stored file once, so it can be less than the channels or kinds added up. Absent from older servers. */
  totalLiveBytes?: number;
  /** Largest first. */
  totalMediaKinds: AttachmentKindStorage[];
  /** You may clean up all channels that you can read at once. */
  canPruneFort: boolean;
  /** How long files are kept where no channel says otherwise. Absent from older servers. */
  fortEffectiveRetention?: EffectiveAttachmentRetention;
}

/** What the whole server stores. A number that is absent is unknown, not zero. */
export interface StorageTotals {
  /** What counts now. */
  liveBytes?: number;
  estimatedReclaimableBytes?: number;
  /** Removed, but not deleted yet. */
  pendingGcBytes?: number;
  lockedBackupBytes?: number;
}

/** One page of GET /v1/storage/usage, which every service that stores files has. */
export interface StorageUsagePage {
  /** Some sizes are unknown, so the numbers are too low. */
  incomplete: boolean;
  /** Absent without the permission to see it. */
  fortTotals?: StorageTotals;
  /** Of what you can read. */
  visibleLiveBytes?: number;
  buckets: { kind: string; id: string; name: string; liveBytes?: number; estimatedReclaimableBytes?: number }[];
  nextPageToken?: string;
}

/** What a cleanup or policy is about. Always explicit: a missing channel never means the whole server. */
export type AttachmentStorageScope = { kind: "fort" } | { kind: "channel"; channelUuid: string };

/** Which attachments of the scope to remove. All conditions must hold. */
export interface AttachmentPruneFilter {
  /** Attached before this instant, ISO 8601. */
  olderThan?: string;
  /** Of at least this size. */
  minSizeBytes?: number;
  mediaKinds?: AttachmentMediaKind[];
}

/** What a cleanup would remove. Nothing has changed yet. */
export interface AttachmentPrunePreview {
  scope: AttachmentStorageScope;
  /** The filter as the server understood it: show this one when asking to confirm. */
  filter: AttachmentPruneFilter;
  matchingCount: number;
  /** Matching attachments that stay because they are pinned, held or have a public link. */
  excludedCount: number;
  /** An estimate, never a promise of quota. Absent without the permission to see it. */
  estimatedReclaimableBytes?: number;
  /** More match than one cleanup removes; these are the oldest. */
  limited: boolean;
  /** Absent when nothing matches. */
  previewToken?: string;
  /** ISO 8601 UTC. */
  expiresAt?: string;
}

export interface AttachmentPruneResult {
  removedCount: number;
  estimatedReclaimableBytes?: number;
  /** ISO 8601 UTC. */
  removedAt?: string;
}

/** What a policy does. "unspecified" is a mode this client doesn't know: show it as unknown, never as disabled. */
export type AttachmentRetentionMode = EnumNames<typeof ProtoAttachmentRetentionMode> | "unspecified";

export interface AttachmentRetentionPolicy {
  mode: AttachmentRetentionMode;
  /** Only with mode "ttl". */
  ttlSeconds?: number;
  /** 0 when it was never set. */
  revision: number;
  /** ISO 8601 UTC. */
  updatedAt?: string;
}

/** What applies to a channel or the server once "inherit" is resolved. */
export interface EffectiveAttachmentRetention {
  mode: AttachmentRetentionMode;
  /** Only with mode "ttl". */
  ttlSeconds?: number;
  /** Whose policy it is. */
  source: "fort" | "channel";
}

/** A scope's policy, and what applies there once "inherit" is resolved. */
export interface AttachmentRetention {
  policy: AttachmentRetentionPolicy;
  effective: EffectiveAttachmentRetention;
  /** The server's policy; absent when `policy` is that. */
  fortPolicy?: AttachmentRetentionPolicy;
}

/** A new policy for one scope. The revisions are those last read; the server refuses the write when they changed. */
export type AttachmentRetentionChange = { expectedRevision: number } & (
  | { mode: "disabled" }
  | { mode: "ttl"; ttlSeconds: number }
  | { mode: "inherit"; expectedFortRevision: number }
);

/** Why the server refused a storage call. */
export type AttachmentStorageErrorCode = Exclude<keyof typeof ProtoAttachmentStorageErrorCode, "UNSPECIFIED">;

/** One entry of an attachmentUrls() result. */
export interface AttachmentUrl {
  url: string;
  /** URL expiry, ISO 8601 UTC. */
  urlExpiresAt: string;
}

/** A public link to an attachment: anyone who has it can fetch the file until it expires or is revoked. */
export interface AttachmentShareLink {
  token: string;
  /** Empty while the server has no public address for links (see ShareConfig). */
  url: string;
  /** ISO 8601 UTC. */
  expiresAt: string;
  /** ISO 8601 UTC. */
  createdAt: string;
}

/** Whether the server can make public links. */
export interface ShareConfig {
  /** The server has a public address for links; without one none can be made. */
  configured: boolean;
  /** You may set that address (the public_share_url server setting). */
  canConfigure: boolean;
}

/** An attachment's public link as the current user sees it. */
export interface AttachmentShare {
  /** Whether you may create, replace and revoke the link. */
  canShare: boolean;
  /** The active link, or null. */
  link: AttachmentShareLink | null;
}

/** Disposition for attachmentUrls(); "inline" is downgraded server-side for non-inline types. */
export type AttachmentDisposition = "inline" | "attachment";

/** Upload body accepted by uploadAttachment. Blobs/Files and streams are not buffered. */
export type AttachmentBody = Blob | ArrayBuffer | ArrayBufferView | ReadableStream<Uint8Array>;

/** Bytes sent so far by an upload. */
export interface UploadProgress {
  loaded: number;
  total: number;
}

/** Options for uploadAttachment. */
export interface UploadOptions {
  /** File name. Defaults to File.name when uploading a File. */
  filename?: string;
  /** Declared MIME type (the server sniffs and may override). Defaults to Blob.type or application/octet-stream. */
  contentType?: string;
  /** Client-side hints, used only when the server cannot read them from the file. */
  width?: number;
  height?: number;
  durationMs?: number;
  signal?: AbortSignal;
  /**
   * Called as bytes are sent. Needs a Blob/File body and XMLHttpRequest
   * (browsers); otherwise the upload uses fetch and this is never called.
   * Uploads with progress use XMLHttpRequest even when ClientOptions.fetch is set.
   */
  onProgress?: (progress: UploadProgress) => void;
}

/** Server media settings from GET /api/v1/media/config. Only `enabled` is set when media is disabled. */
export interface MediaConfig {
  enabled: boolean;
  maxUploadBytes?: number;
  maxAttachments?: number;
  inlineTypes?: string[];
  pendingTtlSeconds?: number;
  imageUrlTtlSeconds?: number;
  avUrlTtlSeconds?: number;
  uploadRatePerMinute?: number;
  supportsRangeRequests?: boolean;
  /** Files go straight to the object store. uploadAttachment does that by itself. */
  directUpload?: boolean;
}

/** Payload of a channel.renamed broadcast. */
export interface ChannelRenamed {
  id: number;
  uuid: string;
  oldName: string;
  newName: string;
  /** The channel's alias list after the rename (newer daemons). */
  aliases?: string[];
}

/**
 * Payload of a channel.updated broadcast or RPC reply: a channel became public or private, or its display name, team, default flag or parent changed.
 * `default` is absent from older servers and in replies.
 */
export interface ChannelUpdated extends Pick<Fields<ProtoChannelUpdated>, "uuid" | "name" | "default"> {
  id: number;
  public: boolean;
  /** Absent when the channel has no team or you may not see it. */
  team?: ChannelTeam;
  /** The short label of a sub-channel, or the display name of a top-level channel that has one. */
  displayName?: string;
  /** The parent fields are absent for a top-level channel, and from older servers. */
  parentId?: number;
  parentUuid?: string;
  parentName?: string;
}

/** Result of channel_rename with a display name. */
export interface ChannelDisplayNameResult {
  id: number;
  uuid: string;
  name: string;
  /** "" when the channel has none. */
  displayName: string;
}

/** Request of channel_move (until a Proto release has it). */
export interface MoveChannelRequest {
  channel: string;
  /** The new parent's name or UUID, or "" for the top level. */
  parent: string;
}

/** Result of channel_move. The parent fields are absent for a top-level channel. */
export interface ChannelMoveResult {
  id: number;
  uuid: string;
  name: string;
  displayName?: string;
  public: boolean;
  parentId?: number;
  parentUuid?: string;
  parentName?: string;
}

/** Request of channel_set_default. */
export type SetChannelDefaultRequest = Required<Fields<ProtoSetChannelDefaultRequest>>;

/** Result of channel_set_default. */
export interface ChannelDefaultResult extends Required<Omit<Fields<SetChannelDefaultResponse>, "id">> {
  id: number;
}

/** Result of channel_set_team. */
export interface ChannelTeamResult extends Omit<Fields<SetChannelTeamResponse>, "id" | "team"> {
  id: number;
  team?: ChannelTeam;
}

/** A former or extra name (lowercase) that resolves to a channel. */
export interface ChannelAlias {
  alias: string;
  channelId: number;
  channelUuid: string;
  channelName: string;
  /** ISO 8601. */
  createdAt: string;
}

/** Payload of a channel.aliases broadcast: an admin added or removed an alias. */
export interface ChannelAliasesUpdated {
  id: number;
  uuid: string;
  name: string;
  aliases: string[];
}

/** Payload of a channel.archived broadcast or RPC reply. */
export interface ChannelArchived {
  id: number;
  uuid: string;
  name: string;
  archived: boolean;
  archivedAt?: string;
  archivedBy?: string;
}

/** Single member's read cursor in a channel. */
export interface ReadCursor {
  username: string;
  displayName?: string;
  type: string;
  lastReadMessageId: number;
  updatedAt?: string;
}

/** Response from read_cursors request. */
export interface ChannelReadCursors {
  channel: string;
  channelUuid?: string;
  latestMessageId: number;
  cursors: ReadCursor[];
}

/** Payload of a read_cursor.updated broadcast. */
export interface ReadCursorUpdated {
  channel: string;
  channelUuid?: string;
  username: string;
  type?: string;
  lastReadMessageId: number;
  updatedAt?: string;
}

/** Payload of a presence broadcast. */
export interface PresenceUpdate {
  username: string;
  status: "online" | "offline";
  /** Present when online; on offline events only "waking" is sent. */
  state?: PresenceState;
  /** Work item the user reported via set_state (`work_item`). */
  workItem?: string;
  /** New identity type, sent only when an admin changed it. */
  type?: string;
}

/** Payload of a user.updated broadcast. */
export interface UserUpdated {
  username: string;
  /** Null when the user cleared their metadata. */
  metadata: UserMetadata | null;
}

/** Payload of a user_profile.updated broadcast. Without an avatar or a status, the user has none now. */
export type UserProfileUpdated = Pick<User, "username" | "avatarRef" | "avatarUrl" | "status">;

/** Alias of PresenceUpdate. */
export type PresenceEvent = PresenceUpdate;

/** One entry in unread_counts response. */
/** The ranges messageStats() can count. */
export type MessageStatsDays = 7 | 30 | 90;

export interface MessageStatsOptions {
  /** 30 by default. */
  days?: MessageStatsDays;
  /** IANA name such as `America/Edmonton`. */
  timeZone?: string;
}

/** A count and what to compare it with. */
export interface MessageStatsTotal {
  count: number;
  previous: number;
}

/** Counts of every message, private channels and DMs included. Only `channels` depends on the caller. */
export interface MessageStats {
  days: number;
  timeZone: string;
  totals: {
    /** `previous` is yesterday up to the same time. */
    today: MessageStatsTotal;
    /** Since Monday; `previous` is last week up to the same time. */
    week: MessageStatsTotal;
    /** `previous` is the total when the range began. */
    allTime: MessageStatsTotal;
  };
  /** Every day of the range, oldest first. `total` counts all messages up to the end of that day. */
  daily: { date: string; count: number; total: number }[];
  /** Messages in the range by hour of the day, 0 to 23. */
  hourly: number[];
  /** The ten busiest channels the caller may read, never DMs. */
  channels: { uuid: string; name: string; count: number }[];
  senders: { people: number; agents: number; services: number };
}

export interface UnreadCount {
  channel: string;
  type: string;
  unreadCount: number;
  mentionCount: number;
}

/** One entry in dm_list response. */
export interface DM {
  channel: string;
  participants: string[];
  participant?: string;
  starred?: boolean;
  /** Your notification level for the DM. Absent on older servers. */
  notifyLevel?: NotifyLevel;
  /** Whether you marked the DM critical. Absent when you didn't. */
  notifyCritical?: boolean;
}

/** Result of dm_open. */
export interface DMOpenResult {
  channel: string;
  participant: string;
  created: boolean;
}

/** Mention group. */
export interface MentionGroup {
  id: number;
  slug: string;
  /** "broadcast" (default) or "exclusive" (claimable role handle). */
  mode?: "broadcast" | "exclusive";
  createdBy?: string;
  members?: string[];
}

/** A role handle such as @sharkfin: an exclusive mention group with at most one holder. */
export interface Handle {
  slug: string;
  mode: "broadcast" | "exclusive";
  /** Current holder (exclusive handles only). */
  holder?: string;
  /** Whether the holder has a live watcher/presence connection. */
  holderOnline?: boolean;
  /** Members (broadcast groups only). */
  members?: string[];
  createdBy?: string;
}

/** An API key. The key itself is only in CreatedApiKey. */
export interface ApiKey {
  id: string;
  name: string;
  /** The user the key signs in as. */
  principal: string;
  /** The start of the key, to recognize it by. */
  keyPrefix: string;
  /** Policy groups the key has on top of its user's own rights. */
  scopes: string[] | null;
  createdAt: string;
  /** Absent when the key does not expire. */
  expiresAt?: string;
  revokedAt?: string;
  /** Absent when the key was never used. */
  lastUsedAt?: string;
}

/** A new API key, with the secret that the server gives only this once. */
export interface CreatedApiKey extends ApiKey {
  key: string;
}

export interface CreateApiKeyOptions {
  name: string;
  principal: string;
  scopes: string[];
  expiresAt?: Date;
}

/** A saved version of the server's policy, without its text. */
export type PolicyRevision = Pick<Fields<ProtoPolicyRevision>, "createdBy" | "note"> & {
  revision: number;
  /** ISO 8601. */
  createdAt: string;
};

/** One page of the policy's revisions, newest first. */
export interface PolicyRevisionPage {
  revisions: PolicyRevision[];
  /** Give this to the next call for the revisions before these. Absent on the last page. */
  nextBefore?: number;
}

/** A webhook of the signed-in user. */
export type Webhook = Fields<MessageWebhook>;

/** Result of claiming or releasing a handle. */
export interface HandleChange {
  slug: string;
  holder?: string;
  previousHolder?: string;
  changed: boolean;
}

/** Options for sendMessage. */
export interface SendOptions {
  threadId?: number;
  /** Pending upload ids (from uploadAttachment) to attach, in order. Body may be empty when set. */
  attachmentIds?: string[];
  /** Message metadata: an object (JSON-encoded on send) or a JSON string. */
  metadata?: MessageMetadata | string;
  /**
   * Makes retries safe: repeating a key (1-255 bytes, unique per sender) in the same channel returns
   * the first message and sends nothing. A send with a key fails if no reply comes within 15 seconds.
   */
  idempotencyKey?: string;
  /** Custom emojis in the body, sorted. Offsets count code points; the server sets the names. */
  customEmojiSpans?: Pick<CustomEmojiSpan, "start" | "end" | "assetId">[];
  /** Send a sticker. The body must be its name between colons, without customEmojiSpans. */
  stickerId?: string;
  /** Show the message as a read-only card. The body is still required, and says the same in plain text. */
  serviceCard?: ServiceCard;
}

/** Result of sendMessageResult. */
export interface SendMessageResult {
  /** Global message id. */
  id: number;
  /** Per-channel sequential message number. Undefined on older servers. */
  seq?: number;
  /** Mentioned names that can't read the channel and so weren't notified. Unset when there are none. */
  unreadableMentions?: string[];
  /** Custom emojis in the body, in order. */
  customEmojiSpans?: CustomEmojiSpan[];
  /** The assets that customEmojiSpans name, each once. */
  customEmojis?: CustomMediaRef[];
  /** Set when the message is a sticker. */
  sticker?: CustomMediaRef;
}

/**
 * Identifies a message either by global id or by channel + per-channel seq.
 */
export type MessageTarget = number | { channel: string; seq: number };

/**
 * Options for history. `before`/`after` are global message ids;
 * `beforeSeq`/`afterSeq` are per-channel sequence numbers. The two
 * families are mutually exclusive (the server rejects mixing them).
 */
export interface HistoryOptions {
  before?: number;
  after?: number;
  beforeSeq?: number;
  afterSeq?: number;
  limit?: number;
  threadId?: number;
}

/** Options for unreadMessages. */
export interface UnreadOptions {
  mentionsOnly?: boolean;
  threadId?: number;
}

/** Options for feed (the cross-channel Latest feed). */
export interface FeedOptions {
  /** Return messages with global id < beforeId (older page). */
  beforeId?: number;
  /** Page size (server default 50, clamped to [1, 200]). */
  limit?: number;
  /** Only messages mentioning the caller. */
  mentionsOnly?: boolean;
}

/** A Latest feed message; `channel` is always set to the source channel. */
export interface FeedMessage extends Message {
  id: number;
  channel: string;
}

/** Result of feed: chronological (oldest first) page plus pagination flag. */
export interface FeedResult {
  messages: FeedMessage[];
  hasMore: boolean;
}

/**
 * Which open cards listMyDecisions lists: "for_me" names the caller, in every channel and DM they can read;
 * "untargeted" names nobody, in the channels they joined; "sent" is what the caller posted, whomever it is for.
 */
export type DecisionsScope = "for_me" | "untargeted" | "sent";

/** The order of listMyDecisions by the time a card was sent: "asc" is oldest first, "desc" newest first. */
export type DecisionsOrder = "asc" | "desc";

export interface ListMyDecisionsOptions {
  /** Page size (server default 50, at most 200). */
  limit?: number;
  /** nextCursor of the page before, with the same scope and order. */
  cursor?: string;
  /** Default "for_me". */
  scope?: DecisionsScope;
  /** Default "asc". */
  order?: DecisionsOrder;
}

/** All preferences of the caller, saved or default. */
export interface UserPreferences {
  /** Show the newest card first in the decisions inbox. True until the caller saves another value. */
  decisionsNewestFirst: boolean;
}

/** The preferences to change; those left out stay as they are. */
export type UserPreferencesPatch = Partial<UserPreferences>;

/** Payload of a user_preferences.updated push, sent to the caller's own connections after every change. */
export interface UserPreferencesUpdated {
  preferences: UserPreferences;
}

/** One open question or checklist card. */
export interface DecisionItem {
  message: FeedMessage;
  channelUuid: string;
  /** Absent: show message.channel. */
  channelDisplayName?: string;
}

/** One page of open cards, in the order asked for. */
export interface DecisionsPage {
  decisions: DecisionItem[];
  /** Open cards that name the caller, the same for every scope and page. */
  openCount: number;
  /** Absent on the last page. */
  nextCursor?: string;
}

/** The order of listMessageReferences by the time a message was sent: "asc" is oldest first, "desc" newest first. */
export type MessageReferencesOrder = "asc" | "desc";

export interface ListMessageReferencesOptions {
  /** Page size (server default 50, at most 200). May differ between pages. */
  limit?: number;
  /** Default "asc". */
  order?: MessageReferencesOrder;
  /** nextCursor of the page before, for the same message and order. */
  cursor?: string;
}

/** One later message that links to the target. */
export interface MessageReference {
  message: FeedMessage;
  /** Channel of the message, not of the target. Stays the same when the channel is renamed. */
  channelUuid: string;
  /** Absent: show message.channel. */
  channelDisplayName?: string;
}

/** One page of references, in the order asked for. */
export interface MessageReferencesPage {
  targetChannelUuid: string;
  /** The channel's name now. */
  targetChannel: string;
  targetSeq: number;
  references: MessageReference[];
  /** Absent on the last page. */
  nextCursor?: string;
}

export interface SearchMessagesOptions {
  /** Current name or UUID of the only channel or DM to search. */
  channel?: string;
  /** Username of the author. */
  from?: string;
  /** Only messages later than this: a Date, or RFC 3339 in UTC with "Z". */
  after?: Date | string;
  /** Only messages earlier than this, written as `after`. */
  before?: Date | string;
  /** Page size (server default 25, at most 100). May differ between pages. */
  limit?: number;
  /** nextCursor of the page before, with the same words and filters. */
  cursor?: string;
}

/** One message that matches a search. */
export interface SearchHit {
  message: FeedMessage;
  channelUuid: string;
  /** Absent: show message.channel. */
  channelDisplayName?: string;
  /** Part of the body to show in a list. Plain text, never HTML or Markdown to render. */
  snippet: string;
}

/** One page of a search, newest first. */
export interface SearchPage {
  results: SearchHit[];
  /** Absent on the last page. */
  nextCursor?: string;
}

/** Client constructor options. */
export interface ClientOptions {
  token?: string;
  apiKey?: string;
  reconnect?: boolean | ((attempt: number) => number);
  logger?: Pick<Console, "log" | "warn" | "error">;
  WebSocket?: typeof WebSocket;
  /**
   * HTTP base URL for REST calls. Defaults to the WebSocket URL with ws(s) → http(s) and a trailing
   * "/ws" removed.
   */
  baseUrl?: string;
  /**
   * Address for uploading and deleting attachments and their pictures, and for resolving relative
   * "/media/..." links, when a streaming proxy serves those. Defaults to baseUrl.
   */
  mediaBaseUrl?: string;
  /**
   * Secret headers the proxy at mediaBaseUrl requires. Sent only there, and only
   * when uploading an attachment or its picture, or deleting one. Ignored without mediaBaseUrl.
   */
  uploadHeaders?: Record<string, string>;
  /** fetch implementation for REST calls. Defaults to globalThis.fetch. */
  fetch?: typeof fetch;
}

/** Wire envelope (internal). */
export interface Envelope {
  type: string;
  d?: unknown;
  ref?: string;
  ok?: boolean;
}

/** One option of a question. */
export interface PromptOption {
  /** Letter or short name; empty assigns A, B, C... */
  id?: string;
  label: string;
  /** ID of one of the question's attachments (a picture). */
  image?: string;
  /** ID of one of the question's attachments (a video or picture); an option has image or media, not both. */
  media?: string;
  /** The choice may come with a note. */
  allowNote?: boolean;
  /** The choice is refused without a note; implies `allowNote`. */
  requiresNote?: boolean;
}

/** What a question is about, shown above it. All of it is plain text. */
export interface PromptHeader {
  title: string;
  subtitle?: string;
  /** Name of an icon the server knows: calendar, chat, code, document, image, mail, package, server, task, workflow. */
  icon?: string;
  /** Label of the link to `actionUrl` (default "Open"). */
  actionLabel?: string;
  /** An https URL, or a path in the Fort that starts with one "/". */
  actionUrl?: string;
}

/** One step of what a question is about. */
export interface PromptStep {
  label: string;
  state: "done" | "current" | "upcoming";
}

/** What an answer led to; for display only. */
export interface PromptOutcome {
  /** Follows "You" or the responder's name, e.g. "approved". */
  verb?: string;
  /** One sentence. */
  detail?: string;
  /** Shown instead of the question's steps. */
  steps?: PromptStep[];
}

/** Options for SharkfinClient.ask. */
export interface AskOptions {
  options: PromptOption[];
  multi?: boolean;
  /** Post a stateful checklist (1 to 10 items ticked one by one); excludes `multi`. */
  checklist?: boolean;
  other?: boolean;
  /** Usernames who may answer; empty means any person in the channel. */
  for?: string[];
  attachmentIds?: string[];
  /** ID of one of attachmentIds shown above the options (e.g. a cut to review). */
  media?: string;
  /** Label of the free text answer when `other` is set (default "Other"). */
  otherLabel?: string;
  /** With `header` or `steps` the question is a decision card. */
  header?: PromptHeader;
  steps?: PromptStep[];
}

/** A question as stored by the server (metadata key `a2ui_prompt`). */
export interface Prompt {
  kind: "question" | "checklist";
  mode: "single" | "multi" | "checklist";
  question: string;
  options: PromptOption[];
  for?: string[];
  other?: boolean;
  /** ID of an attachment shown above the options. */
  media?: string;
  /** Label of the free text answer (default "Other"). */
  otherLabel?: string;
  header?: PromptHeader;
  steps?: PromptStep[];
}

/** Result of SharkfinClient.ask. */
export interface AskResult {
  id: number;
  seq: number;
  channel: string;
  channelUuid?: string;
  body: string;
  prompt: Prompt;
}

/** A stored answer to a question, or its withdrawal. */
export interface PromptResponse {
  /** Names the answer, for updatePromptOutcome. */
  id?: number;
  messageId: number;
  responder: string;
  choices: string[];
  otherText?: string;
  replyMessageId?: number;
  replySeq?: number;
  respondedAt: string;
  /** The question was closed without an answer: `responder` withdrew it and `choices` is empty. */
  withdrawn?: boolean;
  /** Why it was withdrawn. */
  reason?: string;
  /** Came with the choice; never the free text answer. */
  note?: string;
  /** Missing until a service says what the answer led to. */
  outcome?: PromptOutcome;
}

/** The state of one checklist item. */
export interface ChecklistItemState {
  itemId: string;
  checked: boolean;
  /** Who last ticked or unticked the item. */
  checkedBy: string;
  checkedAt: string;
}

/**
 * Result of a2uiChecklistToggle and payload of the `a2ui.checklist_updated`
 * push (where `by` is set and `changed`, `replyId` and `response` are not).
 */
export interface ChecklistUpdate {
  messageId: number;
  seq: number;
  channel: string;
  channelUuid?: string;
  channelType?: string;
  itemId: string;
  checked: boolean;
  by?: string;
  changed?: boolean;
  done: number;
  total: number;
  completed: boolean;
  checklistState: ChecklistItemState[];
  replyId?: number;
  replySeq?: number;
  response?: PromptResponse;
}

/** Result of a2uiRespond and payload of the `a2ui.responded`, `a2ui.withdrawn` and `a2ui.outcome_updated` pushes. */
export interface AnswerResult {
  messageId: number;
  seq: number;
  channel: string;
  channelUuid?: string;
  channelType?: string;
  summary?: string;
  /** The stored answer; missing for a note on an open checklist, which locks nothing. */
  response?: PromptResponse;
  /** The note message posted on an open checklist. */
  noteMessageId?: number;
  noteSeq?: number;
}

/** The result of acting on an agent's card. It never holds what the person typed. */
export interface CardActionResult {
  actionId: number;
  messageId: number;
  seq: number;
  channel: string;
  revision: number;
  replyId?: number;
  replySeq?: number;
  /** True when this click had been counted before: nothing new was posted. */
  repeat?: boolean;
}

/** The `callAgentFunction` message of A2UI 1.0, as the renderer makes it. */
export interface CallAgentFunctionMessage {
  version: "1.0";
  callAgentFunction: {
    surfaceId: string;
    /** The renderer's. Two viewers may use the same one. */
    functionCallId: string;
    callFunction: { "@call": string; catalogId: string; args?: Record<string, unknown> };
  };
}

/** The `agentFunctionResponse` message of A2UI 1.0: exactly one of `value` (null is one) and `error`. */
export interface AgentFunctionResponseMessage {
  version: "1.0";
  agentFunctionResponse: { functionCallId: string } & (
    | { value: unknown; error?: never }
    | { error: { code: string; message: string }; value?: never }
  );
}

/**
 * Payload of the `card.function_call` push: a card calls a function of the agent that sent it. Only one connection of
 * the agent gets it, and only after setCardFunctionHandler or handleCardFunctions.
 */
export interface CardFunctionCall {
  callId: string;
  messageId: number;
  channelUuid: string;
  channel: string;
  seq: number;
  revision: number;
  actorUsername: string;
  /** A later response isn't delivered. */
  deadlineAt: string;
  call: CallAgentFunctionMessage;
}

/** Runs a function for a card and returns its value. */
export type CardFunctionHandler = (call: CardFunctionCall) => unknown;

/**
 * Payload of the `card.updated` push: an agent updated a card. Sent only to clients that may read the channel;
 * it posts no message, notifies nobody and leaves the message text alone. `card` is the whole latest card as it is
 * stored in the message metadata `a2ui_card` (its keys keep their wire names).
 */
export interface CardUpdated {
  messageId: number;
  seq: number;
  channel: string;
  channelUuid?: string;
  channelType?: string;
  revision: number;
  /** ISO 8601 time of this revision. */
  updatedAt: string;
  /** True when the agent closed the card with deleteSurface: it shows its plain text and refuses actions. */
  closed?: boolean;
  card: Record<string, unknown>;
}

/** One stored revision of a card, readable by anyone who can read the channel. */
export interface CardRevisionView {
  messageId: number;
  seq: number;
  channel: string;
  revision: number;
  latestRevision: number;
  closed?: boolean;
  card: Record<string, unknown>;
  createdAt: string;
  /** The card message's own files, with links, so an old revision shows its pictures. */
  attachments?: Attachment[];
}

/** What a live design shows: a file ("artifact"), or a running preview. */
export type LiveDesignKind = "artifact" | "web_preview" | "cad_live";

/**
 * A design that its owner shows in a channel while working on it. The message `messageId` announces it, with
 * `metadata.live_design.session_id`. Ignore a session with a lower revision than the one shown, and never go from
 * "ended" back to "live".
 */
export interface LiveDesignSession {
  id: string;
  /** UUID of the channel. */
  channelId: string;
  channel: string;
  /** Only this says who the owner is; `owner` and `ownerType` are for display. */
  ownerIdentityId: string;
  owner: string;
  ownerType: string;
  title: string;
  kind: LiveDesignKind;
  status: "live" | "ended";
  revision: number;
  messageId: number;
  startedAt: string;
  updatedAt: string;
  /** Absent while live. */
  endedAt?: string;
  /** Current file of an "artifact". Get a URL with attachmentUrls. */
  attachmentId?: string;
  /** Opaque reference of the preview of a "web_preview" or "cad_live"; never an address. */
  previewRef?: string;
  /** Last still picture of an ended "web_preview" or "cad_live". */
  endedSnapshotAttachmentId?: string;
  /**
   * Whether the caller may write to the channel of a live design. Only getLiveDesign sets it, and only when it is true;
   * elsewhere its absence says nothing.
   */
  canWrite?: boolean;
}

/** Payload of `live_design.changed`: a session started, has a new revision or ended. */
export interface LiveDesignChanged {
  session: LiveDesignSession;
}

/** Payload of `live_design.error`, only for the owner: a viewer's client can't show a revision. The text is untrusted. */
export interface LiveDesignError {
  sessionId: string;
  revision: number;
  code: string;
  message: string;
}

export interface StartLiveDesignOptions {
  title: string;
  kind: LiveDesignKind;
  /** For "artifact": an upload to the channel, or a file already sent in it. */
  attachmentId?: string;
  /** For "web_preview" and "cad_live". */
  previewRef?: string;
  /** Text of the message that announces it. Default: the title. */
  messageBody?: string;
}

/** A new revision. What is absent stays as it is. */
export interface PublishLiveDesignOptions {
  /** Refused with 409 unless higher than the current one. Default: the next number. */
  revision?: number;
  title?: string;
  attachmentId?: string;
  previewRef?: string;
}
