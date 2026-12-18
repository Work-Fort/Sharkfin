// A post's videos in the gallery of the post, against a real daemon: Expand opens it, the playback position carries
// over both ways, and on a desktop the player's fullscreen opens the gallery instead of taking the whole window.
import { test, expect, type Locator, type Page } from '@playwright/test';
import { archiveChannel, channelWith, drawnPng } from './image-viewer';
import { fixture, post, type TestFile } from './files';
import { getConfig } from './scope-host';
import { LONG_VIDEO, STEP, focusedIn, loaded, pauseAt, position, pressPlay } from './seek-keys';

const PORTRAIT: TestFile = { name: 'phone.webm', mimeType: 'video/webm', buffer: fixture('portrait.webm'), size: [1080, 1920] };
const BODY = 'A picture and a clip from the phone';

const tokens = () => getConfig().videoTokens[test.info().project.name]!;

const channels: string[] = [];
test.afterAll(async () => {
  for (const channel of channels.splice(0)) await archiveChannel(getConfig(), channel);
});

/** A picture and then a video (a portrait one unless another is given), in one message. */
async function postClip(page: Page, video: TestFile = PORTRAIT): Promise<string> {
  const { reader, poster } = tokens();
  const channel = await channelWith(getConfig(), 'video', [reader, poster]);
  channels.push(channel);
  await page.goto('about:blank');
  const picture = await drawnPng(page, 'sunset.png', 640, 400, 30);
  await post(channel, BODY, [picture, video], poster);
  return channel;
}

async function openChannel(page: Page, channel: string, theme = 'dark'): Promise<Locator> {
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${tokens().reader}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  await page.evaluate((t) => {
    document.documentElement.dataset.theme = t;
    document.documentElement.dataset.voidTheme = 'aurora';
  }, theme);
  const msg = page.locator('.sf-msg').filter({ hasText: BODY });
  await expect(msg).toBeVisible();
  return msg;
}

const lightbox = (page: Page) => page.locator('dialog.void-lightbox-viewer[open]');
const inline = (msg: Locator) => msg.locator('.sf-media-player > void-player > video');
const big = (page: Page) => page.locator('.sf-video-lightbox video');
const ready = (video: Locator) =>
  expect.poll(() => video.evaluate((v: HTMLVideoElement) => v.readyState >= 1 && Number.isFinite(v.duration))).toBe(true);
const time = (video: Locator) => video.evaluate((v: HTMLVideoElement) => v.currentTime);
const seek = (video: Locator, t: number) =>
  video.evaluate(
    (v: HTMLVideoElement, to) =>
      new Promise<void>((resolve) => {
        v.addEventListener('seeked', () => resolve(), { once: true });
        v.currentTime = to;
      }),
    t,
  );

/**
 * Puts the inline video into fullscreen as its own button would. A browser without fullscreen here (headless WebKit)
 * reports it as WebKit's video fullscreen does, with webkitbeginfullscreen.
 */
async function enterFullscreen(page: Page, msg: Locator): Promise<void> {
  // The press gives the page the user activation that requestFullscreen() needs.
  await msg.locator('.sf-msg__text').click();
  await inline(msg).evaluate(async (v: HTMLVideoElement) => {
    try {
      await v.requestFullscreen();
    } catch {
      v.dispatchEvent(new Event('webkitbeginfullscreen'));
    }
  });
}

