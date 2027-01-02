// SPDX-License-Identifier: Apache-2.0
// The sound toggle is one of the "sharkfin" preferences when the host (Scope) has them.
import { afterEach, describe, expect, it, vi } from 'vitest';
import { flush } from 'solid-js';
import { fakePreferences } from '../helpers';

/** The preference is read when the module loads, so each test loads its own copy. */
async function loadSound() {
  vi.resetModules();
  return import('../../src/lib/sound');
}

describe('sound preference in the host', () => {
  afterEach(() => {
    delete window.__WORKFORT_PREFERENCES__;
  });

  it('starts from the host preference', async () => {
    window.__WORKFORT_PREFERENCES__ = fakePreferences({ sound: false }).bridge;
    const { soundEnabled } = await loadSound();
    expect(soundEnabled()).toBe(false);
  });

  it('is on while the host has no sound preference', async () => {
    window.__WORKFORT_PREFERENCES__ = fakePreferences({ sidebarWidth: 300 }).bridge;
    const { soundEnabled } = await loadSound();
    expect(soundEnabled()).toBe(true);
  });

  it('writes a change to the host', async () => {
    const prefs = fakePreferences({});
    window.__WORKFORT_PREFERENCES__ = prefs.bridge;
    const { setSoundEnabled } = await loadSound();
    setSoundEnabled(false);
    expect(prefs.patches).toEqual([['sharkfin', { sound: false }, undefined]]);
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
