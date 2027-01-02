// SPDX-License-Identifier: Apache-2.0
import { Emitter } from "./emitter.js";
import { CardFunctionError, SharkfinError } from "./errors.js";
import type { ClientCapabilities, RegisterWebhookRequest, SetChannelTeamRequest, UpdateWebhookRequest } from "@workfort/proto";
import type {
  Fields,
  Hold,
  HoldActor,
  HoldDelivery,
  HoldAgentResult,
  User,
  UserMetadata,
  UserUpdated,
  UserProfileUpdated,
  UserStatus,
  MyStatus,
  SetMyStatusOptions,
  Channel,
  ChannelNotify,
  NotifyLevel,
  ChannelDisplayNameResult,
  ChannelRenamed,
  ChannelUpdated,
  ChannelMoveResult,
  MoveChannelRequest,
  ChannelTeam,
  ChannelTeamResult,
  ChannelDefaultResult,
  SetChannelDefaultRequest,
  ChannelAliasesUpdated,
  ChannelAlias,
  ChannelArchived,
  ChannelStarred,
  CreateChannelResult,
  ReadCursor,
  ChannelReadCursors,
  ReadCursorUpdated,
  CustomMediaKind,
  CustomMediaAsset,
  CustomMediaRef,
  CustomEmojiSpan,
  ListCustomMediaOptions,
  CustomMediaPage,
  UploadCustomMediaOptions,
  CustomMediaAuditRecord,
  CustomMediaAuditPage,
  CustomMediaLimits,
  CustomMediaUpdated,
  ReactionSelector,
  ReactionGroup,
  ReactionResult,
  MessageReactions,
  ReactionEvent,
  AskOptions,
  AskResult,
  AnswerResult,
  AgentFunctionResponseMessage,
  CallAgentFunctionMessage,
  CardActionResult,
  CardFunctionCall,
  CardFunctionHandler,
  CardRevisionView,
  CardUpdated,
  ChecklistItemState,
  ChecklistUpdate,
  Prompt,
  PromptHeader,
  PromptOption,
  PromptOutcome,
  PromptResponse,
  Message,
  MessageMetadata,
  BroadcastMessage,
  LinkPreview,
  MessageLinkPreviewsUpdated,
  PresenceUpdate,
  PresenceState,
  UnreadCount,
  DM,
  DMOpenResult,
  MentionGroup,
  Handle,
  HandleChange,
  ApiKey,
  CreateApiKeyOptions,
  CreatedApiKey,
  PolicyRevision,
  PolicyRevisionPage,
  Webhook,
  SendOptions,
  ServiceCard,
  SendMessageResult,
  MessageTarget,
  Attachment,
  AttachmentRemoval,
  AttachmentRemovalReason,
  AttachmentMediaKind,
  AttachmentKindStorage,
  ChannelAttachmentStorage,
  ListAttachmentStorageOptions,
  AttachmentStoragePage,
  StorageUsagePage,
  AttachmentStorageScope,
  AttachmentPruneFilter,
  AttachmentPrunePreview,
  AttachmentPruneResult,
  AttachmentRetentionMode,
  AttachmentRetentionPolicy,
  AttachmentRetention,
  EffectiveAttachmentRetention,
  AttachmentRetentionChange,
  AttachmentShare,
  AttachmentShareLink,
  ShareConfig,
  AttachmentUrl,
  AttachmentDisposition,
  AttachmentBody,
  UploadOptions,
  UploadProgress,
  MediaConfig,
  HistoryOptions,
  UnreadOptions,
  FeedOptions,
  DecisionsPage,
  SetupGrant,
  SetupGrantRule,
  SetupGrantRules,
  SetupGrantsChange,
  SetupGrantsPage,
  SidebarOrder,
  WakeAgent,
  WakeAgentsPage,
  WakeChannel,
  WakeChannelsPage,
  ListMessageReferencesOptions,
  ListMyDecisionsOptions,
  UserPreferences,
  UserPreferencesPatch,
  UserPreferencesUpdated,
  MessageReferencesPage,
  SearchMessagesOptions,
  SearchPage,
  LiveDesignChanged,
  LiveDesignError,
  LiveDesignSession,
  PublishLiveDesignOptions,
  StartLiveDesignOptions,
  FeedMessage,
  FeedResult,
  MessageStats,
  MessageStatsOptions,
  ClientOptions,
  Envelope,
} from "./types.js";

type PendingRequest = {
  resolve: (data: unknown) => void;
  reject: (err: Error) => void;
};

/**
 * Convert an object's keys from snake_case to camelCase (shallow).
 */
function toCamel<T>(obj: unknown): T {
  if (typeof obj !== "object" || obj === null || Array.isArray(obj)) return obj as T;
  const result: Record<string, unknown> = {};
  for (const [k, v] of Object.entries(obj as Record<string, unknown>)) {
    result[k.replace(/_([a-z])/g, (_, c) => c.toUpperCase())] = v;
  }
  return result as T;
}

/**
 * Convert an array of objects from snake_case to camelCase (shallow per element).
 */
function toCamelArray<T>(arr: unknown): T[] {
  // Older daemons send null for an empty list.
  if (!Array.isArray(arr)) return [];
  return arr.map((item) => toCamel<T>(item));
}

/** Convert a service card: its own fields, and those of its rows and actor. */
function toServiceCard(raw: unknown): ServiceCard {
  const card = toCamel<ServiceCard>(raw);
  if (card.actor) card.actor = toCamel(card.actor);
  if (card.items) card.items = toCamelArray(card.items);
  return card;
}

/** The opposite of toServiceCard, for sending. */
function fromServiceCard(card: ServiceCard): Record<string, unknown> {
  const snake = (obj: object) =>
    Object.fromEntries(Object.entries(obj).map(([k, v]) => [k.replace(/[A-Z]/g, (c) => `_${c.toLowerCase()}`), v]));
  return {
    ...snake(card),
    ...(card.actor ? { actor: snake(card.actor) } : {}),
    ...(card.items ? { items: card.items.map(snake) } : {}),
  };
}

/** Convert a hold (snake_case ProtoJSON, which leaves out empty fields) to the public shape. */
function toHold(raw: unknown): Hold {
  const h = toCamel<Hold>(raw);
  const actor = (a?: HoldActor) => (a ? toCamel<HoldActor>(a) : undefined);
  const delivery = (d?: HoldDelivery) => (d ? { ...toCamel<HoldDelivery>(d), status: d.status ?? "" } : undefined);
  return {
    ...h,
    holdId: h.holdId ?? "",
    generation: h.generation ?? 0,
    state: h.state ?? "",
    reason: h.reason ?? "",
    target: { kind: h.target?.kind ?? "", id: h.target?.id ?? "" },
    actor: actor(h.actor),
    delegate: actor(h.delegate),
    releasedBy: actor(h.releasedBy),
    runner: delivery(h.runner),
    vm: delivery(h.vm),
  };
}

/** Decode message metadata (a JSON string on the wire). Anything but an object yields undefined. */
function parseMetadata(raw: unknown): MessageMetadata | undefined {
  let value = raw;
  if (typeof value === "string") {
    try {
      value = JSON.parse(value);
    } catch {
      return undefined;
    }
  }
  return typeof value === "object" && value !== null && !Array.isArray(value)
    ? (value as MessageMetadata)
    : undefined;
}

/**
 * Join a root-relative server URL (e.g. "/media/...") onto an HTTP base URL,
 * preserving any base path prefix (reverse proxies). Absolute and
 * protocol-relative URLs are returned unchanged.
 */
export function resolveUrl(baseUrl: string, url: string): string {
  if (url.startsWith("/") && !url.startsWith("//")) {
    return baseUrl.replace(/\/+$/, "") + url;
  }
  return url;
}

/** Parse a Retry-After header (delay in seconds, or an HTTP date) into seconds from now. */
function parseRetryAfter(value: string | null): number | undefined {
  const raw = value?.trim();
  if (!raw) return undefined;
  if (/^\d+$/.test(raw)) return Number(raw);
  const at = Date.parse(raw);
  return Number.isNaN(at) ? undefined : Math.max(0, Math.ceil((at - Date.now()) / 1000));
}

/** Turn an HTTP reply into parsed JSON (undefined when empty), or throw SharkfinError on non-2xx. */
/** The JSON object in an error reply, for those that carry more than a message. */
function jsonObject(text: string): Record<string, unknown> | undefined {
  try {
    const v: unknown = JSON.parse(text);
    return v && typeof v === "object" && !Array.isArray(v) ? (v as Record<string, unknown>) : undefined;
  } catch {
    return undefined;
  }
}

function parseHttpReply(status: number, text: string, retryAfter: string | null): unknown {
  if (status < 200 || status > 299) {
    throw new SharkfinError(`HTTP ${status}: ${text.trim()}`, status, parseRetryAfter(retryAfter), jsonObject(text));
  }
  return text ? JSON.parse(text) : undefined;
}

function toShareLink(raw: unknown): AttachmentShareLink {
  const { token, url = "", expiresAt, createdAt } = toCamel<AttachmentShareLink>(raw);
  return { token, url, expiresAt, createdAt };
}

/** Derive the HTTP base URL from a WebSocket URL (ws→http, wss→https, trailing /ws removed). */
function deriveBaseUrl(wsUrl: string): string {
  let base = wsUrl.replace(/\/+$/, "").replace(/\/ws$/, "").replace(/\/+$/, "");
  if (base.startsWith("ws://")) base = "http://" + base.slice("ws://".length);
  else if (base.startsWith("wss://")) base = "https://" + base.slice("wss://".length);
  return base;
}

/** How long an action on a card waits for its answer before the caller may retry the same click. */
const CARD_ACTION_TIMEOUT_MS = 15000;

/** How long a card function call waits for its answer. The server ends it earlier. */
const CARD_FUNCTION_TIMEOUT_MS = 30000;

/** How long a send with an idempotency key waits for its answer. Others wait on: a retry could send them twice. */
const KEYED_SEND_TIMEOUT_MS = 15000;

/** How often a direct upload is committed before giving up, and the wait before the second try, which then doubles. */
const COMMIT_ATTEMPTS = 4;
const COMMIT_RETRY_MS = 1000;
const MAX_COMMIT_RETRY_MS = 10_000;

/** A signed request to upload one file, as the server sends it. Whoever has the URL can upload with it. */
interface SignedUpload {
  upload_id: string;
  upload_url: string;
  method: string;
  headers?: Record<string, string>;
}

/** The file never reached the object store, such as when its CORS rules don't allow this page. */
class StorageUnreachable extends TypeError {}

/** The signed headers a request can set: the size of the body becomes its Content-Length. */
function signedHeaders(upload: SignedUpload): [string, string][] {
  return Object.entries(upload.headers ?? {}).filter(([name]) => !/^(content-length|host)$/i.test(name));
}

function abortReason(signal?: AbortSignal): unknown {
  return signal?.reason ?? new DOMException("The operation was aborted.", "AbortError");
}

function wait(ms: number, signal?: AbortSignal): Promise<void> {
  return new Promise((resolve, reject) => {
    const onAbort = () => {
      clearTimeout(timer);
      reject(abortReason(signal));
    };
    const timer = setTimeout(() => {
      signal?.removeEventListener("abort", onAbort);
      resolve();
    }, ms);
    if (signal?.aborted) onAbort();
    else signal?.addEventListener("abort", onAbort, { once: true });
  });
}

/** The custom media of a message. */
type CustomContent = Pick<Message, "customEmojiSpans" | "customEmojis" | "sticker">;

function pageQuery(opts: { limit?: number; cursor?: string }): string {
  const q = new URLSearchParams();
  if (opts.limit != null) q.set("limit", String(opts.limit));
  if (opts.cursor) q.set("cursor", opts.cursor);
  const query = q.toString();
  return query ? `?${query}` : "";
}

function toWakeChannel(d: any): WakeChannel {
  return { channelUuid: d.channel_uuid ?? "", channel: d.channel ?? "", archived: d.archived ?? false, createdAt: d.created_at ?? "" };
}

/** An enum value without its prefix, or "unknown" when this version doesn't know it. */
function enumValue<const T extends string>(value: unknown, prefix: string, known: readonly T[]): T | "unknown" {
  return known.find((k) => prefix + k.toUpperCase() === value) ?? "unknown";
}

function toSetupGrantRule(d: any): SetupGrantRule {
  return {
    servicePrincipal: d.service_principal ?? "",
    operation: d.operation ?? "",
    state: enumValue(d.state, "SETUP_GRANT_RULE_STATE_", ["enabled", "disabled", "suspended"]),
    ...(d.suspension_reason
      ? { suspensionReason: enumValue(d.suspension_reason, "SETUP_GRANT_SUSPENSION_REASON_", ["epoch_changed", "history_regressed", "history_mismatch"] as const) }
      : {}),
    optInAfterSeq: Number(d.cutoff?.opt_in_after_seq ?? 0),
    revision: Number(d.revision ?? 0),
    ...(d.updated_by?.username ? { updatedBy: d.updated_by.username } : {}),
    updatedAt: d.updated_at ?? "",
    activeGrantCount: d.active_grant_count ?? 0,
  };
}

function toSetupGrantRules(d: any): SetupGrantRules {
  return { rules: (d?.rules ?? []).map(toSetupGrantRule), operations: d?.operations ?? [], revision: Number(d?.revision ?? 0) };
}

function toSetupGrant(d: any): SetupGrant {
  return {
    servicePrincipal: d.service_principal ?? "",
    operation: d.operation ?? "",
    teamId: d.team_id ?? "",
    state: enumValue(d.state, "SETUP_GRANT_STATE_", ["active", "revoked"]),
    issuedAt: d.issued_at ?? "",
    ...(d.revoked_at ? { revokedAt: d.revoked_at } : {}),
    ...(d.revoked_by?.username ? { revokedBy: d.revoked_by.username } : {}),
  };
}

function toSidebarOrder(d: any): SidebarOrder {
  return {
    parentUuid: d.parent_channel_uuid ?? "",
    childUuids: d.child_channel_uuids ?? [],
    sortedCount: d.sorted_count ?? 0,
    revision: Number(d.revision ?? 0),
  };
}

function toUserPreferences(d: any): UserPreferences {
  return { decisionsNewestFirst: d?.decisions_newest_first ?? false };
}

function toWakeAgent(d: any): WakeAgent {
  return { identityId: d.identity_id ?? "", username: d.username ?? "", eligible: d.eligible ?? false, createdAt: d.created_at ?? "" };
}

