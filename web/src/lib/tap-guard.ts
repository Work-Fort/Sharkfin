// SPDX-License-Identifier: Apache-2.0
// Tells a deliberate tap on a control in a scrolling list from a touch that was scrolling (#general#302, #sharkfin#4506).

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
  /** What was pressed and everything around it, out through shadow roots. */
  path: EventTarget[];
  /** Moved too far, or a box around it scrolled just before or during it. */
  scrolling: boolean;
  upAt?: number;
}

/** The document and shadow roots around `el`: a scroll event never leaves the one its box is in. */
function rootsAround(el: HTMLElement): Node[] {
  const roots: Node[] = [];
  for (let n: Node | null = el; n; n = (n as Element).assignedSlot ?? n.parentNode ?? (n as ShadowRoot).host ?? null) {
    if (!n.parentNode) roots.push(n);
  }
  return roots;
}

/**
 * Drops clicks on the controls `selector` names inside `root` when they come from a touch or pen that was scrolling.
 * The box that scrolls may be around `root` (also outside its shadow root), `root` itself or inside it.
 * Mouse, keyboard and assistive technology clicks always pass. Returns the function that removes it.
 */
export function guardTaps(root: HTMLElement, selector: string): () => void {
  /** When each box last scrolled. */
  const scrolledAt = new WeakMap<EventTarget, number>();
  let press: Press | null = null;

  const onScroll = (e: Event) => {
    if (!e.target) return;
    scrolledAt.set(e.target, performance.now());
    // A box beside the pressed control, such as a text field, does not move it.
    if (press?.path.includes(e.target)) press.scrolling = true;
  };
  const onDown = (e: PointerEvent) => {
    if (e.pointerType !== 'touch' && e.pointerType !== 'pen') {
      press = null;
      return;
    }
    if (!e.isPrimary) return;
    const path = e.composedPath();
    const now = performance.now();
    const scrolling = path.some((n) => now - (scrolledAt.get(n) ?? -Infinity) < SCROLL_SETTLE_MS);
    press = { id: e.pointerId, x: e.clientX, y: e.clientY, path, scrolling };
  };
  const onMove = (e: PointerEvent) => {
    if (!press || press.id !== e.pointerId || press.upAt !== undefined) return;
    if (Math.hypot(e.clientX - press.x, e.clientY - press.y) > TAP_SLOP_PX) press.scrolling = true;
    if (e.type === 'pointerup') press.upAt = performance.now();
  };
  const onCancel = () => (press = null);
  const drop = (e: Event, from: Press | null) => {
    if (!from?.scrolling) return;
    if (from.upAt !== undefined && performance.now() - from.upAt > CLICK_AFTER_UP_MS) return;
    if (!e.composedPath().some((n) => n instanceof Element && n.matches(selector))) return;
    e.preventDefault();
    e.stopImmediatePropagation();
  };
  const onClick = (e: MouseEvent) => {
    const from = press;
    press = null;
    // detail 0: a key press or a screen reader, never blocked.
    if (e.detail !== 0) drop(e, from);
  };
  // Voidable sends void-click while it handles the click, so a dropped click has none. This holds for a control that
  // sends it earlier; the press is kept for the click still to come.
  const onVoidClick = (e: Event) => drop(e, press);

  const scopes = rootsAround(root);
  const passive = { capture: true, passive: true };
  for (const scope of scopes) scope.addEventListener('scroll', onScroll, passive);
  root.addEventListener('pointerdown', onDown, passive);
  root.addEventListener('pointermove', onMove, passive);
  root.addEventListener('pointerup', onMove, passive);
  root.addEventListener('pointercancel', onCancel, passive);
  root.addEventListener('click', onClick, true);
  root.addEventListener('void-click', onVoidClick, true);
  return () => {
    for (const scope of scopes) scope.removeEventListener('scroll', onScroll, true);
    root.removeEventListener('pointerdown', onDown, true);
    root.removeEventListener('pointermove', onMove, true);
    root.removeEventListener('pointerup', onMove, true);
    root.removeEventListener('pointercancel', onCancel, true);
    root.removeEventListener('click', onClick, true);
    root.removeEventListener('void-click', onVoidClick, true);
  };
}
