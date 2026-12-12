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
} from '../../src/lib/sidebar-width';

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
    vi.unstubAllGlobals();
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
});
