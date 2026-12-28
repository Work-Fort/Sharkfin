// SPDX-License-Identifier: Apache-2.0
/**
 * A bounded pool of live video pipelines. Every `<video>` with a `src` holds a decoder pipeline (in WebKitGTK a
 * GStreamer pipeline, with a hardware decoder and a GL sink), and a channel with many clips in its scrollback would
 * otherwise keep one open for each of them: Scope Desktop ran out of decoders and showed green or frozen frames.
 *
 * Chat's inline players (a message's videos, a question's videos) attach their `src` only while they hold one of at
 * most {@link MAX_LIVE_VIDEOS} slots:
 * - A clip that comes into the viewport takes a free slot, or else that of the least recently used clip that is paused
 *   and not shown large: what scrolled in last (the newest clip at the bottom of a chat) is what shows. When every
 *   slot is busy it waits, and takes the next one freed; it never goes over {@link MAX_LIVE_VIDEOS}.
 * - A clip the person wants to play (its play button, a play from code) takes a slot at once, evicting the
 *   least recently used clip that is paused and not shown large.
 * - A clip that leaves the viewport while paused, or is evicted, lets go: it keeps where it was (and its size), takes
 *   its `src` away and lets the browser close the pipeline. It comes back where it was when it gets a slot again.
 * - A playing clip, and one shown large in a gallery, is never evicted.
 * - A clip whose slot is lent (its gallery shows it with a player of its own) keeps the slot but not its `src`, so the
 *   clip has one pipeline, the gallery's.
 */

/** The most `<video>` elements with a `src` at once (the gallery's large player counts through the slot it borrows). */
export const MAX_LIVE_VIDEOS = 3;

/** Where a released clip was, and its size, to come back to. */
export interface SavedPlayback {
  time: number;
  width: number;
  height: number;
  duration: number;
}

export interface VideoSlot {
  /** Whether the clip holds a slot. */
  live(): boolean;
  /** Whether the clip's `src` was taken away on purpose: errors and `emptied` then mean nothing. */
  released(): boolean;
  /** Where the clip was when it let go, until it comes back. */
  saved(): SavedPlayback | null;
  /** The clip came near the viewport, or left it. */
  setNear(near: boolean): void;
  /** The person wants the clip: it takes a slot at once. Returns whether it holds one. */
  claim(): boolean;
  /** Shown large (a gallery shows this very element): never evicted while pinned. */
  setPinned(pinned: boolean): void;
  /**
   * The gallery shows the clip with a player of its own: the slot stays the clip's, its `src` goes. Given back, the
   * clip carries on from `time`.
   */
  lend(): void;
  giveBack(time?: number): void;
  /** The link changed: a live clip changes to it. */
  refresh(): void;
  /** The player leaves the page. */
  dispose(): void;
}

interface Entry {
  video: HTMLVideoElement;
  src: () => string | undefined;
  near: boolean;
  pinned: boolean;
  lent: boolean;
  live: boolean;
  waiting: boolean;
  released: boolean;
  saved: SavedPlayback | null;
  onChange?: (live: boolean) => void;
}

const entries = new WeakMap<HTMLVideoElement, Entry>();

/** Where a pooled clip is now: a released clip, or one still waiting to seek to where it was, reports its saved position. */
export function playbackTime(video: HTMLVideoElement): number {
  const e = entries.get(video);
  if (e?.saved && (!video.hasAttribute('src') || video.readyState < 1)) return e.saved.time;
  return Number.isFinite(video.currentTime) ? video.currentTime : 0;
}

/** The clips holding a slot, least recently used first. */
const live: Entry[] = [];
/** The clips near the viewport waiting for a slot, in the order they asked. */
const waiting: Entry[] = [];

function remove<T>(list: T[], item: T): void {
  const i = list.indexOf(item);
  if (i >= 0) list.splice(i, 1);
}

function playing(e: Entry): boolean {
  return !e.video.paused && !e.video.ended;
}

/** Whether the clip must keep its slot. */
function busy(e: Entry): boolean {
  return e.pinned || e.lent || playing(e);
}

function attach(e: Entry): void {
  const url = e.src();
  if (!url || e.lent) return;
  if (e.video.getAttribute('src') === url) return;
  e.released = false;
  e.video.src = url;
  const saved = e.saved;
  if (!saved || !(saved.time > 0)) return;
  // Once it can seek. Not before: Chromium then keeps the position the element had before it let go.
  const restore = () => {
    if (e.saved !== saved || e.video.getAttribute('src') !== url) return;
    if (Math.abs(e.video.currentTime - saved.time) > 0.01) e.video.currentTime = saved.time;
  };
  e.video.addEventListener('loadedmetadata', restore, { once: true });
}

/** Takes the clip's `src` away, keeping where it was and its size. */
function detach(e: Entry): void {
  const v = e.video;
  if (!v.hasAttribute('src')) return;
  const width = v.videoWidth || e.saved?.width || 0;
  const height = v.videoHeight || e.saved?.height || 0;
  const duration = Number.isFinite(v.duration) ? v.duration : (e.saved?.duration ?? NaN);
  // Where it is once it has metadata, 0 too (a clip sought back to its start stays there); before that, where it was.
  const time = v.readyState >= 1 && Number.isFinite(v.currentTime) ? v.currentTime : (e.saved?.time ?? 0);
  e.saved = { time, width, height, duration };
  // Keeps its frame, in the shape the clip showed: without a picture the element would take the shape of its
  // attributes (or 300×150 without any) and the list would jump.
  if (width && height) {
    v.setAttribute('width', String(width));
    v.setAttribute('height', String(height));
  }
  e.released = true;
  if (!v.paused) v.pause();
  v.removeAttribute('src');
  // Lets the browser close the pipeline now rather than when the element is collected.
  try {
    v.load();
  } catch {
    // jsdom.
  }
  // The load drops the events the element had queued, the "pause" of a clip just paused among them: without it
  // <void-player> would take the clip for playing and start it again once its src is back.
  v.dispatchEvent(new Event('pause'));
}

