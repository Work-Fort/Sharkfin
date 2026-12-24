// SPDX-License-Identifier: Apache-2.0
// Whether the person is using a finger or a mouse right now. By the input itself, not the screen's size: a tablet with
// a mouse, or a touch laptop, has both (#sharkfin#2513).
import { createSignal } from 'solid-js';

function startsWithTouch(): boolean {
  return (
    typeof window !== 'undefined' &&
    typeof window.matchMedia === 'function' &&
    Boolean(window.matchMedia('(hover: none) and (pointer: coarse)')?.matches)
  );
}

const [touchInput, setTouchInput] = createSignal(startsWithTouch());

/** Whether a mouse was used after the last key: then the hovered message has the action bar, not the focused one. */
const [mouseInput, setMouseInput] = createSignal(false);

export { mouseInput, touchInput };

let last: { x: number; y: number } | null = null;

function onPointer(e: PointerEvent): void {
  const moved = last !== null && Math.hypot(e.clientX - last.x, e.clientY - last.y) > 1;
  last = { x: e.clientX, y: e.clientY };
  // A pen hovers on some screens and not on others: it changes nothing.
  if (e.pointerType === 'touch') setTouchInput(true);
  // After a tap WebKit reports a mouse resting on that spot whenever the page changes under it: no one moved a mouse.
  else if (e.pointerType === 'mouse' && (e.type === 'pointerdown' || moved)) {
    setTouchInput(false);
    setMouseInput(true);
  }
}

function onKeyDown(e: KeyboardEvent): void {
  setMouseInput(false);
  // Tabbing through a page is a keyboard, which reaches the action bar by focus.
  if (e.key === 'Tab') setTouchInput(false);
}

let users = 0;

/** Follows the pointer in use for as long as someone needs it. Returns the function that stops. */
export function watchTouchInput(): () => void {
  if (users++ === 0) {
    window.addEventListener('pointerdown', onPointer, { capture: true, passive: true });
    window.addEventListener('pointermove', onPointer, { capture: true, passive: true });
    window.addEventListener('keydown', onKeyDown, true);
  }
  return () => {
    if (--users > 0) return;
    window.removeEventListener('pointerdown', onPointer, true);
    window.removeEventListener('pointermove', onPointer, true);
    window.removeEventListener('keydown', onKeyDown, true);
  };
}
