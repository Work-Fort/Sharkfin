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

export { touchInput };

function onPointer(e: PointerEvent): void {
  // A pen hovers on some screens and not on others: it changes nothing.
  if (e.pointerType === 'touch') setTouchInput(true);
  else if (e.pointerType === 'mouse') setTouchInput(false);
}

function onKeyDown(e: KeyboardEvent): void {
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
