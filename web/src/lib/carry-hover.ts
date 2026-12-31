// SPDX-License-Identifier: Apache-2.0
import { domEvent } from './void-events';

/**
 * Carries a hover over from a bare trigger to the tooltip or hover card that is put around it. Those open on a
 * `mouseover` of their trigger. Chromium sends one after the trigger has moved into them; WebKit does not, when the
 * pointer was on the trigger already, so the first hover would open nothing.
 *
 * Returns ref callbacks: `bare` for what holds the trigger before, `mounted` for the tooltip or hover card.
 */
export function carryHover(): { bare: (el: HTMLElement) => void; mounted: (el: HTMLElement) => void } {
  let over = false;
  // Not for touch: a tap sends its own mouse events, after the finger is up.
  const onOver = domEvent('pointerover', (e) => (over = e.pointerType !== 'touch'));
  const onOut = domEvent('pointerout', () => (over = false));
  const track = (el: HTMLElement) => {
    onOver(el);
    onOut(el);
  };
  return {
    bare: track,
    mounted(el) {
      if (!over) return;
      track(el);
      // Once it is in the page and listens. Where the browser sends its own too, that only restarts the opening delay.
      void customElements.whenDefined(el.localName).then(() => {
        const trigger = el.firstElementChild?.firstElementChild;
        if (over && el.isConnected) trigger?.dispatchEvent(new MouseEvent('mouseover', { bubbles: true, composed: true }));
      });
    },
  };
}