export class SharkfinClient extends Emitter {
  private ws: WebSocket | null = null;
  private pending = new Map<string, PendingRequest>();
  private refSeq = 0;
  private url: string;
  private opts: ClientOptions;
  private _closed = false;
  private cardFunctionHandler?: CardFunctionHandler;
  /** MediaConfig.directUpload of the last settings; undefined before the first. */
  private directUpload?: boolean;

  constructor(url: string, opts: ClientOptions = {}) {
    super();
    this.url = url;
    this.opts = opts;
  }

  /** Connect to the server. Authentication is provided via token or apiKey options. */
  async connect(): Promise<void> {
    this._closed = false;
    const headers: Record<string, string> = {};
    if (this.opts.token) {
      headers["Authorization"] = `Bearer ${this.opts.token}`;
    } else if (this.opts.apiKey) {
      headers["Authorization"] = `Bearer ${this.opts.apiKey}`;
    }

    const WS = this.opts.WebSocket ?? WebSocket;
    // The native browser WebSocket doesn't support custom headers —
    // the second argument is treated as subprotocols. Only pass the
    // options object when a custom WebSocket implementation (e.g., 'ws'
    // in Node.js) is provided, or when there are headers to send.
    const hasHeaders = Object.keys(headers).length > 0;
    const ws = hasHeaders && this.opts.WebSocket
      ? new WS(this.url, { headers } as any)
      : new WS(this.url);
    this.ws = ws;

    await new Promise<void>((resolve, reject) => {
      const onOpen = () => {
        ws.removeEventListener("open", onOpen as EventListener);
        ws.removeEventListener("error", onError);
        ws.removeEventListener("close", onError);
        this.setupMessageHandler(ws);
        resolve();
      };

      const onError = () => {
        ws.removeEventListener("open", onOpen as EventListener);
        reject(new Error("Failed to connect"));
      };

      ws.addEventListener("open", onOpen as EventListener);
      ws.addEventListener("error", onError);
      // A socket closed before it opened may end without an error event.
      ws.addEventListener("close", onError);
    });
  }

  /** Close the connection. */
  close(): void {
    this._closed = true;
    if (this.ws) {
      this.ws.close();
      this.ws = null;
    }
    // Reject all pending requests.
    for (const [, p] of this.pending) {
      p.reject(new Error("client: closed"));
    }
    this.pending.clear();
  }

  private setupMessageHandler(ws: WebSocket): void {
    ws.addEventListener("message", ((event: MessageEvent | { data: string }) => {
      const data = typeof event === "object" && "data" in event ? event.data : event;
      const env: Envelope = JSON.parse(typeof data === "string" ? data : data.toString());

      if (env.ref) {
        // Reply to a pending request.
        const pending = this.pending.get(env.ref);
        if (pending) {
          this.pending.delete(env.ref);
          if (env.ok === false) {
            const d = env.d as { message?: string; error?: string } | null;
            pending.reject(
              new SharkfinError(d?.message ?? d?.error ?? "unknown error", undefined, undefined, d ?? undefined),
            );
          } else {
            pending.resolve(env.d);
          }
        }
      } else {
        // Server push.
        switch (env.type) {
          case "message.new":
            this.emit("message", this.toMessage<BroadcastMessage>(env.d));
            break;
          case "channel.renamed":
            this.emit("channel.renamed", toCamel<ChannelRenamed>(env.d));
            break;
          case "channel.updated":
            this.emit("channel.updated", toCamel<ChannelUpdated>(env.d));
            break;
          case "channel.aliases":
            this.emit("channel.aliases", toCamel<ChannelAliasesUpdated>(env.d));
            break;
          case "channel.archived":
            this.emit("channel.archived", toCamel<ChannelArchived>(env.d));
            break;
          case "channel.starred":
            this.emit("channel.starred", toCamel<ChannelStarred>(env.d));
            break;
          case "read_cursor.updated":
            this.emit("read_cursor.updated", toCamel<ReadCursorUpdated>(env.d));
            break;
          case "presence":
            this.emit("presence", toCamel<PresenceUpdate>(env.d));
            break;
          case "user.updated":
            this.emit("user.updated", toCamel<UserUpdated>(env.d));
            break;
          case "user_profile.updated": {
            const { username, avatar_ref, status } = env.d as { username: string; avatar_ref?: string; status?: unknown };
            this.emit("user_profile.updated", {
              username,
              ...this.avatar(avatar_ref),
              ...(status ? { status: this.toStatus(status) } : {}),
            } satisfies UserProfileUpdated);
            break;
          }
          case "reaction.added":
          case "reaction.removed":
            this.emit(env.type, this.toReaction<ReactionEvent>(env.d));
            break;
          case "custom_media.updated": {
            const { action, asset } = env.d as { action: CustomMediaUpdated["action"]; asset: unknown };
            this.emit("custom_media.updated", { action, asset: this.toCustomAsset(asset) } satisfies CustomMediaUpdated);
            break;
          }
          case "a2ui.responded":
            this.emit("a2ui.responded", toAnswerResult(env.d));
            break;
          case "a2ui.withdrawn":
            this.emit("a2ui.withdrawn", toAnswerResult(env.d));
            break;
          case "a2ui.outcome_updated":
            this.emit("a2ui.outcome_updated", toAnswerResult(env.d));
            break;
          case "a2ui.checklist_updated":
            this.emit("a2ui.checklist_updated", toChecklistUpdate(env.d));
            break;
          case "user_preferences.updated":
            this.emit("user_preferences.updated", {
              preferences: toUserPreferences((env.d as { preferences?: unknown } | null)?.preferences),
            } satisfies UserPreferencesUpdated);
            break;
          case "decisions.changed":
            this.emit("decisions.changed", {});
            break;
          case "live_design.changed":
            this.emit("live_design.changed", {
              session: toLiveDesign((env.d as { session?: unknown } | null)?.session),
            } satisfies LiveDesignChanged);
            break;
          case "live_design.error":
            this.emit("live_design.error", toLiveDesignError(env.d));
            break;
          case "message.link_previews": {
            const update = toCamel<MessageLinkPreviewsUpdated>(env.d);
            this.emit("message.link_previews", {
              ...update,
              linkPreviews: (update.linkPreviews ?? []).map((p) => this.toLinkPreview(p)),
              linkPreviewsPending: update.linkPreviewsPending ?? false,
              linkPreviewsRemoved: update.linkPreviewsRemoved ?? false,
            } satisfies MessageLinkPreviewsUpdated);
            break;
          }
          case "card.updated":
            this.emit("card.updated", toCardUpdated(env.d));
            break;
          case "card.function_call": {
            const call = toCardFunctionCall(env.d);
            if (this.cardFunctionHandler) void this.answerCardFunction(this.cardFunctionHandler, call);
            else this.emit("card.function_call", call);
            break;
          }
          case "hold.changed":
            this.emit("hold.changed", toHold(env.d));
            break;
          case "handle.changed":
            this.emit("handle.changed", toCamel<HandleChange>(env.d));
            break;
          default:
            this.emit(env.type, env.d);
        }
      }
    }) as EventListener);

    ws.addEventListener("close", () => {
      this.emit("disconnect");
      // Reject all pending requests.
      for (const [, p] of this.pending) {
        p.reject(new Error("client: disconnected"));
      }
      this.pending.clear();

      // Handle reconnection if configured.
      if (this.opts.reconnect && !this._closed) {
        this.reconnectLoop();
      }
    });
  }

  private async reconnectLoop(): Promise<void> {
    const backoff =
      typeof this.opts.reconnect === "function"
        ? this.opts.reconnect
        : (attempt: number) => Math.min(1000 * 2 ** attempt, 30000);

    for (let attempt = 0; ; attempt++) {
      if (this._closed) return;
      const delay = backoff(attempt);
      if (delay < 0) return;
      await new Promise((r) => setTimeout(r, delay));
      if (this._closed) return;
      try {
        await this.connect();
        if (this.cardFunctionHandler) {
          this.setCardFunctionHandler(true).catch(() => {}); // the connection closed again: the next one registers
        }
        this.emit("reconnect");
        return;
      } catch {
        // retry
      }
    }
  }

  private nextRef(): string {
    return `ref_${++this.refSeq}`;
  }

  /** HTTP base URL used for REST calls and media URL resolution. */
  get baseUrl(): string {
    return this.opts.baseUrl?.replace(/\/+$/, "") ?? deriveBaseUrl(this.url);
  }

  /** Base URL for attachment uploads, deletes and links: ClientOptions.mediaBaseUrl, else baseUrl. */
  get mediaBaseUrl(): string {
    return this.opts.mediaBaseUrl?.replace(/\/+$/, "") || this.baseUrl;
  }

  /** Make a server-issued URL absolute (root-relative "/media/..." paths are joined onto mediaBaseUrl). */
  resolveUrl(url: string): string {
    return resolveUrl(this.mediaBaseUrl, url);
  }

  /** Convert a wire attachment (snake_case, relative URL) to the public shape. */
  private toAttachment(raw: unknown): Attachment {
    const a = toCamel<Attachment>(raw);
    if (a.removal) {
      const removal = toCamel<Partial<AttachmentRemoval>>(a.removal);
      a.removal = {
        ...(removal.removedAt ? { removedAt: removal.removedAt } : {}),
        reason: fromWireEnum(REMOVAL_REASON, removal.reason, REMOVAL_REASONS, "unspecified"),
      };
      // Whatever else was sent, a removed file is not offered.
      a.inline = false;
      delete a.url;
      delete a.urlExpiresAt;
    }
    if (a.url) a.url = this.resolveUrl(a.url);
    return a;
  }

  /** A custom media URL, which needs the caller's session with the daemon itself. */
  private customUrls(raw: { media_url?: string; still_url?: string }): Pick<CustomMediaRef, "mediaUrl" | "stillUrl"> {
    return {
      ...(raw.media_url ? { mediaUrl: resolveUrl(this.baseUrl, raw.media_url) } : {}),
      ...(raw.still_url ? { stillUrl: resolveUrl(this.baseUrl, raw.still_url) } : {}),
    };
  }

  private avatar(ref?: string): Pick<User, "avatarRef" | "avatarUrl"> {
    return ref ? { avatarRef: ref, avatarUrl: resolveUrl(this.baseUrl, `/api/v1/avatars/${encodeURIComponent(ref)}`) } : {};
  }

  private toStatus(raw: any): UserStatus {
    const id: string | undefined = raw.custom_emoji_id || undefined;
    const file = (part: string) => resolveUrl(this.baseUrl, `/api/v1/custom-media/${encodeURIComponent(id!)}/${part}`);
    return {
      text: raw.text ?? "",
      ...(raw.emoji ? { emoji: raw.emoji } : {}),
      ...(id ? { customEmojiId: id, customEmojiUrl: file("content"), customEmojiStillUrl: file("still") } : {}),
      ...(raw.expires_at ? { expiresAt: raw.expires_at } : {}),
    };
  }

  private toMyStatus(raw: any): MyStatus {
    return { ...(raw?.status ? { status: this.toStatus(raw.status) } : {}), appearOffline: Boolean(raw?.appear_offline) };
  }

  private toCustomRef(raw: any): CustomMediaRef {
    return {
      id: raw.id ?? "",
      kind: fromWireKind(raw.kind),
      name: raw.name ?? "",
      altText: raw.alt_text ?? "",
      ...this.customUrls(raw),
      animated: raw.animated ?? false,
      width: raw.width ?? 0,
      height: raw.height ?? 0,
      retired: raw.retired ?? false,
      redacted: raw.redacted ?? false,
    };
  }

  private toCustomAsset(raw: any): CustomMediaAsset {
    const { redacted: _, ...asset } = this.toCustomRef(raw);
    const scope = raw.scope === "CUSTOM_MEDIA_SCOPE_TEAM" ? "team" : "fort";
    return { ...asset, scope, ...(raw.team_id ? { teamId: raw.team_id } : {}), bytes: Number(raw.bytes ?? 0), createdAt: raw.created_at ?? "" };
  }

  /** Convert the custom media of a message whose own keys are camelCase already. */
  private convertCustomContent(m: CustomContent): void {
    if (Array.isArray(m.customEmojiSpans)) {
      m.customEmojiSpans = m.customEmojiSpans.map((raw) => {
        const s = toCamel<Partial<CustomEmojiSpan>>(raw);
        return { start: s.start ?? 0, end: s.end ?? 0, assetId: s.assetId ?? "", fallbackName: s.fallbackName ?? "" };
      });
    }
    if (Array.isArray(m.customEmojis)) m.customEmojis = m.customEmojis.map((r) => this.toCustomRef(r));
    if (m.sticker) m.sticker = this.toCustomRef(m.sticker);
  }

  private toLinkPreview(raw: unknown): LinkPreview {
    const p = toCamel<LinkPreview>(raw);
    // These need the session, so they are on the server itself, not on mediaBaseUrl.
    if (p.imageUrl) p.imageUrl = resolveUrl(this.baseUrl, p.imageUrl);
    if (p.iconUrl) p.iconUrl = resolveUrl(this.baseUrl, p.iconUrl);
    return p;
  }

  private toReactionGroup(raw: unknown): ReactionGroup {
    const g = toCamel<ReactionGroup>(raw);
    if (g?.customEmoji) g.customEmoji = this.toCustomRef(g.customEmoji);
    return g;
  }

  /** Convert a reaction result or event with its groups. */
  private toReaction<T extends { reactions: ReactionGroup[]; customEmoji?: CustomMediaRef }>(raw: unknown): T {
    const r = toCamel<T>(raw);
    if (r?.customEmoji) r.customEmoji = this.toCustomRef(r.customEmoji);
    if (Array.isArray(r?.reactions)) r.reactions = r.reactions.map((g) => this.toReactionGroup(g));
    return r;
  }

