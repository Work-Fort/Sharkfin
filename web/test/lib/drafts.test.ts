// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest';
import { loadDraft, saveDraft, clearDraft, resetDrafts, restoreDraft } from '../../src/lib/drafts';
import { MAX_BYTES, jsonBytes } from '../../src/lib/preferences';
import { fakePreferences } from '../helpers';

describe('drafts store helper', () => {
  beforeEach(() => {
    resetDrafts();
  });

  it('saves, loads, and clears per-channel drafts', () => {
    expect(loadDraft('general')).toBe('');
    saveDraft('general', 'draft one');
    saveDraft('sharkfin', 'draft two');
    expect(loadDraft('general')).toBe('draft one');
    expect(loadDraft('sharkfin')).toBe('draft two');

    clearDraft('general');
    expect(loadDraft('general')).toBe('');
    expect(loadDraft('sharkfin')).toBe('draft two');
  });

  it('deletes entry when saved empty string', () => {
    saveDraft('general', 'hello');
    expect(loadDraft('general')).toBe('hello');
    saveDraft('general', '');
    expect(loadDraft('general')).toBe('');
  });

  it('puts unsent text back ahead of anything typed since', () => {
    restoreDraft('general', 'unsent');
    expect(loadDraft('general')).toBe('unsent');
    saveDraft('general', 'typed since');
    restoreDraft('general', 'unsent');
    expect(loadDraft('general')).toBe('unsent\ntyped since');
  });
});

describe("drafts in the user's preferences", () => {
  let prefs: ReturnType<typeof fakePreferences>;
  const saved = () => (prefs.value().drafts ?? {}) as Record<string, { text: string; at: number }>;
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] });
    resetDrafts();
    prefs = fakePreferences({ sound: false });
    window.__WORKFORT_PREFERENCES__ = prefs.bridge;
  });
  afterEach(() => {
    resetDrafts();
    delete window.__WORKFORT_PREFERENCES__;
    vi.useRealTimers();
  });
  const later = () => vi.advanceTimersByTime(1000);

  it('are there after a reload, and gone once sent', async () => {
    saveDraft('general', 'hello');
    vi.resetModules();
    const next = await import('../../src/lib/drafts');
    expect(next.loadDraft('general')).toBe('hello');
    next.clearDraft('general');
    expect(saved()).toEqual({});
    expect(loadDraft('general')).toBe('');
    expect(prefs.value().sound).toBe(false);
  });

  it('change one by one, so that two devices do not undo each other', () => {
    saveDraft('general', 'here');
    prefs.set({ drafts: { ops: { text: 'from the phone', at: 1 } } });
    saveDraft('general', 'here too');
    expect(loadDraft('ops')).toBe('from the phone');
    prefs.set({ drafts: { general: { text: 'changed on the phone', at: Date.now() + 1 } } });
    expect(loadDraft('general')).toBe('changed on the phone');
  });

  it('keep the newest ones within their share, the rest until the page is closed', () => {
    for (let i = 0; i < 10; i++) {
      later();
      saveDraft(`c${i}`, `${i}`.repeat(1000));
    }
    expect(jsonBytes(saved())).toBeLessThanOrEqual(MAX_BYTES.drafts);
    expect(Object.keys(saved())).toEqual(['c5', 'c6', 'c7', 'c8', 'c9']);
    for (let i = 0; i < 10; i++) expect(loadDraft(`c${i}`)).toBe(`${i}`.repeat(1000));
  });

  it('are at most 50', () => {
    for (let i = 0; i < 60; i++) {
      later();
      saveDraft(`c${i}`, 'x');
    }
    expect(Object.keys(saved())).toHaveLength(50);
    expect(saved().c9).toBeUndefined();
    expect(loadDraft('c9')).toBe('x');
  });

  it('keep a text that is too long in the page, and no older version of it anywhere', () => {
    saveDraft('general', 'short');
    saveDraft('ops', 'other');
    const long = 'é'.repeat(MAX_BYTES.drafts / 2);
    saveDraft('general', long);
    expect(Object.keys(saved())).toEqual(['ops']);
    expect(loadDraft('general')).toBe(long);
    later();
    saveDraft('general', 'short again');
    expect(saved().general!.text).toBe('short again');
    clearDraft('general');
    expect(loadDraft('general')).toBe('');
  });

  it('stay in the page when the host refuses them', () => {
    prefs.set({ other: 'x'.repeat(16 * 1024 - 100) });
    saveDraft('general', 'y'.repeat(200));
    expect(saved()).toEqual({});
    expect(loadDraft('general')).toBe('y'.repeat(200));
  });

  it('ignore what is no draft', () => {
    prefs.set({ drafts: { a: 'text', b: { text: 5, at: 1 }, c: { text: 'x' }, d: 7 } });
    for (const c of ['a', 'b', 'c', 'd']) expect(loadDraft(c)).toBe('');
  });
});
