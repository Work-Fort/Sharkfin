// SPDX-License-Identifier: Apache-2.0
import type { Channel, User } from '@workfort/sharkfin-client';

export interface AutocompleteTrigger {
  kind: '@' | '#';
  query: string;
  start: number;
  end: number;
}

export type MessageSegment =
  | { type: 'text'; value: string }
  | { type: 'mention'; value: string }
  | { type: 'channel'; value: string; navigable: boolean }
  | { type: 'message-ref'; channel: string; messageId: number; label: string; navigable: boolean };

const TOKEN_CHAR_RE = /^[a-zA-Z0-9_-]$/;
const DELIM_CHAR_RE = /^[\s(\[{"']$/;
const MAX_SUGGESTIONS = 10;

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

/** Filters and ranks channels for #channel autocomplete (prefix matches first, joined first). */
export function filterChannels(channels: Channel[], query: string): Channel[] {
  const q = query.trim().toLowerCase();
  const matches = q
    ? channels.filter((c) => c.name.toLowerCase().includes(q))
    : [...channels];

  matches.sort((a, b) => {
    const aName = a.name.toLowerCase();
    const bName = b.name.toLowerCase();
    if (q) {
      const aPrefix = aName.startsWith(q) ? 0 : 1;
      const bPrefix = bName.startsWith(q) ? 0 : 1;
      if (aPrefix !== bPrefix) return aPrefix - bPrefix;
    }
    if (a.member !== b.member) return a.member ? -1 : 1;
    return aName.localeCompare(bName);
  });

  return matches.slice(0, MAX_SUGGESTIONS);
}

/** Splits a message body into plain text, @mention, and #channel segments. */
export function parseMessageSegments(
  body: string,
  knownUsers?: ReadonlySet<string>,
  knownChannels?: ReadonlySet<string>,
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
      if (knownChannels && knownChannels.size > 0 && !knownChannels.has(name)) {
        continue;
      }
      const navigable = knownChannels ? knownChannels.has(name) : false;
      pushText(body.slice(lastIndex, idx));
      if (msgRefRaw) {
        const messageId = Number(msgRefRaw);
        if (Number.isSafeInteger(messageId) && messageId > 0) {
          segments.push({
            type: 'message-ref',
            channel: name,
            messageId,
            label: match[0],
            navigable,
          });
          lastIndex = idx + match[0].length;
          continue;
        }
      }
      segments.push({
        type: 'channel',
        value: name,
        navigable,
      });
      lastIndex = idx + match[0].length;
    }
  }

  pushText(body.slice(lastIndex));
  return segments.length > 0 ? segments : [{ type: 'text', value: body }];
}
