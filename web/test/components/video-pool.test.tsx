// SPDX-License-Identifier: Apache-2.0
// The bounded pool of live video pipelines: at most three inline videos hold a src, a press on one without a src takes a
// slot from the oldest paused one, a playing video is never evicted, and Expand leaves one pipeline for the clip.
import { describe, it, expect, vi, afterEach } from 'vitest';
import { render } from '@solidjs/web';
import '@voidable/ui';
import type { Attachment } from '@workfort/sharkfin-client';
import { MessageAttachments } from '../../src/components/attachments';
import { flushPromises } from '../helpers';

const disposers: Array<() => void> = [];
afterEach(() => {
  while (disposers.length > 0) disposers.pop()!();
  vi.restoreAllMocks();
  delete (globalThis as { IntersectionObserver?: unknown }).IntersectionObserver;
});

const later = (ms: number) => new Date(Date.now() + ms).toISOString();
const clip = (n: number): Attachment => ({
  id: `v${n}`,
  filename: `clip ${n}.mp4`,
  contentType: 'video/mp4',
  sizeBytes: 10,
  width: 1280,
  height: 720,
  inline: true,
  url: `http://h/media/v${n}?n=0`,
  urlExpiresAt: later(600_000),
});

function setup(attachments: Attachment[]) {
  const container = document.createElement('div');
  container.className = 'sf-messages';
  document.body.appendChild(container);
  const dispose = render(() => <MessageAttachments attachments={attachments} group="message-1" />, container);
  disposers.push(() => {
    dispose();
    container.remove();
  });
  const videos = () => [...container.querySelectorAll<HTMLVideoElement>('.sf-media-player > void-player > video')];
  const withSrc = () => [...document.querySelectorAll<HTMLVideoElement>('video[src]')];
  return { el: container, videos, withSrc };
}

interface FakeObserver {
  cb: IntersectionObserverCallback;
  targets: Element[];
  options?: IntersectionObserverInit;
  disconnected: boolean;
}

/** An IntersectionObserver that reports only what a test tells it to; returns the observers made. */
function fakeObservers(): FakeObserver[] {
  const observers: FakeObserver[] = [];
  (globalThis as { IntersectionObserver?: unknown }).IntersectionObserver = class {
    self: FakeObserver;
    constructor(cb: IntersectionObserverCallback, options?: IntersectionObserverInit) {
      this.self = { cb, targets: [], options, disconnected: false };
      observers.push(this.self);
    }
    observe(t: Element) {
      this.self.targets.push(t);
    }
    unobserve(t: Element) {
      this.self.targets = this.self.targets.filter((x) => x !== t);
    }
    disconnect() {
      this.self.targets = [];
      this.self.disconnected = true;
    }
  };
  return observers;
}
const entry = (target: Element, isIntersecting: boolean) => ({ isIntersecting, target }) as IntersectionObserverEntry;
const report = (o: FakeObserver, ...entries: IntersectionObserverEntry[]) => o.cb(entries, {} as IntersectionObserver);
const labels = (vs: HTMLVideoElement[]) => vs.map((v) => v.getAttribute('aria-label'));

/** Gives a video a playback state jsdom doesn't have; play() and pause() fire their events as a browser's do. */
function fake(media: HTMLVideoElement, time = 0) {
  const state = { time, paused: true };
  Object.defineProperty(media, 'currentTime', { configurable: true, get: () => state.time, set: (t: number) => (state.time = t) });
  Object.defineProperty(media, 'paused', { configurable: true, get: () => state.paused });
  Object.defineProperty(media, 'ended', { configurable: true, get: () => false });
  Object.defineProperty(media, 'videoWidth', { configurable: true, get: () => 1280 });
  Object.defineProperty(media, 'videoHeight', { configurable: true, get: () => 720 });
  media.play = vi.fn(() => {
    if (state.paused) {
      state.paused = false;
      media.dispatchEvent(new Event('play'));
    }
    return Promise.resolve();
  });
  media.pause = vi.fn(() => {
    if (state.paused) return;
    state.paused = true;
    media.dispatchEvent(new Event('pause'));
  });
  return state;
}