  /** Camel-case a wire message, including nested attachments and metadata. */
  private toMessage<
    T extends {
      attachments?: Attachment[];
      metadata?: MessageMetadata;
      promptResponses?: PromptResponse[];
      checklistState?: ChecklistItemState[];
      reactions?: ReactionGroup[];
      linkPreviews?: LinkPreview[];
      serviceCard?: ServiceCard;
    } & CustomContent,
  >(raw: unknown): T {
    const m = toCamel<T>(raw);
    if (m) this.convertCustomContent(m);
    if (m && Array.isArray(m.reactions)) m.reactions = m.reactions.map((r) => this.toReactionGroup(r));
    if (m && Array.isArray(m.promptResponses)) {
      m.promptResponses = m.promptResponses.map((r) => toCamel<PromptResponse>(r));
    }
    if (m && Array.isArray(m.checklistState)) {
      m.checklistState = toCamelArray<ChecklistItemState>(m.checklistState);
    }
    if (m && Array.isArray(m.attachments)) {
      m.attachments = m.attachments.map((a) => this.toAttachment(a));
    }
    if (m?.serviceCard) m.serviceCard = toServiceCard(m.serviceCard);
    if (m && Array.isArray(m.linkPreviews)) {
      m.linkPreviews = m.linkPreviews.map((p) => this.toLinkPreview(p));
    }
    if (m && "metadata" in m) {
      const metadata = parseMetadata(m.metadata);
      if (metadata) m.metadata = metadata;
      else delete m.metadata;
    }
    return m;
  }

  /**
   * Perform an authenticated HTTP request against `base`. Throws
   * SharkfinError (with status) on non-2xx. Returns parsed JSON, or
   * undefined for empty responses.
   */
  private async http(
    path: string,
    init: RequestInit & { duplex?: "half" } = {},
    base: string = this.baseUrl,
  ): Promise<unknown> {
    const fetchImpl = this.opts.fetch ?? globalThis.fetch;
    if (!fetchImpl) throw new Error("client: fetch is not available; pass opts.fetch");
    const headers = this.httpHeaders(init.headers);
    const res = await fetchImpl(base + path, { credentials: "same-origin", ...init, headers });
    return parseHttpReply(res.status, await res.text(), res.headers.get("Retry-After"));
  }

  /** Send a hold request. Errors carry the server's own text; a 409 also carries `{code, hold}` as `body`. */
  private async holdHttp(path: string, body?: object): Promise<{ status: number; data: any }> {
    const fetchImpl = this.opts.fetch ?? globalThis.fetch;
    if (!fetchImpl) throw new Error("client: fetch is not available; pass opts.fetch");
    const res = await fetchImpl(`${this.baseUrl}/api/v1/agent-holds${path}`, {
      credentials: "same-origin",
      headers: this.httpHeaders(body ? { "Content-Type": "application/json" } : undefined),
      ...(body ? { method: "POST", body: JSON.stringify(body) } : {}),
    });
    const text = await res.text();
    if (res.ok) return { status: res.status, data: JSON.parse(text) };
    let conflict: { code?: string; hold?: unknown } | undefined;
    if (res.status === 409) {
      try {
        conflict = JSON.parse(text);
      } catch {
        // Plain text: an ordinary refusal.
      }
    }
    if (conflict?.hold) {
      throw new SharkfinError("the hold changed", 409, undefined, { code: conflict.code, hold: toHold(conflict.hold) });
    }
    throw new SharkfinError(text.trim() || `HTTP ${res.status}`, res.status);
  }

  /** Remove the link previews of your own message for good. Doing it again is not an error. */
  async removeLinkPreviews(messageId: number): Promise<void> {
    await this.http(`/api/v1/messages/${messageId}/link-previews`, { method: "DELETE" });
  }

  /** The open hold on the sender of a message (its `sender_metadata.hold_target`), or undefined. */
  async agentHold(messageId: number): Promise<Hold | undefined> {
    const { data } = await this.holdHttp(`?message_id=${messageId}`);
    return data.active ? toHold(data.hold) : undefined;
  }

  /** Interrupt and hold the sender of a message, for a signed-in person with `agent_control:hold`. Never retried. */
  async holdAgent(messageId: number, reason: string): Promise<HoldAgentResult> {
    const { status, data } = await this.holdHttp("", { message_id: messageId, reason });
    return { hold: toHold(data), created: status === 201 };
  }

  /**
   * Release a hold on the sender of a message, for a signed-in person with `agent_control:release`. When `generation` is no longer
   * current it throws a SharkfinError with status 409 whose `body.hold` is the current Hold.
   */
  async releaseAgent(messageId: number, holdId: string, generation: number): Promise<Hold> {
    const { data } = await this.holdHttp(`/${encodeURIComponent(holdId)}/release`, { message_id: messageId, generation });
    return toHold(data);
  }

  /** POST, PUT or DELETE an attachment: the only requests that carry ClientOptions.uploadHeaders. */
  private mediaHttp(path: string, init: RequestInit & { duplex?: "half" }): Promise<unknown> {
    const secret = this.uploadHeaders();
    // fetch would repeat custom headers to wherever a redirect points.
    const redirect = Object.keys(secret).length > 0 ? ({ redirect: "error" } as const) : {};
    return this.http(
      path,
      { ...init, ...redirect, headers: { ...(init.headers as Record<string, string>), ...secret } },
      this.mediaBaseUrl,
    );
  }

  /** The secret upload headers, which belong to mediaBaseUrl: none without it. */
  private uploadHeaders(): Record<string, string> {
    return (this.opts.mediaBaseUrl && this.opts.uploadHeaders) || {};
  }

  private httpHeaders(init?: HeadersInit): Headers {
    const headers = new Headers(init);
    const token = this.opts.token ?? this.opts.apiKey;
    if (token) headers.set("Authorization", `Bearer ${token}`);
    return headers;
  }

  /**
   * POST a Blob with XMLHttpRequest, which unlike fetch reports upload
   * progress. Auth, errors and aborts behave as in http(): XHR sends cookies to
   * the same origin only, as fetch does with credentials "same-origin".
   */
  private async xhrUpload(
    path: string,
    body: Blob,
    contentType: string,
    onProgress: (progress: UploadProgress) => void,
    signal?: AbortSignal,
  ): Promise<unknown> {
    const headers = this.httpHeaders({ "Content-Type": contentType, ...this.uploadHeaders() });
    const xhr = await this.xhrSend("POST", this.mediaBaseUrl + path, headers, body, onProgress, signal);
    return parseHttpReply(xhr.status, xhr.responseText, xhr.getResponseHeader("Retry-After"));
  }

  /** Resolves with the answer, whatever its status. */
  private xhrSend(
    method: string,
    url: string,
    headers: Iterable<[string, string]>,
    body: Blob,
    onProgress: (progress: UploadProgress) => void,
    signal?: AbortSignal,
  ): Promise<XMLHttpRequest> {
    return new Promise((resolve, reject) => {
      if (signal?.aborted) {
        reject(abortReason(signal));
        return;
      }
      const xhr = new XMLHttpRequest();
      const onAbort = () => xhr.abort();
      xhr.open(method, url);
      for (const [name, value] of headers) xhr.setRequestHeader(name, value);
      xhr.upload.onprogress = (e) => {
        onProgress({ loaded: e.loaded, total: e.lengthComputable ? e.total : body.size });
      };
      xhr.onload = () => resolve(xhr);
      // Same error type as a failed fetch.
      xhr.onerror = () => reject(new TypeError("Failed to upload: network error"));
      xhr.onabort = () => reject(abortReason(signal));
      xhr.onloadend = () => signal?.removeEventListener("abort", onAbort);
      signal?.addEventListener("abort", onAbort, { once: true });
      xhr.send(body);
    });
  }

  private async request(type: string, d?: unknown, timeoutMs?: number): Promise<unknown> {
    if (!this.ws || this.ws.readyState !== 1) throw new Error("client: not connected");

    const ref = this.nextRef();
    const envelope: Envelope = { type, ref };
    if (d !== undefined && d !== null) {
      envelope.d = d;
    }

    return new Promise<unknown>((resolve, reject) => {
      let timer: ReturnType<typeof setTimeout> | undefined;
      const done = <T>(f: (v: T) => void) => (v: T) => {
        if (timer) clearTimeout(timer);
        f(v);
      };
      this.pending.set(ref, { resolve: done(resolve), reject: done(reject) });
      if (timeoutMs) {
        timer = setTimeout(() => {
          this.pending.delete(ref);
          reject(new Error("client: timeout"));
        }, timeoutMs);
      }
      this.ws!.send(JSON.stringify(envelope));
    });
  }

  // --- Users ---

  async users(): Promise<User[]> {
    const data = (await this.request("user_list")) as { users: unknown[] };
    return toCamelArray<User>(data.users).map((u) => ({
      ...u,
      ...this.avatar(u.avatarRef),
      ...(u.status ? { status: this.toStatus(u.status) } : {}),
    }));
  }

  /** Set the caller's avatar: a PNG, JPEG, WebP or GIF image of up to 10 MiB. */
  async setMyAvatar(image: Blob): Promise<Pick<User, "avatarRef" | "avatarUrl">> {
    const form = new FormData();
    form.append("file", image, "avatar");
    const data = (await this.http("/api/v1/me/avatar", { method: "PUT", body: form })) as { avatar_ref?: string };
    return this.avatar(data.avatar_ref);
  }

  /** Remove the caller's avatar. */
  async removeMyAvatar(): Promise<void> {
    await this.http("/api/v1/me/avatar", { method: "DELETE" });
  }

  /** The caller's own status. */
  async myStatus(): Promise<MyStatus> {
    return this.toMyStatus(await this.http("/api/v1/me/status"));
  }

  /** Replace the caller's status; without a text and an emoji they have none. */
  async setMyStatus(opts: SetMyStatusOptions): Promise<MyStatus> {
    const body = {
      ...(opts.text ? { text: opts.text } : {}),
      ...(opts.emoji ? { emoji: opts.emoji } : {}),
      ...(opts.customEmojiId ? { custom_emoji_id: opts.customEmojiId } : {}),
      ...(opts.expiresAt ? { expires_at: opts.expiresAt.toISOString() } : {}),
      ...(opts.appearOffline != null ? { appear_offline: opts.appearOffline } : {}),
    };
    return this.toMyStatus(
      await this.http("/api/v1/me/status", {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(body),
      }),
    );
  }

  /** Clear the caller's status. They keep appearing offline if they do. */
  async clearMyStatus(): Promise<MyStatus> {
    return this.toMyStatus(await this.http("/api/v1/me/status", { method: "DELETE" }));
  }

  // --- Channels ---

  async channels(opts?: { includeArchived?: boolean }): Promise<Channel[]> {
    const payload = opts?.includeArchived ? { include_archived: true } : undefined;
    const data = (await this.request("channel_list", payload)) as { channels: unknown[] };
    return toCamelArray<Channel>(data.channels ?? []);
  }

  /** Creates a channel. `team` (a slug) and `displayName` are for top-level channels only. */
  async createChannel(
    name: string,
    isPublic?: boolean,
    opts?: { parent?: string; members?: string[]; team?: string; displayName?: string },
  ): Promise<CreateChannelResult> {
    const payload: Record<string, unknown> = { name };
    if (typeof isPublic === "boolean") {
      payload.public = isPublic;
    }
    if (opts?.parent) {
      payload.parent = opts.parent;
    }
    if (opts?.members && opts.members.length > 0) {
      payload.members = opts.members;
    }
    if (opts?.team) {
      payload.team = opts.team;
    }
    if (opts?.displayName) {
      payload.display_name = opts.displayName;
    }
    const data = (await this.request("channel_create", payload)) as unknown;
    return toCamel<CreateChannelResult>(data ?? { name });
  }

  async inviteToChannel(channel: string, username: string): Promise<void> {
    await this.request("channel_invite", { channel, username });
  }

  async joinChannel(channel: string): Promise<void> {
    await this.request("channel_join", { channel });
  }

  /** Makes a channel a sub-channel of a parent (names or UUIDs), or a top-level channel with "". It keeps its name. */
  async moveChannel(channel: string, parent: string): Promise<ChannelMoveResult> {
    const req: MoveChannelRequest = { channel, parent };
    const data = (await this.request("channel_move", req)) as unknown;
    return toCamel<ChannelMoveResult>(data);
  }

  /** Renames a channel and its sub-channels named "<old name>-...". */
  async renameChannel(channel: string, name: string): Promise<void> {
    await this.request("channel_rename", { channel, name });
  }

  /** Sets the display name of a top-level channel (name or UUID), or clears it with "". Its name stays its address. */
  async setChannelDisplayName(channel: string, displayName: string): Promise<ChannelDisplayNameResult> {
    const data = (await this.request("channel_rename", { channel, display_name: displayName })) as unknown;
    return toCamel<ChannelDisplayNameResult>(data);
  }

  /** Makes a channel (name or UUID) public or private. */
  async setChannelPublic(channel: string, isPublic: boolean): Promise<ChannelUpdated> {
    const data = (await this.request("channel_set_visibility", { channel, public: isPublic })) as unknown;
    return toCamel<ChannelUpdated>(data);
  }

  /** Groups a channel (name or UUID) under a team, or under none with "". Changes no access. */
  async setChannelTeam(channel: string, teamSlug: string): Promise<ChannelTeamResult> {
    const req: Fields<SetChannelTeamRequest> = { channel, team: teamSlug };
    const data = (await this.request("channel_set_team", req)) as unknown;
    return toCamel<ChannelTeamResult>(data);
  }

  /** Sets whether new users join a public channel (name or UUID). Existing users stay as they are. */
  async setChannelDefault(channel: string, isDefault: boolean): Promise<ChannelDefaultResult> {
    const req: SetChannelDefaultRequest = { channel, default: isDefault };
    const data = (await this.request("channel_set_default", req)) as unknown;
    return toCamel<ChannelDefaultResult>(data);
  }

  /** The aliases of one channel (name or UUID), or of all channels. Needs rename_channel, as changing them does. */
  async listChannelAliases(channel?: string): Promise<ChannelAlias[]> {
    const query = channel ? `?channel=${encodeURIComponent(channel)}` : "";
    return toCamelArray<ChannelAlias>((await this.http(`/api/v1/channel-aliases${query}`)) as unknown[]);
  }

