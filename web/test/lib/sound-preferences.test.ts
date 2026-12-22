// SPDX-License-Identifier: Apache-2.0
// The sound toggle is one of the "sharkfin" preferences when the host (Scope) has them.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { flush } from 'solid-js';
import { fakePreferences } from '../helpers';

const store = new Map<string, string>();

/** The preference is read when the module loads, so each test loads its own copy. */
async function loadSound() {
  vi.resetModules();
  return import('../../src/lib/sound');
}

describe('sound preference in the host', () => {
  beforeEach(() => {
    store.clear();
    vi.stubGlobal('localStorage', {
      getItem: (k: string) => store.get(k) ?? null,
      setItem: (k: string, v: string) => void store.set(k, String(v)),
    });
  });

  afterEach(() => {
    delete window.__WORKFORT_PREFERENCES__;
    vi.unstubAllGlobals();
  });

  it('starts from the host preference rather than localStorage', async () => {
    store.set('sharkfin:sound', 'on');
    window.__WORKFORT_PREFERENCES__ = fakePreferences({ sound: false }).bridge;
    const { soundEnabled } = await loadSound();
    expect(soundEnabled()).toBe(false);
  });

  it('starts from localStorage while the host has no sound preference', async () => {
    store.set('sharkfin:sound', 'off');
    window.__WORKFORT_PREFERENCES__ = fakePreferences({ sidebarWidth: 300 }).bridge;
    const { soundEnabled } = await loadSound();
    expect(soundEnabled()).toBe(false);
  });

  it('writes a change to the host and localStorage', async () => {
    const prefs = fakePreferences({});
    window.__WORKFORT_PREFERENCES__ = prefs.bridge;
    const { setSoundEnabled } = await loadSound();
    setSoundEnabled(false);
    expect(prefs.patches).toEqual([['sharkfin', { sound: false }, undefined]]);
    expect(store.get('sharkfin:sound')).toBe('off');
  });

  it('follows a change made in another session', async () => {
    const prefs = fakePreferences({});
    window.__WORKFORT_PREFERENCES__ = prefs.bridge;
    const { soundEnabled } = await loadSound();
    expect(soundEnabled()).toBe(true);
    prefs.set({ sound: false });
    flush();
    expect(soundEnabled()).toBe(false);
  });
});
