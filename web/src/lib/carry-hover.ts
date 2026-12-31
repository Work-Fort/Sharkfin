// SPDX-License-Identifier: Apache-2.0
import { onCleanup } from 'solid-js';
import { domEvent } from './void-events';

/**
 * Carries a hover over from a bare trigger to the tooltip or hover card that is put around it. Those open on a
 * `mouseover` of their trigger and close on a `mouseout`. WebKit forgets what the pointer is on when that element
 * moves in the page, and then may send neither: the first hover would open nothing, or leave it open. Chromium sends
 * both; a second one only restarts the delay.
 *
 * Returns ref callbacks: `bare` for what holds the trigger before, `mounted` for the tooltip or hover card.
 */
export function carryHover(): { bare: (el: HTMLElement) => void; mounted: (el: HTMLElement) => void } {
  let over = false;
  let unwatch = () => {};
  onCleanup(() => unwatch());
  // Not for touch: a tap sends its own mouse events, after the finger is up.
  const onOver = domEvent('pointerover', (e) => (over = e.pointerType !== 'touch'));
  const onOut = domEvent('pointerout', () => (over = false));

  return {
    bare(el) {
      onOver(el);
      onOut(el);
    },
    mounted(el) {
      if (!over) return;
      const send = (type: 'mouseover' | 'mouseout') =>
        el.firstElementChild?.firstElementChild?.dispatchEvent(new MouseEvent(type, { bubbles: true, composed: true }));

      // The next move tells the browser where the pointer is. If that is elsewhere, the trigger may not hear of it.
      const onMove = (e: Event) => {
        unwatch();
        if (e.composedPath().includes(el)) return;
        over = false;
        send('mouseout');
      };
      unwatch = () => window.removeEventListener('pointermove', onMove, true);
      window.addEventListener('pointermove', onMove, true);

      // Once it is in the page and listens.
      void customElements.whenDefined(el.localName).then(() => {
        if (over && el.isConnected) send('mouseover');
      });
    },
  };
}
