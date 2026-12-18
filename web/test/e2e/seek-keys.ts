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
 * Where the play button of an audio player's control bar is, from its left edge.
 *
 * Chromium starts the bar with it. WebKit's Adwaita controls (WebKitGTK, WPE: Linux WebKit, Scope Desktop) start it
 * with a 15 s skip back instead, 16px icons 16px apart from 16px in (WebCore's modern-media-controls,
 * `InlineMediaControls.leftContainerButtons` and `ButtonsContainer`): 20px there skips back and leaves the clip
 * paused. At the 24rem width of a clip on the page that button is never dropped, so play is the second, at 48–64px.
 */
const audioPlayX = (browser: string) => (browser === 'webkit' ? 56 : 20);

/** What a test that waits on the clip should print when it times out: where it was clicked and how the clip is. */
export async function mediaState(media: Locator): Promise<string> {
  const box = await media.boundingBox();
  const state = await media.evaluate((el: HTMLMediaElement) => ({
    paused: el.paused,
    currentTime: el.currentTime,
    readyState: el.readyState,
    networkState: el.networkState,
    error: el.error?.code ?? null,
    focused: el.matches(':focus'),
    focusWithin: el.matches(':focus-within'),
  }));
  return JSON.stringify({ box, ...state });
}

/**
 * Clicks the clip's play button at the start of its control bar, as a person does: on an audio player's bar (see
 * `audioPlayX`), and above the timeline at the bottom of a video. Returns where it clicked, for a failure's message.
 */
export async function pressPlay(media: Locator): Promise<string> {
  await media.scrollIntoViewIfNeeded();
  const box = (await media.boundingBox())!;
  const audio = await media.evaluate((el) => el.localName === 'audio');
  const browser = media.page().context().browser()?.browserType().name() ?? '';
  const position = { x: audio ? audioPlayX(browser) : 20, y: audio ? box.height / 2 : box.height - 48 };
  await media.click({ position });
  return `${browser} clicked ${JSON.stringify(position)}`;
}

/** Waits for the clip to be playing (or paused), and says where it was clicked and how the clip is if it never is. */
export async function expectPaused(media: Locator, paused: boolean, clicked: string): Promise<void> {
  try {
    await expect.poll(() => media.evaluate((el: HTMLMediaElement) => el.paused)).toBe(paused);
  } catch (err) {
    throw new Error(`${paused ? 'not paused' : 'not playing'} after a click on its controls (${clicked}): ${await mediaState(media)}`, { cause: err });
  }
}