test.describe('videos in the gallery', () => {
  for (const theme of ['dark', 'light']) {
    test(`Expand shows a portrait video whole, on the scrim (${theme})`, async ({ page }) => {
      await page.setViewportSize({ width: 1280, height: 800 });
      const errors: string[] = [];
      page.on('pageerror', (err) => errors.push(err.message));
      const channel = await postClip(page);
      const msg = await openChannel(page, channel, theme);
      const player = msg.locator('.sf-media-player');
      // Expand beside Download, the same kind of button, as View is beside a document's Download.
      const buttons = player.locator('.sf-media-player__meta void-button');
      await expect(buttons).toHaveText(['Expand', 'Download']);
      const [expand, download] = await Promise.all([buttons.nth(0).boundingBox(), buttons.nth(1).boundingBox()]);
      expect(Math.round(expand!.y)).toBe(Math.round(download!.y));
      expect(Math.round(expand!.height)).toBe(Math.round(download!.height));
      expect(expand!.x).toBeLessThan(download!.x);
      await ready(inline(msg));
      await player.screenshot({ path: `/tmp/sf-video-inline-${theme}.png` });

      await player.getByRole('button', { name: `Expand ${PORTRAIT.name}` }).click();
      const box = lightbox(page);
      await expect(box.locator('.void-lightbox-viewer-count')).toHaveText('2 / 2');
      await expect(box.locator('.sf-viewer-header__file')).toHaveText(PORTRAIT.name);
      await expect(box.locator('.sf-viewer-header__author')).toHaveText(`video-poster-${test.info().project.name}`);
      await ready(big(page));
      await expect.poll(() => box.evaluate((d) => getComputedStyle(d).opacity)).toBe('1');

      const fit = await box.evaluate((d) => {
        const content = d.querySelector<HTMLElement>('void-lightbox-content.sf-video-lightbox')!;
        const video = content.querySelector('video')!.getBoundingClientRect();
        const area = content.getBoundingClientRect();
        return {
          surface: getComputedStyle(content).backgroundColor,
          scrolls: content.scrollHeight > content.clientHeight + 1 || content.scrollWidth > content.clientWidth + 1,
          video: { top: video.top, bottom: video.bottom, left: video.left, right: video.right, ratio: video.width / video.height },
          area: { top: area.top, bottom: area.bottom, left: area.left, right: area.right, height: area.height },
        };
      });
      expect(fit.surface).toMatch(/^(transparent|rgba\(0, 0, 0, 0\))$/);
      expect(fit.scrolls).toBe(false);
      // Inside the stage and the window, filling its height, in its own shape.
      expect(fit.video.top).toBeGreaterThanOrEqual(fit.area.top - 1);
      expect(fit.video.bottom).toBeLessThanOrEqual(Math.min(fit.area.bottom, 800) + 1);
      expect(fit.video.left).toBeGreaterThanOrEqual(fit.area.left - 1);
      expect(fit.video.right).toBeLessThanOrEqual(fit.area.right + 1);
      expect(fit.video.bottom - fit.video.top).toBeGreaterThan(fit.area.height * 0.9);
      expect(fit.video.ratio).toBeCloseTo(1080 / 1920, 1);
      await page.screenshot({ path: `/tmp/sf-video-lightbox-${theme}.png` });

      await page.keyboard.press('Escape');
      await expect(lightbox(page)).toHaveCount(0);
      expect(errors).toEqual([]);
    });
  }

  test('the playback position carries over into the gallery and back, and the large player goes with it', async ({ page }) => {
    const channel = await postClip(page);
    const msg = await openChannel(page, channel);
    const small = inline(msg);
    await ready(small);
    const duration = await small.evaluate((v: HTMLVideoElement) => v.duration);
    await seek(small, duration / 2);

    await msg.getByRole('button', { name: `Expand ${PORTRAIT.name}` }).click();
    await expect(big(page)).toHaveCount(1);
    await expect.poll(() => time(big(page))).toBeCloseTo(duration / 2, 1);
    await expect.poll(() => big(page).evaluate((v: HTMLVideoElement) => v.paused)).toBe(true);
    await seek(big(page), duration / 4);

    await page.keyboard.press('Escape');
    await expect(lightbox(page)).toHaveCount(0);
    await expect(big(page)).toHaveCount(0);
    await expect.poll(() => time(small)).toBeCloseTo(duration / 4, 1);

    // A playing video plays on in the gallery, and the inline one pauses meanwhile.
    await small.evaluate((v: HTMLVideoElement) => {
      v.muted = true;
      return v.play();
    });
    await msg.getByRole('button', { name: `Expand ${PORTRAIT.name}` }).click();
    await expect.poll(() => big(page).evaluate((v: HTMLVideoElement) => !v.paused)).toBe(true);
    expect(await small.evaluate((v: HTMLVideoElement) => v.paused)).toBe(true);
    // Browsing away pauses and unmounts it.
    await lightbox(page).getByRole('button', { name: 'Previous' }).click();
    await expect(lightbox(page).locator('.void-lightbox-viewer-count')).toHaveText('1 / 2');
    await expect(big(page)).toHaveCount(0);
    expect(await small.evaluate((v: HTMLVideoElement) => v.paused)).toBe(true);
  });

  test('a picture and a video of one post are browsed as one gallery, each with its header and download', async ({ page }) => {
    const channel = await postClip(page);
    const msg = await openChannel(page, channel);
    await msg.getByRole('button', { name: 'View image: sunset.png' }).click();
    const box = lightbox(page);
    await expect(box.locator('.void-lightbox-viewer-count')).toHaveText('1 / 2');
    await expect(box.locator('.void-lightbox-viewer-stage img')).toHaveAttribute('alt', 'sunset.png');
    await expect(big(page)).toHaveCount(0);

    await page.keyboard.press('ArrowRight');
    await expect(box.locator('.void-lightbox-viewer-count')).toHaveText('2 / 2');
    await expect(box.locator('.sf-viewer-header__file')).toHaveText(PORTRAIT.name);
    await expect(big(page)).toHaveCount(1);
    await expect(box.getByRole('link', { name: 'Download' })).toHaveAttribute('href', /disp=attachment/);
    const started = page.waitForEvent('download');
    await box.getByRole('link', { name: 'Download' }).click();
    expect((await started).suggestedFilename()).toBe(PORTRAIT.name);

    await box.getByRole('button', { name: 'Previous' }).click();
    await expect(box.locator('.void-lightbox-viewer-count')).toHaveText('1 / 2');
    await expect(big(page)).toHaveCount(0);
  });

  test("on a desktop the player's fullscreen opens the gallery instead", async ({ page, browserName }) => {
    const channel = await postClip(page);
    const msg = await openChannel(page, channel);
    const small = inline(msg);
    await ready(small);
    await expect(small).toHaveAttribute('controlslist', 'nodownload nofullscreen');
    if (browserName === 'chromium') {
      expect(await small.evaluate((v: HTMLVideoElement) => v.controlsList.contains('nofullscreen'))).toBe(true);
    }
    await enterFullscreen(page, msg);
    await expect(lightbox(page)).toHaveCount(1);
    await expect(lightbox(page).locator('.void-lightbox-viewer-count')).toHaveText('2 / 2');
    await expect.poll(() => page.evaluate(() => document.fullscreenElement === null)).toBe(true);
    await expect(big(page)).toHaveAttribute('controlslist', 'nodownload nofullscreen');
  });

  test("on a phone the player's own fullscreen is left alone", async ({ page }) => {
    await page.addInitScript(() => {
      (window as { WorkFortAndroid?: unknown }).WorkFortAndroid = {};
    });
    const channel = await postClip(page);
    const msg = await openChannel(page, channel);
    const small = inline(msg);
    await ready(small);
    await expect(small).toHaveAttribute('controlslist', 'nodownload');
    // Still in the gallery, with Expand.
    await expect(msg.getByRole('button', { name: `Expand ${PORTRAIT.name}` })).toBeVisible();
    await enterFullscreen(page, msg);
    // Give a redirect the time it would take.
    await page.waitForTimeout(300);
    await expect(lightbox(page)).toHaveCount(0);
    const fullscreen = await page.evaluate(() => document.fullscreenElement?.localName ?? null);
    if (fullscreen !== null) expect(fullscreen).toBe('video');
    await page.evaluate(() => document.fullscreenElement && document.exitFullscreen());
  });

  test('a touch screen without hover counts as a phone', async ({ browser, browserName }) => {
    test.skip(browserName !== 'chromium', 'touch emulation that matches (hover: none) is Chromium');
    const context = await browser.newContext({ hasTouch: true, isMobile: true, viewport: { width: 390, height: 844 } });
    const page = await context.newPage();
    try {
      const channel = await postClip(page);
      const msg = await openChannel(page, channel);
      expect(await page.evaluate(() => matchMedia('(hover: none) and (pointer: coarse)').matches)).toBe(true);
      await expect(inline(msg)).toHaveAttribute('controlslist', 'nodownload');
    } finally {
      await context.close();
    }
  });

  test('ArrowLeft and ArrowRight seek the video 5 s while it has the focus, and browse the gallery from its buttons', async ({ page }) => {
    const channel = await postClip(page, LONG_VIDEO);
    const msg = await openChannel(page, channel);
    await msg.getByRole('button', { name: `Expand ${LONG_VIDEO.name}` }).click();
    const box = lightbox(page);
    const count = box.locator('.void-lightbox-viewer-count');
    await expect(count).toHaveText('2 / 2');
    const video = big(page);
    await expect(video).toHaveCount(1);
    test.skip(!(await video.evaluate((v: HTMLVideoElement, type) => v.canPlayType(type) !== '', LONG_VIDEO.mimeType)), 'this browser build has no codec for it');
    await loaded(video);
    await video.evaluate((v: HTMLVideoElement) => {
      v.muted = true;
    });
    await expect.poll(() => box.evaluate((d) => getComputedStyle(d).opacity)).toBe('1');

    // A click on the video's play button leaves the focus with its player: the arrows seek it and stay on its slide.
    await pressPlay(video);
    await expect.poll(() => video.evaluate((v: HTMLVideoElement) => v.paused)).toBe(false);
    expect(await focusedIn(page.locator('.sf-video-lightbox void-player'))).toBe(true);
    await pauseAt(video, 6);
    await page.keyboard.press('ArrowRight');
    await position(video).toBe(6 + STEP);
    await page.keyboard.press('ArrowLeft');
    await position(video).toBe(6);
    await page.keyboard.press('ArrowLeft');
    await position(video).toBe(6 - STEP);
    await expect(count).toHaveText('2 / 2');
    await expect(video).toHaveCount(1);

    // From the gallery's own buttons the arrows browse it, and leave the video alone.
    await box.getByRole('button', { name: 'Close' }).focus();
    await page.keyboard.press('ArrowLeft');
    await expect(count).toHaveText('1 / 2');
    await expect(big(page)).toHaveCount(0);
    await page.keyboard.press('ArrowRight');
    await expect(count).toHaveText('2 / 2');
    await expect(big(page)).toHaveCount(1);
  });
});