function take(e: Entry): void {
  remove(waiting, e);
  e.waiting = false;
  e.live = true;
  live.push(e);
  attach(e);
  e.onChange?.(true);
}

/** Frees the clip's slot and hands it to a clip waiting for one. */
function release(e: Entry, handOn = true): void {
  if (!e.live) return;
  remove(live, e);
  e.live = false;
  detach(e);
  e.onChange?.(false);
  if (e.near) {
    // Still in view (evicted): it comes back with the next free slot.
    e.waiting = true;
    if (!waiting.includes(e)) waiting.push(e);
  }
  if (handOn) offer();
}

function offer(): void {
  while (live.length < MAX_LIVE_VIDEOS && waiting.length > 0) take(waiting.shift()!);
}

let offerScheduled = false;

/**
 * Hands out free slots once the current synchronous work is done. A list that goes away disposes its clips one by one:
 * offering at each would open a pipeline for a sibling that is about to go too.
 */
function scheduleOffer(): void {
  if (offerScheduled) return;
  offerScheduled = true;
  queueMicrotask(() => {
    offerScheduled = false;
    offer();
  });
}

/**
 * How a clip takes a slot when none is free: `wait` for one, take that of the least recently used `idle` clip (paused,
 * not shown large) or wait when every slot is busy, or `force` it (what the person asked for), over the limit when
 * every slot is busy.
 */
type Acquire = 'wait' | 'idle' | 'force';

/** A slot for the clip: a free one, or, as `mode` says, that of the least recently used clip that can let go. */
function acquire(e: Entry, mode: Acquire): boolean {
  if (e.live) {
    // Most recently used now.
    remove(live, e);
    live.push(e);
    return true;
  }
  while (live.length >= MAX_LIVE_VIDEOS) {
    const victim = mode === 'wait' ? undefined : live.find((x) => !busy(x));
    if (!victim) break;
    release(victim, false);
  }
  if (live.length >= MAX_LIVE_VIDEOS && mode !== 'force') {
    e.waiting = true;
    if (!waiting.includes(e)) waiting.push(e);
    return false;
  }
  // With every slot busy (playing, or shown large), what the person asked for comes first.
  take(e);
  return true;
}

/** The clip is no longer busy: away from the viewport, it lets go. */
function settle(e: Entry): void {
  if (e.live && !e.near && !busy(e)) release(e);
}

/**
 * Puts an inline player's video in the pool. `src` is its link; the pool sets and removes the element's `src`
 * attribute itself, which nothing else may set. The clip waits for {@link VideoSlot.setNear} or
 * {@link VideoSlot.claim} before it gets a slot.
 */
export function poolVideo(
  video: HTMLVideoElement,
  src: () => string | undefined,
  onChange?: (live: boolean) => void,
): VideoSlot {
  const e: Entry = { video, src, near: false, pinned: false, lent: false, live: false, waiting: false, released: false, saved: null, onChange };

  entries.set(video, e);

  // A play from code on a clip without a src: it plays once the src is back. (The native controls of a clip without a
  // src don't play, and Chromium's keep the press to themselves: the player shows a play button of its own instead.)
  const onPlay = () => {
    if (e.live || e.lent) return;
    if (claim()) void Promise.resolve(video.play()).catch(() => {});
  };
  const onIdle = () => settle(e);
  video.addEventListener('play', onPlay);
  video.addEventListener('pause', onIdle);
  video.addEventListener('ended', onIdle);

  function claim(): boolean {
    if (e.lent) return true;
    return acquire(e, 'force');
  }

  return {
    live: () => e.live,
    released: () => e.released,
    saved: () => e.saved,
    setNear(near) {
      if (e.near === near) return;
      e.near = near;
      if (near) {
        if (!e.live) acquire(e, 'idle');
      } else {
        remove(waiting, e);
        e.waiting = false;
        settle(e);
      }
    },
    claim,
    setPinned(pinned) {
      if (e.pinned === pinned) return;
      e.pinned = pinned;
      if (pinned) acquire(e, 'force');
      else settle(e);
    },
    lend() {
      if (e.lent) return;
      // Lent first, so a clip that was waiting gets the slot (the gallery's player needs it) without its own src.
      e.lent = true;
      acquire(e, 'force');
      detach(e);
    },
    giveBack(time) {
      if (!e.lent) return;
      e.lent = false;
      if (time !== undefined && Number.isFinite(time)) {
        e.saved = { ...(e.saved ?? { width: 0, height: 0, duration: NaN }), time };
      }
      if (e.live) attach(e);
      settle(e);
    },
    refresh() {
      if (e.live) attach(e);
    },
    dispose() {
      video.removeEventListener('play', onPlay);
      video.removeEventListener('pause', onIdle);
      video.removeEventListener('ended', onIdle);
      remove(waiting, e);
      e.near = false;
      e.lent = false;
      e.pinned = false;
      e.onChange = undefined;
      if (e.live) {
        remove(live, e);
        e.live = false;
        detach(e);
        scheduleOffer();
      }
    },
  };
}

/** How many clips hold a slot (for tests). */
export function liveVideoCount(): number {
  return live.length;
}
