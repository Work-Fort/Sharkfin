// SPDX-License-Identifier: Apache-2.0
import { flush } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const KEY = 'sharkfin:live-search';
const load = () => import('../../src/lib/live-search');

beforeEach(() => {
  vi.resetModules();
  localStorage.clear();
});
afterEach(() => {
  delete window.__WORKFORT_PREFERENCES__;
});

describe('the live search setting', () => {
  it('is off until someone turns it on, and is kept on this device', async () => {
    const first = await load();
    expect(first.liveSearch()).toBe(false);
    first.setLiveSearch(true);
    expect(localStorage.getItem(KEY)).toBe('on');
    vi.resetModules();
    expect((await load()).liveSearch()).toBe(true);
  });

  it.each(['true', '1', '', 'yes'])('stays off for an unknown stored value: "%s"', async (raw) => {
    localStorage.setItem(KEY, raw);
    expect((await load()).liveSearch()).toBe(false);
  });

  it("uses and saves the host's preference, which wins over this device's", async () => {
    localStorage.setItem(KEY, 'on');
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
