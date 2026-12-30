// SPDX-License-Identifier: Apache-2.0

/**
 * A deep-link target. `seq` is the per-channel message number (canonical);
 * `messageId` is the legacy global message id, kept for old links. When both
 * are present consumers prefer `seq`.
 */
export interface DeepLinkTarget {
  channel?: string;
  seq?: number;
  messageId?: number;
}

/** Message identity used to build references: per-channel `seq`, falling back to global `id`. */
export interface MessageRefSource {
  seq?: number;
  id?: number;
}

export interface DeepLinkDetail {
  rawRoute?: string;
  serviceRoute?: string;
  path?: string;
  search?: string;
  hash?: string;
  channel?: string;
  seq?: number | string;
  messageId?: number | string;
  message_id?: number | string;
}

function cleanChannel(value: unknown): string | undefined {
  if (typeof value !== 'string') return undefined;
  const trimmed = value.replace(/^#/, '').trim();
  return trimmed.length > 0 ? trimmed : undefined;
}

function parseMessageId(value: unknown): number | undefined {
  if (typeof value === 'number') {
    return Number.isSafeInteger(value) && value > 0 ? value : undefined;
  }
  if (typeof value === 'string') {
    const trimmed = value.trim();
    if (!/^\d+$/.test(trimmed)) return undefined;
    const parsed = Number(trimmed);
    return Number.isSafeInteger(parsed) && parsed > 0 ? parsed : undefined;
  }
  return undefined;
}

function parseHashMessageId(hash: unknown): number | undefined {
  if (typeof hash !== 'string') return undefined;
  const match = /^#(?:msg-|message-)?(\d+)$/i.exec(hash.trim());
  return match ? parseMessageId(match[1]) : undefined;
}

function parseRouteString(route: string): DeepLinkTarget | null {
  const trimmed = route.trim();
  if (!trimmed) return null;
  try {
    const normalized = trimmed.startsWith('?') ? `/${trimmed}` : trimmed;
    const url = new URL(normalized, 'http://sharkfin.local');
    let channel = cleanChannel(url.searchParams.get('channel'));
    let seq = parseMessageId(url.searchParams.get('seq'));
    // /c/<channel>/<seq> (also under Scope's /forts/<fort>/chat mount).
    const seqPathMatch = SEQ_PATH_RE.exec(url.pathname);
    if (seqPathMatch) {
      channel ??= cleanChannel(safeDecode(seqPathMatch[1]));
      seq ??= parseMessageId(seqPathMatch[2]);
    }
    if (!channel) {
      const channelPathMatch = /(?:^|\/)channels\/([^/]+)/.exec(url.pathname);
      if (channelPathMatch) {
        channel = cleanChannel(decodeURIComponent(channelPathMatch[1]));
      }
    }
    if (!channel && !isStatsPath(url.pathname) && !isStoragePath(url.pathname) && !isDecisionsPath(url.pathname)) {
      const chatPathMatch = /(?:^|\/)chat\/([^/?#]+)/.exec(url.pathname);
      if (chatPathMatch) {
        channel = cleanChannel(decodeURIComponent(chatPathMatch[1]));
      }
    }
    const messageId =
      parseMessageId(url.searchParams.get('message_id') ?? url.searchParams.get('messageId')) ??
      parseHashMessageId(url.hash);

    return compactTarget({ channel, seq, messageId });
  } catch {
    return null;
  }
}

/** The Stats page's path, `/stats` or `/forts/<fort>/chat/stats`. A channel named "stats" is `/c/stats`. */
export function isStatsPath(pathname: string): boolean {
  return /^(?:(?:\/forts\/[^/]+)?\/chat)?\/stats\/?$/.test(pathname);
}

/** The Storage page's path, `/chat/storage` or `/forts/<fort>/chat/storage`. A channel named "storage" is `/c/storage`. */
export function isStoragePath(pathname: string): boolean {
  return /^(?:\/forts\/[^/]+)?\/chat\/storage\/?$/.test(pathname);
}

/** The path of Decisions, `/chat/decisions` or `/forts/<fort>/chat/decisions`. A channel named "decisions" is `/c/decisions`. */
export function isDecisionsPath(pathname: string): boolean {
  return /^(?:\/forts\/[^/]+)?\/chat\/decisions\/?$/.test(pathname);
}

function safeDecode(value: string): string {
  try {
    return decodeURIComponent(value);
  } catch {
    return value;
  }
}

/** `/c/<channel>[/<seq>]` at the end of a path, optionally under `/forts/<fort>/chat` or `/ui`. */
const SEQ_PATH_RE = /(?:^|\/)c\/([^/?#]+)(?:\/(\d+))?\/?$/;

function hasMessageRef(target: DeepLinkTarget): boolean {
  return target.seq != null || target.messageId != null;
}

function compactTarget(target: DeepLinkTarget): DeepLinkTarget | null {
  if (!target.channel && !hasMessageRef(target)) return null;
  return {
    ...(target.channel ? { channel: target.channel } : {}),
    ...(target.seq != null ? { seq: target.seq } : {}),
    ...(target.messageId != null ? { messageId: target.messageId } : {}),
  };
}

function mergeTarget(base: DeepLinkTarget, extra: DeepLinkTarget | null): DeepLinkTarget {
  if (!extra) return base;
  // The message reference (seq and/or legacy id) is taken as a unit from the
  // first source that has one, so two sources cannot mix into a bogus target.
  const ref = hasMessageRef(base) ? base : extra;
  return {
    channel: base.channel ?? extra.channel,
    seq: ref.seq,
    messageId: ref.messageId,
  };
}

export function parseDeepLink(input?: string | DeepLinkDetail | null): DeepLinkTarget | null {
  if (!input) return null;
  if (typeof input === 'string') {
    return parseRouteString(input);
  }

  let target: DeepLinkTarget = {
    channel: cleanChannel(input.channel),
    seq: parseMessageId(input.seq),
    messageId: parseMessageId(input.messageId ?? input.message_id),
  };

  if (input.search) {
    target = mergeTarget(target, parseRouteString(input.search));
  }
  if (input.serviceRoute) {
    target = mergeTarget(target, parseRouteString(input.serviceRoute));
  }
  if (input.path) {
    target = mergeTarget(target, parseRouteString(`${input.path}${input.search ?? ''}`));
  }
  if (input.rawRoute) {
    target = mergeTarget(target, parseRouteString(input.rawRoute));
  }
  if (input.hash && !hasMessageRef(target)) {
    const hashMsgId = parseHashMessageId(input.hash);
    if (hashMsgId != null) {
      target.messageId = hashMsgId;
    }
  }

  return compactTarget(target);
}

function normalizePermalinkBasePath(pathname?: string): string {
  let basePath = pathname || '/';
  if (basePath.startsWith('/channels/') || basePath === '/stats' || basePath === '/stats/' || /^\/chat\/(?:storage|decisions)\/?$/.test(basePath)) {
    basePath = '/';
  }
  basePath = basePath.replace(/\/chat\/c\/[^/?#]+(?:\/\d+)?\/?$/, '/chat');
  basePath = basePath.replace(/\/chat\/[^/?#]+$/, '/chat');
  if (/^\/c\/[^/?#]+(?:\/\d+)?\/?$/.test(basePath)) {
    basePath = '/';
  }
  return basePath;
}

function setMessageRefParams(params: URLSearchParams, target: DeepLinkTarget): void {
  if (target.seq != null) {
    params.set('seq', String(target.seq));
  } else if (target.messageId != null) {
    params.set('message_id', String(target.messageId));
  }
}

/** Resolves the number used in a `#channel#N` reference: seq when known, else the global id. */
function referenceNumber(message: MessageRefSource): number | undefined {
  if (message.seq != null && message.seq > 0) return message.seq;
  if (message.id != null && message.id > 0) return message.id;
  return undefined;
}

/** Builds a canonical relative URL preserving Scope's /forts/<fort>/chat mount when present. */
export function buildCanonicalHistoryUrl(
  target: DeepLinkTarget,
  loc?: Pick<Location, 'pathname'>,
): string | null {
  if (!target.channel && !hasMessageRef(target)) return null;
  const locationObj = loc ?? (typeof window !== 'undefined' ? window.location : undefined);
  const basePath = normalizePermalinkBasePath(locationObj?.pathname);
  const params = new URLSearchParams();
  if (target.channel) {
    params.set('channel', target.channel);
  }
  setMessageRefParams(params, target);
  return `${basePath}?${params.toString()}`;
}

/**
 * Parses a link href into a DeepLinkTarget when it points to an in-app
 * Sharkfin/Scope permalink (relative Sharkfin/Scope route or same-origin URL).
 */
export function parseInAppPermalink(
  href: string,
  loc?: Pick<Location, 'origin' | 'pathname'>,
): DeepLinkTarget | null {
  const trimmed = href.trim();
  if (!trimmed || trimmed.startsWith('//') || trimmed.includes('\\')) return null;

  const isExplicitRelative =
    trimmed.startsWith('?') ||
    trimmed.startsWith('/') ||
    /^#(?:msg-|message-)\d+$/i.test(trimmed);

  try {
    let parsed: URL;
    if (isExplicitRelative) {
      const basePath = loc?.pathname || '/';
      parsed = new URL(trimmed, `http://sharkfin.local${basePath.startsWith('/') ? basePath : `/${basePath}`}`);
    } else {
      parsed = new URL(trimmed);
      if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') return null;
      const origin = loc?.origin ?? (typeof window !== 'undefined' ? window.location.origin : '');
      if (!origin || origin === 'null' || parsed.origin !== origin) return null;
    }

    const hasParam =
      parsed.searchParams.has('channel') ||
      parsed.searchParams.has('seq') ||
      parsed.searchParams.has('message_id') ||
      parsed.searchParams.has('messageId');
    const hasChannelPath =
      /(?:^|\/)channels\/[^/]+/.test(parsed.pathname) ||
      /^(?:\/forts\/[^/]+\/chat)?\/c\/[^/?#]+(?:\/\d+)?\/?$/.test(parsed.pathname) ||
      /^(?:\/forts\/[^/]+)?\/chat(?:\/[^/?#]+)?\/?$/.test(parsed.pathname);
    const hasMsgHash = /^#(?:msg-|message-)\d+$/i.test(parsed.hash);

    if (!hasParam && !hasChannelPath && !hasMsgHash) return null;
    return parseRouteString(`${parsed.pathname}${parsed.search}${parsed.hash}`);
  } catch {
    return null;
  }
}

/**
 * Formats a canonical in-chat message reference (`#channel#seq`). Falls back to
 * the global id when the server did not supply a seq (older servers).
 */
export function formatMessageReference(channel: string, message: MessageRefSource): string {
  const n = referenceNumber(message);
  return n != null ? `#${channel}#${n}` : `#${channel}`;
}

/** Most reply_to targets a message may carry (matches the server). */
const MAX_REPLY_TO = 10;
/** A user, mention group or project handle name (the @mention charset). */
const REPLY_TO_TARGET_RE = /^[A-Za-z0-9_-]{1,64}$/;

function normalizeReplyToTargets(raw: unknown): string[] {
  if (!Array.isArray(raw)) return [];
  const out: string[] = [];
  const seen = new Set<string>();
  for (const entry of raw) {
    if (typeof entry !== 'string') continue;
    const target = entry.trim().replace(/^@/, '');
    if (!REPLY_TO_TARGET_RE.test(target)) continue;
    const key = target.toLowerCase();
    if (seen.has(key)) continue;
    seen.add(key);
    out.push(target);
    if (out.length === MAX_REPLY_TO) break;
  }
  return out;
}

/**
 * Reads the valid `reply_to` targets of message metadata (a JSON string or the
 * decoded object): who replies should mention instead of the sender. Strips a
 * leading `@`, drops invalid names and case-insensitive duplicates.
 */
export function parseReplyTo(metadata?: string | Record<string, unknown> | null): string[] {
  if (!metadata) return [];
  let obj: unknown = metadata;
  if (typeof metadata === 'string') {
    try {
      obj = JSON.parse(metadata);
    } catch {
      return [];
    }
  }
  if (!obj || typeof obj !== 'object' || Array.isArray(obj)) return [];
  return normalizeReplyToTargets((obj as Record<string, unknown>).reply_to);
}

/** Replies are routed to someone other than the sender alone, so a sender-only reply is worth offering too. */
export function repliesGoElsewhere(replyTo: string[], from: string): boolean {
  return replyTo.length > 0 && !(replyTo.length === 1 && replyTo[0].toLowerCase() === from.toLowerCase());
}

/**
 * Formats a reply insert snippet (`@author #channel#seq`) for the composer.
 * With valid `replyTo` targets it mentions them instead (`@t1 @t2 #channel#seq`).
 */
export function formatReplyReference(
  from: string,
  channel: string,
  message: MessageRefSource,
  replyTo?: string[],
): string {
  const ref = formatMessageReference(channel, message);
  const targets = normalizeReplyToTargets(replyTo);
  if (targets.length > 0) return `${targets.map((t) => `@${t}`).join(' ')} ${ref}`;
  const author = from.trim().replace(/^@+/, '');
  return author ? `@${author} ${ref}` : ref;
}

/**
 * Converts a standalone same-origin or relative Sharkfin/Scope message permalink
 * into its compact `#channel#seq` (or `#channel`) form for pasting into chat.
 * Legacy `message_id` permalinks carry a global id, which is not a valid
 * `#channel#N` reference, so they are left as links.
 */
export function formatPastedPermalink(
  pasted: string,
  loc?: Pick<Location, 'origin' | 'pathname'>,
): string | null {
  const trimmed = pasted.trim();
  if (!trimmed || /\s/.test(trimmed)) return null;
  const target = parseInAppPermalink(trimmed, loc);
  if (!target?.channel) return null;
  if (target.seq != null) {
    return formatMessageReference(target.channel, { seq: target.seq });
  }
  if (target.messageId != null) return null;
  return `#${target.channel}`;
}

/**
 * Builds a shareable permalink for a message using the current host/path
 * context: `?channel=<ch>&seq=<seq>`, or `?channel=<ch>&message_id=<id>` when
 * the message has no seq (older servers).
 */
export function buildMessagePermalink(
  channel: string,
  message: MessageRefSource,
  loc?: Pick<Location, 'origin' | 'pathname'>,
): string {
  const locationObj = loc ?? (typeof window !== 'undefined' ? window.location : undefined);
  const origin = locationObj?.origin && locationObj.origin !== 'null' ? locationObj.origin : '';
  const basePath = normalizePermalinkBasePath(locationObj?.pathname);
  const params = new URLSearchParams({ channel });
  const seq = message.seq != null && message.seq > 0 ? message.seq : undefined;
  setMessageRefParams(params, { seq, messageId: seq == null ? message.id : undefined });
  return `${origin}${basePath}?${params.toString()}`;
}

/** Builds an SSO login redirect URL preserving the current path, search, and hash. */
export function buildLoginUrl(loc?: Pick<Location, 'pathname' | 'search' | 'hash'>): string {
  const locationObj = loc ?? (typeof window !== 'undefined' ? window.location : undefined);
  const raw = locationObj
    ? `${locationObj.pathname || '/'}${locationObj.search || ''}${locationObj.hash || ''}`
    : '/';
  const safe = raw.startsWith('/') && !raw.startsWith('//') && !raw.includes('\\') ? raw : '/';
  return `/auth/login?return_to=${encodeURIComponent(safe)}`;
}

/** Scope's chat mount (`/forts/<fort>/chat`) when the path is under it, else null. */
export function scopeChatBasePath(pathname?: string): string | null {
  const match = /^(\/forts\/[^/]+\/chat)(?:\/|$)/.exec(pathname ?? '');
  return match ? match[1] : null;
}

/** One-shot message params: under Scope they never stay in the page URL (`?channel=` does). */
const MESSAGE_LINK_PARAMS = ['seq', 'message_id', 'messageId'];

/**
 * The page URL under Scope's chat mount without its one-shot message link (`&seq=`,
 * `&message_id=`, a `/c/<channel>/<seq>` path or a `#msg-<id>` hash), or null when the page is not
 * under Scope or carries none. `?channel=` stays (a `/c/<channel>/<seq>` path becomes it), so a
 * reload reopens the conversation, but a reload must never jump back to an old message
 * (#scope#924, #sharkfin#1686); the message lives on in Chat's history state instead.
 */
export function scopeCleanUrl(loc: Pick<Location, 'pathname' | 'search' | 'hash'>): string | null {
  const base = scopeChatBasePath(loc.pathname);
  if (!base) return null;
  let changed = false;
  let pathname = loc.pathname;
  const params = new URLSearchParams(loc.search);
  const rest = pathname.slice(base.length);
  if (rest && rest !== '/') {
    const pathTarget = parseRouteString(pathname);
    if (pathTarget) {
      pathname = base;
      changed = true;
      if (pathTarget.channel && !params.has('channel')) params.set('channel', pathTarget.channel);
    }
  }
  for (const key of MESSAGE_LINK_PARAMS) {
    if (params.has(key)) {
      params.delete(key);
      changed = true;
    }
  }
  let hash = loc.hash;
  if (hash && parseHashMessageId(hash) != null) {
    hash = '';
    changed = true;
  }
  if (!changed) return null;
  const search = params.toString();
  return `${pathname}${search ? `?${search}` : ''}${hash}`;
}
