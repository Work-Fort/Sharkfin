// SPDX-License-Identifier: Apache-2.0
import { flush } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const load = () => import('../../src/lib/show-link-previews');

beforeEach(() => vi.resetModules());
afterEach(() => {
  vi.restoreAllMocks();
  delete window.__WORKFORT_PREFERENCES__;
});

describe('the link previews setting', () => {
  it('is on until turned off, and never uses the storage of the browser', async () => {
    const read = vi.spyOn(Storage.prototype, 'getItem');
    const write = vi.spyOn(Storage.prototype, 'setItem');
    const { showLinkPreviews, setShowLinkPreviews } = await load();
    expect(showLinkPreviews()).toBe(true);
    setShowLinkPreviews(false);
    flush();
    expect(showLinkPreviews()).toBe(false);
    expect(read).not.toHaveBeenCalled();
    expect(write).not.toHaveBeenCalled();
  });

  it("uses, saves and follows the host's preference", async () => {
    const patch = vi.fn(async () => {});
    let tell: (v: Record<string, unknown>) => void = () => {};
    window.__WORKFORT_PREFERENCES__ = {
      get: () => ({ linkPreviews: false }) as never,
      patch,
      subscribe: (_ns, cb) => ((tell = cb), () => {}),
    };
    const { showLinkPreviews, setShowLinkPreviews } = await load();
    expect(showLinkPreviews()).toBe(false);
    setShowLinkPreviews(true);
    expect(patch).toHaveBeenCalledWith('sharkfin', { linkPreviews: true }, undefined);
    tell({ linkPreviews: false });
    flush();
    expect(showLinkPreviews()).toBe(false);
    tell({});
    flush();
    expect(showLinkPreviews()).toBe(true);
  });
});
