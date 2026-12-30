// SPDX-License-Identifier: Apache-2.0
import {
  customMediaErrorCode,
  type CustomEmojiSpan,
  type CustomMediaAsset,
  type CustomMediaErrorCode,
  type CustomMediaRef,
  type ReactionGroup,
  type SendOptions,
} from '@workfort/sharkfin-client';

/** The part of an asset that is drawn, from the catalog, a message or a reaction. */
export type CustomPicture = Pick<CustomMediaRef, 'name' | 'altText' | 'mediaUrl' | 'stillUrl' | 'width' | 'height'> & {
  redacted?: boolean;
};

/** The custom media of a message to send. */
export type CustomSend = Pick<SendOptions, 'customEmojiSpans' | 'stickerId'>;

/** The custom media fields of a message, without the unset ones. */
export function customContent(m: CustomFields): CustomFields {
  return {
    ...(m.customEmojiSpans?.length ? { customEmojiSpans: m.customEmojiSpans } : {}),
    ...(m.customEmojis?.length ? { customEmojis: m.customEmojis } : {}),
    ...(m.sticker ? { sticker: m.sticker } : {}),
  };
}

export interface CustomFields {
  customEmojiSpans?: CustomEmojiSpan[];
  customEmojis?: CustomMediaRef[];
  sticker?: CustomMediaRef;
}

const NAME = /^[a-z0-9_-]{2,32}$/;
/** Whether the server takes this as the name of an asset. */
export const isCustomMediaName = (name: string): boolean => NAME.test(name);

/** A name to start from, made of a file's name. */
export function suggestedName(filename: string): string {
  return filename
    .replace(/\.[^.]*$/, '')
    .toLowerCase()
    .replace(/[^a-z0-9_-]+/g, '_')
    .replace(/^_+|_+$/g, '')
    .slice(0, 32);
}

// --- Emojis in a message body ---

/*
 * Before the Markdown of a body is parsed, each custom emoji becomes a mark: its number between two Unicode
 * noncharacters. Those never mean anything in text, and marks a sender put in the body are taken out first.
 */
const OPEN = '\uFDD0';
const CLOSE = '\uFDD1';
const NONCHARACTERS = /[\uFDD0\uFDD1]/g;
const MARK = /\uFDD0(\d+)\uFDD1/g;

/** The body with each custom emoji replaced by a mark; without spans, the body itself. */
export function markEmojis(body: string, spans?: readonly CustomEmojiSpan[]): string {
  if (!spans?.length) return body;
  // The server counts code points, not UTF-16 units.
  const points = Array.from(body);
  const text = (from: number, to: number) => points.slice(from, to).join('').replace(NONCHARACTERS, '');
  let out = '';
  let at = 0;
  spans.forEach((span, i) => {
    if (span.start < at || span.end <= span.start || span.end > points.length) return;
    out += `${text(at, span.start)}${OPEN}${i}${CLOSE}`;
    at = span.end;
  });
  return out + text(at, points.length);
}

/** Whether two lists of spans mark the same emojis in the same places. */
export const sameEmojiSpans = (a: readonly CustomEmojiSpan[], b: readonly CustomEmojiSpan[]): boolean =>
  a.length === b.length &&
  a.every((s, i) => {
    const t = b[i]!;
    return s.start === t.start && s.end === t.end && s.assetId === t.assetId && s.fallbackName === t.fallbackName;
  });

/** What an emoji is written as where no picture can be. */
export const emojiText = (span: Pick<CustomEmojiSpan, 'fallbackName'>): string => `:${span.fallbackName || 'emoji'}:`;

/** Marked text with the names back, for code, link addresses and plain strings. */
export function unmarkEmojis(text: string, spans?: readonly CustomEmojiSpan[]): string {
  return spans?.length ? text.replace(MARK, (_, i) => (spans[Number(i)] ? emojiText(spans[Number(i)]!) : '')) : text;
}

/** Marked text as runs of text and the numbers of the emojis between them. */
export function splitEmojis(text: string): Array<string | number> {
  if (!text.includes(OPEN)) return [text];
  // Every second part is the number the mark captured.
  return text
    .split(MARK)
    .map((part, i) => (i % 2 ? Number(part) : part))
    .filter((part) => part !== '');
}

// --- Emojis in the message box ---

/** A picked emoji in the message box, in UTF-16 units as the textarea counts. */
export interface PickedEmoji {
  start: number;
  end: number;
  assetId: string;
}

/** Moves the picked emojis along when `[start, end)` is replaced. One whose text is touched is no emoji any more. */
export function shiftEdit(picked: readonly PickedEmoji[], start: number, end: number, inserted: number): PickedEmoji[] {
  const by = inserted - (end - start);
  return picked.flatMap((p) => {
    if (p.end <= start) return [p];
    return p.start >= end ? [{ ...p, start: p.start + by, end: p.end + by }] : [];
  });
}

/** shiftEdit for an edit known only by the text before and after it. */
export function shiftPicked(picked: readonly PickedEmoji[], before: string, after: string): PickedEmoji[] {
  if (picked.length === 0 || before === after) return [...picked];
  const most = Math.min(before.length, after.length);
  const same = (limit: number, at: (text: string, i: number) => string | undefined) => {
    let n = 0;
    while (n < limit && at(before, n) === at(after, n)) n++;
    return n;
  };
  const fromStart = (text: string, i: number) => text[i];
  const fromEnd = (text: string, i: number) => text[text.length - 1 - i];
  const shift = (head: number, tail: number) =>
    shiftEdit(picked, head, before.length - tail, after.length - tail - head);
  // A colon typed before `:name:` could as well be one typed after its first: take what keeps more emojis.
  const head = same(most, fromStart);
  const early = shift(head, same(most - head, fromEnd));
  const tail = same(most, fromEnd);
  const late = shift(same(most - tail, fromStart), tail);
  return late.length > early.length ? late : early;
}

