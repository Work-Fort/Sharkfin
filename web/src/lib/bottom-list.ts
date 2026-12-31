// SPDX-License-Identifier: Apache-2.0
import { dropRoom, scrollIntoPlace, watchHoverTarget } from './hover-target';

/** This close to the end counts as at the end. */
const NEAR_BOTTOM_PX = 40;
/** This close to the start, older rows are loaded. */
const NEAR_TOP_PX = 200;
/** This long after the last turn of the wheel, or the last scroll that followed it, the reader has stopped. */
const WHEEL_MS = 200;

interface BottomListOptions {
  /** Matches the rows that can hold the reader's place; not those that are on their way out. */
  rows: string;
  /** Whether loadOlder would load anything now. */
  canLoadOlder: () => boolean;
  loadOlder: () => void;
}

/**
 * Scrolls a list as a chat does, with the newest row at the end: at the end it stays there whatever comes or goes,
 * elsewhere the rows in view stay where they are, and near the start it loads older ones. While the mouse is on a row,
 * that row stays under it, also at the end, unless the reader turns the wheel.
 * `content` is the only child of `scroller`, which needs `overflow-anchor: none`.
 */
export function watchBottomList(scroller: HTMLElement, content: HTMLElement, opts: BottomListOptions) {
  let atEnd = true;
  // The rows in view and how far below the top of the list they are. More than one, as any of them may go.
  let places: { row: HTMLElement; top: number }[] = [];
  let size = '';
  // The row under the mouse. `atEnd` then says whether to go back to the end once the mouse has left.
  let held: { row: HTMLElement; top: number } | null = null;
  // Where settle left the list, until the reader scrolls.
  let settledAt: number | undefined;
  // Where the list was when `places` and `held` were last right.
  let knownTop = scroller.scrollTop;
  // Runs while the reader turns the wheel.
  let wheeling: ReturnType<typeof setTimeout> | undefined;
  let wheelingUp = false;

  const currentSize = () => `${scroller.scrollHeight}/${scroller.clientHeight}/${scroller.clientWidth}`;
  const topOf = (row: HTMLElement) => row.getBoundingClientRect().top - scroller.getBoundingClientRect().top;

  /** Takes where the list is now as the reader's place. */
  function remember(): void {
    atEnd = scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight <= NEAR_BOTTOM_PX;
    rememberPlaces();
  }

  function rememberPlaces(): void {
    places = [];
    if (atEnd) return;
    const view = scroller.getBoundingClientRect();
    for (const row of content.querySelectorAll<HTMLElement>(opts.rows)) {
      const rect = row.getBoundingClientRect();
      if (rect.top >= view.bottom) break;
      if (rect.bottom > view.top + 1) places.push({ row, top: rect.top - view.top });
    }
  }

  function loadNearTop(): void {
    if (scroller.clientHeight > 0 && scroller.scrollTop <= NEAR_TOP_PX && opts.canLoadOlder()) opts.loadOlder();
  }

  /**
   * Takes over what the wheel scrolled since `knownTop`, and returns whether it did. The list can change in the same
   * frame, so that onScroll leaves it to settle: going back to the old place would undo the reader's scroll.
   */
  function followWheel(): boolean {
    const by = scroller.scrollTop - knownTop;
    if (!wheeling || by === 0) return false;
    knownTop = scroller.scrollTop;
    if (held) held.top -= by;
    for (const place of places) place.top -= by;
    if (atEnd && by < -NEAR_BOTTOM_PX) remember();
    return true;
  }

  function keepWheeling(): void {
    clearTimeout(wheeling);
    wheeling = setTimeout(() => {
      wheeling = undefined;
      settle();
    }, WHEEL_MS);
  }

  function onWheel(e: WheelEvent): void {
    // With Ctrl it zooms.
    if (e.ctrlKey) return;
    wheelingUp = e.deltaY < 0;
    keepWheeling();
    followWheel();
    // The reader scrolls the list itself, not the room that held a row in place.
    if (held && dropRoom(content)) {
      if (!atEnd) scroller.scrollTop += topOf(held.row) - held.top;
      held.top = topOf(held.row);
      knownTop = scroller.scrollTop;
    }
  }

  /** Puts the list back to the reader's place after its contents or its size changed. */
  function settle(): void {
    if (scroller.clientHeight === 0) return;
    hover.check();
    const wheeled = followWheel();
    if (held) {
      const { row, top } = held;
      if (!wheeling) scrollIntoPlace(scroller, content, () => topOf(row) - top);
      // No room for it: the wheel must be able to reach both ends.
      else if (Math.abs(topOf(row) - top) >= 0.5) scroller.scrollTop += topOf(row) - top;
    } else if (atEnd) {
      if (!wheeling || !wheelingUp) scroller.scrollTop = scroller.scrollHeight;
    } else {
      const place = places.find((p) => p.row.isConnected && p.row.matches(opts.rows));
      if (place) scroller.scrollTop += topOf(place.row) - place.top;
      // Otherwise it is at an end of the list, or everything in view went.
      if (!place || Math.abs(topOf(place.row) - place.top) > 1) remember();
    }
    size = currentSize();
    settledAt = knownTop = scroller.scrollTop;
    if (wheeled) placeChanged();
    loadNearTop();
  }

  function onScroll(): void {
    // The browser moved the list as it changed size; the observer puts it back.
    if (size !== currentSize()) return;
    if (wheeling && scroller.scrollTop !== settledAt) keepWheeling();
    // Its own correction is not a new place: WebKit scrolls to whole pixels only, so that taking the rounded place in
    // each frame of a card's way out would add up.
    if (scroller.scrollTop === settledAt) return;
    settledAt = undefined;
    knownTop = scroller.scrollTop;
    placeChanged();
    loadNearTop();
  }

  /** After the reader scrolled. */
  function placeChanged(): void {
    remember();
    if (!held) return;
    held.top = topOf(held.row);
    // Another row may be under the mouse now, or none.
    hover.recheck();
  }

  function onHover(row: HTMLElement | null): void {
    followWheel();
    if (row) {
      if (held?.row !== row) held = { row, top: topOf(row) };
      return;
    }
    if (!held) return;
    const last = held;
    held = null;
    if (dropRoom(content) && !atEnd && last.row.isConnected) scroller.scrollTop += topOf(last.row) - last.top;
    rememberPlaces();
    settle();
  }

  const hover = watchHoverTarget(scroller, { targetOf: (el) => el.closest<HTMLElement>(opts.rows), onHover });
  scroller.addEventListener('scroll', onScroll, { passive: true });
  scroller.addEventListener('wheel', onWheel, { passive: true });
  const observer = typeof ResizeObserver === 'undefined' ? undefined : new ResizeObserver(settle);
  observer?.observe(scroller);
  observer?.observe(content);

  return {
    settle,
    stop(): void {
      hover.stop();
      clearTimeout(wheeling);
      scroller.removeEventListener('wheel', onWheel);
      scroller.removeEventListener('scroll', onScroll);
      observer?.disconnect();
    },
  };
}
