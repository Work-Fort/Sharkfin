// SPDX-License-Identifier: Apache-2.0
// Tells a long press on something in a list from scrolling it, tapping it or using a field in it (#sharkfin#2513).
import { SCROLL_SETTLE_MS, TAP_SLOP_PX } from './tap-guard';

/** Just before the browsers' own long press (500 ms), so theirs never starts. */
export const LONG_PRESS_MS = 450;
/** How long after the finger lifts the browser may still send its click. */
const CLICK_AFTER_UP_MS = 700;

/** Pressing and holding these means something of their own: placing the caret, dragging a slider. */
const OWN_PRESS =
  'input, textarea, select, [contenteditable]:not([contenteditable="false"]), [role="slider"], void-slider, video[controls], audio[controls]';
/** Shown over the list although they are inside one of its items. */
const OVERLAY = 'dialog, [popover], void-dialog, void-drawer, void-lightbox-content, void-popover-content, void-hover-card-content';

/** The item pressed, or null when the press is for a field in it or an overlay it opened. */
function pressedItem(e: Event, root: HTMLElement, selector: string): HTMLElement | null {
  for (const node of e.composedPath()) {
    if (node === root) return null;
    if (!(node instanceof HTMLElement)) continue;
    if (node.matches(selector)) return node;
    if (node.matches(OWN_PRESS) || node.matches(OVERLAY)) return null;
  }
  return null;
}

/**
 * Calls `onLongPress` with the item (matching `selector`) that a finger or pen rested on inside `root`. The browser's own
 * answer to that press (its menu, and the click when the finger lifts) is dropped. Returns the function that removes it.
 */
export function watchLongPress(root: HTMLElement, selector: string, onLongPress: (item: HTMLElement) => void): () => void {
  let press: { id: number; x: number; y: number; item: HTMLElement; timer: ReturnType<typeof setTimeout> } | null = null;
  /** The pointer whose long press was taken, until its click can no longer come. */
  let taken: { id: number; upAt?: number } | null = null;
  /** The last touch was dragging, so what scrolls after it is that drag running out, not the app moving the list. */
  let dragged = false;
  let lastScroll = -Infinity;

  const cancel = () => {
    if (press) clearTimeout(press.timer);
    press = null;
  };
  const take = () => {
    if (!press) return;
    const { id, item } = press;
    cancel();
    taken = { id };
    if (item.isConnected) onLongPress(item);
  };
  const onDown = (e: PointerEvent) => {
    cancel();
    // A second finger is a pinch.
    if (!e.isPrimary) return;
    taken = null;
    if (e.pointerType === 'mouse' || !e.composedPath().includes(root)) return;
    // This press stopped a list that was still moving.
    const stopping = dragged && performance.now() - lastScroll < SCROLL_SETTLE_MS;
    dragged = false;
    if (stopping) return;
    const item = pressedItem(e, root, selector);
    if (item) press = { id: e.pointerId, x: e.clientX, y: e.clientY, item, timer: setTimeout(take, LONG_PRESS_MS) };
  };
  const onMove = (e: PointerEvent) => {
    if (press && press.id === e.pointerId && Math.hypot(e.clientX - press.x, e.clientY - press.y) > TAP_SLOP_PX) cancel();
  };
  const onUp = (e: PointerEvent) => {
    if (press && press.id === e.pointerId) cancel();
    // The browser took the pointer to scroll with it.
    if (e.type === 'pointercancel' && taken?.id !== e.pointerId) dragged = true;
    if (taken && taken.id === e.pointerId) taken.upAt = performance.now();
  };
  const afterLongPress = () =>
    taken !== null && (taken.upAt === undefined || performance.now() - taken.upAt < CLICK_AFTER_UP_MS);
  const onContextMenu = (e: MouseEvent) => {
    if (press) {
      // The browser was quicker, or a screen reader asked for its long press.
      e.preventDefault();
      take();
    } else if (afterLongPress()) {
      e.preventDefault();
    }
  };
  const onClick = (e: MouseEvent) => {
    // detail 0: a key press or a screen reader.
    if (!afterLongPress() || e.detail === 0) return;
    taken = null;
    e.preventDefault();
    e.stopImmediatePropagation();
  };
  const onScroll = () => {
    lastScroll = performance.now();
  };

  // On the window: the finger lifts over whatever the long press opened.
  const passive = { capture: true, passive: true };
  root.addEventListener('scroll', onScroll, { passive: true });
  window.addEventListener('pointerdown', onDown, passive);
  window.addEventListener('pointermove', onMove, passive);
  window.addEventListener('pointerup', onUp, passive);
  window.addEventListener('pointercancel', onUp, passive);
  window.addEventListener('contextmenu', onContextMenu, true);
  window.addEventListener('click', onClick, true);
  return () => {
    cancel();
    root.removeEventListener('scroll', onScroll);
    window.removeEventListener('pointerdown', onDown, true);
    window.removeEventListener('pointermove', onMove, true);
    window.removeEventListener('pointerup', onUp, true);
    window.removeEventListener('pointercancel', onUp, true);
    window.removeEventListener('contextmenu', onContextMenu, true);
    window.removeEventListener('click', onClick, true);
  };
}
