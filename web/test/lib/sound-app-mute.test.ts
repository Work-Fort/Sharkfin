// SPDX-License-Identifier: Apache-2.0
// In a Scope with the per-app mute, Scope keeps the setting and the sound toggle shows and changes it.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { flush } from 'solid-js';
import { fakePreferences, fakeSoundBridge } from '../helpers';

const store = new Map<string, string>();
const w = window as { __WORKFORT_SOUNDS__?: unknown; __WORKFORT_NOTIFICATIONS_MUTED__?: unknown };

/** Scope installs its bridge before the remote loads, so each test loads its own copy. */
async function loadSound(bridge?: unknown) {
  if (bridge) w.__WORKFORT_SOUNDS__ = bridge;
  vi.resetModules();
  return import('../../src/lib/sound');
}

describe('mute kept by Scope', () => {
  beforeEach(() => {
    store.clear();
    vi.stubGlobal('localStorage', {
      getItem: (k: string) => store.get(k) ?? null,
      setItem: (k: string, v: string) => void store.set(k, String(v)),
    });
  });

  afterEach(() => {
    delete w.__WORKFORT_SOUNDS__;
    delete w.__WORKFORT_NOTIFICATIONS_MUTED__;
    delete window.__WORKFORT_PREFERENCES__;
    vi.unstubAllGlobals();
  });

  it('muting goes to Scope for sharkfin only, and is not stored by Sharkfin', async () => {
    const prefs = fakePreferences({});
    window.__WORKFORT_PREFERENCES__ = prefs.bridge;
    const scope = fakeSoundBridge();
    const { toggleSound, soundEnabled, playNotificationSound } = await loadSound(scope.bridge);

    expect(toggleSound()).toBe(false);
    flush();
    expect(scope.setCalls).toEqual([['sharkfin', true]]);
    expect(soundEnabled()).toBe(false);
    expect(playNotificationSound('mention')).toBe(false);
    expect(scope.played).toEqual([]);
    expect(store.has('sharkfin:sound')).toBe(false);
    expect(prefs.patches).toEqual([]);
    expect(w.__WORKFORT_NOTIFICATIONS_MUTED__).toBeUndefined();
  });

  it('unmuting plays one preview, through Scope', async () => {
    const scope = fakeSoundBridge(['sharkfin']);
    const { toggleSound, soundEnabled } = await loadSound(scope.bridge);
    expect(soundEnabled()).toBe(false);

    expect(toggleSound()).toBe(true);
    flush();
    expect(soundEnabled()).toBe(true);
    expect(scope.setCalls).toEqual([['sharkfin', false]]);
    expect(scope.played).toEqual(['sharkfin:urgent']);
  });

  it('an old "off" kept by Sharkfin neither silences sounds nor reaches Scope', async () => {
    store.set('sharkfin:sound', 'off');
    const prefs = fakePreferences({ sound: false });
    window.__WORKFORT_PREFERENCES__ = prefs.bridge;
    const scope = fakeSoundBridge();
    const { soundEnabled, playNotificationSound, watchAppMuted } = await loadSound(scope.bridge);
    const release = watchAppMuted();
    prefs.set({ sound: false });
    flush();

    expect(soundEnabled()).toBe(true);
    expect(playNotificationSound('message')).toBe(true);
    expect(scope.played).toEqual(['sharkfin:default']);
    expect(scope.setCalls).toEqual([]);
    expect(store.get('sharkfin:sound')).toBe('off');
    release();
  });

  it('follows a change in Scope while watched, ignores other apps, and unsubscribes', async () => {
    const scope = fakeSoundBridge();
    const { soundEnabled, playNotificationSound, watchAppMuted } = await loadSound(scope.bridge);
    const release = watchAppMuted();
    expect(scope.subscribers.size).toBe(1);

    scope.change('flow', true);
    flush();
    expect(soundEnabled()).toBe(true);
    expect(playNotificationSound('message')).toBe(true);

    scope.change('sharkfin', true);
    flush();
    expect(soundEnabled()).toBe(false);
    expect(playNotificationSound('mention')).toBe(false);

    release();
    expect(scope.subscribers.size).toBe(0);
    // Changed while nothing was mounted: the next mount reads it again.
    scope.change('sharkfin', false);
    const again = watchAppMuted();
    flush();
    expect(soundEnabled()).toBe(true);
    again();
  });

  it('does nothing while Scope mutes all notifications', async () => {
    w.__WORKFORT_NOTIFICATIONS_MUTED__ = true;
    const scope = fakeSoundBridge();
    const { toggleSound } = await loadSound(scope.bridge);
    expect(toggleSound()).toBe(true);
    expect(scope.setCalls).toEqual([]);
    expect(scope.played).toEqual([]);
  });

  it('keeps its own setting on an older Scope, whose bridge has no setMuted', async () => {
    const play = vi.fn();
    const { toggleSound, soundEnabled, playNotificationSound, watchAppMuted } = await loadSound(
      Object.freeze({ handlesBackground: true, play }),
    );
    const release = watchAppMuted();
    expect(toggleSound()).toBe(false);
    flush();
    expect(soundEnabled()).toBe(false);
    expect(store.get('sharkfin:sound')).toBe('off');
    expect(playNotificationSound('mention')).toBe(false);
    expect(play).not.toHaveBeenCalled();
    release();
  });
});
