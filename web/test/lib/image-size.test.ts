// SPDX-License-Identifier: Apache-2.0
import { afterEach, describe, expect, it, vi } from 'vitest';
import { flush } from 'solid-js';
import { fakePreferences } from '../helpers';

async function load() {
  vi.resetModules();
  return import('../../src/lib/image-size');
}

describe('image size', () => {
  afterEach(() => {
    delete window.__WORKFORT_PREFERENCES__;
  });

  it('is medium until set, and for anything unknown', async () => {
    expect((await load()).imageSize()).toBe('medium');
    window.__WORKFORT_PREFERENCES__ = fakePreferences({ imageSize: 'enormous' }).bridge;
    expect((await load()).imageSize()).toBe('medium');
  });

  it("is kept in the user's preferences", async () => {
    window.__WORKFORT_PREFERENCES__ = fakePreferences({}).bridge;
    const first = await load();
    first.setImageSize('large');
    flush();
    expect(first.imageSize()).toBe('large');
    expect((await load()).imageSize()).toBe('large');
  });

  it('follows the other windows and devices', async () => {
    const prefs = fakePreferences({});
    window.__WORKFORT_PREFERENCES__ = prefs.bridge;
    const { imageSize } = await load();
    prefs.set({ imageSize: 'small' });
    flush();
    expect(imageSize()).toBe('small');
    prefs.set({ imageSize: null });
    flush();
    expect(imageSize()).toBe('medium');
  });

  it('works without a host, until the page is closed', async () => {
    const { imageSize, setImageSize } = await load();
    setImageSize('small');
    flush();
    expect(imageSize()).toBe('small');
    expect((await load()).imageSize()).toBe('medium');
  });
});
