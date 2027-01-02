// SPDX-License-Identifier: Apache-2.0
import { flush } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { fakePreferences } from '../helpers';

const load = () => import('../../src/lib/live-search');

beforeEach(() => {
  vi.resetModules();
});
afterEach(() => {
  delete window.__WORKFORT_PREFERENCES__;
});

describe('the live search setting', () => {
  it("is off until someone turns it on, and is kept in the user's preferences", async () => {
    window.__WORKFORT_PREFERENCES__ = fakePreferences({}).bridge;
    const first = await load();
    expect(first.liveSearch()).toBe(false);
    first.setLiveSearch(true);
    vi.resetModules();
    expect((await load()).liveSearch()).toBe(true);
  });

  it.each(['true', 1, '', 'on'])('stays off for an unknown stored value: "%s"', async (liveSearch) => {
    window.__WORKFORT_PREFERENCES__ = fakePreferences({ liveSearch }).bridge;
    expect((await load()).liveSearch()).toBe(false);
  });

  it("uses and saves the host's preference, and follows it", async () => {
    const patch = vi.fn(async () => {});
    let tell: (v: Record<string, unknown>) => void = () => {};
    window.__WORKFORT_PREFERENCES__ = {
      get: () => ({ liveSearch: false }) as never,
      patch,
      subscribe: (_ns, cb) => ((tell = cb), () => {}),
    };
    const { liveSearch, setLiveSearch } = await load();
    expect(liveSearch()).toBe(false);
    setLiveSearch(true);
    expect(patch).toHaveBeenCalledWith('sharkfin', { liveSearch: true }, undefined);
    tell({ liveSearch: false });
    flush();
    expect(liveSearch()).toBe(false);
  });
});
