// SPDX-License-Identifier: Apache-2.0
import type { Handle } from '@workfort/sharkfin-client';
import { parseMarkdown } from './markdown';
import { BROADCAST_MENTIONS, parseMessageSegments } from './mentions';

/** Rows of a card shown before "N more". */
export const CARD_ROWS = 3;

/**
 * The address when it is https or a path on the Fort, otherwise null. The server refuses others too. Browsers drop tabs
 * and newlines from an address and read "\" as "/", so neither may be in it.
 */
export function safeCardUrl(value: unknown): string | null {
  // eslint-disable-next-line no-control-regex
  if (typeof value !== 'string' || /[\s\\\u0000-\u001f\u007f]/.test(value)) return null;
  if (value.startsWith('/')) return value.startsWith('//') ? null : value;
  try {
    const u = new URL(value);
    return /^https:\/\//i.test(value) && u.protocol === 'https:' && u.host && !u.username && !u.password ? value : null;
  } catch {
    return null;
  }
}

/** The names that a parsed text mentions; code mentions nobody. */
function namesIn(node: unknown, out: string[] = []): string[] {
  if (Array.isArray(node)) node.forEach((n) => namesIn(n, out));
  else if (node && typeof node === 'object') {
    const n = node as { type?: string; value?: unknown };
    if (n.type === 'text' && typeof n.value === 'string') {
      for (const seg of parseMessageSegments(n.value)) {
        if (seg.type === 'mention' && !BROADCAST_MENTIONS.has(seg.value.toLowerCase())) out.push(seg.value);
      }
    } else Object.values(n).forEach((v) => namesIn(v, out));
  }
  return out;
}

/**
 * Whom a message with a card calls without naming them in the card's Markdown. History has the holder of a mentioned
 * handle and the members of a mentioned group, so those go by the name that the message's body uses for them.
 */
export function cardPings(
  mentions: readonly string[] | undefined,
  markdown: string | undefined,
  body: string,
  handles?: ReadonlyMap<string, Handle>,
): string[] {
  if (!mentions?.length) return [];
  const calls = (name: string, who: string) => {
    const handle = handles?.get(name);
    return name === who || handle?.holder === who || Boolean(handle?.members?.includes(who));
  };
  const inCard = markdown ? namesIn(parseMarkdown(markdown)) : [];
  const inBody = namesIn(parseMarkdown(body));
  const out = new Set<string>();
  for (const who of mentions) {
    if (inCard.some((name) => calls(name, who))) continue;
    out.add(inBody.includes(who) ? who : (inBody.find((name) => calls(name, who)) ?? who));
  }
  return [...out];
}

/**
 * How high `el` is down to the end of its line number `max`, or null when it has no more lines than that. Cutting there
 * cuts no line and no word. What has no lines, such as a diagram, counts by its height.
 */
export function heightOfLines(el: HTMLElement, max: number): number | null {
  const range = document.createRange();
  if (typeof range.getClientRects !== 'function') return null;
  const top = el.getBoundingClientRect().top;
  const lines: { top: number; bottom: number }[] = [];
  const walker = document.createTreeWalker(el, NodeFilter.SHOW_TEXT);
  for (let node = walker.nextNode(); node; node = walker.nextNode()) {
    range.selectNodeContents(node);
    for (const r of range.getClientRects()) {
      if (r.width === 0 || r.height === 0) continue;
      const middle = (r.top + r.bottom) / 2;
      const line = lines.find((l) => middle > l.top && middle < l.bottom);
      if (!line) {
        if (lines.length === max) return Math.ceil(lines[max - 1]!.bottom - top) + 2;
        lines.push({ top: r.top, bottom: r.bottom });
      } else line.bottom = Math.max(line.bottom, r.bottom);
    }
  }
  const limit = 2 * max * (parseFloat(getComputedStyle(el).lineHeight) || 20);
  return el.getBoundingClientRect().height > limit ? Math.ceil(limit) : null;
}
