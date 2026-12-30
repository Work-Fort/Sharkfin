// SPDX-License-Identifier: Apache-2.0
// Sorting the rows of a list by dragging them with the mouse. Touch keeps scrolling the list: rows have a menu for that.

/** A press that moved this far is dragging the row, not clicking it. */
const DRAG_SLOP_PX = 5;

interface RowDragOptions {
  /** The rows that can be dragged. */
  row: string;
  /** Controls in a row, which keep their own press. */
  controls: string;
  /** The rows that `row` can be sorted among, itself included. */
  siblings: (row: HTMLElement) => HTMLElement[];
  onDrop: (row: HTMLElement, target: HTMLElement, place: 'before' | 'after') => void;
}

/**
 * Lets the rows inside `root` be dragged among their siblings. The dragged row has `data-dragging`, and the one it would
 * land beside `data-drop="before"` or `"after"`. Escape cancels. Returns the function that removes it.
 */
export function watchRowDrag(root: HTMLElement, opts: RowDragOptions): () => void {
  let press: { id: number; x: number; y: number; row: HTMLElement; dragging: boolean } | null = null;
  let drop: { target: HTMLElement; place: 'before' | 'after' } | null = null;
  /** The press became a drag, so the click that ends it is not one. */
  let dragged = false;

  const mark = (next: typeof drop) => {
    if (drop && drop.target !== next?.target) drop.target.removeAttribute('data-drop');
    next?.target.setAttribute('data-drop', next.place);
    drop = next;
  };
  const finish = () => {
    press?.row.removeAttribute('data-dragging');
    mark(null);
    press = null;
  };

  /** Where the row would land with the pointer at this point: nowhere when that is outside the list or changes nothing. */
  const dropAt = (row: HTMLElement, x: number, y: number): typeof drop => {
    const rows = opts.siblings(row);
    const boxes = rows.map((r) => r.getBoundingClientRect());
    const first = boxes[0];
    const last = boxes[boxes.length - 1];
    if (!first || !last || x < first.left || x > first.right || y < first.top - first.height || y > last.bottom + last.height) {
      return null;
    }
    const from = rows.indexOf(row);
    // The gap the pointer is nearest to: gap i is before row i.
    const below = boxes.findIndex((b) => y < b.top + b.height / 2);
    const gap = below < 0 ? rows.length : below;
    if (from < 0 || gap === from || gap === from + 1) return null;
    return gap < rows.length ? { target: rows[gap]!, place: 'before' } : { target: rows[gap - 1]!, place: 'after' };
  };

  const onDown = (e: PointerEvent) => {
    finish();
    dragged = false;
    if (e.pointerType !== 'mouse' || e.button !== 0) return;
    for (const node of e.composedPath()) {
      if (node === root) return;
      if (!(node instanceof HTMLElement)) continue;
      if (node.matches(opts.controls)) return;
      if (!node.matches(opts.row)) continue;
      press = { id: e.pointerId, x: e.clientX, y: e.clientY, row: node, dragging: false };
      return;
    }
  };
  const onMove = (e: PointerEvent) => {
    if (!press || press.id !== e.pointerId) return;
    if (!press.dragging) {
      if (Math.hypot(e.clientX - press.x, e.clientY - press.y) <= DRAG_SLOP_PX) return;
      press.dragging = dragged = true;
      press.row.setAttribute('data-dragging', '');
    }
    mark(dropAt(press.row, e.clientX, e.clientY));
  };
  const onUp = (e: PointerEvent) => {
    if (!press || press.id !== e.pointerId) return;
    const { row, dragging } = press;
    // The list may have changed or scrolled since the last move.
    const at = dragging && row.isConnected ? dropAt(row, e.clientX, e.clientY) : null;
    finish();
    if (at) opts.onDrop(row, at.target, at.place);
  };
  const onClick = (e: MouseEvent) => {
    if (!dragged || e.detail === 0) return;
    dragged = false;
    e.preventDefault();
    e.stopImmediatePropagation();
  };
  const onKeyDown = (e: KeyboardEvent) => {
    if (e.key !== 'Escape' || !press?.dragging) return;
    e.preventDefault();
    e.stopImmediatePropagation();
    finish();
  };
  /** The browser would select the names, or drag a selection. */
  const onNative = (e: Event) => {
    if (press) e.preventDefault();
  };

  const listeners: [EventTarget, string, EventListener][] = [
    [root, 'pointerdown', onDown as EventListener],
    [root, 'selectstart', onNative],
    [root, 'dragstart', onNative],
    // On the window: the pointer can leave the list.
    [window, 'pointermove', onMove as EventListener],
    [window, 'pointerup', onUp as EventListener],
    [window, 'pointercancel', finish],
    [window, 'blur', finish],
    [window, 'click', onClick as EventListener],
    [window, 'keydown', onKeyDown as EventListener],
  ];
  for (const [target, type, listener] of listeners) target.addEventListener(type, listener, true);
  return () => {
    finish();
    for (const [target, type, listener] of listeners) target.removeEventListener(type, listener, true);
  };
}
