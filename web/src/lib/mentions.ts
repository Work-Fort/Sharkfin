// SPDX-License-Identifier: Apache-2.0
import type { Channel, Handle, User } from '@workfort/sharkfin-client';
import { channelLabel, channelMatches } from './channel-tree';

export type MentionPresenceStatus = 'online' | 'away' | 'offline';

export type MentionCandidate =
  | { kind: 'handle'; value: string; label: string; handle: Handle; online: boolean; status: MentionPresenceStatus }
  | { kind: 'user'; value: string; label: string; user: User; online: boolean; status: MentionPresenceStatus }
  | { kind: 'broadcast'; value: string; label: string; description: string };

export interface AutocompleteTrigger {
  kind: '@' | '#';
  query: string;
  start: number;
  end: number;
}

export type MessageSegment =
  | { type: 'text'; value: string }
  | { type: 'mention'; value: string }
  /** `canonical` is set when `value` is a former name (alias) of a renamed channel. */
  | { type: 'channel'; value: string; navigable: boolean; canonical?: string }
  /** `#channel#N` / `#channel/N`: N is the per-channel message seq. */
  | { type: 'message-ref'; channel: string; seq: number; label: string; navigable: boolean; canonical?: string };

const TOKEN_CHAR_RE = /^[a-zA-Z0-9_-]$/;
const DELIM_CHAR_RE = /^[\s(\[{"']$/;
const MAX_SUGGESTIONS = 10;
const MENTION_CONT_RE = /^[A-Za-z0-9_/@-]$/;
const ASCII_ALNUM_RE = /^[A-Za-z0-9]$/;

/**
 * Whether an @token ending at `endIdx` is a whole mention rather than part of a longer path,
 * such as a scoped package (`@scope/pkg`, `@scope/pkg@1.0.0`) or a domain (`@example.com`).
 * Trailing punctuation like `,` `:` `)` `'s` or a sentence-ending `.` still ends a mention.
 * Mirrors `isMentionEnd` in `pkg/daemon/mentions.go`.
 */
export function isMentionEnd(body: string, endIdx: number): boolean {
  if (endIdx >= body.length) return true;
  const c = body[endIdx];
  if (MENTION_CONT_RE.test(c)) return false;
  if (c === '.' && endIdx + 1 < body.length && ASCII_ALNUM_RE.test(body[endIdx + 1])) return false;
  return true;
}

/** Whether `body` mentions `@username` as a whole token (not inside an address or scoped package path). */
export function bodyMentionsUser(body: string, username: string): boolean {
  if (!body || !username) return false;
  const needle = `@${username}`;
  let idx = body.indexOf(needle);
  while (idx !== -1) {
    const leadingOk = idx === 0 || DELIM_CHAR_RE.test(body[idx - 1]);
    if (leadingOk && isMentionEnd(body, idx + needle.length)) return true;
    idx = body.indexOf(needle, idx + 1);
  }
  return false;
}

/**
 * Whether the sender supplied the mention list (`mentions_explicit` on the wire).
 * Body text that looks like a mention must then not count as one.
 */
export function hasExplicitMentions(msg: object): boolean {
  return (msg as { mentionsExplicit?: boolean }).mentionsExplicit === true;
}

export const BROADCAST_MENTIONS: ReadonlySet<string> = new Set(['all']);

/**
 * Detects an active @user or #channel trigger immediately before the caret.
 * Requires the trigger character to be at position 0 or preceded by whitespace/opening punctuation.
 */
export function detectTrigger(text: string, caret: number): AutocompleteTrigger | null {
  const pos = Math.max(0, Math.min(caret, text.length));
  let i = pos;
  while (i > 0 && TOKEN_CHAR_RE.test(text[i - 1])) {
    i--;
  }
  if (i === 0) return null;
  const triggerChar = text[i - 1];
  if (triggerChar !== '@' && triggerChar !== '#') return null;

  const start = i - 1;
  if (start > 0 && !DELIM_CHAR_RE.test(text[start - 1])) {
    return null;
  }

  return {
    kind: triggerChar,
    query: text.slice(i, pos),
    start,
    end: pos,
  };
}

/**
 * Replaces the active trigger span with the chosen identifier and ensures a trailing space.
 */
export function applyCompletion(
  text: string,
  trigger: AutocompleteTrigger,
  value: string,
): { text: string; caret: number } {
  const before = text.slice(0, trigger.start);
  const after = text.slice(trigger.end);
  const inserted = `${trigger.kind}${value}`;
  if (after.startsWith(' ')) {
    const next = `${before}${inserted}${after}`;
    return { text: next, caret: before.length + inserted.length + 1 };
  }
  const next = `${before}${inserted} ${after}`;
  return { text: next, caret: before.length + inserted.length + 1 };
}

/** Filters and ranks users for @mention autocomplete (prefix matches first, online first). */
export function filterUsers(users: User[], query: string): User[] {
  const q = query.trim().toLowerCase();
  const matches = q
    ? users.filter((u) => u.username.toLowerCase().includes(q))
    : [...users];

  matches.sort((a, b) => {
    const aName = a.username.toLowerCase();
    const bName = b.username.toLowerCase();
    if (q) {
      const aPrefix = aName.startsWith(q) ? 0 : 1;
      const bPrefix = bName.startsWith(q) ? 0 : 1;
      if (aPrefix !== bPrefix) return aPrefix - bPrefix;
    }
    if (a.online !== b.online) return a.online ? -1 : 1;
    return aName.localeCompare(bName);
  });

  return matches.slice(0, MAX_SUGGESTIONS);
}

function userStatus(u: User): MentionPresenceStatus {
  if (!u.online) return 'offline';
  return u.state === 'idle' ? 'away' : 'online';
}

function isHumanUser(u: User): boolean {
  return !u.type || u.type === 'user';
}

/**
 * Filters, deduplicates, and ranks @-mention candidates (role handles, users, and @all).
 * - Deduplicates handle/username collisions (real usernames win, matching server resolution).
 * - Leaves out users the policy hides (`autocompleteHidden`); their handles stay. Once nothing else
 *   matches what is typed, it offers them after all: whoever types `@sharkfin-l` wants `@sharkfin-lead`.
 * - Merges live user presence into handle holder status dots.
 * - On bare `@`: prioritizes the active channel's handle (if any), then online humans,
 *   then held online handles, then online agents, so many project handles never drown out humans.
 * - On non-empty queries: ranks exact matches -> prefix matches (online/held first, handles ahead
 *   of agents) -> substring matches, and always caps the list at `limit` (default 10).
 */
export function filterMentionCandidates(opts: {
  users: User[];
  handles: Handle[];
  query: string;
  activeChannel?: string;
  isDM?: boolean;
  limit?: number;
}): MentionCandidate[] {
  const limit = opts.limit ?? MAX_SUGGESTIONS;
  const q = opts.query.trim().toLowerCase();
  const activeChannelNorm = opts.activeChannel?.trim().toLowerCase() ?? '';

  const userByLower = new Map<string, User>();
  for (const u of opts.users) {
    userByLower.set(u.username.toLowerCase(), u);
  }

  type Ranked = {
    candidate: Exclude<MentionCandidate, { kind: 'broadcast' }>;
    tier: number;
    subTier: number;
    nameLower: string;
  };

  let ranked: Ranked[] = [];
  const hidden: Ranked[] = [];
  const seen = new Set<string>();

  // Collect users first so real usernames win any slug collision.
  for (const user of opts.users) {
    const nameLower = user.username.toLowerCase();
    if (seen.has(nameLower)) continue;
    if (q && !nameLower.includes(q)) continue;
    seen.add(nameLower);

    const status = userStatus(user);
    const online = user.online;
    const human = isHumanUser(user);

    let tier: number;
    let subTier: number;
    if (q === '') {
      // Bare '@': online humans (1) -> online agents (3) -> offline humans (4) -> offline agents (7).
      tier = online ? (human ? 1 : 3) : (human ? 4 : 7);
      subTier = status === 'online' ? 0 : status === 'away' ? 1 : 2;
    } else {
      const matchKind = nameLower === q ? 0 : nameLower.startsWith(q) ? 1 : 2;
      tier = matchKind;
      // Within a match tier: online humans/handles before online agents before offline.
      subTier = online ? (human ? 1 : 2) : (human ? 4 : 5);
    }

    // Even when hidden, the name stays in userByLower (handle presence) and seen (slug collisions).
    (user.autocompleteHidden ? hidden : ranked).push({
      candidate: { kind: 'user', value: user.username, label: user.username, user, online, status },
      tier,
      subTier,
      nameLower,
    });
  }

  for (const handle of opts.handles) {
    if (handle.mode !== 'exclusive') continue;
    const slugLower = handle.slug.toLowerCase();
    if (seen.has(slugLower)) continue;
    if (q && !slugLower.includes(q)) continue;
    seen.add(slugLower);

    const holderUser = handle.holder ? userByLower.get(handle.holder.toLowerCase()) : undefined;
    let status: MentionPresenceStatus = 'offline';
    let online = false;
    if (handle.holder) {
      if (holderUser?.online && holderUser.state === 'idle') {
        status = 'away';
        online = true;
      } else if (handle.holderOnline || holderUser?.online) {
        status = 'online';
        online = true;
      }
    }

    let tier: number;
    let subTier: number;
    if (q === '') {
      // Bare '@': active channel's handle at top (0), held online handles (2), held offline (5), unheld (6).
      if (activeChannelNorm && slugLower === activeChannelNorm) {
        tier = 0;
        subTier = online ? 0 : handle.holder ? 1 : 2;
      } else if (online) {
        tier = 2;
        subTier = status === 'online' ? 0 : 1;
      } else {
        tier = handle.holder ? 5 : 6;
        subTier = 0;
      }
    } else {
      const matchKind = slugLower === q ? 0 : slugLower.startsWith(q) ? 1 : 2;
      tier = matchKind;
      // Prefix-matching handles rank at the top of online (0) or held-offline (3) / unheld (4).
      subTier = online ? 0 : handle.holder ? 3 : 4;
    }

    ranked.push({
      candidate: { kind: 'handle', value: handle.slug, label: handle.slug, handle, online, status },
      tier,
      subTier,
      nameLower: slugLower,
    });
  }

  // Broadcast mention groups (such as @workfort-team from Hive) notify every member.
  const groups: { candidate: MentionCandidate; tier: number; nameLower: string }[] = [];
  for (const handle of opts.handles) {
    if (handle.mode !== 'broadcast') continue;
    const slugLower = handle.slug.toLowerCase();
    if (seen.has(slugLower)) continue;
    if (q && !slugLower.includes(q)) continue;
    seen.add(slugLower);
    const n = handle.members?.length ?? 0;
    groups.push({
      candidate: {
        kind: 'broadcast',
        value: handle.slug,
        label: handle.slug,
        description: `Notify ${n} ${n === 1 ? 'member' : 'members'}`,
      },
      // Bare '@': after everyone else; typed: by match kind, behind people and handles that match as well.
      tier: q === '' ? 8 : slugLower === q ? 0 : slugLower.startsWith(q) ? 1 : 2,
      nameLower: slugLower,
    });
  }

  const offerAll = !opts.isDM && (q === '' || 'all'.startsWith(q));
  if (q && ranked.length === 0 && groups.length === 0 && !offerAll) ranked = hidden;

  ranked.sort(
    (a, b) => a.tier - b.tier || a.subTier - b.subTier || a.nameLower.localeCompare(b.nameLower),
  );

  const merged: { candidate: MentionCandidate; tier: number; subTier: number; nameLower: string }[] = [
    ...ranked,
    ...groups.map((g) => ({ ...g, subTier: 6 })),
  ];
  merged.sort(
    (a, b) => a.tier - b.tier || a.subTier - b.subTier || a.nameLower.localeCompare(b.nameLower),
  );
  const items: MentionCandidate[] = merged.map((r) => r.candidate);
  if (offerAll) {
    const allItem: MentionCandidate = {
      kind: 'broadcast',
      value: 'all',
      label: 'all',
      description: 'Notify everyone in channel',
    };
    if (q === 'all') {
      return [allItem, ...items].slice(0, limit);
    }
    return [...items.slice(0, Math.max(0, limit - 1)), allItem];
  }
  return items.slice(0, limit);
}

/** Filters and ranks channels for #channel autocomplete (prefix matches first, joined first). */
export function filterChannels(channels: Channel[], query: string): Channel[] {
  const q = query.trim().toLowerCase();
  const matches = q
    ? channels.filter((c) => channelMatches(c, q))
    : [...channels];

  matches.sort((a, b) => {
    const aName = a.name.toLowerCase();
    const bName = b.name.toLowerCase();
    if (q) {
      const aPrefix = aName.startsWith(q) || channelLabel(a).toLowerCase().startsWith(q) ? 0 : 1;
      const bPrefix = bName.startsWith(q) || channelLabel(b).toLowerCase().startsWith(q) ? 0 : 1;
      if (aPrefix !== bPrefix) return aPrefix - bPrefix;
    }
    if (a.member !== b.member) return a.member ? -1 : 1;
    return aName.localeCompare(bName);
  });

  return matches.slice(0, MAX_SUGGESTIONS);
}

/**
 * Maps each channel alias (a former name, lowercase) to its live channel name, so historical
 * `#old-name` / `#old-name#seq` links and `/c/<old-name>/<seq>` URLs keep resolving after a
 * rename. A live channel name always wins over an alias of the same name.
 */
export function buildChannelAliasMap(channels: readonly Channel[]): Map<string, string> {
  const live = new Set(channels.map((c) => c.name.toLowerCase()));
  const map = new Map<string, string>();
  for (const ch of channels) {
    for (const alias of ch.aliases ?? []) {
      const key = alias.toLowerCase();
      if (!live.has(key)) map.set(key, ch.name);
    }
  }
  return map;
}

/** The live channel an alias (former name) resolves to, case-insensitively, or undefined. */
export function resolveChannelAlias(
  aliases: ReadonlyMap<string, string> | undefined,
  name: string,
): string | undefined {
  return aliases?.get(name.toLowerCase());
}

/** Splits a message body into plain text, @mention, and #channel segments. */
export function parseMessageSegments(
  body: string,
  knownUsers?: ReadonlySet<string>,
  knownChannels?: ReadonlySet<string>,
  channelAliases?: ReadonlyMap<string, string>,
): MessageSegment[] {
  if (!body) return [{ type: 'text', value: '' }];

  const segments: MessageSegment[] = [];
  const pushText = (chunk: string) => {
    if (!chunk) return;
    const last = segments[segments.length - 1];
    if (last && last.type === 'text') {
      last.value += chunk;
    } else {
      segments.push({ type: 'text', value: chunk });
    }
  };

  const re = /(?:@([a-zA-Z0-9_-]+)|#([a-zA-Z0-9_-]+)(?:(?:#|\/)([1-9]\d*))?)/g;
  let lastIndex = 0;
  let match: RegExpExecArray | null;

  while ((match = re.exec(body)) !== null) {
    const idx = match.index;
    const validBoundary = idx === 0 || DELIM_CHAR_RE.test(body[idx - 1]);
    if (!validBoundary) continue;

    if (match[1] != null) {
      if (!isMentionEnd(body, idx + match[0].length)) continue;
      const name = match[1];
      const isBroadcast = BROADCAST_MENTIONS.has(name.toLowerCase());
      if (!isBroadcast && knownUsers && knownUsers.size > 0 && !knownUsers.has(name)) {
        continue;
      }
      pushText(body.slice(lastIndex, idx));
      segments.push({ type: 'mention', value: name });
      lastIndex = idx + match[0].length;
    } else {
      const name = match[2]!;
      const msgRefRaw = match[3];
      const isLive = Boolean(knownChannels?.has(name));
      const canonical = isLive ? undefined : resolveChannelAlias(channelAliases, name);
      if (knownChannels && knownChannels.size > 0 && !isLive && !canonical) {
        continue;
      }
      const navigable = isLive || Boolean(canonical);
      const alias = canonical ? { canonical } : {};
      pushText(body.slice(lastIndex, idx));
      if (msgRefRaw) {
        const seq = Number(msgRefRaw);
        if (Number.isSafeInteger(seq) && seq > 0) {
          segments.push({
            type: 'message-ref',
            channel: name,
            seq,
            label: match[0],
            navigable,
            ...alias,
          });
          lastIndex = idx + match[0].length;
          continue;
        }
      }
      segments.push({
        type: 'channel',
        value: name,
        navigable,
        ...alias,
      });
      lastIndex = idx + match[0].length;
    }
  }

  pushText(body.slice(lastIndex));
  return segments.length > 0 ? segments : [{ type: 'text', value: body }];
}

/** Whether two parses of a message render the same. */
export function sameSegments(a: MessageSegment[], b: MessageSegment[]): boolean {
  return JSON.stringify(a) === JSON.stringify(b);
}
