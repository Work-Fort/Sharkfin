// SPDX-License-Identifier: Apache-2.0
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { flush } from 'solid-js';
import type { Channel } from '@workfort/sharkfin-client';
import { fakePreferences } from '../helpers';

const channel = (name: string, uuid?: string) => ({ name, uuid }) as Channel;
const load = async () => {
  vi.resetModules();
  return import('../../src/stores/collapsed-channels');
};
beforeEach(() => {
  delete window.__WORKFORT_PREFERENCES__;
});
afterEach(() => {
  delete window.__WORKFORT_PREFERENCES__;
});

it('remembers folded channels by UUID, so that a rename does not unfold them', async () => {
  const prefs = fakePreferences({});
  window.__WORKFORT_PREFERENCES__ = prefs.bridge;
  const first = await load();
  first.toggleCollapsed(channel('ops', 'u-1'));
  first.toggleCollapsed(channel('dev', 'u-2'));
  first.toggleCollapsed(channel('dev', 'u-2'));
  expect(prefs.value()).toEqual({ collapsedChannels: { 'u-1': true } });
  const { isCollapsed } = await load();
  expect([isCollapsed(channel('renamed', 'u-1')), isCollapsed(channel('dev', 'u-2'))]).toEqual([true, false]);
});

it('follows another device', async () => {
  const prefs = fakePreferences({ collapsedChannels: { 'u-1': true } });
  window.__WORKFORT_PREFERENCES__ = prefs.bridge;
  const { isCollapsed } = await load();
  prefs.set({ collapsedChannels: { 'u-1': null, 'u-2': true } });
  flush();
  expect([isCollapsed(channel('ops', 'u-1')), isCollapsed(channel('dev', 'u-2'))]).toEqual([false, true]);
});

it('works without a host', async () => {
  const { isCollapsed, toggleCollapsed } = await load();
  toggleCollapsed(channel('ops'));
  flush();
  expect(isCollapsed(channel('ops'))).toBe(true);
});