  /** Makes another name resolve to a channel (name or UUID). The server lowercases it. */
  async addChannelAlias(channel: string, alias: string): Promise<ChannelAlias> {
    const data = await this.http(`/api/v1/channels/${encodeURIComponent(channel)}/aliases`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ alias }),
    });
    return toCamel<ChannelAlias>(data);
  }

  /** Removes an alias; links that use it stop working. */
  async removeChannelAlias(alias: string): Promise<void> {
    await this.http(`/api/v1/channel-aliases/${encodeURIComponent(alias)}`, { method: "DELETE" });
  }

  async archiveChannel(channel: string): Promise<ChannelArchived> {
    const data = (await this.request("channel_archive", { channel })) as unknown;
    return toCamel<ChannelArchived>(data);
  }

  async unarchiveChannel(channel: string): Promise<ChannelArchived> {
    const data = (await this.request("channel_unarchive", { channel })) as unknown;
    return toCamel<ChannelArchived>(data);
  }

  /** Stars or unstars a channel or DM for the current identity. */
  async setChannelStarred(channel: string, starred: boolean): Promise<ChannelStarred> {
    const data = (await this.request("channel_star", { channel, starred })) as unknown;
    return toCamel<ChannelStarred>(data);
  }

  /**
   * Changes your notification level for a channel or DM, whether it is critical,
   * or both. What is left out stays as it is.
   */
  async setChannelNotify(
    channel: string,
    level?: NotifyLevel,
    opts?: { notifyCritical?: boolean },
  ): Promise<ChannelNotify> {
    const d: Record<string, unknown> = { channel };
    if (level !== undefined) d.level = level;
    if (opts?.notifyCritical !== undefined) d.notify_critical = opts.notifyCritical;
    const data = (await this.request("channel_notify", d)) as unknown;
    return toCamel<ChannelNotify>(data);
  }

  // --- Messages ---

  /** Send a message and return its global id. See sendMessageResult for the per-channel seq. */
  async sendMessage(channel: string, body: string, opts?: SendOptions): Promise<number> {
    return (await this.sendMessageResult(channel, body, opts)).id;
  }

  /** Send a message and return both its global id and per-channel seq (seq is undefined on older servers). */
  async sendMessageResult(channel: string, body: string, opts?: SendOptions): Promise<SendMessageResult> {
    const d: Record<string, unknown> = { channel, body };
    if (opts?.threadId != null) d.thread_id = opts.threadId;
    if (opts?.attachmentIds?.length) d.attachment_ids = opts.attachmentIds;
    if (opts?.metadata != null) {
      d.metadata = typeof opts.metadata === "string" ? opts.metadata : JSON.stringify(opts.metadata);
    }
    if (opts?.idempotencyKey != null) d.idempotency_key = opts.idempotencyKey;
    if (opts?.customEmojiSpans?.length) {
      d.custom_emoji_spans = opts.customEmojiSpans.map((s) => ({ start: s.start, end: s.end, asset_id: s.assetId }));
    }
    if (opts?.stickerId != null) d.sticker_id = opts.stickerId;
    if (opts?.serviceCard) d.service_card = fromServiceCard(opts.serviceCard);
    const timeoutMs = opts?.idempotencyKey != null ? KEYED_SEND_TIMEOUT_MS : undefined;
    const data = (await this.request("send_message", d, timeoutMs)) as {
      id: number;
      seq?: number;
      unreadable_mentions?: string[];
    };
    const result: SendMessageResult = { id: data.id };
    if (typeof data.seq === "number" && data.seq > 0) result.seq = data.seq;
    if (data.unreadable_mentions?.length) result.unreadableMentions = data.unreadable_mentions;
    const { customEmojiSpans, customEmojis, sticker } = toCamel<CustomContent>(data);
    const content: CustomContent = {
      ...(customEmojiSpans ? { customEmojiSpans } : {}),
      ...(customEmojis ? { customEmojis } : {}),
      ...(sticker ? { sticker } : {}),
    };
    this.convertCustomContent(content);
    Object.assign(result, content);
    return result;
  }

  async history(channel: string, opts?: HistoryOptions): Promise<Message[]> {
    const d: Record<string, unknown> = { channel };
    if (opts?.before != null) d.before = opts.before;
    if (opts?.after != null) d.after = opts.after;
    if (opts?.beforeSeq != null) d.before_seq = opts.beforeSeq;
    if (opts?.afterSeq != null) d.after_seq = opts.afterSeq;
    if (opts?.limit != null) d.limit = opts.limit;
    if (opts?.threadId != null) d.thread_id = opts.threadId;
    const data = (await this.request("history", d)) as { messages: unknown[] };
    return (Array.isArray(data.messages) ? data.messages : []).map((m) => this.toMessage<Message>(m));
  }

  async unreadMessages(channel?: string, opts?: UnreadOptions): Promise<Message[]> {
    const d: Record<string, unknown> = {};
    if (channel) d.channel = channel;
    if (opts?.mentionsOnly) d.mentions_only = true;
    if (opts?.threadId != null) d.thread_id = opts.threadId;
    const data = (await this.request("unread_messages", d)) as { messages: unknown[] };
    return (Array.isArray(data.messages) ? data.messages : []).map((m) => this.toMessage<Message>(m));
  }

  /**
   * Read-only Latest feed across the caller's joined, non-archived channels
   * (DMs excluded), in chronological order. Never advances read cursors.
   */
  async feed(opts?: FeedOptions): Promise<FeedResult> {
    const d: Record<string, unknown> = {};
    if (opts?.beforeId != null) d.before_id = opts.beforeId;
    if (opts?.limit != null) d.limit = opts.limit;
    if (opts?.mentionsOnly) d.mentions_only = true;
    const data = (await this.request("feed", d)) as { messages?: unknown[]; has_more?: boolean };
    const messages = (Array.isArray(data?.messages) ? data.messages : []).map((m) => this.toMessage<FeedMessage>(m));
    return { messages, hasMore: !!data?.has_more };
  }

  /**
   * The open question and checklist cards that wait for the caller, oldest first (HTTP GET
   * /api/v1/me/decisions). Marks nothing as read. Read it again after a `decisions.changed` event and every reconnect.
   */
  async listMyDecisions(opts: ListMyDecisionsOptions = {}): Promise<DecisionsPage> {
    const q = new URLSearchParams();
    if (opts.limit != null) q.set("limit", String(opts.limit));
    if (opts.cursor) q.set("cursor", opts.cursor);
    if (opts.scope) q.set("scope", opts.scope);
    if (opts.order) q.set("order", opts.order);
    const query = q.toString();
    const data = (await this.http(`/api/v1/me/decisions${query ? `?${query}` : ""}`)) as any;
    return {
      decisions: (data?.decisions ?? []).map((d: any) => ({
        message: this.toMessage<FeedMessage>(withNumberIds(d.message)),
        channelUuid: d.channel_uuid ?? "",
        ...(d.channel_display_name ? { channelDisplayName: d.channel_display_name } : {}),
      })),
      openCount: data?.open_count ?? 0,
      ...(data?.next_cursor ? { nextCursor: data.next_cursor } : {}),
    };
  }

  /**
   * The later messages that link to a message with #channel#seq, oldest first by default (HTTP GET
   * /api/v1/channels/{channel}/messages/{seq}/references). `channel` is a name, an alias or a UUID. Marks nothing as
   * read. Rejects with status 404 when the message is missing or can't be read, also between two pages.
   */
  async listMessageReferences(channel: string, seq: number, opts: ListMessageReferencesOptions = {}): Promise<MessageReferencesPage> {
    const q = new URLSearchParams();
    if (opts.limit != null) q.set("limit", String(opts.limit));
    if (opts.order) q.set("order", opts.order);
    if (opts.cursor) q.set("cursor", opts.cursor);
    const query = q.toString();
    const path = `/api/v1/channels/${encodeURIComponent(channel)}/messages/${seq}/references`;
    const data = (await this.http(`${path}${query ? `?${query}` : ""}`)) as any;
    return {
      targetChannelUuid: data?.target_channel_uuid ?? "",
      targetChannel: data?.target_channel ?? "",
      targetSeq: Number(data?.target_seq ?? seq),
      references: (data?.references ?? []).map((r: any) => ({
        message: this.toMessage<FeedMessage>(withNumberIds(r.message)),
        channelUuid: r.channel_uuid ?? "",
        ...(r.channel_display_name ? { channelDisplayName: r.channel_display_name } : {}),
      })),
      ...(data?.next_cursor ? { nextCursor: data.next_cursor } : {}),
    };
  }

  /** Show a design in a channel and announce it there with a message (HTTP POST /api/v1/live-designs). */
  async startLiveDesign(channel: string, opts: StartLiveDesignOptions): Promise<LiveDesignSession> {
    return this.liveDesignHttp("", "POST", {
      channel,
      title: opts.title,
      kind: opts.kind,
      attachment_id: opts.attachmentId,
      preview_ref: opts.previewRef,
      message_body: opts.messageBody,
    });
  }

  /** The live designs of a channel: live ones first, then ended ones, the last updated first (at most 100). */
  async listLiveDesigns(channel: string): Promise<LiveDesignSession[]> {
    const data = (await this.http(`/api/v1/channels/${encodeURIComponent(channel)}/live-designs`)) as {
      sessions?: unknown[];
    } | null;
    return (data?.sessions ?? []).map(toLiveDesign);
  }

  async getLiveDesign(id: string): Promise<LiveDesignSession> {
    return this.liveDesignHttp(`/${encodeURIComponent(id)}`);
  }

  /** Publish a new revision of a live design of one's own. A 409 means that it ended, or that `revision` isn't higher. */
  async publishLiveDesign(id: string, opts: PublishLiveDesignOptions = {}): Promise<LiveDesignSession> {
    return this.liveDesignHttp(`/${encodeURIComponent(id)}`, "PATCH", {
      revision: opts.revision,
      title: opts.title,
      attachment_id: opts.attachmentId,
      preview_ref: opts.previewRef,
    });
  }

  /** End a live design for good. For its owner, and for admins. */
  async endLiveDesign(id: string, opts: { endedSnapshotAttachmentId?: string } = {}): Promise<LiveDesignSession> {
    return this.liveDesignHttp(`/${encodeURIComponent(id)}/end`, "POST", {
      ended_snapshot_attachment_id: opts.endedSnapshotAttachmentId,
    });
  }

  /**
   * Tell the owner, and nobody else, that this client can't show a revision. Resolves to whether one of the owner's
   * connections got it. Never put a secret or a signed URL in the message.
   */
  async reportLiveDesignError(id: string, error: { revision: number; code: string; message?: string }): Promise<boolean> {
    const data = (await this.http(`/api/v1/live-designs/${encodeURIComponent(id)}/errors`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ revision: error.revision, code: error.code, message: error.message }),
    })) as { recorded?: boolean } | null;
    return data?.recorded === true;
  }

  private async liveDesignHttp(path: string, method = "GET", body?: object): Promise<LiveDesignSession> {
    return toLiveDesign(
      await this.http(`/api/v1/live-designs${path}`, {
        method,
        ...(body ? { headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) } : {}),
      }),
    );
  }

  /**
   * Messages that have all words of `q`, whole and in any order, in every channel and DM the caller can read, newest
   * first (HTTP GET /api/v1/messages/search). There are no operators. Marks nothing as read.
   */
  async searchMessages(q: string, opts: SearchMessagesOptions = {}): Promise<SearchPage> {
    const query = new URLSearchParams({ q });
    if (opts.channel) query.set("channel", opts.channel);
    if (opts.from) query.set("from", opts.from);
    if (opts.after) query.set("after", utcInstant(opts.after));
    if (opts.before) query.set("before", utcInstant(opts.before));
    if (opts.limit != null) query.set("limit", String(opts.limit));
    if (opts.cursor) query.set("cursor", opts.cursor);
    const data = (await this.http(`/api/v1/messages/search?${query}`)) as any;
    return {
      results: (data?.results ?? []).map((hit: any) => ({
        message: this.toMessage<FeedMessage>(withNumberIds(hit.message)),
        channelUuid: hit.channel_uuid ?? "",
        ...(hit.channel_display_name ? { channelDisplayName: hit.channel_display_name } : {}),
        snippet: hit.snippet ?? "",
      })),
      ...(data?.next_cursor ? { nextCursor: data.next_cursor } : {}),
    };
  }

  /** The caller's preferences, saved or default (HTTP GET /api/v1/me/preferences). They are the same on all their devices. */
  async myPreferences(): Promise<UserPreferences> {
    return toUserPreferences(await this.http("/api/v1/me/preferences"));
  }

  /**
   * Change the preferences that are set in `patch`, and return all of them (HTTP PATCH /api/v1/me/preferences). Every
   * connection of the caller gets a `user_preferences.updated` event.
   */
  async updateMyPreferences(patch: UserPreferencesPatch): Promise<UserPreferences> {
    return toUserPreferences(
      await this.http("/api/v1/me/preferences", {
        method: "PATCH",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ decisions_newest_first: patch.decisionsNewestFirst }),
      }),
    );
  }

  /**
   * The caller's order of the sub-channels of each channel they can see (HTTP GET /api/v1/me/sidebar-order).
   * It is the same on all their devices.
   */
  async sidebarOrder(): Promise<SidebarOrder[]> {
    const data = (await this.http("/api/v1/me/sidebar-order")) as any;
    return (data?.parents ?? []).map(toSidebarOrder);
  }

  /**
   * Replace the caller's order of one channel's sub-channels, by UUID; an empty list makes it alphabetical again.
   * Rejects with status 409 when `expectedRevision` isn't the order's revision any more: read it again first.
   */
  async setSidebarOrder(parentUuid: string, childUuids: readonly string[], expectedRevision: number): Promise<SidebarOrder> {
    const body = { expected_revision: String(expectedRevision), ...(childUuids.length ? { child_channel_uuids: childUuids } : {}) };
    return toSidebarOrder(
      await this.http(`/api/v1/me/sidebar-order/${encodeURIComponent(parentUuid)}`, {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(body),
      }),
    );
  }

  /** The channels whose posts wake the caller, an agent, oldest opt-in first (HTTP GET /api/v1/me/wake-channels). */
  async listWakeChannels(opts: { limit?: number; cursor?: string } = {}): Promise<WakeChannelsPage> {
    const data = (await this.http(`/api/v1/me/wake-channels${pageQuery(opts)}`)) as any;
    return {
      channels: (data?.channels ?? []).map(toWakeChannel),
      ...(data?.next_cursor ? { nextCursor: data.next_cursor } : {}),
    };
  }

  /** Let people's posts in a channel wake the caller, an agent, while it is offline. Changes no notification level. */
  async addWakeChannel(channel: string): Promise<WakeChannel> {
    return toWakeChannel(await this.http(`/api/v1/me/wake-channels/${encodeURIComponent(channel)}`, { method: "PUT" }));
  }

  /** Undo addWakeChannel. By UUID it also works after losing access to the channel. */
  async removeWakeChannel(channel: string): Promise<void> {
    await this.http(`/api/v1/me/wake-channels/${encodeURIComponent(channel)}`, { method: "DELETE" });
  }

  /**
   * The agents that posts in a channel wake, oldest opt-in first (HTTP GET
   * /api/v1/channels/{channel}/wake-agents). This and changing them needs `manage_roles`.
   */
  async listWakeAgents(channel: string, opts: { limit?: number; cursor?: string } = {}): Promise<WakeAgentsPage> {
    const data = (await this.http(`/api/v1/channels/${encodeURIComponent(channel)}/wake-agents${pageQuery(opts)}`)) as any;
    return {
      agents: (data?.agents ?? []).map(toWakeAgent),
      ...(data?.next_cursor ? { nextCursor: data.next_cursor } : {}),
    };
  }

  /** Let people's posts in a channel wake an agent that can read it. */
  async addWakeAgent(channel: string, username: string): Promise<WakeAgent> {
    const path = `/api/v1/channels/${encodeURIComponent(channel)}/wake-agents/${encodeURIComponent(username)}`;
    return toWakeAgent(await this.http(path, { method: "PUT" }));
  }

  /** Undo addWakeAgent, also for an agent that is no longer eligible. */
  async removeWakeAgent(channel: string, username: string): Promise<void> {
    const path = `/api/v1/channels/${encodeURIComponent(channel)}/wake-agents/${encodeURIComponent(username)}`;
    await this.http(path, { method: "DELETE" });
  }

  /**
   * Message counts of the whole server (HTTP GET /api/v1/stats/messages).
   * Days and hours are grouped in `timeZone`, an IANA name; UTC by default.
   */
  async messageStats(opts: MessageStatsOptions = {}): Promise<MessageStats> {
    const q = new URLSearchParams();
    if (opts.days != null) q.set("days", String(opts.days));
    if (opts.timeZone) q.set("tz", opts.timeZone);
    const query = q.toString();
    const { time_zone, totals, ...rest } = (await this.http(`/api/v1/stats/messages${query ? `?${query}` : ""}`)) as any;
    return {
      ...rest,
      timeZone: time_zone,
      totals: { today: totals.today, week: totals.week, allTime: totals.all_time },
    };
  }

  /**
   * Fetch a single message by its per-channel sequence number
   * (HTTP GET /api/v1/channels/{channel}/messages/{seq}). Rejects with
   * SharkfinError (status 404) when no such message exists.
   */
  async getMessageBySeq(channel: string, seq: number): Promise<Message> {
    const raw = await this.http(
      `/api/v1/channels/${encodeURIComponent(channel)}/messages/${encodeURIComponent(String(seq))}`,
    );
    const m = this.toMessage<Message>(raw);
    if (m.channel == null) m.channel = channel;
    return m;
  }

  // --- Attachments ---

  /**
   * Upload a file to a channel as a pending attachment: straight to the server's
   * object store when MediaConfig.directUpload is set, otherwise through the server
   * (HTTP POST /api/v1/channels/{channel}/attachments). Blobs/Files are streamed
   * rather than buffered, and so are ReadableStreams sent through the server; a
   * direct upload reads them first to know their size. Pass the returned id in
   * SendOptions.attachmentIds to attach it to a message. Set
   * UploadOptions.onProgress to follow a Blob/File upload in browsers.
   */
  async uploadAttachment(channel: string, data: AttachmentBody, opts: UploadOptions = {}): Promise<Attachment> {
    const blob = typeof Blob !== "undefined" && data instanceof Blob ? data : undefined;
    const filename = opts.filename ?? (blob as { name?: string } | undefined)?.name ?? "";
    const contentType = opts.contentType || blob?.type || "application/octet-stream";
    if (await this.offersDirectUpload(opts.signal)) {
      const file = blob ?? (await new Response(data as BodyInit).blob());
      // Only a Blob/File given by the caller reports progress, as documented.
      const onProgress = blob ? opts.onProgress : undefined;
      let unreachable: unknown;
      try {
        const attachment = await this.uploadDirect(channel, file, filename, contentType, { ...opts, onProgress });
        if (attachment) return attachment;
      } catch (err) {
        if (!(err instanceof StorageUnreachable)) throw err;
        unreachable = err;
      }
      try {
        return await this.uploadAttachmentThroughServer(channel, file, filename, contentType, { ...opts, onProgress });
      } catch (err) {
        // A server that leaves files to the object store answers 409 here, which says nothing about what went wrong.
        throw unreachable && err instanceof SharkfinError && err.status === 409 ? unreachable : err;
      }
    }
    return this.uploadAttachmentThroughServer(channel, data, filename, contentType, opts);
  }

  /** MediaConfig.directUpload, asking for the settings once when nobody has yet. */
  private async offersDirectUpload(signal?: AbortSignal): Promise<boolean> {
    if (signal?.aborted) throw abortReason(signal);
    if (this.directUpload === undefined) {
      // Without an answer, the upload itself reports what is wrong.
      await this.mediaConfig().catch(() => {});
      if (signal?.aborted) throw abortReason(signal);
    }
    return this.directUpload === true;
  }

  /** Init, upload, commit. Undefined when the server no longer offers it. */
  private async uploadDirect(
    channel: string,
    file: Blob,
    filename: string,
    contentType: string,
    opts: UploadOptions,
  ): Promise<Attachment | undefined> {
    const path = `/api/v1/channels/${encodeURIComponent(channel)}/attachments/direct-uploads`;
    const post = (to: string, body: object) =>
      this.http(to, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(body),
        signal: opts.signal,
      });
    const hints = {
      ...(opts.width != null ? { width: opts.width } : {}),
      ...(opts.height != null ? { height: opts.height } : {}),
      ...(opts.durationMs != null ? { duration_ms: opts.durationMs } : {}),
    };
    let upload: SignedUpload;
    try {
      upload = (await post(path, {
        filename,
        declared_content_type: contentType,
        size_bytes: file.size,
        ...hints,
      })) as SignedUpload;
    } catch (err) {
      if (err instanceof SharkfinError && err.status === 501) return undefined;
      throw err;
    }
    await this.putSigned(upload, file, opts);

    // A commit can be repeated: the server answers with the same attachment.
    for (let attempt = 1, delay = COMMIT_RETRY_MS; ; attempt++, delay *= 2) {
      try {
        const res = (await post(`${path}/${encodeURIComponent(upload.upload_id)}/commit`, hints)) as { attachment: unknown };
        return this.toAttachment(res.attachment);
      } catch (err) {
        const refused = err instanceof SharkfinError && (err.status ?? 0) < 500;
        if (refused || attempt === COMMIT_ATTEMPTS || opts.signal?.aborted) throw err;
        const asked = err instanceof SharkfinError && err.retryAfter != null ? err.retryAfter * 1000 : delay;
        await wait(Math.min(asked, MAX_COMMIT_RETRY_MS), opts.signal);
      }
    }
  }

  /** Send the file with exactly the signed headers: no cookies, token or upload headers leave for the object store. */
  private async putSigned(upload: SignedUpload, file: Blob, opts: UploadOptions): Promise<void> {
    // The signature covers the Content-Type, which a typed Blob would otherwise set.
    const headers = signedHeaders(upload);
    let sent = false;
    let status: number;
    try {
      if (opts.onProgress && typeof XMLHttpRequest !== "undefined") {
        const onProgress = (p: UploadProgress) => {
          sent ||= p.loaded > 0;
          opts.onProgress!(p);
        };
        status = (await this.xhrSend(upload.method, upload.upload_url, headers, file, onProgress, opts.signal)).status;
      } else {
        const fetchImpl = this.opts.fetch ?? globalThis.fetch;
        if (!fetchImpl) throw new Error("client: fetch is not available; pass opts.fetch");
        const res = await fetchImpl(upload.upload_url, {
          method: upload.method,
          headers,
          body: file,
          credentials: "omit",
          redirect: "error",
          signal: opts.signal,
        });
        status = res.status;
      }
    } catch (err) {
      if (err instanceof TypeError && !sent && !opts.signal?.aborted) {
        throw new StorageUnreachable("Failed to upload: the storage could not be reached", { cause: err });
      }
      throw err;
    }
    // 412: a repeat of this request already stored the file. The commit checks it.
    if ((status < 200 || status > 299) && status !== 412) {
      throw new SharkfinError(`HTTP ${status}: the storage refused the upload`, status);
    }
  }

  private async uploadAttachmentThroughServer(
    channel: string,
    data: AttachmentBody,
    filename: string,
    contentType: string,
    opts: UploadOptions,
  ): Promise<Attachment> {
    const blob = typeof Blob !== "undefined" && data instanceof Blob ? data : undefined;
    const q = new URLSearchParams({ filename });
    if (opts.width != null) q.set("width", String(opts.width));
    if (opts.height != null) q.set("height", String(opts.height));
    if (opts.durationMs != null) q.set("duration_ms", String(opts.durationMs));
    const path = `/api/v1/channels/${encodeURIComponent(channel)}/attachments?${q.toString()}`;
    if (opts.onProgress && blob && typeof XMLHttpRequest !== "undefined") {
      const res = (await this.xhrUpload(path, blob, contentType, opts.onProgress, opts.signal)) as { attachment: unknown };
      return this.toAttachment(res.attachment);
    }
    const init: RequestInit & { duplex?: "half" } = {
      method: "POST",
      headers: { "Content-Type": contentType },
      body: data as BodyInit,
      signal: opts.signal,
    };
    // Streaming request bodies require half-duplex mode.
    if (typeof ReadableStream !== "undefined" && data instanceof ReadableStream) init.duplex = "half";
    const res = (await this.mediaHttp(path, init)) as { attachment: unknown };
    return this.toAttachment(res.attachment);
  }

  /** Delete one of the caller's pending (not yet sent) uploads. Rejects with status 404 if unavailable. */
  async deletePendingAttachment(channel: string, id: string): Promise<void> {
    await this.mediaHttp(
      `/api/v1/channels/${encodeURIComponent(channel)}/attachments/${encodeURIComponent(id)}`,
      { method: "DELETE" },
    );
  }

  /**
   * Set the still picture (WebP or PNG, up to 1 MiB) of one of the caller's pending 3D models (HTTP PUT
   * /api/v1/channels/{channel}/attachments/{id}/poster). It is served at the path of the file's own /media
   * link plus "/poster", with the same query.
   */
  async setAttachmentPoster(channel: string, id: string, poster: Blob, opts: { signal?: AbortSignal } = {}): Promise<void> {
    await this.mediaHttp(
      `/api/v1/channels/${encodeURIComponent(channel)}/attachments/${encodeURIComponent(id)}/poster`,
      { method: "PUT", headers: { "Content-Type": poster.type || "application/octet-stream" }, body: poster, signal: opts.signal },
    );
  }

  /**
   * Issue fresh signed URLs for attachment ids (attachment_urls over the
   * WebSocket), keyed by id. Ids the caller may not read are omitted.
   * With `proxy`, the URLs go through the daemon's own /media route even when
   * the store presigns, so the page can fetch() the bytes without bucket CORS.
   */
  async attachmentUrls(
    ids: string[],
    disposition?: AttachmentDisposition,
    opts?: { proxy?: boolean },
  ): Promise<Record<string, AttachmentUrl>> {
    const d: Record<string, unknown> = { ids };
    if (disposition) d.disposition = disposition;
    if (opts?.proxy) d.proxy = true;
    const data = (await this.request("attachment_urls", d)) as { urls?: Record<string, unknown> | null };
    const out: Record<string, AttachmentUrl> = {};
    for (const [id, raw] of Object.entries(data?.urls ?? {})) {
      const u = toCamel<AttachmentUrl>(raw);
      out[id] = { url: this.resolveUrl(u.url), urlExpiresAt: u.urlExpiresAt };
    }
    return out;
  }

  /** Whether the server can make public links, and whether you may set that up (HTTP GET /api/v1/media/share-config). */
  async shareConfig(): Promise<ShareConfig> {
    return toCamel<ShareConfig>(await this.http("/api/v1/media/share-config"));
  }

  /** The attachment's active public link, if any, and whether you may make or revoke one. */
  async getAttachmentShare(id: string): Promise<AttachmentShare> {
    const d = (await this.http(this.sharePath(id))) as { active?: boolean; can_share?: boolean };
    return { canShare: !!d.can_share, link: d.active ? toShareLink(d) : null };
  }

  /**
   * Makes a public link to an attachment that works for ttlSeconds (300 to 7776000). An attachment has one active
   * link: without `replace`, an existing one is returned with `created: false`; with it, that one is revoked.
   */
  async createAttachmentShare(
    id: string,
    opts: { ttlSeconds: number; replace?: boolean },
  ): Promise<{ created: boolean; link: AttachmentShareLink }> {
    try {
      const d = await this.http(this.sharePath(id), {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ ttl_seconds: opts.ttlSeconds, ...(opts.replace ? { replace: true } : {}) }),
      });
      return { created: true, link: toShareLink(d) };
    } catch (err) {
      if (!(err instanceof SharkfinError) || err.status !== 409 || !err.body?.url) throw err;
      return { created: false, link: toShareLink(err.body) };
    }
  }

  /** Revokes the attachment's active public link; it stops working at once. */
  async revokeAttachmentShare(id: string): Promise<void> {
    await this.http(this.sharePath(id), { method: "DELETE" });
  }

  private sharePath(id: string): string {
    return `/api/v1/attachments/${encodeURIComponent(id)}/share`;
  }

  // --- Attachment storage ---
  // Refusals of these calls have an attachmentStorageErrorCode().

  private storageJson(path: string, method: string, body: object): Promise<any> {
    return this.http(path, { method, headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) });
  }

  /** What attachments use, for each channel and DM you can read, largest first. */
  async attachmentStorage(opts: ListAttachmentStorageOptions = {}): Promise<AttachmentStoragePage> {
    const q = new URLSearchParams();
    if (opts.channelUuid) q.set("channel_uuid", opts.channelUuid);
    for (const kind of opts.mediaKinds ?? []) q.append("media_kinds", MEDIA_KIND + kind.toUpperCase());
    if (opts.pageSize != null) q.set("page_size", String(opts.pageSize));
    if (opts.pageToken) q.set("page_token", opts.pageToken);
    const query = q.toString();
    const data = (await this.http(`/api/v1/storage/attachments${query ? `?${query}` : ""}`)) as any;
    return {
      channels: (data.channels ?? []).map(toChannelStorage),
      ...(data.next_page_token ? { nextPageToken: data.next_page_token } : {}),
      totalAttachmentCount: Number(data.total_attachment_count ?? 0),
      ...bytes("totalLiveBytes", data.total_live_bytes),
      totalMediaKinds: (data.total_media_kinds ?? []).map(toKindStorage),
      canPruneFort: data.can_prune_fort === true,
      ...(data.fort_effective_retention ? { fortEffectiveRetention: toEffectiveRetention(data.fort_effective_retention) } : {}),
    };
  }

  /** How much the server stores, and each channel and DM you can read, by UUID. */
  async storageUsage(opts: { pageSize?: number; pageToken?: string } = {}): Promise<StorageUsagePage> {
    const q = new URLSearchParams();
    if (opts.pageSize != null) q.set("page_size", String(opts.pageSize));
    if (opts.pageToken) q.set("page_token", opts.pageToken);
    const query = q.toString();
    const d = (await this.http(`/v1/storage/usage${query ? `?${query}` : ""}`)) as any;
    const t = d.fort_totals;
    return {
      incomplete: d.incomplete === true,
      ...(t
        ? {
            fortTotals: {
              ...bytes("liveBytes", t.live_bytes),
              ...estimate(t),
              ...bytes("pendingGcBytes", t.pending_gc_bytes),
              ...bytes("lockedBackupBytes", t.locked_backup_bytes),
            },
          }
        : {}),
      ...bytes("visibleLiveBytes", d.visible_live_bytes),
      buckets: (d.buckets ?? []).map((b: any) => ({
        kind: b.kind ?? "",
        id: b.id ?? "",
        name: b.name ?? "",
        ...bytes("liveBytes", b.live_bytes),
        ...estimate(b),
      })),
      ...(d.next_page_token ? { nextPageToken: d.next_page_token } : {}),
    };
  }

  /** What removing attachments would do. Changes nothing; pass its previewToken to pruneAttachments to go ahead. */
  async previewAttachmentPrune(
    scope: AttachmentStorageScope,
    filter: AttachmentPruneFilter = {},
  ): Promise<AttachmentPrunePreview> {
    const wire = {
      ...(filter.olderThan ? { older_than: filter.olderThan } : {}),
      ...(filter.minSizeBytes ? { min_size_bytes: String(filter.minSizeBytes) } : {}),
      ...(filter.mediaKinds?.length ? { media_kinds: filter.mediaKinds.map((k) => MEDIA_KIND + k.toUpperCase()) } : {}),
    };
    const d = await this.storageJson("/api/v1/storage/attachments/prune/preview", "POST", {
      scope: toWireScope(scope),
      ...(Object.keys(wire).length > 0 ? { filter: wire } : {}),
    });
    const f = d.filter ?? {};
    return {
      scope: d.scope ? fromWireScope(d.scope) : scope,
      filter: {
        ...(f.older_than ? { olderThan: f.older_than } : {}),
        ...(Number(f.min_size_bytes ?? 0) ? { minSizeBytes: Number(f.min_size_bytes) } : {}),
        ...(f.media_kinds?.length ? { mediaKinds: f.media_kinds.map(fromWireMediaKind) } : {}),
      },
      matchingCount: Number(d.matching_count ?? 0),
      excludedCount: Number(d.excluded_count ?? 0),
      ...estimate(d),
      limited: d.limited === true,
      ...(d.preview_token ? { previewToken: d.preview_token } : {}),
      ...(d.expires_at ? { expiresAt: d.expires_at } : {}),
    };
  }

  /**
   * Removes exactly the attachments of a preview from their messages, for good. Call it only once someone agreed to
   * the preview. After a failure, retry with the same idempotencyKey: a run that did happen is answered, not repeated.
   */
  async pruneAttachments(previewToken: string, idempotencyKey: string): Promise<AttachmentPruneResult> {
    const d = await this.storageJson("/api/v1/storage/attachments/prune", "POST", {
      preview_token: previewToken,
      confirm: true,
      idempotency_key: idempotencyKey,
    });
    return {
      removedCount: Number(d.removed_count ?? 0),
      ...estimate(d),
      ...(d.removed_at ? { removedAt: d.removed_at } : {}),
    };
  }

  /** How long attachments are kept in a scope. For admins and super admins. */
  async attachmentRetention(scope: AttachmentStorageScope): Promise<AttachmentRetention> {
    const { kind, channel_uuid } = toWireScope(scope);
    const q = new URLSearchParams({ scope_kind: kind, ...(channel_uuid ? { channel_uuid } : {}) });
    return toRetention(await this.http(`/api/v1/admin/storage/retention?${q}`), scope);
  }

  /** Replaces the policy of a scope. Refused with REVISION_CONFLICT when a revision isn't the current one. */
  async setAttachmentRetention(
    scope: AttachmentStorageScope,
    change: AttachmentRetentionChange,
  ): Promise<AttachmentRetention> {
    const d = await this.storageJson("/api/v1/admin/storage/retention", "PUT", {
      scope: toWireScope(scope),
      mode: RETENTION_MODE + change.mode.toUpperCase(),
      ...(change.mode === "ttl" ? { ttl_seconds: String(change.ttlSeconds) } : {}),
      expected_revision: String(change.expectedRevision),
      ...(change.mode === "inherit" ? { expected_fort_revision: String(change.expectedFortRevision) } : {}),
    });
    return toRetention(d, scope);
  }

  /** Server media settings (HTTP GET /api/v1/media/config). */
  async mediaConfig(): Promise<MediaConfig> {
    const config = toCamel<MediaConfig>(await this.http("/api/v1/media/config"));
    this.directUpload = config?.directUpload === true;
    return config;
  }

  async unreadCounts(): Promise<UnreadCount[]> {
    const data = (await this.request("unread_counts")) as { counts: unknown[] };
    return toCamelArray<UnreadCount>(data.counts);
  }

  async markRead(channel: string, messageId?: number): Promise<void> {
    const d: Record<string, unknown> = { channel };
    if (messageId != null && messageId > 0) d.message_id = messageId;
    await this.request("mark_read", d);
  }

  async readCursors(channel: string): Promise<ChannelReadCursors> {
    const data = (await this.request("read_cursors", { channel })) as {
      channel: string;
      channel_uuid?: string;
      latest_message_id?: number;
      cursors?: unknown[];
    };
    return {
      channel: data.channel,
      channelUuid: data.channel_uuid,
      latestMessageId: data.latest_message_id ?? 0,
      cursors: toCamelArray<ReadCursor>(data.cursors ?? []),
    };
  }

  // --- DMs ---

  async dmOpen(username: string): Promise<DMOpenResult> {
    const data = (await this.request("dm_open", { username })) as unknown;
    return toCamel<DMOpenResult>(data);
  }

  async dmList(): Promise<DM[]> {
    const data = (await this.request("dm_list")) as { dms?: unknown[] };
    const list = toCamelArray<DM>(data.dms ?? []);
    return list.map((dm) => ({
      ...dm,
      participants:
        Array.isArray(dm.participants) && dm.participants.length > 0
          ? dm.participants
          : dm.participant
            ? [dm.participant]
            : [],
    }));
  }

  // --- Presence ---

  /**
   * Set the caller's presence state ("active", "idle", "waking", "working")
   * and optional work item (omitted clears it).
   */
  async setState(state: PresenceState, workItem?: string): Promise<void> {
    const d: Record<string, string> = { state };
    if (workItem) d.work_item = workItem;
    await this.request("set_state", d);
  }

  /**
   * Tell the server that a person just used the UI, from which it works out when they are away. Only for real input
   * in a visible UI. There is no answer; returns false, sending nothing, while not connected.
   */
  uiActivity(): boolean {
    if (this.ws?.readyState !== 1) return false;
    this.ws.send(JSON.stringify({ type: "ui_activity" }));
    return true;
  }

  // --- Info ---

  async ping(): Promise<void> {
    await this.request("ping");
  }

  async version(): Promise<string> {
    const data = (await this.request("version")) as { version: string };
    return data.version;
  }

  async capabilities(): Promise<string[]> {
    const data = (await this.request("capabilities")) as Pick<ClientCapabilities, "permissions">;
    return data.permissions;
  }

  /** The teams the signed-in person is in. Empty when the server has no teams. */
  async myTeams(): Promise<ChannelTeam[]> {
    const data = (await this.request("capabilities")) as Partial<Pick<ClientCapabilities, "teams">>;
    return data.teams ?? [];
  }

  // --- Settings ---

  async setSetting(key: string, value: string): Promise<void> {
    await this.request("set_setting", { key, value });
  }

  async getSettings(): Promise<Record<string, string>> {
    const data = (await this.request("get_settings")) as { settings: Record<string, string> };
    return data.settings;
  }

  // --- Mention Groups ---

  async createMentionGroup(slug: string): Promise<number> {
    const data = (await this.request("mention_group_create", { slug })) as { id: number };
    return data.id;
  }

  async deleteMentionGroup(slug: string): Promise<void> {
    await this.request("mention_group_delete", { slug });
  }

  async getMentionGroup(slug: string): Promise<MentionGroup> {
    const data = (await this.request("mention_group_get", { slug })) as unknown;
    return toCamel<MentionGroup>(data);
  }

  async listMentionGroups(): Promise<MentionGroup[]> {
    const data = (await this.request("mention_group_list")) as { groups: unknown[] };
    return toCamelArray<MentionGroup>(data.groups);
  }

  async addMentionGroupMember(slug: string, username: string): Promise<void> {
    await this.request("mention_group_add_member", { slug, username });
  }

  async removeMentionGroupMember(slug: string, username: string): Promise<void> {
    await this.request("mention_group_remove_member", { slug, username });
  }

  // --- Role handles (@sharkfin etc.) ---

  /** List role handles; pass all=true to include broadcast mention groups. */
  async listHandles(all = false): Promise<Handle[]> {
    const data = (await this.request("handle_list", all ? { all: true } : {})) as { handles: unknown[] | null };
    return toCamelArray<Handle>(data.handles ?? []);
  }

  /** Claim an exclusive handle (silent no-op if already held by the caller). */
  async claimHandle(handle: string): Promise<HandleChange> {
    const data = (await this.request("handle_claim", { handle })) as unknown;
    return toCamel<HandleChange>(data);
  }

  /** Release an exclusive handle held by the caller (admins may release any). */
  async releaseHandle(handle: string): Promise<HandleChange> {
    const data = (await this.request("handle_release", { handle })) as unknown;
    return toCamel<HandleChange>(data);
  }

  /** Delete an exclusive handle that nobody holds (admins only). */
  async deleteHandle(handle: string): Promise<void> {
    await this.http(`/api/v1/handles/${encodeURIComponent(handle)}`, { method: "DELETE" });
  }

  // --- API keys and sessions (manage_roles) ---

  /** The API keys of one user, or of everyone, revoked and expired ones too, oldest first. */
  async listApiKeys(principal?: string): Promise<ApiKey[]> {
    const data = await this.http(`/api/v1/api-keys${principal ? `?principal=${encodeURIComponent(principal)}` : ""}`);
    return toCamelArray<ApiKey>(data as unknown[]);
  }

  /** Create an API key. The result has the secret, which can't be read again. */
  async createApiKey({ name, principal, scopes, expiresAt }: CreateApiKeyOptions): Promise<CreatedApiKey> {
    const data = await this.http("/api/v1/api-keys", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ name, principal, scopes, expires_at: expiresAt?.toISOString() }),
    });
    return toCamel<CreatedApiKey>(data);
  }

  async revokeApiKey(id: string): Promise<void> {
    await this.http(`/api/v1/api-keys/${encodeURIComponent(id)}`, { method: "DELETE" });
  }

  /** Sign a user out everywhere: revokes all their sessions and API keys. */
  async revokeUserSessions(username: string): Promise<void> {
    await this.http(`/api/v1/admin/identities/${encodeURIComponent(username)}/sessions`, { method: "DELETE" });
  }

  // --- Policy revisions (manage_roles) ---

  /** The saved revisions of the policy, newest first, a page at a time. */
  async listPolicyRevisions({ before, limit }: { before?: number; limit?: number } = {}): Promise<PolicyRevisionPage> {
    const query = new URLSearchParams();
    if (before !== undefined) query.set("before", String(before));
    if (limit !== undefined) query.set("limit", String(limit));
    // ProtoJSON: 64-bit numbers are strings, and empty fields are left out.
    const data = (await this.http(`/api/v1/policy/shared/revisions${query.size ? `?${query}` : ""}`)) as {
      revisions?: Record<string, unknown>[];
      next_before?: string;
    };
    return {
      revisions: (data.revisions ?? []).map((raw) => {
        const r = toCamel<Partial<PolicyRevision>>(raw);
        return { revision: Number(r.revision), createdBy: r.createdBy ?? "", note: r.note ?? "", createdAt: r.createdAt ?? "" };
      }),
      nextBefore: data.next_before === undefined ? undefined : Number(data.next_before),
    };
  }

  /** The policy as it was saved in one revision (HuJSON). */
  async policyRevisionText(revision: number): Promise<string> {
    const data = (await this.http(`/api/v1/policy/shared/revisions/${revision}`)) as { snapshot?: { hujson?: string } };
    return data.snapshot?.hujson ?? "";
  }

  // --- Setup grants for newly created teams (admins and super admins) ---

  /** Which services get grants for newly created teams by themselves. */
  async setupGrantRules(): Promise<SetupGrantRules> {
    return toSetupGrantRules(await this.http("/api/v1/policy/setup-grants/rules"));
  }

  /**
   * Issue grants for teams created from now on. Rejects with status 409 when `baseRevision` isn't the current
   * revision any more, and with 503 when Hive's team history can't be read.
   */
  async enableSetupGrants(change: SetupGrantsChange, baseRevision: number): Promise<Omit<SetupGrantRules, "operations">> {
    return this.changeSetupGrants("enable", change, baseRevision);
  }

  /** Stop new grants. Issued ones keep working until they are revoked. */
  async disableSetupGrants(change: SetupGrantsChange, baseRevision?: number): Promise<Omit<SetupGrantRules, "operations">> {
    return this.changeSetupGrants("disable", change, baseRevision);
  }

  private async changeSetupGrants(what: string, change: SetupGrantsChange, baseRevision?: number) {
    const { rules, revision } = toSetupGrantRules(
      await this.postSetupGrants(`rules/${what}`, {
        idempotency_key: change.idempotencyKey,
        service_principal: change.servicePrincipal,
        operations: change.operations,
        ...(baseRevision === undefined ? {} : { base_revision: String(baseRevision) }),
        ...(change.note ? { note: change.note } : {}),
      }),
    );
    return { rules, revision };
  }

  private postSetupGrants(path: string, body: unknown): Promise<unknown> {
    return this.http(`/api/v1/policy/setup-grants/${path}`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
    });
  }

  /** The issued grants, a page at a time. Permissions given by hand in the policy aren't among them. */
  async setupGrants(
    opts: { servicePrincipal?: string; operation?: string; teamId?: string; includeRevoked?: boolean; limit?: number; pageToken?: string } = {},
  ): Promise<SetupGrantsPage> {
    const q = new URLSearchParams();
    if (opts.servicePrincipal) q.set("service_principal", opts.servicePrincipal);
    if (opts.operation) q.set("operation", opts.operation);
    if (opts.teamId) q.set("team_id", opts.teamId);
    if (opts.includeRevoked) q.set("include_revoked", "true");
    if (opts.limit !== undefined) q.set("limit", String(opts.limit));
    if (opts.pageToken) q.set("page_token", opts.pageToken);
    const data = (await this.http(`/api/v1/policy/setup-grants/grants${q.size ? `?${q}` : ""}`)) as any;
    return { grants: (data?.grants ?? []).map(toSetupGrant), ...(data?.next_page_token ? { nextPageToken: data.next_page_token } : {}) };
  }

  /** Revoke one grant for good: it is never issued again. */
  async revokeSetupGrant(servicePrincipal: string, operation: string, teamId: string, note?: string): Promise<SetupGrant> {
    const data = (await this.postSetupGrants("grants/revoke", {
      service_principal: servicePrincipal,
      operation,
      team_id: teamId,
      ...(note ? { note } : {}),
    })) as any;
    return toSetupGrant(data?.grant ?? {});
  }

  /** Revoke the grants of some teams, or of all, for good. Returns how many there were. Rules stay as they are. */
  async bulkRevokeSetupGrants(servicePrincipal: string, operations: readonly string[], teams: readonly string[] | "all", note?: string): Promise<number> {
    const data = (await this.postSetupGrants("grants/bulk-revoke", {
      service_principal: servicePrincipal,
      operations,
      ...(teams === "all" ? { all_teams: true } : { team_ids: teams }),
      ...(note ? { note } : {}),
    })) as any;
    return data?.revoked_count ?? 0;
  }

  // --- Webhooks ---

  /** The signed-in user's own webhooks. */
  async listWebhooks(): Promise<Webhook[]> {
    return toCamelArray<Webhook>(await this.http("/api/v1/webhooks"));
  }

  /** Register a webhook. For a URL that is registered already, it is that webhook, in the format given, if any. */
  async registerWebhook(url: string, format?: string): Promise<Webhook> {
    const req: Partial<Fields<RegisterWebhookRequest>> = { url, format };
    const data = await this.http("/api/v1/webhooks", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(req),
    });
    return toCamel<Webhook>(data);
  }

  async setWebhookFormat(id: string, format: string): Promise<Webhook> {
    const req: Fields<UpdateWebhookRequest> = { format };
    const data = await this.http(`/api/v1/webhooks/${encodeURIComponent(id)}`, {
      method: "PATCH",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(req),
    });
    return toCamel<Webhook>(data);
  }

  async deleteWebhook(id: string): Promise<void> {
    await this.http(`/api/v1/webhooks/${encodeURIComponent(id)}`, { method: "DELETE" });
  }

  // --- Custom emojis and stickers ---

  private customMediaHttp(path: string, method = "GET", body?: object): Promise<any> {
    return this.http(path, {
      method,
      ...(body ? { headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) } : {}),
    });
  }

  /** List the catalog, newest first. Errors of these methods have a customMediaErrorCode(). */
  async listCustomMedia(opts: ListCustomMediaOptions = {}): Promise<CustomMediaPage> {
    const q = new URLSearchParams();
    if (opts.kind) q.set("kind", toWireKind(opts.kind));
    if (opts.q) q.set("q", opts.q);
    if (opts.cursor) q.set("cursor", opts.cursor);
    if (opts.limit != null) q.set("limit", String(opts.limit));
    if (opts.includeRetired) q.set("include_retired", "true");
    if (opts.scope) q.set("scope", `CUSTOM_MEDIA_SCOPE_${opts.scope.toUpperCase()}`);
    if (opts.teamId) q.set("team_id", opts.teamId);
    if (opts.mine) q.set("mine", "true");
    const data = await this.customMediaHttp("/api/v1/custom-media" + (q.size ? `?${q}` : ""));
    return {
      assets: (data.assets ?? []).map((a: unknown) => this.toCustomAsset(a)),
      ...(data.next_cursor ? { nextCursor: data.next_cursor } : {}),
    };
  }

  /**
   * Upload a WebP image as a custom emoji or sticker. For the whole fort it needs emoji:manage; for a team, emoji:upload
   * and being in it.
   */
  async uploadCustomMedia(file: Blob, opts: UploadCustomMediaOptions): Promise<CustomMediaAsset> {
    const form = new FormData();
    form.append("scope", opts.teamId ? "CUSTOM_MEDIA_SCOPE_TEAM" : "CUSTOM_MEDIA_SCOPE_FORT");
    if (opts.teamId) form.append("team_id", opts.teamId);
    form.append("kind", toWireKind(opts.kind));
    form.append("name", opts.name);
    form.append("alt_text", opts.altText);
    // The server reads the parts in order: the file comes last.
    form.append("file", new Blob([file], { type: "image/webp" }), `${opts.name}.webp`);
    return this.toCustomAsset(await this.http("/api/v1/custom-media", { method: "POST", body: form, signal: opts.signal }));
  }

  /** Rename an asset or change its alt text. Needs emoji:manage, or to have uploaded it for a team one is still in. */
  async updateCustomMedia(id: string, changes: { name?: string; altText?: string }): Promise<CustomMediaAsset> {
    const body = {
      ...(changes.name != null ? { name: changes.name } : {}),
      ...(changes.altText != null ? { alt_text: changes.altText } : {}),
    };
    return this.toCustomAsset(await this.customMediaHttp(`/api/v1/custom-media/${encodeURIComponent(id)}`, "PATCH", body));
  }

  /** Retire an asset for good. Its name becomes free. Needs the same as updateCustomMedia. */
  async retireCustomMedia(id: string): Promise<void> {
    await this.customMediaHttp(`/api/v1/custom-media/${encodeURIComponent(id)}`, "DELETE");
  }

  /** Who uploaded and retired which asset, newest first. Needs emoji:manage. */
  async listCustomMediaAudit(opts: { cursor?: string; limit?: number } = {}): Promise<CustomMediaAuditPage> {
    const q = new URLSearchParams();
    if (opts.cursor) q.set("cursor", opts.cursor);
    if (opts.limit != null) q.set("limit", String(opts.limit));
    const data = await this.customMediaHttp("/api/v1/admin/custom-media/audit" + (q.size ? `?${q}` : ""));
    return {
      records: (data.records ?? []).map((r: any) => ({
        asset: this.toCustomAsset(r.asset),
        createdBy: r.created_by ?? "",
        ...(r.retired_by ? { retiredBy: r.retired_by } : {}),
        ...(r.retired_at ? { retiredAt: r.retired_at } : {}),
      })),
      ...(data.next_cursor ? { nextCursor: data.next_cursor } : {}),
    };
  }

  /** The limits for uploads. Needs emoji:manage. */
  async customMediaLimits(): Promise<CustomMediaLimits> {
    return toLimits(await this.customMediaHttp("/api/v1/admin/custom-media/limits"));
  }

  /** Replace all limits. Needs emoji:manage and the right to change server settings. */
  async setCustomMediaLimits(limits: CustomMediaLimits): Promise<CustomMediaLimits> {
    return toLimits(
      await this.customMediaHttp("/api/v1/admin/custom-media/limits", "PUT", {
        emoji_max_bytes: limits.emojiMaxBytes,
        emoji_max_dimension: limits.emojiMaxDimension,
        sticker_max_bytes: limits.stickerMaxBytes,
        sticker_max_dimension: limits.stickerMaxDimension,
        max_frames: limits.maxFrames,
        max_total_pixels: limits.maxTotalPixels,
        max_assets: limits.maxAssets,
      }),
    );
  }

  // --- Reactions ---
  //
  // Each method accepts either a global message id or a { channel, seq }
  // target. Seq targets are sent as `channel` + `seq` instead of `message_id`.

  async addReaction(target: MessageTarget, emoji: ReactionSelector): Promise<ReactionResult> {
    const data = (await this.request("reaction_add", { ...reactionTarget(target), ...reactionSelector(emoji) })) as unknown;
    return this.toReaction<ReactionResult>(data);
  }

  async removeReaction(target: MessageTarget, emoji: ReactionSelector): Promise<ReactionResult> {
    const data = (await this.request("reaction_remove", { ...reactionTarget(target), ...reactionSelector(emoji) })) as unknown;
    return this.toReaction<ReactionResult>(data);
  }

  async toggleReaction(target: MessageTarget, emoji: ReactionSelector): Promise<ReactionResult> {
    const data = (await this.request("reaction_toggle", { ...reactionTarget(target), ...reactionSelector(emoji) })) as unknown;
    return this.toReaction<ReactionResult>(data);
  }

  async listReactions(target: MessageTarget): Promise<ReactionGroup[]> {
    const data = (await this.request("reaction_list", reactionTarget(target))) as {
      reactions?: ReactionGroup[];
    };
    return (data.reactions ?? []).map((g) => this.toReactionGroup(g));
  }

  /**
   * List the reactions to up to 100 messages by their global ids, duplicates included. Each message is in the answer
   * once, in no promised order: match them by messageId. Messages that are missing or that the caller can't read are
   * left out.
   */
  async batchListReactions(messageIds: number[]): Promise<MessageReactions[]> {
    const data = (await this.http("/api/v1/messages/reactions/batch", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ message_ids: messageIds }),
    })) as { messages?: unknown[] };
    return (data.messages ?? []).map((m) => this.toReaction<MessageReactions>(m));
  }

  // --- Questions (A2UI) ---

  /**
   * Ask a question with 2 to 10 options. Does not wait: the answer arrives
   * as a message mentioning the asker and as an `a2ui.responded` push.
   */
  async ask(channel: string, question: string, opts: AskOptions): Promise<AskResult> {
    const data = (await this.request("ask", {
      channel,
      question,
      options: opts.options.map(({ allowNote, requiresNote, ...o }) => ({
        ...o,
        ...(allowNote ? { allow_note: true } : {}),
        ...(requiresNote ? { requires_note: true } : {}),
      })),
      multi: opts.multi ?? false,
      ...(opts.checklist ? { checklist: true } : {}),
      other: opts.other ?? false,
      for: opts.for ?? [],
      attachment_ids: opts.attachmentIds ?? [],
      ...(opts.media ? { media: opts.media } : {}),
      ...(opts.otherLabel ? { other_label: opts.otherLabel } : {}),
      ...(opts.header ? { header: toWireHeader(opts.header) } : {}),
      ...(opts.steps?.length ? { steps: opts.steps } : {}),
    })) as unknown;
    const res = toCamel<AskResult>(data);
    if (res && typeof res.prompt === "object" && res.prompt !== null) {
      res.prompt = toCamel<Prompt>(res.prompt);
      res.prompt.options = toCamelArray<PromptOption>(res.prompt.options);
      if (res.prompt.header) res.prompt.header = toCamel<PromptHeader>(res.prompt.header);
    }
    return res;
  }

  /**
   * Answer a question. The server checks choices against its stored options. `senderMetadata` is recorded on the
   * answer message instead of the identity's metadata.
   */
  async a2uiRespond(
    target: MessageTarget,
    answer: { choices?: string[]; otherText?: string; note?: string; senderMetadata?: UserMetadata },
  ): Promise<AnswerResult> {
    const d: Record<string, unknown> = { ...reactionTarget(target), choices: answer.choices ?? [] };
    if (answer.otherText !== undefined) d.other_text = answer.otherText;
    if (answer.note) d.note = answer.note;
    if (answer.senderMetadata !== undefined) d.sender_metadata = answer.senderMetadata;
    const data = (await this.request("a2ui_respond", d)) as unknown;
    return toAnswerResult(data);
  }

  /**
   * Set what the answer to a question led to (POST /api/v1/messages/{id}/a2ui-outcome). Only its asker may (status
   * 403), once it is answered (409 before that, or when `responseId` names another answer). The answer itself stays
   * as it is, and the same request again changes nothing.
   */
  async updatePromptOutcome(messageId: number, outcome: PromptOutcome, opts: { responseId?: number } = {}): Promise<AnswerResult> {
    const data = await this.http(`/api/v1/messages/${messageId}/a2ui-outcome`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ outcome, ...(opts.responseId ? { response_id: opts.responseId } : {}) }),
    });
    return toAnswerResult(data);
  }

  /**
   * Close an open question or checklist without an answer (POST /api/v1/messages/{id}/a2ui-resolve). For its sender,
   * who must be able to write to the channel (status 403), and prompt resolvers. A closed card stays as it is (409).
   */
  async a2uiWithdraw(messageId: number, opts: { reason?: string } = {}): Promise<void> {
    await this.http(`/api/v1/messages/${messageId}/a2ui-resolve`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ withdrawn: true, ...(opts.reason ? { summary: opts.reason } : {}) }),
    });
  }

  /**
   * Act on an agent's card: the spec's `action` message (as `void-a2ui-message` delivers it). `revision` is the
   * revision the person saw and `clickId` is the same for a retry of one click. The server answers with the action's
   * ID (never what was typed) and posts the reply that wakes the agent. Refusals carry a `body`: 409 the latest
   * card, 422 `confirmation_required` with the text to show first.
   */
  async cardAction(
    target: MessageTarget,
    req: {
      revision: number;
      clickId: string;
      action: unknown;
      dataModel?: unknown;
      confirmedText?: string;
      /** Recorded on the reply instead of the identity's metadata. */
      senderMetadata?: UserMetadata;
    },
  ): Promise<CardActionResult> {
    const d: Record<string, unknown> = {
      ...reactionTarget(target),
      revision: req.revision,
      click_id: req.clickId,
      action: req.action,
    };
    if (req.dataModel !== undefined) d.dataModel = req.dataModel;
    if (req.confirmedText !== undefined) d.confirmed_text = req.confirmedText;
    if (req.senderMetadata !== undefined) d.sender_metadata = req.senderMetadata;
    return toCamel<CardActionResult>(await this.request("a2ui_card_action", d, CARD_ACTION_TIMEOUT_MS));
  }

  /**
   * Call a function of the agent that sent a card, and wait for its answer (at most about 25 seconds). `call` is the
   * renderer's `callAgentFunction` message and the result the `agentFunctionResponse` to hand back to it, also when the
   * call got no value (`error`, for example AGENT_OFFLINE or TIMEOUT). `requestId` is new for each call; a repeated one
   * is refused with a `body.code` (call_pending, call_finished or request_id_reused), and a changed or closed card with
   * the latest card and no `code`.
   */
  async cardFunctionCall(
    target: MessageTarget,
    req: { revision: number; requestId: string; call: CallAgentFunctionMessage },
  ): Promise<{ callId: string; response: AgentFunctionResponseMessage }> {
    const d = { ...reactionTarget(target), revision: req.revision, request_id: req.requestId, call: req.call };
    const res = (await this.request("card_function_call", d, CARD_FUNCTION_TIMEOUT_MS)) as {
      call_id: string;
      response: AgentFunctionResponseMessage;
    };
    return { callId: res.call_id, response: res.response };
  }

  /**
   * Answer a call of a card this identity sent. False: no call with this ID waits for this identity (it ended, was
   * answered before, or belongs to another agent).
   */
  async cardFunctionRespond(callId: string, response: AgentFunctionResponseMessage): Promise<boolean> {
    const res = (await this.request("card_function_respond", { call_id: callId, response }, CARD_ACTION_TIMEOUT_MS)) as {
      accepted: boolean;
    };
    return res.accepted;
  }

  /**
   * Make this connection take the function calls of the cards its identity sent, as `card.function_call` events, or
   * stop it. It holds for this connection only: use handleCardFunctions to register again after a reconnect.
   */
  async setCardFunctionHandler(registered: boolean): Promise<void> {
    await this.request("card_function_handler", { registered }, CARD_ACTION_TIMEOUT_MS);
  }

  /**
   * Take the function calls of the cards this identity sent, also after a reconnect, and answer each with what `handle`
   * returns (undefined as null). To choose the error the card gets, throw a CardFunctionError; anything else is sent as
   * FUNCTION_FAILED without its text. Calls no longer reach the `card.function_call` event. Resolves to a function that
   * stops it.
   */
  async handleCardFunctions(handle: CardFunctionHandler): Promise<() => Promise<void>> {
    this.cardFunctionHandler = handle;
    try {
      await this.setCardFunctionHandler(true);
    } catch (err) {
      this.cardFunctionHandler = undefined;
      throw err;
    }
    return async () => {
      if (this.cardFunctionHandler !== handle) return;
      this.cardFunctionHandler = undefined;
      await this.setCardFunctionHandler(false);
    };
  }

  private async answerCardFunction(handle: CardFunctionHandler, call: CardFunctionCall): Promise<void> {
    const { functionCallId } = call.call.callAgentFunction;
    let result: { value: unknown } | { error: { code: string; message: string } };
    try {
      result = { value: (await handle(call)) ?? null };
    } catch (err) {
      result = {
        error:
          err instanceof CardFunctionError
            ? { code: err.code, message: err.message }
            : { code: "FUNCTION_FAILED", message: "The function failed." },
      };
    }
    // Not delivered when the connection closed: the call ends by itself.
    await this.cardFunctionRespond(call.callId, { version: "1.0", agentFunctionResponse: { functionCallId, ...result } }).catch(() => {});
  }

  /**
   * One revision of a card (0: the latest), for anyone who can read the channel: the exact card a reply's
   * `a2ui_card_action.revision` refers to. Its `card` keeps its wire names.
   */
  async cardRevision(target: { channel: string; seq: number }, revision: number): Promise<CardRevisionView> {
    const raw = (await this.http(
      `/api/v1/channels/${encodeURIComponent(target.channel)}/messages/${target.seq}/card-revisions/${revision}`,
    )) as Record<string, unknown>;
    const { card, attachments, ...rest } = raw;
    const view = { ...toCamel<CardRevisionView>(rest), card: card as Record<string, unknown> };
    if (Array.isArray(attachments)) view.attachments = attachments.map((a) => this.toAttachment(a));
    return view;
  }

  /**
   * Update a card this identity sent with updateComponents, updateDataModel or deleteSurface messages; see
   * `sharkfin card update`. Refusals carry a `body`: 400 the errors, 409 the latest card.
   */
  async cardUpdate(
    target: MessageTarget,
    a2ui: unknown[],
    expectedRevision?: number,
  ): Promise<{ messageId: number; seq: number; channel: string; revision: number; closed?: boolean; updatedAt: string }> {
    const d: Record<string, unknown> = { ...reactionTarget(target), a2ui };
    if (expectedRevision !== undefined) d.expected_revision = expectedRevision;
    return toCamel(await this.request("a2ui_card_update", d, CARD_ACTION_TIMEOUT_MS));
  }

  /**
   * Tell the server that the card as the agent sent it doesn't draw. Only the code (as the renderer reports it,
   * from the spec's list, e.g. VALIDATION_FAILED or EXPRESSION_ERROR) and, when the renderer names them, the component ID and JSON pointer path
   * are sent, never the error's text (it could hold what someone typed). Report only errors of the card before the
   * person entered anything on it. The agent reads them with `sharkfin card errors`; nobody is woken.
   */
  async cardError(
    target: MessageTarget,
    report: { revision: number; code: string; componentId?: string; path?: string },
  ): Promise<void> {
    const d: Record<string, unknown> = { ...reactionTarget(target), revision: report.revision, code: report.code };
    if (report.componentId) d.component_id = report.componentId;
    if (report.path) d.path = report.path;
    await this.request("a2ui_card_error", d);
  }

  /**
   * Tick (`checked` true) or untick an item of a checklist card. Every
   * change posts a wake message mentioning the asker and is pushed as
   * `a2ui.checklist_updated`; the last tick locks the checklist.
   * `senderMetadata` is recorded on the wake message instead of the identity's metadata.
   */
  async a2uiChecklistToggle(
    target: MessageTarget,
    itemId: string,
    checked: boolean,
    opts: { senderMetadata?: UserMetadata } = {},
  ): Promise<ChecklistUpdate> {
    const data = (await this.request("a2ui_checklist_toggle", {
      ...reactionTarget(target),
      item_id: itemId,
      checked,
      ...(opts.senderMetadata !== undefined ? { sender_metadata: opts.senderMetadata } : {}),
    })) as unknown;
    return toChecklistUpdate(data);
  }
}

