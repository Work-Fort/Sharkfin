// SPDX-License-Identifier: Apache-2.0
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  DEFAULT_SIDEBAR_WIDTH,
  MAX_SIDEBAR_WIDTH,
  MIN_SIDEBAR_WIDTH,
  SIDEBAR_WIDTH_KEY,
  clampSidebarWidth,
  loadSidebarWidth,
  saveSidebarWidth,
  watchSidebarWidth,
} from '../../src/lib/sidebar-width';
import { fakePreferences } from '../helpers';

describe('sidebar width persistence', () => {
  beforeEach(() => {
    const store = new Map<string, string>();
    vi.stubGlobal('localStorage', {
      getItem: (k: string) => store.get(k) ?? null,
      setItem: (k: string, v: string) => {
        store.set(k, String(v));
      },
      removeItem: (k: string) => {
        store.delete(k);
      },
      clear: () => {
        store.clear();
      },
    });
  });

  afterEach(() => {
    delete window.__WORKFORT_PREFERENCES__;
    vi.unstubAllGlobals();
  });

  it('ranges from 180 to 480 px, like the sidebar in Scope', () => {
    expect([MIN_SIDEBAR_WIDTH, DEFAULT_SIDEBAR_WIDTH, MAX_SIDEBAR_WIDTH]).toEqual([180, 240, 480]);
  });

  it('clamps values within configured bounds', () => {
    expect(clampSidebarWidth(Number.NaN)).toBe(DEFAULT_SIDEBAR_WIDTH);
    expect(clampSidebarWidth(80)).toBe(MIN_SIDEBAR_WIDTH);
    expect(clampSidebarWidth(700)).toBe(MAX_SIDEBAR_WIDTH);
    expect(clampSidebarWidth(295.6)).toBe(296);
  });

  it('loads default when missing or invalid and persists clamped width', () => {
    expect(loadSidebarWidth()).toBe(DEFAULT_SIDEBAR_WIDTH);

    localStorage.setItem(SIDEBAR_WIDTH_KEY, 'not-a-number');
    expect(loadSidebarWidth()).toBe(DEFAULT_SIDEBAR_WIDTH);

    saveSidebarWidth(340);
    expect(localStorage.getItem(SIDEBAR_WIDTH_KEY)).toBe('340');
    expect(loadSidebarWidth()).toBe(340);

    localStorage.setItem(SIDEBAR_WIDTH_KEY, '900');
    expect(loadSidebarWidth()).toBe(MAX_SIDEBAR_WIDTH);
  });

  it('reads and writes the "sharkfin" preferences when the host has them', () => {
    const prefs = fakePreferences({ sidebarWidth: 300 });
    window.__WORKFORT_PREFERENCES__ = prefs.bridge;
    localStorage.setItem(SIDEBAR_WIDTH_KEY, '200');
    expect(loadSidebarWidth()).toBe(300);

    saveSidebarWidth(900);
    expect(prefs.patches).toEqual([['sharkfin', { sidebarWidth: 480 }, { immediate: true }]]);
    expect(loadSidebarWidth()).toBe(480);
  });

  it('falls back to localStorage while the preferences have no valid width', () => {
    localStorage.setItem(SIDEBAR_WIDTH_KEY, '320');
    window.__WORKFORT_PREFERENCES__ = fakePreferences({}).bridge;
    expect(loadSidebarWidth()).toBe(320);
    window.__WORKFORT_PREFERENCES__ = fakePreferences({ sidebarWidth: 'wide' }).bridge;
    expect(loadSidebarWidth()).toBe(320);
  });

  it('survives preferences that throw or reject', () => {
    localStorage.setItem(SIDEBAR_WIDTH_KEY, '320');
    const fail = () => {
      throw new Error('broken');
    };
    window.__WORKFORT_PREFERENCES__ = { get: fail, patch: fail, subscribe: fail } as never;
    expect(loadSidebarWidth()).toBe(320);
    expect(() => saveSidebarWidth(260)).not.toThrow();
    expect(loadSidebarWidth()).toBe(260);
    expect(() => watchSidebarWidth(() => {})()).not.toThrow();
  });

  it('reports a width changed in another session until released', () => {
    const prefs = fakePreferences({});
    window.__WORKFORT_PREFERENCES__ = prefs.bridge;
    const seen: number[] = [];
    const release = watchSidebarWidth((px) => seen.push(px));
    prefs.set({ sidebarWidth: 410 });
    prefs.set({ sound: false });
    release();
    prefs.set({ sidebarWidth: 200 });
    expect(seen).toEqual([410]);
  });
});
