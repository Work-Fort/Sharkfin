// SPDX-License-Identifier: Apache-2.0
// Tells a deliberate tap on a question card from a touch that was scrolling (#general#302).

/** A finger or pen that moved further than this since it went down was dragging, not tapping. */
export const TAP_SLOP_PX = 10;
/** A press this soon after the list scrolled was stopping it. */
export const SCROLL_SETTLE_MS = 300;
/** How long after the finger lifts its click may come; a later click is not from that touch. */
const CLICK_AFTER_UP_MS = 700;

interface Press {
  id: number;
  x: number;
  y: number;
  /** Moved too far, or the list scrolled just before or during it. */
  scrolling: boolean;
  upAt?: number;
}

/**
 * Drops clicks on the controls `selector` names inside `root` when they come from a touch or pen that was scrolling.
 * Mouse, keyboard and assistive technology clicks always pass. Returns the function that removes it.
 */
export function guardTaps(root: HTMLElement, selector: string): () => void {
  let lastScroll = -Infinity;
  let press: Press | null = null;

  const onScroll = (e: Event) => {
    // The message list, or anything else that moves the card.
    if (!(e.target instanceof Node) || !e.target.contains(root)) return;
    lastScroll = performance.now();
    if (press) press.scrolling = true;
  };
  const onDown = (e: PointerEvent) => {
    if (e.pointerType !== 'touch' && e.pointerType !== 'pen') {
      press = null;
      return;
    }
    if (!e.isPrimary) return;
    press = { id: e.pointerId, x: e.clientX, y: e.clientY, scrolling: performance.now() - lastScroll < SCROLL_SETTLE_MS };
  };
  const onMove = (e: PointerEvent) => {
    if (!press || press.id !== e.pointerId || press.upAt !== undefined) return;
    if (Math.hypot(e.clientX - press.x, e.clientY - press.y) > TAP_SLOP_PX) press.scrolling = true;
    if (e.type === 'pointerup') press.upAt = performance.now();
  };
  const onCancel = () => (press = null);
  const onClick = (e: MouseEvent) => {
    const from = press;
    press = null;
    // detail 0: a key press or a screen reader, never blocked.
    if (!from?.scrolling || e.detail === 0) return;
    if (from.upAt !== undefined && performance.now() - from.upAt > CLICK_AFTER_UP_MS) return;
    if (!e.composedPath().some((n) => n instanceof Element && n.matches(selector))) return;
    e.preventDefault();
    e.stopImmediatePropagation();
  };

  // Scroll events don't bubble, and don't leave a shadow root.
  const scope = root.getRootNode();
  const passive = { capture: true, passive: true };
  scope.addEventListener('scroll', onScroll, passive);
  root.addEventListener('pointerdown', onDown, passive);
  root.addEventListener('pointermove', onMove, passive);
  root.addEventListener('pointerup', onMove, passive);
  root.addEventListener('pointercancel', onCancel, passive);
  root.addEventListener('click', onClick, true);
  return () => {
    scope.removeEventListener('scroll', onScroll, true);
    root.removeEventListener('pointerdown', onDown, true);
    root.removeEventListener('pointermove', onMove, true);
    root.removeEventListener('pointerup', onMove, true);
    root.removeEventListener('pointercancel', onCancel, true);
    root.removeEventListener('click', onClick, true);
  };
}