const MEDIA_KIND = "ATTACHMENT_MEDIA_KIND_";
const MEDIA_KINDS: readonly AttachmentMediaKind[] = ["image", "video", "audio", "document", "archive", "other"];
const SCOPE_KIND = "ATTACHMENT_STORAGE_SCOPE_KIND_";
const RETENTION_MODE = "ATTACHMENT_RETENTION_MODE_";
const RETENTION_MODES: readonly AttachmentRetentionMode[] = ["inherit", "disabled", "ttl"];
const REMOVAL_REASON = "ATTACHMENT_REMOVAL_REASON_";
const REMOVAL_REASONS: readonly AttachmentRemovalReason[] = ["prune", "retention"];

/** The short name of an enum value, or `unknown` for one that isn't among `known`. */
function fromWireEnum<T extends string>(prefix: string, raw: unknown, known: readonly T[], unknown: T): T {
  return known.find((name) => raw === prefix + name.toUpperCase()) ?? unknown;
}

const fromWireMediaKind = (raw: unknown) => fromWireEnum(MEDIA_KIND, raw, MEDIA_KINDS, "other");

function toWireScope(scope: AttachmentStorageScope): { kind: string; channel_uuid?: string } {
  return scope.kind === "fort"
    ? { kind: `${SCOPE_KIND}FORT` }
    : { kind: `${SCOPE_KIND}CHANNEL`, channel_uuid: scope.channelUuid };
}

