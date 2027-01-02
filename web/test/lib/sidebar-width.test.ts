// SPDX-License-Identifier: Apache-2.0
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import {
  DEFAULT_SIDEBAR_WIDTH,
  MAX_SIDEBAR_WIDTH,
  MIN_SIDEBAR_WIDTH,
  clampSidebarWidth,
  loadSidebarWidth,
  saveSidebarWidth,
  watchSidebarWidth,
} from '../../src/lib/sidebar-width';
import { resetPagePreferences } from '../../src/lib/preferences';
import { fakePreferences } from '../helpers';

describe('sidebar width persistence', () => {
  beforeEach(resetPagePreferences);

  afterEach(() => {
    delete window.__WORKFORT_PREFERENCES__;
  });

  it('ranges from 180 to 480 px, like the sidebar in Scope', () => {
    expect([MIN_SIDEBAR_WIDTH, DEFAULT_SIDEBAR_WIDTH, MAX_SIDEBAR_WIDTH]).toEqual([180, 264, 480]);
  });

  it('clamps values within configured bounds', () => {
    expect(clampSidebarWidth(Number.NaN)).toBe(DEFAULT_SIDEBAR_WIDTH);
    expect(clampSidebarWidth(80)).toBe(MIN_SIDEBAR_WIDTH);
    expect(clampSidebarWidth(700)).toBe(MAX_SIDEBAR_WIDTH);
    expect(clampSidebarWidth(295.6)).toBe(296);
  });

  it('is the default until saved, clamped, and then lasts as long as the page without a host', () => {
    expect(loadSidebarWidth()).toBe(DEFAULT_SIDEBAR_WIDTH);
    saveSidebarWidth(340);
    expect(loadSidebarWidth()).toBe(340);
    saveSidebarWidth(900);
    expect(loadSidebarWidth()).toBe(MAX_SIDEBAR_WIDTH);
  });

  it('reads and writes the "sharkfin" preferences when the host has them', () => {
    const prefs = fakePreferences({ sidebarWidth: 300 });
    window.__WORKFORT_PREFERENCES__ = prefs.bridge;
    expect(loadSidebarWidth()).toBe(300);

    saveSidebarWidth(900);
    expect(prefs.patches).toEqual([['sharkfin', { sidebarWidth: 480 }, { immediate: true }]]);
    expect(loadSidebarWidth()).toBe(480);
  });

  it.each(['wide', 0, -5, Number.NaN, null])('is the default for an invalid value: %s', (sidebarWidth) => {
    window.__WORKFORT_PREFERENCES__ = fakePreferences({ sidebarWidth }).bridge;
    expect(loadSidebarWidth()).toBe(DEFAULT_SIDEBAR_WIDTH);
  });

  it('survives preferences that throw or reject', () => {
    const fail = () => {
      throw new Error('broken');
    };
    window.__WORKFORT_PREFERENCES__ = { get: fail, patch: fail, subscribe: fail } as never;
    expect(loadSidebarWidth()).toBe(DEFAULT_SIDEBAR_WIDTH);
    expect(() => saveSidebarWidth(260)).not.toThrow();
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
