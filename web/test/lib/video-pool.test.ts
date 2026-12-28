// SPDX-License-Identifier: Apache-2.0
import { afterEach, describe, expect, it } from 'vitest';
import { MAX_LIVE_VIDEOS, liveVideoCount, poolVideo, type VideoSlot } from '../../src/lib/video-pool';

const slots: VideoSlot[] = [];
afterEach(() => {
  while (slots.length > 0) slots.pop()!.dispose();
});

/** A video whose paused state the test sets, and a slot for it in the pool. */
function clip(n: number) {
  const video = document.createElement('video');
  let paused = true;
  Object.defineProperty(video, 'paused', { configurable: true, get: () => paused });
  Object.defineProperty(video, 'ended', { configurable: true, get: () => false });
  const changes: boolean[] = [];
  const slot = poolVideo(video, () => `http://h/media/v${n}`, (live) => changes.push(live));
  slots.push(slot);
  return {
    video,
    slot,
    changes,
    play() {
      paused = false;
    },
    pause() {
      paused = true;
      video.dispatchEvent(new Event('pause'));
    },
  };
}

describe('the video pool', () => {
  it('gives free slots to clips coming into the viewport', () => {
    const clips = [1, 2, 3].map(clip);
    for (const c of clips) c.slot.setNear(true);
    expect(MAX_LIVE_VIDEOS).toBe(3);
    expect(liveVideoCount()).toBe(3);
    expect(clips.map((c) => c.video.hasAttribute('src'))).toEqual([true, true, true]);
    expect(clips[0]!.changes).toEqual([true]);
  });

  it('gives a clip coming into the viewport the slot of the least recently used paused clip', async () => {
    // Three older paused clips hold every slot; the newest, at the bottom of the chat, scrolls in.
    const [a, b, c, d] = [1, 2, 3, 4].map(clip);
    for (const x of [a, b, c]) x!.slot.setNear(true);
    d!.slot.setNear(true);
    expect([a, b, c, d].map((x) => x!.video.hasAttribute('src'))).toEqual([false, true, true, true]);
    expect(liveVideoCount()).toBe(3);
    expect(a!.changes).toEqual([true, false]);
    // Still in view, the evicted clip comes back with the next free slot.
    slots.splice(slots.indexOf(b!.slot), 1);
    b!.slot.dispose();
    await Promise.resolve();
    expect(a!.video.hasAttribute('src')).toBe(true);
    expect(liveVideoCount()).toBe(3);
  });

  it('makes a clip coming into the viewport wait when every slot is busy, never going over the limit', () => {
    const [a, b, c, d] = [1, 2, 3, 4].map(clip);
    for (const x of [a, b, c]) x!.slot.setNear(true);
    a!.play();
    b!.play();
    c!.slot.setPinned(true);
    d!.slot.setNear(true);
    expect(d!.video.hasAttribute('src')).toBe(false);
    expect(d!.changes).toEqual([]);
    expect(liveVideoCount()).toBe(3);
    a!.slot.setNear(false);
    a!.pause();
    expect(d!.video.hasAttribute('src')).toBe(true);
    expect(liveVideoCount()).toBe(3);
  });

  it('keeps a clip sought back to its start there when it lets go and comes back', () => {
    const a = clip(1);
    let time = 0;
    let ready = 0;
    Object.defineProperty(a.video, 'currentTime', { configurable: true, get: () => time, set: (t: number) => (time = t) });
    Object.defineProperty(a.video, 'readyState', { configurable: true, get: () => ready });
    a.slot.setNear(true);
    ready = 1;
    time = 9;
    a.slot.setNear(false);
    expect(a.slot.saved()?.time).toBe(9);
    // Back, where it was; then sought to its start, and away again.
    a.slot.setNear(true);
    ready = 1;
    time = 0;
    a.slot.setNear(false);
    expect(a.slot.saved()?.time).toBe(0);
  });

  it('never evicts a playing clip, or one shown large, for a clip the person wants', () => {
    const [a, b, c, d] = [1, 2, 3, 4].map(clip);
    for (const x of [a, b, c]) x!.slot.setNear(true);
    a!.play();
    b!.slot.setPinned(true);
    expect(d!.slot.claim()).toBe(true);
    expect(a!.video.hasAttribute('src')).toBe(true);
    expect(b!.video.hasAttribute('src')).toBe(true);
    expect(c!.video.hasAttribute('src')).toBe(false);
    expect(d!.video.hasAttribute('src')).toBe(true);
    expect(liveVideoCount()).toBe(3);
  });

  it('keeps a playing clip that leaves the viewport until it pauses', () => {
    const [a, b] = [1, 2].map(clip);
    a!.slot.setNear(true);
    b!.slot.setNear(true);
    a!.play();
    a!.slot.setNear(false);
    expect(a!.video.hasAttribute('src')).toBe(true);
    a!.pause();
    expect(a!.video.hasAttribute('src')).toBe(false);
    expect(a!.slot.released()).toBe(true);
  });

  it('a lent slot keeps its place without a src, and the clip comes back with it where the gallery was', () => {
    const [a, b, c, d] = [1, 2, 3, 4].map(clip);
    for (const x of [a, b, c]) x!.slot.setNear(true);
    a!.slot.lend();
    expect(a!.video.hasAttribute('src')).toBe(false);
    expect(a!.slot.live()).toBe(true);
    // The gallery's player holds it: nobody takes it.
    d!.slot.claim();
    expect(a!.slot.live()).toBe(true);
    a!.slot.giveBack(12);
    expect(a!.video.getAttribute('src')).toBe('http://h/media/v1');
    expect(a!.slot.saved()?.time).toBe(12);
  });

  it('hands a freed slot on to a clip that waits', async () => {
    const clips = [1, 2, 3, 4].map(clip);
    for (const c of clips.slice(0, 3)) c.slot.setNear(true);
    // Every slot busy: the fourth waits.
    for (const c of clips.slice(0, 3)) c.play();
    clips[3]!.slot.setNear(true);
    expect(clips[3]!.video.hasAttribute('src')).toBe(false);
    slots.splice(slots.indexOf(clips[1]!.slot), 1);
    clips[1]!.slot.dispose();
    await Promise.resolve();
    expect(clips[3]!.video.hasAttribute('src')).toBe(true);
    expect(liveVideoCount()).toBe(3);
  });

  it('gives no slot to a clip that goes away together with the one that freed it', async () => {
    const clips = [1, 2, 3, 4, 5, 6].map(clip);
    for (const c of clips.slice(0, 3)) {
      c.slot.setNear(true);
      c.play();
    }
    for (const c of clips.slice(3)) c.slot.setNear(true);
    const last = clips[5]!;
    for (const c of clips.slice(0, 5)) {
      slots.splice(slots.indexOf(c.slot), 1);
      c.slot.dispose();
    }
    expect(last.video.hasAttribute('src')).toBe(false);
    await Promise.resolve();
    // The two that waited and went were never attached; the one that stays was.
    expect(clips.slice(3).map((c) => c.changes)).toEqual([[], [], [true]]);
    expect(clips.slice(3, 5).map((c) => c.slot.released())).toEqual([false, false]);
    expect(last.video.hasAttribute('src')).toBe(true);
    expect(liveVideoCount()).toBe(1);
  });
});