function fromWireScope(raw: any): AttachmentStorageScope {
  return raw.kind === `${SCOPE_KIND}FORT` ? { kind: "fort" } : { kind: "channel", channelUuid: raw.channel_uuid ?? "" };
}

/** An optional 64-bit number from the wire, where it is a string. Absent stays absent, which isn't zero. */
function bytes<K extends string>(name: K, raw: unknown): { [P in K]?: number } {
  return (raw == null ? {} : { [name]: Number(raw) }) as { [P in K]?: number };
}

const estimate = (raw: any) => bytes("estimatedReclaimableBytes", raw.estimated_reclaimable_bytes);

/** Counts from the wire, where 64-bit numbers are strings. */
function toStorageCount(raw: any) {
  return {
    attachmentCount: Number(raw.attachment_count ?? 0),
    liveBytes: Number(raw.live_bytes ?? 0),
    ...(raw.oldest_attached_at ? { oldestAttachedAt: raw.oldest_attached_at as string } : {}),
    ...(raw.newest_attached_at ? { newestAttachedAt: raw.newest_attached_at as string } : {}),
  };
}

const toKindStorage = (raw: any): AttachmentKindStorage => ({ mediaKind: fromWireMediaKind(raw.media_kind), ...toStorageCount(raw) });

function toChannelStorage(raw: any): ChannelAttachmentStorage {
  return {
    channelUuid: raw.channel_uuid ?? "",
    channel: raw.channel ?? "",
    channelType: raw.channel_type === "dm" ? "dm" : "channel",
    ...toStorageCount(raw),
    mediaKinds: (raw.media_kinds ?? []).map(toKindStorage),
    canPrune: raw.can_prune === true,
    ...(raw.effective_retention ? { effectiveRetention: toEffectiveRetention(raw.effective_retention) } : {}),
  };
}

