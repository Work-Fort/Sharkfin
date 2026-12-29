// SPDX-License-Identifier: Apache-2.0
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { flush } from 'solid-js';
import { createNarrowPane } from '../../src/lib/pane-layout';

describe('createNarrowPane', () => {
  const originalMatchMedia = window.matchMedia;
  const originalObserver = globalThis.ResizeObserver;
  let narrowWindow = false;
  let resized: (() => void) | undefined;
  const changed = new Set<() => void>();

  beforeEach(() => {
    narrowWindow = false;
    window.matchMedia = ((media: string) => ({
      media,
      get matches() {
        return narrowWindow;
      },
      addEventListener: (_: string, f: () => void) => changed.add(f),
      removeEventListener: (_: string, f: () => void) => changed.delete(f),
    })) as unknown as typeof window.matchMedia;
    globalThis.ResizeObserver = class {
      constructor(callback: () => void) {
        resized = callback;
      }
      observe() {}
      disconnect() {
        resized = undefined;
      }
    } as unknown as typeof ResizeObserver;
  });
  afterEach(() => {
    window.matchMedia = originalMatchMedia;
    globalThis.ResizeObserver = originalObserver;
    changed.clear();
  });

  function paneOf(width: number) {
    const el = document.createElement('div');
    const state = { width };
    Object.defineProperty(el, 'offsetWidth', { get: () => state.width });
    return { el, state };
  }

  it('is narrow under 52rem, and follows the pane', () => {
    const pane = createNarrowPane();
    const { el, state } = paneOf(832);
    const stop = pane.watch(el);
    flush();
    expect(pane.narrow()).toBe(false);
    state.width = 831;
    resized!();
    flush();
    expect(pane.narrow()).toBe(true);
    stop();
    expect(resized).toBeUndefined();
  });

  it('is narrow in a portrait window however wide the pane is', () => {
    const pane = createNarrowPane();
    const stop = pane.watch(paneOf(1200).el);
    narrowWindow = true;
    for (const f of changed) f();
    flush();
    expect(pane.narrow()).toBe(true);
    stop();
    expect(changed.size).toBe(0);
  });

  it('says nothing about a pane that is not shown', () => {
    const pane = createNarrowPane();
    pane.watch(paneOf(0).el);
    flush();
    expect(pane.narrow()).toBe(false);
  });
});
