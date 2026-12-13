// SPDX-License-Identifier: Apache-2.0

/** User from user_list response. */
export interface User {
  username: string;
  online: boolean;
  type: string;
  state?: string;
}

export type NotifyLevel = "all" | "mentions" | "none";

/** Channel from channel_list response. */
export interface Channel {
  uuid?: string;
  name: string;
  displayName?: string;
  parentId?: number;
  parentUuid?: string;
  parentName?: string;
  public: boolean;
  member: boolean;
  notifyLevel?: NotifyLevel;
  archived?: boolean;
  archivedAt?: string;
  archivedBy?: string;
  starred?: boolean;
}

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
  emoji: string;
  count: number;
  users: string[];
}

/** Result of reaction_add / reaction_remove / reaction_toggle RPC. */
export interface ReactionResult {
  messageId: number;
  channel: string;
  channelUuid?: string;
  emoji: string;
  added: boolean;
  changed: boolean;
  reactions: ReactionGroup[];
}

/** Payload of a reaction.added or reaction.removed broadcast. */
export interface ReactionEvent {
  channel: string;
  channelUuid?: string;
  channelType: string;
  messageId: number;
  emoji: string;
  username: string;
  reactions: ReactionGroup[];
}

/** Message from history or unread_messages response. Wire format uses snake_case. */
export interface Message {
  id?: number;
  channel?: string;
  from: string;
  fromType?: string;
  body: string;
  sentAt: string;
  threadId?: number;
  mentions?: string[];
  reactions?: ReactionGroup[];
}

/** Payload of a message.new broadcast. */
export interface BroadcastMessage {
  id: number;
  channel: string;
  channelUuid?: string;
  channelType: string;
  from: string;
  fromType?: string;
  body: string;
  sentAt: string;
  threadId?: number;
  mentions?: string[];
}

/** Payload of a channel.renamed broadcast. */
export interface ChannelRenamed {
  id: number;
  uuid: string;
  oldName: string;
  newName: string;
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
  state?: "active" | "idle";
}

/** One entry in unread_counts response. */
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
}

/** Options for history. */
export interface HistoryOptions {
  before?: number;
  after?: number;
  limit?: number;
  threadId?: number;
}

/** Options for unreadMessages. */
export interface UnreadOptions {
  mentionsOnly?: boolean;
  threadId?: number;
}

/** Client constructor options. */
export interface ClientOptions {
  token?: string;
  apiKey?: string;
  reconnect?: boolean | ((attempt: number) => number);
  logger?: Pick<Console, "log" | "warn" | "error">;
  WebSocket?: typeof WebSocket;
}

/** Wire envelope (internal). */
export interface Envelope {
  type: string;
  d?: unknown;
  ref?: string;
  ok?: boolean;
}