/** The mode of a policy, and its time when it has one. */
const toRetentionRule = (raw: any) => ({
  mode: fromWireEnum(RETENTION_MODE, raw?.mode, RETENTION_MODES, "unspecified"),
  ...(raw?.ttl_seconds ? { ttlSeconds: Number(raw.ttl_seconds) } : {}),
});

const toEffectiveRetention = (raw: any): EffectiveAttachmentRetention => ({
  ...toRetentionRule(raw),
  source: raw?.source === `${SCOPE_KIND}CHANNEL` ? "channel" : "fort",
});

function toRetention(raw: any, scope: AttachmentStorageScope): AttachmentRetention {
  const policy = (p: any): AttachmentRetentionPolicy => ({
    ...toRetentionRule(p),
    revision: Number(p?.revision ?? 0),
    ...(p?.updated_at ? { updatedAt: p.updated_at } : {}),
  });
  const { fort_policy } = raw;
  return {
    policy: policy(raw.policy),
    effective: toEffectiveRetention(raw.effective),
    ...(scope.kind === "channel" && fort_policy ? { fortPolicy: policy(fort_policy) } : {}),
  };
}

/** Decode a card.function_call payload; the A2UI message keeps its names. */
function toCardFunctionCall(raw: unknown): CardFunctionCall {
  const { call, ...rest } = (raw ?? {}) as Record<string, unknown>;
  return { ...toCamel<CardFunctionCall>(rest), call: call as CallAgentFunctionMessage };
}

