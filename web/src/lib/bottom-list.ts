// SPDX-License-Identifier: Apache-2.0
import { dropRoom, scrollIntoPlace, watchHoverTarget } from './hover-target';

/** This close to the end counts as at the end. */
const NEAR_BOTTOM_PX = 40;
/** This close to the start, older rows are loaded. */
const NEAR_TOP_PX = 200;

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
 * that row stays under it, also at the end.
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

  /** Puts the list back to the reader's place after its contents or its size changed. */
  function settle(): void {
    if (scroller.clientHeight === 0) return;
    hover.check();
    if (held) {
      const { row, top } = held;
      scrollIntoPlace(scroller, content, () => topOf(row) - top);
    } else if (atEnd) {
      scroller.scrollTop = scroller.scrollHeight;
    } else {
      const place = places.find((p) => p.row.isConnected && p.row.matches(opts.rows));
      if (place) scroller.scrollTop += topOf(place.row) - place.top;
      // Otherwise it is at an end of the list, or everything in view went.
      if (!place || Math.abs(topOf(place.row) - place.top) > 1) remember();
    }
    size = currentSize();
    settledAt = scroller.scrollTop;
    loadNearTop();
  }

  function onScroll(): void {
    // The browser moved the list as it changed size; the observer puts it back.
    if (size !== currentSize()) return;
    // Its own correction is not a new place: WebKit scrolls to whole pixels only, so that taking the rounded place in
    // each frame of a card's way out would add up.
    if (scroller.scrollTop === settledAt) return;
    settledAt = undefined;
    remember();
    if (held) {
      held.top = topOf(held.row);
      // Another row may be under the mouse now, or none.
      hover.recheck();
    }
    loadNearTop();
  }

  function onHover(row: HTMLElement | null): void {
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
  const observer = typeof ResizeObserver === 'undefined' ? undefined : new ResizeObserver(settle);
  observer?.observe(scroller);
  observer?.observe(content);

  return {
    settle,
    stop(): void {
      hover.stop();
      scroller.removeEventListener('scroll', onScroll);
      observer?.disconnect();
    },
  };
}
