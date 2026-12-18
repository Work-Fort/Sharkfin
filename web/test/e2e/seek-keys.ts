// ArrowLeft and ArrowRight in a clip's player: 5 s back and on, for the specs that press them.
import { expect, type Locator } from '@playwright/test';
import { fixture, type TestFile } from './files';

/** 16 s each: long enough that 5 s on and back lands apart from the start, the end and a browser's own steps. */
export const LONG_VIDEO: TestFile = { name: 'long clip.webm', mimeType: 'video/webm', buffer: fixture('seek.webm') };
export const LONG_AUDIO: TestFile = { name: 'long tone.mp3', mimeType: 'audio/mpeg', buffer: fixture('seek.mp3') };

/** The step `<void-player>` seeks by. */
export const STEP = 5;

/** Whether the clip knows its length, so a seek can be clamped to it. */
export const loaded = (media: Locator) =>
  expect
    .poll(() => media.evaluate((el: HTMLMediaElement) => el.readyState >= 1 && Number.isFinite(el.duration)))
    .toBe(true);

export const duration = (media: Locator) => media.evaluate((el: HTMLMediaElement) => el.duration);

/** Pauses the clip and puts it at `time`, once the browser has got there. */
export const pauseAt = (media: Locator, time: number) =>
  media.evaluate(
    (el: HTMLMediaElement, to) =>
      new Promise<void>((resolve) => {
        el.pause();
        if (el.currentTime === to && !el.seeking) return resolve();
        el.addEventListener('seeked', () => resolve(), { once: true });
        el.currentTime = to;
      }),
    time,
  );

/** Where a paused clip is, once any seek has finished. */
export const position = (media: Locator) =>
  expect.poll(() => media.evaluate((el: HTMLMediaElement) => (el.seeking ? -1 : Math.round(el.currentTime * 100) / 100)));

/** Whether the page's focus is inside the clip's own player, where its keys go. */
export const focusedIn = (player: Locator) =>
  player.evaluate((p) => {
    let el: Element | null = document.activeElement;
    while (el?.shadowRoot?.activeElement) el = el.shadowRoot.activeElement;
    return !!el && p.contains(el);
  });

/**
 * Clicks the clip's play button at the start of its control bar, as a person does: the middle of an audio player's
 * bar, and above the timeline at the bottom of a video.
 */
export async function pressPlay(media: Locator): Promise<void> {
  await media.scrollIntoViewIfNeeded();
  const box = (await media.boundingBox())!;
  const audio = await media.evaluate((el) => el.localName === 'audio');
  await media.click({ position: { x: 20, y: audio ? box.height / 2 : box.height - 48 } });
}
