// SPDX-License-Identifier: Apache-2.0
// Whether there is a touch screen, also beside a mouse: a touch laptop has both. As `(any-pointer: coarse)` in chat.css.
import { createSignal } from 'solid-js';

const query = () =>
  typeof window !== 'undefined' && typeof window.matchMedia === 'function' ? window.matchMedia('(any-pointer: coarse)') : undefined;

export function createTouchScreen() {
  const [touchScreen, setTouchScreen] = createSignal(Boolean(query()?.matches));

  /** Follows screens that come and go. Returns the function that stops. */
  function watch(): () => void {
    const list = query();
    const update = () => setTouchScreen(Boolean(list?.matches));
    update();
    list?.addEventListener?.('change', update);
    return () => list?.removeEventListener?.('change', update);
  }

  return { touchScreen, watch };
}