/** The play button over a video without a src: its own controls can't play it. */
const resumeButton = (v: HTMLVideoElement) => v.parentElement!.querySelector<HTMLButtonElement>(':scope > .sf-video-resume');
const press = (v: HTMLVideoElement) => {
  const button = resumeButton(v);
  expect(button, 'a play button over a video without a src').not.toBeNull();
  button!.click();
};
const show = (lb: Element, reason = 'trigger') => lb.dispatchEvent(new CustomEvent('void-show', { detail: { reason } }));
const hide = (lb: Element, reason = 'escape') => lb.dispatchEvent(new CustomEvent('void-hide', { detail: { reason } }));

describe('the video decoder pool', () => {
  it('attaches a src to at most three of eight inline videos', () => {
    const { videos, withSrc } = setup([1, 2, 3, 4, 5, 6, 7, 8].map(clip));
    expect(videos()).toHaveLength(8);
    expect(withSrc().length).toBeLessThanOrEqual(3);
    expect(withSrc().length).toBeGreaterThan(0);
  });

  it('a press on the play button of a video without a src takes the slot of the oldest paused one, and plays', async () => {
    const { videos, withSrc } = setup([1, 2, 3, 4, 5, 6, 7, 8].map(clip));
    for (const v of videos()) fake(v);
    const [first] = withSrc();
    // Only the videos without a src have one.
    expect(resumeButton(first!)).toBeNull();
    const idle = videos().find((v) => !v.hasAttribute('src'))!;
    expect(resumeButton(idle)!.getAttribute('aria-label')).toMatch(/^Play clip \d\.mp4$/);
    press(idle);
    expect(idle.getAttribute('src')).toMatch(/\/media\/v\d\?n=0/);
    expect(first!.hasAttribute('src')).toBe(false);
    expect(withSrc().length).toBeLessThanOrEqual(3);
    expect(idle.play).toHaveBeenCalledTimes(1);
    expect(idle.paused).toBe(false);
    await flushPromises();
    expect(resumeButton(idle)).toBeNull();
    expect(resumeButton(first!)).not.toBeNull();
  });

  it('a play from code on a video without a src takes a slot and plays', async () => {
    const { videos, withSrc } = setup([1, 2, 3, 4, 5].map(clip));
    for (const v of videos()) fake(v);
    const idle = videos().find((v) => !v.hasAttribute('src'))!;
    void idle.play();
    await flushPromises();
    expect(idle.hasAttribute('src')).toBe(true);
    expect(withSrc().length).toBeLessThanOrEqual(3);
    expect(idle.paused).toBe(false);
  });

  it('keeps the place and the size of a released video, and goes back there', () => {
    const { videos, withSrc } = setup([1, 2, 3, 4].map(clip));
    const states = videos().map((v) => fake(v));
    const first = withSrc()[0]!;
    states[videos().indexOf(first)]!.time = 7.5;
    press(videos().find((v) => !v.hasAttribute('src'))!);
    expect(first.hasAttribute('src')).toBe(false);
    expect(first.getAttribute('width')).toBe('1280');
    expect(first.getAttribute('height')).toBe('720');
    // A deliberate release is no failure.
    first.dispatchEvent(new Event('error'));
    first.dispatchEvent(new Event('emptied'));
    expect(first.closest('.sf-media-player')!.hasAttribute('data-failed')).toBe(false);

    press(first);
    expect(first.hasAttribute('src')).toBe(true);
    // Once it can seek.
    first.dispatchEvent(new Event('loadedmetadata'));
    expect(first.currentTime).toBe(7.5);
  });

  it('gives the newest video coming into view a slot, and releases a paused video that leaves it', () => {
    const observers = fakeObservers();
    const { videos, withSrc } = setup([1, 2, 3, 4].map(clip));
    // Only what is in view counts: an offscreen clip doesn't hoard a slot an extra screen away.
    expect(observers[0]!.options?.rootMargin).toBe('0px');
    const toggle = (i: number, on: boolean) => {
      const o = observers.find((x) => x.targets.some((t) => t.contains(videos()[i]!)))!;
      report(o, entry(o.targets.find((t) => t.contains(videos()[i]!))!, on));
    };
    for (const v of videos()) fake(v);
    expect(withSrc()).toHaveLength(0);
    for (let i = 0; i < 4; i++) toggle(i, true);
    // The newest clip, at the bottom, takes the slot of the oldest paused one.
    expect(withSrc()).toEqual(videos().slice(1, 4));
    // A paused clip leaves the view: it lets go, and the one still in view that waits takes its slot.
    toggle(1, false);
    expect(videos()[1]!.hasAttribute('src')).toBe(false);
    expect(videos()[0]!.hasAttribute('src')).toBe(true);
    expect(withSrc()).toHaveLength(3);
  });

  // Browsers call the observers of one frame in any order, and which clips load must not depend on it.
  it('loads the newest clips in view, whatever order the browser reports them in', () => {
    const observers = fakeObservers();
    const { videos, withSrc } = setup([1, 2, 3, 4, 5].map(clip));
    for (const v of videos()) fake(v);
    // One frame: every clip comes into view, the newest reported first, through one observer or several.
    for (const o of [...observers].reverse()) report(o, ...[...o.targets].reverse().map((t) => entry(t, true)));
    expect(labels(withSrc())).toEqual(['clip 3.mp4', 'clip 4.mp4', 'clip 5.mp4']);
  });

  it('frees the slots of clips leaving the view before those entering ask for one', () => {
    const observers = fakeObservers();
    const { videos, withSrc } = setup([1, 2, 3, 4, 5].map(clip));
    for (const v of videos()) fake(v);
    expect(observers, 'one observer for the pane').toHaveLength(1);
    const [o] = observers;
    const t = [...o!.targets];
    report(o!, entry(t[0]!, true), entry(t[1]!, true), entry(t[2]!, true));
    const kept = vi.spyOn(videos()[2]!, 'load');
    // One frame: 4 and 5 come in, reported before 1 and 2 leave. 3 stays, and must not be evicted on the way.
    report(o!, entry(t[4]!, true), entry(t[3]!, true), entry(t[0]!, false), entry(t[1]!, false));
    expect(labels(withSrc())).toEqual(['clip 3.mp4', 'clip 4.mp4', 'clip 5.mp4']);
    expect(kept).not.toHaveBeenCalled();
    // Several entries for one clip: the last one counts.
    report(o!, entry(t[4]!, false), entry(t[4]!, true), entry(t[3]!, true), entry(t[3]!, false));
    expect(labels(withSrc())).toEqual(['clip 3.mp4', 'clip 5.mp4']);
  });

  it('lets go of the observer with the last clip, and ignores what it still reports', () => {
    const observers = fakeObservers();
    const { videos, withSrc } = setup([1, 2].map(clip));
    for (const v of videos()) fake(v);
    const [o] = observers;
    const gone = [...o!.targets];
    disposers.pop()!();
    expect(o!.disconnected).toBe(true);
    report(o!, ...gone.map((t) => entry(t, true)));
    expect(withSrc()).toHaveLength(0);
    // A new pane gets an observer of its own.
    setup([clip(3)]);
    expect(observers).toHaveLength(2);
  });

  it('Expand leaves one live pipeline for the clip, and gives the inline video back at the gallery time', async () => {
    const { el, videos } = setup([clip(1)]);
    const small = videos()[0]!;
    const state = fake(small, 3);
    expect(small.hasAttribute('src')).toBe(true);
    const lb = el.querySelector('.sf-media-player void-lightbox')!;
    show(lb);
    const big = el.querySelector<HTMLVideoElement>('.sf-video-lightbox video')!;
    expect(big.getAttribute('src')).toBe('http://h/media/v1?n=0');
    expect(small.hasAttribute('src')).toBe(false);
    expect(document.querySelectorAll('video[src]')).toHaveLength(1);
    Object.defineProperty(big, 'currentTime', { configurable: true, get: () => 9, set: () => {} });
    hide(lb);
    await flushPromises();
    expect(el.querySelector('.sf-video-lightbox video')).toBeNull();
    // The large player let go of its pipeline as it went, before the inline one took its src back.
    expect(big.hasAttribute('src')).toBe(false);
    expect(small.getAttribute('src')).toBe('http://h/media/v1?n=0');
    // What the closed large player reports then is no failure.
    big.dispatchEvent(new Event('error'));
    expect(el.querySelector('.sf-media-player')!.hasAttribute('data-failed')).toBe(false);
    small.dispatchEvent(new Event('loadedmetadata'));
    expect(state.time).toBe(9);
  });
});
