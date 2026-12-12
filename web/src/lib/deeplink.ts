// SPDX-License-Identifier: Apache-2.0

export interface DeepLinkTarget {
  channel?: string;
  messageId?: number;
}

export interface DeepLinkDetail {
  rawRoute?: string;
  serviceRoute?: string;
  path?: string;
  search?: string;
  hash?: string;
  channel?: string;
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
    if (!channel) {
      const channelPathMatch = /(?:^|\/)channels\/([^/]+)/.exec(url.pathname);
      if (channelPathMatch) {
        channel = cleanChannel(decodeURIComponent(channelPathMatch[1]));
      }
    }
    if (!channel) {
      const chatPathMatch = /(?:^|\/)chat\/([^/?#]+)/.exec(url.pathname);
      if (chatPathMatch) {
        channel = cleanChannel(decodeURIComponent(chatPathMatch[1]));
      }
    }
    const messageId =
      parseMessageId(url.searchParams.get('message_id') ?? url.searchParams.get('messageId')) ??
      parseHashMessageId(url.hash);

    if (!channel && messageId == null) return null;
    return {
      ...(channel ? { channel } : {}),
      ...(messageId != null ? { messageId } : {}),
    };
  } catch {
    return null;
  }
}

function mergeTarget(base: DeepLinkTarget, extra: DeepLinkTarget | null): DeepLinkTarget {
  if (!extra) return base;
  return {
    channel: base.channel ?? extra.channel,
    messageId: base.messageId ?? extra.messageId,
  };
}

export function parseDeepLink(input?: string | DeepLinkDetail | null): DeepLinkTarget | null {
  if (!input) return null;
  if (typeof input === 'string') {
    return parseRouteString(input);
  }

  let target: DeepLinkTarget = {
    channel: cleanChannel(input.channel),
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
  if (input.hash && target.messageId == null) {
    const hashMsgId = parseHashMessageId(input.hash);
    if (hashMsgId != null) {
      target.messageId = hashMsgId;
    }
  }

  if (!target.channel && target.messageId == null) return null;
  return {
    ...(target.channel ? { channel: target.channel } : {}),
    ...(target.messageId != null ? { messageId: target.messageId } : {}),
  };
}

function normalizePermalinkBasePath(pathname?: string): string {
  let basePath = pathname || '/';
  if (basePath.startsWith('/channels/')) {
    basePath = '/';
  }
  basePath = basePath.replace(/\/chat\/[^/?#]+$/, '/chat');
  return basePath;
}

/** Builds a canonical relative URL preserving Scope's /forts/<fort>/chat mount when present. */
export function buildCanonicalHistoryUrl(
  target: DeepLinkTarget,
  loc?: Pick<Location, 'pathname'>,
): string | null {
  if (!target.channel && target.messageId == null) return null;
  const locationObj = loc ?? (typeof window !== 'undefined' ? window.location : undefined);
  const basePath = normalizePermalinkBasePath(locationObj?.pathname);
  const params = new URLSearchParams();
  if (target.channel) {
    params.set('channel', target.channel);
  }
  if (target.messageId != null) {
    params.set('message_id', String(target.messageId));
  }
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
      parsed.searchParams.has('message_id') ||
      parsed.searchParams.has('messageId');
    const hasChannelPath =
      /(?:^|\/)channels\/[^/]+/.test(parsed.pathname) ||
      /^(?:\/forts\/[^/]+)?\/chat(?:\/[^/?#]+)?\/?$/.test(parsed.pathname);
    const hasMsgHash = /^#(?:msg-|message-)\d+$/i.test(parsed.hash);

    if (!hasParam && !hasChannelPath && !hasMsgHash) return null;
    return parseRouteString(`${parsed.pathname}${parsed.search}${parsed.hash}`);
  } catch {
    return null;
  }
}

/** Formats a canonical in-chat message reference (`#channel#id`). */
export function formatMessageReference(channel: string, messageId: number): string {
  return `#${channel}#${messageId}`;
}

/** Formats a reply insert snippet (`@author #channel#id`) for the composer. */
export function formatReplyReference(from: string, channel: string, messageId: number): string {
  const ref = formatMessageReference(channel, messageId);
  const author = from.trim().replace(/^@+/, '');
  return author ? `@${author} ${ref}` : ref;
}

/**
 * Converts a standalone same-origin or relative Sharkfin/Scope message permalink
 * into its compact `#channel#id` (or `#channel`) form for pasting into chat.
 */
export function formatPastedPermalink(
  pasted: string,
  loc?: Pick<Location, 'origin' | 'pathname'>,
): string | null {
  const trimmed = pasted.trim();
  if (!trimmed || /\s/.test(trimmed)) return null;
  const target = parseInAppPermalink(trimmed, loc);
  if (!target?.channel) return null;
  if (target.messageId != null) {
    return formatMessageReference(target.channel, target.messageId);
  }
  return `#${target.channel}`;
}

/** Builds a shareable permalink for a message using the current host/path context. */
export function buildMessagePermalink(
  channel: string,
  messageId: number,
  loc?: Pick<Location, 'origin' | 'pathname'>,
): string {
  const locationObj = loc ?? (typeof window !== 'undefined' ? window.location : undefined);
  const origin = locationObj?.origin && locationObj.origin !== 'null' ? locationObj.origin : '';
  const basePath = normalizePermalinkBasePath(locationObj?.pathname);
  const params = new URLSearchParams({
    channel,
    message_id: String(messageId),
  });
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
