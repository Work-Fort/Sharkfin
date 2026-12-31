// SPDX-License-Identifier: Apache-2.0
// What a mouse is about to click in a list, and keeping it under the mouse as the list changes (#sharkfin#5107).

/** How long after the mouse left its target that is still held, so that it can cross the gap to the next one. */
const LEAVE_MS = 150;

interface HoverTargetOptions {
  /** The target that an element of the list belongs to. */
  targetOf: (el: Element) => HTMLElement | null;
  /** Each time the mouse moves on a target, and once with null after it left. */
  onHover: (target: HTMLElement | null) => void;
}

/**
 * Follows which target in `scroller` a mouse or pen is on. Only by the reader's own movement: browsers also report a
 * pointer entering and leaving when the page moves under one at rest, and acting on that would move the list again.
 */
export function watchHoverTarget(scroller: HTMLElement, opts: HoverTargetOptions) {
  let current: HTMLElement | null = null;
  let at: { x: number; y: number } | null = null;
  let leaving: ReturnType<typeof setTimeout> | undefined;

  function set(target: HTMLElement | null): void {
    clearTimeout(leaving);
    leaving = undefined;
    if (!target && !current) return;
    current = target;
    opts.onHover(target);
  }

  function leave(): void {
    if (current) leaving ??= setTimeout(() => set(null), LEAVE_MS);
  }

  /** Looks at what is under the resting pointer now. */
  function recheck(): void {
    if (!current) return;
    const root = scroller.getRootNode() as Document | ShadowRoot;
    const el = at ? root.elementFromPoint?.(at.x, at.y) : null;
    set(el && scroller.contains(el) ? opts.targetOf(el) : null);
  }

  function onPointer(e: PointerEvent): void {
    const moved = !at || at.x !== e.clientX || at.y !== e.clientY;
    at = { x: e.clientX, y: e.clientY };
    if (e.pointerType === 'touch') {
      set(null);
      return;
    }
    if (!moved && e.type === 'pointermove') return;
    // The first element in the list's own tree: inside a component, the event's is in its shadow root.
    const el = e.composedPath().find((n): n is Element => n instanceof Element && scroller.contains(n));
    const target = el ? opts.targetOf(el) : null;
    if (target) set(target);
    // A press that began on the target may still end on it.
    else if (e.type === 'pointerup' || e.buttons === 0) leave();
  }

  function onLeavePage(): void {
    at = null;
    leave();
  }

  const types = ['pointermove', 'pointerdown', 'pointerup'] as const;
  for (const type of types) window.addEventListener(type, onPointer, { capture: true, passive: true });
  document.documentElement.addEventListener('pointerleave', onLeavePage);

  return {
    current: () => current,
    recheck,
    /** The target went for good. What comes under the resting pointer instead isn't the reader's until they move. */
    release: () => set(null),
    /** After the list changed: the target may have gone. */
    check(): void {
      if (current && !(current.isConnected && opts.targetOf(current) === current)) recheck();
    },
    stop(): void {
      clearTimeout(leaving);
      current = null;
      for (const type of types) window.removeEventListener(type, onPointer, true);
      document.documentElement.removeEventListener('pointerleave', onLeavePage);
    },
  };
}

/**
 * Scrolls by `offset()`, how far something is below its place. Where the list can't scroll that far, as at its ends or
 * when it is short, `content` gets room for it until `dropRoom`.
 */
export function scrollIntoPlace(scroller: HTMLElement, content: HTMLElement, offset: () => number): void {
  if (Math.abs(offset()) < 0.5) return;
  scroller.scrollTop += offset();
  const rest = offset();
  // WebKit scrolls to whole pixels only.
  if (Math.abs(rest) < 1) return;
  const style = getComputedStyle(content);
  if (rest > 0) {
    content.style.paddingBottom = `${(parseFloat(style.paddingBottom) || 0) + Math.ceil(rest)}px`;
    scroller.scrollTop += rest;
  } else {
    content.style.marginTop = `${(parseFloat(style.marginTop) || 0) - rest}px`;
  }
}

/** Takes away the room that `scrollIntoPlace` made. Returns whether there was any. */
export function dropRoom(content: HTMLElement): boolean {
  if (!content.style.paddingBottom && !content.style.marginTop) return false;
  content.style.paddingBottom = '';
  content.style.marginTop = '';
  return true;
}
