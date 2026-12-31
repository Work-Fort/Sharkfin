// SPDX-License-Identifier: Apache-2.0
import { dropRoom, scrollIntoPlace, watchHoverTarget } from './hover-target';

/** This close to the end counts as at the end. */
const NEAR_BOTTOM_PX = 40;
/** This close to the start, older rows are loaded. */
const NEAR_TOP_PX = 200;
/** This long after the last turn of the wheel, or the last scroll that followed it, the reader has stopped. */
const WHEEL_MS = 300;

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
  // Where the list was when `places` and `held` were last right, while the wheel scrolls it.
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
    if (atEnd && !(wheeling && wheelingUp)) return;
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

  /** The row that keeps its place: the one under the mouse, or else the first in view that is still there. */
  const anchor = () => held ?? places.find((p) => p.row.isConnected && p.row.matches(opts.rows));
  /** How far `place` is below where it was. */
  const offset = (place: { row: HTMLElement; top: number } | null | undefined) => (place ? topOf(place.row) - place.top : 0);

  // WebKit scrolls a turn of the wheel over many frames, and setting scrollTop ends that, even to the value it has. So
  // these two only set it when there is something to change.
  function scrollBy(by: number): void {
    if (Math.abs(by) >= 0.5) scroller.scrollTop += by;
  }

  function scrollToEnd(): void {
    if (scroller.scrollHeight - scroller.clientHeight - scroller.scrollTop >= 1) scroller.scrollTop = scroller.scrollHeight;
  }

  /** What the list looks like now is known: the next scroll from here is the reader's. */
  function noteSettled(): void {
    size = currentSize();
    settledAt = knownTop = scroller.scrollTop;
  }

  /** Takes over what the wheel scrolled since `knownTop`, as the list can change before the scroll event comes. */
  function followWheel(): void {
    const by = scroller.scrollTop - knownTop;
    knownTop = scroller.scrollTop;
    if (by === 0) return;
    if (held) held.top -= by;
    for (const place of places) place.top -= by;
  }

  function keepWheeling(): void {
    clearTimeout(wheeling);
    wheeling = setTimeout(stopWheeling, WHEEL_MS);
  }

  function onWheel(e: WheelEvent): void {
    // With Ctrl it zooms.
    if (e.ctrlKey || e.deltaY === 0) return;
    const started = !wheeling || wheelingUp !== e.deltaY < 0;
    wheelingUp = e.deltaY < 0;
    keepWheeling();
    // On the way up the end no longer holds the list.
    if (started && size === currentSize()) rememberPlaces();
  }

  /** Scrolls instead of the room that settleWheeling gave the list, which leaves the rows where they are. */
  function scrollForRoom(): void {
    const place = anchor();
    const before = place && topOf(place.row);
    if (!dropRoom(content)) return;
    if (place) scrollBy(topOf(place.row) - before!);
    noteSettled();
    placeChanged();
  }

  function stopWheeling(): void {
    followWheel();
    wheeling = undefined;
    const hadRoom = Boolean(content.style.paddingBottom || content.style.marginTop);
    // Before the room goes: the reader may have scrolled to the end of it.
    remember();
    if (!hadRoom) return;
    if (atEnd) {
      dropRoom(content);
      scrollToEnd();
      if (held) held.top = topOf(held.row);
      noteSettled();
    } else {
      scrollForRoom();
    }
    loadNearTop();
  }

  /** Keeps the rows in place while the wheel scrolls them: by moving the content, not by scrolling. */
  function settleWheeling(): void {
    followWheel();
    if (atEnd && !wheelingUp) {
      scrollToEnd();
      if (held) held.top = topOf(held.row);
    } else {
      const by = offset(anchor());
      if (Math.abs(by) >= 0.5) content.style.marginTop = `${(parseFloat(getComputedStyle(content).marginTop) || 0) - by}px`;
      if (Math.abs(offset(anchor())) > 1) remember();
    }
    noteSettled();
    reachTop();
  }

  /** Near the start the wheel must get to the rows that the room keeps out of reach. */
  function reachTop(): void {
    if (wheeling && wheelingUp && content.style.marginTop && scroller.scrollTop <= NEAR_TOP_PX) scrollForRoom();
    loadNearTop();
  }

  /** Puts the list back to the reader's place after its contents or its size changed. */
  function settle(): void {
    if (scroller.clientHeight === 0) return;
    // Not the row that comes under the mouse instead: holding that one would keep the list off its end.
    if (held && !(held.row.isConnected && held.row.matches(opts.rows))) hover.release();
    if (wheeling) {
      settleWheeling();
      return;
    }
    if (held) {
      const place = held;
      scrollIntoPlace(scroller, content, () => offset(place));
    } else if (atEnd) {
      scrollToEnd();
    } else {
      const place = anchor();
      scrollBy(offset(place));
      // Otherwise it is at an end of the list, or everything in view went.
      if (!place || Math.abs(offset(place)) > 1) remember();
    }
    noteSettled();
    loadNearTop();
  }

  function onScroll(): void {
    // The browser moved the list as it changed size; the observer puts it back.
    if (size !== currentSize()) return;
    // Its own correction is not a new place: WebKit scrolls to whole pixels only, so that taking the rounded place in
    // each frame of a card's way out would add up.
    if (scroller.scrollTop === settledAt) return;
    if (wheeling) keepWheeling();
    settledAt = undefined;
    knownTop = scroller.scrollTop;
    placeChanged();
    reachTop();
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
    if (row) {
      if (held?.row !== row) held = { row, top: topOf(row) };
      return;
    }
    if (!held) return;
    const last = held;
    held = null;
    // The wheel moved it off the row, and has not come to rest.
    if (wheeling) {
      rememberPlaces();
      return;
    }
    if (dropRoom(content) && !atEnd && last.row.isConnected) scrollBy(offset(last));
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