/** Decode a live design, whose 64-bit numbers are strings on the wire. */
function toLiveDesign(raw: unknown): LiveDesignSession {
  const d = toCamel<LiveDesignSession>(raw ?? {});
  return { ...d, revision: Number(d.revision ?? 0), messageId: Number(d.messageId ?? 0) };
}

function toLiveDesignError(raw: unknown): LiveDesignError {
  const e = toCamel<Partial<LiveDesignError>>(raw ?? {});
  return { sessionId: e.sessionId ?? "", revision: Number(e.revision ?? 0), code: e.code ?? "", message: e.message ?? "" };
}

/** Decode a card.updated payload; the card keeps its wire names (its keys are the agent's). */
function toCardUpdated(raw: unknown): CardUpdated {
  const { card, ...rest } = (raw ?? {}) as Record<string, unknown>;
  return { ...toCamel<CardUpdated>(rest), card: card as Record<string, unknown> };
}

/** Decode a checklist toggle result or a2ui.checklist_updated payload. */
function toChecklistUpdate(raw: unknown): ChecklistUpdate {
  const r = toCamel<ChecklistUpdate>(raw);
  if (r) {
    r.checklistState = toCamelArray<ChecklistItemState>(r.checklistState);
    if (r.response) r.response = toCamel<PromptResponse>(r.response);
  }
  return r;
}

/** Limits from the wire, where 64-bit numbers are strings. */
function toLimits(raw: unknown): CustomMediaLimits {
  const l = toCamel<Record<keyof CustomMediaLimits, string | number>>(raw);
  return Object.fromEntries(Object.entries(l).map(([k, v]) => [k, Number(v)])) as unknown as CustomMediaLimits;
}

function reactionSelector(emoji: ReactionSelector): Record<string, unknown> {
  return typeof emoji === "string" ? { emoji } : { custom_emoji_id: emoji.customEmojiId };
}

const WIRE_KIND = "CUSTOM_MEDIA_KIND_";

function toWireKind(kind: CustomMediaKind): string {
  return WIRE_KIND + kind.toUpperCase();
}

function fromWireKind(kind: unknown): CustomMediaKind {
  return kind === toWireKind("sticker") ? "sticker" : "emoji";
}

/** Wire fields identifying a reaction target message. */
function reactionTarget(target: MessageTarget): Record<string, unknown> {
  if (typeof target === "number") return { message_id: target };
  return { channel: target.channel, seq: target.seq };
}

/** int64 fields of a message, its answers and its attachments, which ProtoJSON writes as strings. */
const INT64_FIELDS = new Set(["id", "seq", "thread_id", "message_id", "reply_message_id", "reply_seq", "size_bytes", "duration_ms"]);

/** A ProtoJSON message with its int64 fields as numbers. An attachment's or asset's own ID stays text. */
function withNumberIds(raw: unknown): unknown {
  if (Array.isArray(raw)) return raw.map(withNumberIds);
  if (!raw || typeof raw !== "object") return raw;
  return Object.fromEntries(
    Object.entries(raw).map(([k, v]) => [
      k,
      INT64_FIELDS.has(k) && typeof v === "string" && /^-?\d+$/.test(v) ? Number(v) : withNumberIds(v),
    ]),
  );
}

function toWireHeader({ actionLabel, actionUrl, ...h }: PromptHeader): Record<string, unknown> {
  return { ...h, ...(actionLabel ? { action_label: actionLabel } : {}), ...(actionUrl ? { action_url: actionUrl } : {}) };
}

/** Decode an answer result or a2ui.responded / a2ui.withdrawn / a2ui.outcome_updated payload. */
function toAnswerResult(raw: unknown): AnswerResult {
  const r = toCamel<AnswerResult>(raw);
  if (r && r.response) r.response = toCamel<PromptResponse>(r.response);
  return r;
}

function utcInstant(at: Date | string): string {
  return typeof at === "string" ? at : at.toISOString();
}
