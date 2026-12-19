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
  it('gives free slots to clips near the viewport, and makes the others wait', () => {
    const clips = [1, 2, 3, 4].map(clip);
    for (const c of clips) c.slot.setNear(true);
    expect(MAX_LIVE_VIDEOS).toBe(3);
    expect(liveVideoCount()).toBe(3);
    expect(clips.map((c) => c.video.hasAttribute('src'))).toEqual([true, true, true, false]);
    expect(clips[0]!.changes).toEqual([true]);
    expect(clips[3]!.changes).toEqual([]);
  });

  it('never evicts a playing clip, or one shown large, for a clip the person wants', () => {
    const [a, b, c, d] = [1, 2, 3, 4].map(clip);
    for (const x of [a, b, c, d]) x!.slot.setNear(true);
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

  it('hands a freed slot on to a clip that waits', () => {
    const clips = [1, 2, 3, 4].map(clip);
    for (const c of clips) c.slot.setNear(true);
    slots.splice(slots.indexOf(clips[1]!.slot), 1);
    clips[1]!.slot.dispose();
    expect(clips[3]!.video.hasAttribute('src')).toBe(true);
    expect(liveVideoCount()).toBe(3);
  });
});
