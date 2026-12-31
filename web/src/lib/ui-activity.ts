// SPDX-License-Identifier: Apache-2.0

/**
 * Tells the server when someone uses Sharkfin, from which it works out who is away (`ui_activity`). Only the fact
 * is sent, never a key or a position. Nothing else counts as use: not focus, a page shown again, or a reconnect.
 * Nothing is sent when someone leaves either: the server counts from the last input it heard of.
 */

/** The parts of the page that are Sharkfin's. In Scope the rest of the page belongs to others. */
const areas = new Set<EventTarget>();

/** Marks an element, and all in it, as Sharkfin's. Returns what undoes that. */
export function addActivityArea(el: EventTarget): () => void {
  areas.add(el);
  return () => void areas.delete(el);
}

/** At most one signal in this time: far below the shortest time to away the settings offer, a minute. */
export const ACTIVITY_INTERVAL_MS = 10_000;

// Not scroll: that also fires when new messages move the list. Wheel, touch, keys and the pointer cover people's own.
const INPUT_EVENTS = ['pointerdown', 'pointermove', 'keydown', 'wheel', 'touchstart', 'touchmove'] as const;

export interface UIActivityOptions {
  /** Sends the signal; false when it could not, so that the next input tries again. */
  send: () => boolean;
  /** Whether a person caused the event, rather than a script. */
  isGenuine?: (event: Event) => boolean;
}

/** Signals input in Sharkfin while it runs, which is while a Chat view is mounted. Returns what stops it. */
export function startUIActivity({ send, isGenuine = (e) => e.isTrusted }: UIActivityOptions): () => void {
  let lastSent = -Infinity;
  let pointer: string | undefined;
  /** The last press was in Sharkfin. Keys go to the body when nothing there has the focus. */
  let pressedInside = false;

  const inside = (e: Event) => {
    const path = e.composedPath();
    if (path.some((t) => areas.has(t))) return true;
    return e.type === 'keydown' && pressedInside && (path[0] === document.body || path[0] === document.documentElement);
  };

  /** Browsers also send a move when the page changes under a pointer that is still. */
  const moved = (e: PointerEvent) => {
    const at = `${e.screenX},${e.screenY}`;
    const before = pointer;
    pointer = at;
    return before !== undefined && before !== at;
  };

  const onInput = (e: Event) => {
    if (!isGenuine(e) || document.visibilityState !== 'visible') return;
    if (e.type === 'pointermove' && !moved(e as PointerEvent)) return;
    const here = inside(e);
    if (e.type === 'pointerdown') pressedInside = here;
    if (!here) return;
    const now = performance.now();
    if (now - lastSent < ACTIVITY_INTERVAL_MS) return;
    if (send()) lastSent = now;
  };

  // The pointer may have moved elsewhere meanwhile: where it is on return is no input.
  const forgetPointer = () => (pointer = undefined);

  const options = { capture: true, passive: true };
  for (const type of INPUT_EVENTS) window.addEventListener(type, onInput, options);
  window.addEventListener('focus', forgetPointer);
  document.addEventListener('visibilitychange', forgetPointer);
  return () => {
    for (const type of INPUT_EVENTS) window.removeEventListener(type, onInput, options);
    window.removeEventListener('focus', forgetPointer);
    document.removeEventListener('visibilitychange', forgetPointer);
  };
}
