// SPDX-License-Identifier: Apache-2.0
import { afterEach, describe, expect, it, vi } from 'vitest';
import { loadLastChannel, saveLastChannel } from '../../src/lib/last-channel';
import { hintDone, loadPaneSize, saveHintDone, savePaneSize } from '../../src/lib/live-design';
import { MAX_BYTES, jsonBytes, parseFlags, patchFlag, patchPreferences, readPreferences, resetPagePreferences, watchPreference } from '../../src/lib/preferences';
import { fakePreferences } from '../helpers';

afterEach(() => {
  delete window.__WORKFORT_PREFERENCES__;
  resetPagePreferences();
});

describe.each(['in Scope', 'without a host'])('preferences %s', (where) => {
  const start = () => {
    if (where === 'in Scope') window.__WORKFORT_PREFERENCES__ = fakePreferences({}).bridge;
  };

  it('merges objects, and null deletes', () => {
    start();
    patchPreferences({ collapsedChannels: { a: true, b: true }, sound: false });
    patchPreferences({ collapsedChannels: { a: null, c: true }, sound: null });
    expect(readPreferences()).toEqual({ collapsedChannels: { b: true, c: true } });
  });

  it('tells of a change of one preference, not of others, until released', () => {
    start();
    const seen = vi.fn();
    const release = watchPreference('imageSize', seen);
    patchPreferences({ sound: false });
    patchPreferences({ imageSize: 'large' });
    patchPreferences({ imageSize: 'large' });
    release();
    patchPreferences({ imageSize: 'small' });
    expect(seen.mock.calls).toEqual([['large']]);
  });

  it('remembers the last channel and the live design pane', () => {
    start();
    expect([loadLastChannel(), loadPaneSize('liveDesignPaneWidth'), hintDone()]).toEqual([null, null, false]);
    saveLastChannel('c-1');
    savePaneSize('liveDesignPaneWidth', 412.6);
    savePaneSize('liveDesignPaneHeight', 300);
    saveHintDone();
    expect([loadLastChannel(), loadPaneSize('liveDesignPaneWidth'), loadPaneSize('liveDesignPaneHeight'), hintDone()]).toEqual(['c-1', 413, 300, true]);
  });
});

it('saves the last channel only when it changes', () => {
  const prefs = fakePreferences({ lastChannel: 'c-1' });
  window.__WORKFORT_PREFERENCES__ = prefs.bridge;
  saveLastChannel('c-1');
  expect(prefs.patches).toEqual([]);
});

it('drops other flags when one more would take too much room', () => {
  window.__WORKFORT_PREFERENCES__ = fakePreferences({}).bridge;
  for (let i = 0; i < 300; i++) patchFlag('collapsedChannels', `0b9e1f6c-0000-4000-8000-${String(i).padStart(12, '0')}`, true);
  const flags = parseFlags(readPreferences().collapsedChannels);
  expect(jsonBytes(Object.fromEntries(flags))).toBeLessThanOrEqual(MAX_BYTES.collapsedChannels);
  expect(flags.size).toBeGreaterThan(100);
  expect(flags.get('0b9e1f6c-0000-4000-8000-000000000299')).toBe(true);
});

it('leaves room for the other preferences when all that grow are full', () => {
  expect(Object.values(MAX_BYTES).reduce((a, b) => a + b)).toBeLessThanOrEqual(15 * 1024);
});
