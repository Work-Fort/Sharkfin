// SPDX-License-Identifier: Apache-2.0
// Tells a deliberate tap on a control in a scrolling list from a touch that was scrolling (#general#302, #sharkfin#4506).

/** A finger or pen that moved further than this since it went down was dragging, not tapping. */
export const TAP_SLOP_PX = 10;
/** A press this soon after the list scrolled was stopping it. */
export const SCROLL_SETTLE_MS = 300;
/** How long after the finger lifts its click may come; a later click is not from that touch. */
const CLICK_AFTER_UP_MS = 700;

/** The last touch or pen press, in `root` or around it. */
interface Touch {
  id: number;
  x: number;
  y: number;
  /** What was pressed and everything around it, out through shadow roots. */
  path: EventTarget[];
  /** Moved too far, or a box around it scrolled just before or during it: its click is not a tap. */
  scrolling: boolean;
  /** Moved too far, or the browser took it to scroll: what it touched may coast on after it. */
  dragged: boolean;
  /** Its click came, or cannot come any more. */
  spent: boolean;
  /** When the finger lifted. */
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
 * Only scrolling by touch counts: a list the app scrolls itself (to a row, to a new message) can be tapped at once.
 * Mouse, keyboard and assistive technology clicks always pass. Returns the function that removes it.
 */
export function guardTaps(root: HTMLElement, selector: string): () => void {
  /** When each box was last scrolled by touch. */
  const scrolledAt = new WeakMap<EventTarget, number>();
  let touch: Touch | null = null;

  const justScrolled = (box: EventTarget) => performance.now() - (scrolledAt.get(box) ?? -Infinity) < SCROLL_SETTLE_MS;
  const onScroll = (e: Event) => {
    const box = e.target;
    if (!box) return;
    // A box beside the pressed control, such as a text field, does not move it.
    const touched = touch?.path.includes(box) ? touch : null;
    const held = touched !== null && touched.upAt === undefined;
    const released = touched?.dragged && touched.upAt !== undefined && performance.now() - touched.upAt < SCROLL_SETTLE_MS;
    // The last case is a list that coasts on.
    if (!held && !released && !justScrolled(box)) return;
    scrolledAt.set(box, performance.now());
    if (held) touched.scrolling = true;
  };
  // Runs once per scope, the innermost last: that one sees the whole path.
  const onDown = (e: PointerEvent) => {
    if (e.pointerType !== 'touch' && e.pointerType !== 'pen') {
      touch = null;
      return;
    }
    if (!e.isPrimary) return;
    const path = e.composedPath();
    touch = { id: e.pointerId, x: e.clientX, y: e.clientY, path, scrolling: path.some(justScrolled), dragged: false, spent: false };
  };
  const onMove = (e: PointerEvent) => {
    if (!touch || touch.id !== e.pointerId || touch.upAt !== undefined) return;
    if (Math.hypot(e.clientX - touch.x, e.clientY - touch.y) > TAP_SLOP_PX) touch.scrolling = touch.dragged = true;
    if (e.type === 'pointerup') touch.upAt = performance.now();
  };
  // The browser scrolls with this finger now. It is still down, and only touch events tell when it lifts.
  const onCancel = (e: PointerEvent) => {
    if (touch?.id === e.pointerId) touch.dragged = touch.spent = true;
  };
  const onTouchEnd = (e: TouchEvent) => {
    if (touch && touch.upAt === undefined && !e.touches?.length) touch.upAt = performance.now();
  };
  const drop = (e: Event) => {
    if (!touch?.scrolling || touch.spent) return;
    if (touch.upAt !== undefined && performance.now() - touch.upAt > CLICK_AFTER_UP_MS) return;
    if (!e.composedPath().some((n) => n instanceof Element && n.matches(selector))) return;
    e.preventDefault();
    e.stopImmediatePropagation();
  };
  const onClick = (e: MouseEvent) => {
    // detail 0: a key press or a screen reader, never blocked.
    if (e.detail !== 0) drop(e);
    if (touch) touch.spent = true;
  };

  const passive = { capture: true, passive: true };
  // Around `root` too: a drag that starts beside it can scroll it.
  const watched = [
    ['scroll', onScroll],
    ['pointerdown', onDown],
    ['pointermove', onMove],
    ['pointerup', onMove],
    ['pointercancel', onCancel],
    ['touchend', onTouchEnd],
    ['touchcancel', onTouchEnd],
  ] as [string, EventListener][];
  const scopes = rootsAround(root);
  for (const scope of scopes) for (const [type, listener] of watched) scope.addEventListener(type, listener, passive);
  root.addEventListener('click', onClick, true);
  // Voidable sends void-click while it handles the click, so a dropped click has none. This holds for a control that
  // sends it earlier; the touch is not spent by it, for the click still to come.
  root.addEventListener('void-click', drop, true);
  return () => {
    for (const scope of scopes) for (const [type, listener] of watched) scope.removeEventListener(type, listener, true);
    root.removeEventListener('click', onClick, true);
    root.removeEventListener('void-click', drop, true);
  };
}
