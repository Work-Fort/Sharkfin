// SPDX-License-Identifier: Apache-2.0
// Whether the message pane is narrow. By the pane itself and not only the window: a sidebar, an open drawer or a split
// screen can leave little room in a wide window. Not a container query: where that implies layout containment, what is
// fixed inside a message would be placed in the pane and not in the window.
import { createSignal } from 'solid-js';

/** A pane narrower than this has no room for a column beside the text. */
const NARROW_PANE_REM = 52;
const NARROW_WINDOW = '(max-width: 640px), (orientation: portrait)';

const narrowWindow = () =>
  typeof window !== 'undefined' && typeof window.matchMedia === 'function'
    ? window.matchMedia(NARROW_WINDOW)
    : undefined;

function narrowerThanLimit(pane: HTMLElement): boolean {
  // With its scrollbar, so that a layout which adds or removes one can't switch itself back. 0 while it isn't shown.
  const width = pane.offsetWidth;
  const rem = parseFloat(getComputedStyle(document.documentElement).fontSize) || 16;
  return width > 0 && width < NARROW_PANE_REM * rem;
}

export function createNarrowPane() {
  const [narrow, setNarrow] = createSignal(Boolean(narrowWindow()?.matches));

  /** Follows the pane's size and the window's shape. Returns the function that stops. */
  function watch(pane: HTMLElement): () => void {
    const query = narrowWindow();
    const update = () => setNarrow(Boolean(query?.matches) || narrowerThanLimit(pane));
    update();
    query?.addEventListener?.('change', update);
    const ro = typeof ResizeObserver === 'undefined' ? undefined : new ResizeObserver(update);
    ro?.observe(pane);
    return () => {
      query?.removeEventListener?.('change', update);
      ro?.disconnect();
    };
  }

  return { narrow, watch };
}
