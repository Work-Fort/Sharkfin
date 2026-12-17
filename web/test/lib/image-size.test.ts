// SPDX-License-Identifier: Apache-2.0
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { flush } from 'solid-js';

const KEY = 'sharkfin:image-size';
let store: Map<string, string>;

async function load() {
  vi.resetModules();
  return import('../../src/lib/image-size');
}

describe('image size', () => {
  beforeEach(() => {
    store = new Map();
    vi.stubGlobal('localStorage', {
      getItem: (k: string) => store.get(k) ?? null,
      setItem: (k: string, v: string) => void store.set(k, v),
    });
  });
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('is medium until set, and for anything unknown', async () => {
    expect((await load()).imageSize()).toBe('medium');
    store.set(KEY, 'enormous');
    expect((await load()).imageSize()).toBe('medium');
  });

  it('keeps the size on the device', async () => {
    const first = await load();
    first.setImageSize('large');
    flush();
    expect(first.imageSize()).toBe('large');
    expect((await load()).imageSize()).toBe('large');
  });

  it('follows the other windows', async () => {
    const { imageSize } = await load();
    store.set(KEY, 'small');
    window.dispatchEvent(new StorageEvent('storage', { key: 'sharkfin:sound' }));
    expect(imageSize()).toBe('medium');
    window.dispatchEvent(new StorageEvent('storage', { key: KEY }));
    expect(imageSize()).toBe('small');
    store.clear();
    window.dispatchEvent(new StorageEvent('storage', { key: null }));
    expect(imageSize()).toBe('medium');
  });

  it('works without storage', async () => {
    vi.stubGlobal('localStorage', undefined);
    const { imageSize, setImageSize } = await load();
    setImageSize('small');
    flush();
    expect(imageSize()).toBe('small');
  });
});