/** The picked emojis of the text as it is sent: trimmed, counted in code points. */
export function spansToSend(value: string, picked: readonly PickedEmoji[]): NonNullable<CustomSend['customEmojiSpans']> {
  const lead = value.length - value.trimStart().length;
  const count = (to: number) => Array.from(value.slice(lead, to)).length;
  return [...picked]
    .sort((a, b) => a.start - b.start)
    .map((p) => ({ start: count(p.start), end: count(p.end), assetId: p.assetId }));
}

/** The inverse of spansToSend, for text put back in the message box. */
export function pickedFromSpans(body: string, spans: CustomSend['customEmojiSpans']): PickedEmoji[] {
  if (!spans?.length) return [];
  const points = Array.from(body);
  const units = (to: number) => points.slice(0, to).join('').length;
  return spans.map((s) => ({ start: units(s.start), end: units(s.end), assetId: s.assetId }));
}

// --- Live changes ---

function changedRef(ref: CustomMediaRef, asset: CustomMediaAsset): CustomMediaRef {
  const { bytes: _bytes, createdAt: _createdAt, scope: _scope, teamId: _teamId, mediaUrl, stillUrl, ...rest } = asset;
  return { ...rest, ...(mediaUrl ? { mediaUrl } : {}), ...(stillUrl ? { stillUrl } : {}), redacted: ref.redacted };
}

/** Messages with a renamed or retired asset brought up to date; the others keep their identity. */
export function withCustomAsset<T extends CustomFields & { reactions?: ReactionGroup[] }>(
  messages: T[],
  asset: CustomMediaAsset,
): T[] {
  let changed = false;
  const next = messages.map((m) => {
    const inBody = m.customEmojis?.some((r) => r.id === asset.id);
    const isSticker = m.sticker?.id === asset.id;
    const inReactions = m.reactions?.some((g) => g.customEmojiId === asset.id);
    if (!inBody && !isSticker && !inReactions) return m;
    changed = true;
    return {
      ...m,
      ...(inBody ? { customEmojis: m.customEmojis!.map((r) => (r.id === asset.id ? changedRef(r, asset) : r)) } : {}),
      ...(isSticker ? { sticker: changedRef(m.sticker!, asset) } : {}),
      ...(inReactions
        ? {
            reactions: m.reactions!.map((g) =>
              g.customEmojiId === asset.id && g.customEmoji
                ? { ...g, emoji: `:${asset.name}:`, customEmoji: changedRef(g.customEmoji, asset) }
                : g,
            ),
          }
        : {}),
    };
  });
  return changed ? next : messages;
}

function sameRef(a?: CustomMediaRef, b?: CustomMediaRef): boolean {
  if (!a || !b) return a === b;
  return (
    a.id === b.id && a.name === b.name && a.altText === b.altText && a.mediaUrl === b.mediaUrl &&
    a.stillUrl === b.stillUrl && a.retired === b.retired && a.redacted === b.redacted
  );
}

/** Whether two versions of a message show the same custom media. */
export function sameCustomContent(a: CustomFields, b: CustomFields): boolean {
  const sa = a.customEmojiSpans ?? [];
  const sb = b.customEmojiSpans ?? [];
  const ra = a.customEmojis ?? [];
  const rb = b.customEmojis ?? [];
  return (
    sameRef(a.sticker, b.sticker) &&
    sa.length === sb.length && sa.every((s, i) => s.start === sb[i]!.start && s.end === sb[i]!.end && s.assetId === sb[i]!.assetId) &&
    ra.length === rb.length && ra.every((r, i) => sameRef(r, rb[i]))
  );
}

/** Whether two groups are of the same reaction and show the same picture. */
export const sameCustomReaction = (a: ReactionGroup, b: ReactionGroup): boolean =>
  a.customEmojiId === b.customEmojiId && sameRef(a.customEmoji, b.customEmoji);

// --- Refusals ---

const MESSAGES: Partial<Record<CustomMediaErrorCode, string>> = {
  INVALID_METADATA: 'Use a name of 2 to 32 lowercase letters, digits, _ or -, and a description of up to 200 characters on one line.',
  INVALID_MEDIA: "This file isn't a WebP picture that can be used.",
  FILE_TOO_LARGE: 'This file is too large.',
  DIMENSIONS_EXCEEDED: 'This picture has too many pixels on a side.',
  ANIMATION_LIMIT_EXCEEDED: 'This animation has too many frames or pixels.',
  QUOTA_EXCEEDED: 'There is no room for more. Retire one you no longer need, or raise the limit.',
  NAME_TAKEN: 'Another emoji or sticker has this name.',
  NOT_FOUND: 'This one no longer exists.',
  ASSET_RETIRED: 'This one was retired and can no longer be used.',
  INVALID_SPAN: "Custom emojis can't be in code or links. Take them out and send again.",
  INVALID_STICKER_FALLBACK: 'This sticker was just renamed. Choose it again.',
  INVALID_LIMITS: 'One of the limits is missing or out of range.',
  PERMISSION_DENIED: "You don't have permission to do this.",
};

/** What to tell the user about a refusal, or undefined when the error isn't one of custom media. */
export function customMediaMessage(err: unknown): string | undefined {
  const code = customMediaErrorCode(err);
  return code && (MESSAGES[code] ?? 'The server refused this.');
}
