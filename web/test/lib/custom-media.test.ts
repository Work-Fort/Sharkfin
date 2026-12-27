// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import { SharkfinError, type CustomMediaAsset, type CustomMediaRef } from '@workfort/sharkfin-client';
import {
  customMediaMessage,
  markEmojis,
  pickedFromSpans,
  sameCustomContent,
  shiftPicked,
  spansToSend,
  splitEmojis,
  suggestedName,
  unmarkEmojis,
  withCustomAsset,
} from '../../src/lib/custom-media';

const ref = (over: Partial<CustomMediaRef> = {}): CustomMediaRef => ({
  id: 'cm_1', kind: 'emoji', name: 'party', altText: 'Party', mediaUrl: '/m', animated: false,
  width: 64, height: 64, retired: false, redacted: false, ...over,
});
const span = (start: number, end: number, fallbackName = 'party', assetId = 'cm_1') => ({ start, end, assetId, fallbackName });

describe('marks in a body', () => {
  it('counts code points, so an emoji of two UTF-16 units before a span does not shift it', () => {
    const body = '🎉🎉 :party: done';
    const spans = [span(3, 10)];
    const marked = markEmojis(body, spans);
    expect(splitEmojis(marked)).toEqual(['🎉🎉 ', 0, ' done']);
    expect(unmarkEmojis(marked, spans)).toBe(body);
  });

  it('leaves a typed name without a span alone', () => {
    expect(markEmojis(':party: :party:', undefined)).toBe(':party: :party:');
    expect(splitEmojis(markEmojis(':party: :party:', [span(8, 15)]))).toEqual([':party: ', 0]);
  });

  it('takes out marks a sender wrote, and skips spans that do not fit', () => {
    const forged = '\uFDD00\uFDD1 :party:';
    expect(splitEmojis(markEmojis(forged, [span(4, 11)]))).toEqual(['0 ', 0]);
    expect(markEmojis('hi', [span(0, 9)])).toBe('hi');
    expect(splitEmojis(markEmojis(':party:', [span(0, 7), span(3, 7)]))).toEqual([0]);
  });
});

describe('picked emojis in the message box', () => {
  const at = (start: number, name = ':party:') => ({ start, end: start + name.length, assetId: 'cm_1' });

  it('moves with edits before it and stays with edits after it', () => {
    expect(shiftPicked([at(3)], 'hi :party:', 'oh hi :party:')).toEqual([at(6)]);
    expect(shiftPicked([at(3)], 'hi :party:', 'hi :party: now')).toEqual([at(3)]);
    expect(shiftPicked([at(3)], 'hi :party:', ':party:')).toEqual([at(0)]);
  });

  it('is only text once it was changed or taken out', () => {
    expect(shiftPicked([at(0)], ':party:', ':parties:')).toEqual([]);
    expect(shiftPicked([at(0)], ':party:', '')).toEqual([]);
  });

  it('survives a colon typed right before or after it', () => {
    expect(shiftPicked([at(0)], ':party:', '::party:')).toEqual([at(1)]);
    expect(shiftPicked([at(0)], ':party:', ':party::')).toEqual([at(0)]);
  });

  it('is sent in code points of the trimmed text, and comes back from them', () => {
    const value = '  🎉 :party: ';
    const spans = spansToSend(value, [at(5)]);
    expect(spans).toEqual([{ start: 2, end: 9, assetId: 'cm_1' }]);
    expect(pickedFromSpans(value.trim(), spans)).toEqual([at(3)]);
  });
});

describe('live changes', () => {
  const asset = (over: Partial<CustomMediaAsset> = {}): CustomMediaAsset => ({
    id: 'cm_1', kind: 'emoji', name: 'fiesta', altText: 'Fiesta', mediaUrl: '/m', animated: false, width: 64, height: 64,
    bytes: 9, retired: false, createdAt: '2026-01-01T00:00:00Z', ...over,
  });
  const group = { emoji: ':party:', count: 1, users: ['a'], customEmojiId: 'cm_1', customEmoji: ref() };

  it('renames in bodies, stickers and reactions, and keeps other messages as they are', () => {
    const other = { customEmojis: [ref({ id: 'cm_2' })] };
    const list = [{ customEmojis: [ref()] }, { sticker: ref() }, { reactions: [group] }, other];
    const next = withCustomAsset(list as Array<(typeof list)[0] & { reactions?: (typeof group)[] }>, asset());
    expect(next[0]!.customEmojis![0]!.name).toBe('fiesta');
    expect((next[1] as { sticker: CustomMediaRef }).sticker.name).toBe('fiesta');
    expect(next[2]!.reactions![0]!.emoji).toBe(':fiesta:');
    expect(next[3]).toBe(other);
    expect(withCustomAsset([other], asset())).toEqual([other]);
  });

  it('takes the address away from a retired one', () => {
    const [m] = withCustomAsset([{ customEmojis: [ref()] }], asset({ retired: true, mediaUrl: undefined }));
    expect(m!.customEmojis![0]).toMatchObject({ retired: true });
    expect(m!.customEmojis![0]!.mediaUrl).toBeUndefined();
  });

  it('tells a changed picture from the same one', () => {
    expect(sameCustomContent({ customEmojis: [ref()] }, { customEmojis: [ref()] })).toBe(true);
    expect(sameCustomContent({ customEmojis: [ref()] }, { customEmojis: [ref({ retired: true })] })).toBe(false);
    expect(sameCustomContent({}, { sticker: ref() })).toBe(false);
  });
});

it('words refusals, and leaves other errors to the caller', () => {
  const refusal = new SharkfinError('x', 409, undefined, { code: 'CUSTOM_MEDIA_ERROR_CODE_NAME_TAKEN', message: 'x' });
  expect(customMediaMessage(refusal)).toBe('Another emoji or sticker has this name.');
  expect(customMediaMessage(new Error('offline'))).toBeUndefined();
});

it('makes a name of a file name', () => {
  expect(suggestedName('Party Parrot (2).webp')).toBe('party_parrot_2');
});
