// Zoom and pan in the open gallery, for a message's pictures and for a question's: buttons, keys, double click, dragging and
// fingers. The viewer is Voidable's; these check that nothing of the page around it (the question's keys and answer
// buttons, its unfolding text, the message list's long press) gets in the way.
import { test, expect, type Locator, type Page } from '@playwright/test';
import { mkdirSync } from 'fs';
import { fixture, imageLoaded, post, request } from './files';
import {
  answerer, archiveChannels, ask, box, button, caption, card, large, lightbox, newChannel, open, PHONE, QUESTION, screenshotLike, settled, tokens, upload,
} from './gallery';

type Point = { x: number; y: number };
type Box = Point & { width: number; height: number };

const SHOTS = process.env.QUESTION_SHOTS_DIR;
const DESKTOP = { width: 1280, height: 860 };
const stage = (page: Page) => lightbox(page).locator('.void-lightbox-viewer-stage');
const centre = (b: Box): Point => ({ x: b.x + b.width / 2, y: b.y + b.height / 2 });
const chromium = () => test.info().project.name === 'chromium';

test.afterAll(archiveChannels);

/** The box of an element once nothing moves it any more. */
async function still(page: Page, l: Locator): Promise<Box> {
  await settled(page);
  let last = '';
  await expect
    .poll(async () => {
      const now = JSON.stringify(await box(l));
      const same = now === last;
      last = now;
      return same;
    }, { intervals: [50] })
    .toBe(true);
  return JSON.parse(last);
}

/** The enlarged picture leaves no gap at a side it is long enough to reach, and is in the middle otherwise. */
async function inBounds(page: Page): Promise<void> {
  const b = await still(page, large(page));
  const s = await box(stage(page));
  for (const [at, size] of [['x', 'width'], ['y', 'height']] as const) {
    if (b[size] > s[size] + 1) {
      expect(b[at], `${at} start`).toBeLessThanOrEqual(s[at] + 1);
      expect(b[at] + b[size], `${at} end`).toBeGreaterThanOrEqual(s[at] + s[size] - 1);
    } else expect(Math.abs(centre(b)[at] - centre(s)[at]), `${at} middle`).toBeLessThan(1.5);
  }
}

const same = (a: Box, b: Box) => {
  for (const k of ['x', 'y', 'width', 'height'] as const) expect(a[k], k).toBeCloseTo(b[k], 0);
};

async function shot(page: Page, name: string): Promise<void> {
  if (!SHOTS) return;
  mkdirSync(SHOTS, { recursive: true });
  for (const theme of ['dark', 'light']) {
    await page.evaluate((t) => {
      document.documentElement.dataset.theme = t;
      document.documentElement.dataset.voidTheme = 'aurora';
    }, theme);
    await settled(page);
    await page.screenshot({ path: `${SHOTS}/${test.info().project.name}-zoom-${name}-${theme}.png` });
  }
}

const NAMES = ['first.png', 'second.png'] as const;
/** Two tall pictures as one gallery, opened on the first. */
const GALLERIES = {
  message: async (page: Page) => {
    const channel = await newChannel();
    await post(channel, 'Two screens', [await screenshotLike(page, NAMES[0], 780, 1560), await screenshotLike(page, NAMES[1], 780, 1560)], tokens().asker);
    await open(page, channel);
    await page.getByRole('button', { name: `View image: ${NAMES[0]}` }).click();
  },
  question: async (page: Page) => {
    const channel = await newChannel();
    const ids: string[] = [];
    for (const name of NAMES) ids.push(await upload(channel, await screenshotLike(page, name, 780, 1560)));
    await request('ask', {
      channel,
      question: 'Which screen?',
      options: [{ label: QUESTION.slice(0, 180), image: ids[0] }, { label: 'Light', image: ids[1] }],
      attachment_ids: ids,
      for: [answerer()],
    }, tokens().asker);
    await open(page, channel);
    await expect(card(page).locator('void-a2ui-surface, .sf-question__image').first()).toBeVisible();
    await card(page).getByRole('button', { name: /View image/ }).first().click();
  },
};

async function opened(page: Page, kind: keyof typeof GALLERIES): Promise<Box> {
  await GALLERIES[kind](page);
  await expect(lightbox(page)).toBeVisible();
  await imageLoaded(large(page));
  return still(page, large(page));
}
const count = (page: Page) => lightbox(page).locator('.void-lightbox-viewer-count');

/** Fingers on the large picture, each along a line. The browser's own touches in Chromium, pointer events in WebKit. */
async function fingers(page: Page, paths: [Point, Point][], hold = 0): Promise<void> {
  const steps = 8;
  const on = (n: number) => paths.map(([a, b], id) => ({ x: a.x + ((b.x - a.x) * n) / steps, y: a.y + ((b.y - a.y) * n) / steps, id }));
  if (chromium()) {
    const cdp = await page.context().newCDPSession(page);
    const touch = (type: 'touchStart' | 'touchMove' | 'touchEnd', touchPoints: ReturnType<typeof on>) =>
      cdp.send('Input.dispatchTouchEvent', { type, touchPoints });
    await touch('touchStart', on(0));
    if (hold) await page.waitForTimeout(hold);
    for (let n = 1; n <= steps; n++) {
      await touch('touchMove', on(n));
      await page.waitForTimeout(16);
    }
    await touch('touchEnd', []);
    await cdp.detach();
    return;
  }
  await page.evaluate(
    async ({ frames, hold }) => {
      const targets = frames[0]!.map((p) => document.elementFromPoint(p.x, p.y)!);
      const send = (type: string, points: { x: number; y: number }[]) =>
        points.forEach((p, i) =>
          targets[i]!.dispatchEvent(
            new PointerEvent(type, {
              bubbles: true, cancelable: true, composed: true, pointerId: 40 + i, pointerType: 'touch', isPrimary: i === 0,
              button: type === 'pointermove' ? -1 : 0, buttons: type === 'pointerup' ? 0 : 1, clientX: p.x, clientY: p.y,
            }),
          ),
        );
      send('pointerdown', frames[0]!);
      if (hold) await new Promise((r) => setTimeout(r, hold));
      for (const points of frames.slice(1)) {
        await new Promise((r) => requestAnimationFrame(r));
        send('pointermove', points);
      }
      send('pointerup', frames.at(-1)!);
    },
    { frames: Array.from({ length: steps + 1 }, (_, n) => on(n)), hold },
  );
}

for (const kind of ['message', 'question'] as const) {
  for (const [size, viewport] of [['phone', PHONE], ['desktop', DESKTOP]] as const) {
    test(`a ${kind}'s pictures on a ${size}: the buttons and the keys zoom, the arrows move the enlarged picture and browse a fitted one`, async ({ page }) => {
      await page.setViewportSize(viewport);
      const fitted = await opened(page, kind);
      await shot(page, `${kind}-${size}-fitted`);
      await expect(button(page, 'Zoom out')).toHaveAttribute('aria-disabled', 'true');
      await button(page, 'Zoom in').click();
      expect((await still(page, large(page))).width / fitted.width).toBeCloseTo(1.5, 1);
      await inBounds(page);
      await button(page, 'Zoom in').click();
      await button(page, 'Zoom out').click();
      expect((await still(page, large(page))).width / fitted.width).toBeCloseTo(1.5, 1);
      await button(page, 'Fit to window').click();
      same(await still(page, large(page)), fitted);

      for (let i = 0; i < 3; i++) await page.keyboard.press('+');
      const big = await still(page, large(page));
      expect(big.width / fitted.width).toBeCloseTo(3.4, 1);
      await page.keyboard.press('ArrowDown');
      expect((await still(page, large(page))).y).toBeLessThan(big.y - 50);
      for (let i = 0; i < 15; i++) await page.keyboard.press('ArrowRight');
      // At its right edge: still the same picture.
      await expect(count(page)).toHaveText('1 / 2');
      await inBounds(page);
      await shot(page, `${kind}-${size}-enlarged`);
      await page.keyboard.press('-');
      await page.keyboard.press('0');
      same(await still(page, large(page)), fitted);
      await page.keyboard.press('ArrowRight');
      await expect(count(page)).toHaveText('2 / 2');
    });

    test(`a ${kind}'s pictures on a ${size}: a double click enlarges, dragging moves up to the edges, and browsing starts fitted`, async ({ page }) => {
      await page.setViewportSize(viewport);
      const fitted = await opened(page, kind);
      const c = centre(fitted);
      await page.mouse.dblclick(c.x, c.y);
      const big = await still(page, large(page));
      expect(big.width).toBeGreaterThanOrEqual(fitted.width * 2 - 1);
      await page.mouse.move(c.x, c.y);
      await page.mouse.down();
      await page.mouse.move(c.x, c.y + 90, { steps: 6 });
      await page.mouse.up();
      expect((await still(page, large(page))).y).toBeGreaterThan(big.y + 50);
      await page.mouse.move(c.x, c.y);
      await page.mouse.down();
      await page.mouse.move(c.x, c.y + 4000, { steps: 6 });
      await page.mouse.up();
      await inBounds(page);
      await expect(lightbox(page)).toBeVisible();

      await button(page, 'Next image').click();
      await expect(count(page)).toHaveText('2 / 2');
      await expect(button(page, 'Fit to window')).toHaveAttribute('aria-disabled', 'true');
      await button(page, 'Previous image').click();
      await imageLoaded(large(page));
      same(await still(page, large(page)), fitted);
      await page.mouse.dblclick(c.x, c.y);
      await expect(button(page, 'Fit to window')).not.toHaveAttribute('aria-disabled');
      await page.keyboard.press('Escape');
      await expect(lightbox(page)).toHaveCount(0);
      if (kind === 'question') await expect(card(page)).not.toHaveAttribute('data-question-state', /answered|waiting/);
    });
  }
}

test.describe('with fingers', () => {
  test.use({ viewport: PHONE, hasTouch: true });

  for (const kind of ['message', 'question'] as const) {
    test(`a ${kind}'s pictures: double tap, pinch and one finger; no message menu opens and nothing browses or closes`, async ({ page }) => {
      const fitted = await opened(page, kind);
      const c = centre(fitted);
      await page.touchscreen.tap(c.x, c.y);
      await page.touchscreen.tap(c.x, c.y);
      await expect(button(page, 'Fit to window')).not.toHaveAttribute('aria-disabled');
      expect((await still(page, large(page))).width).toBeGreaterThanOrEqual(fitted.width * 2 - 1);
      await page.waitForTimeout(400); // Not a third tap of the same double tap.
      await page.touchscreen.tap(c.x, c.y);
      await page.touchscreen.tap(c.x, c.y);
      await expect(button(page, 'Fit to window')).toHaveAttribute('aria-disabled', 'true');
      same(await still(page, large(page)), fitted);

      await fingers(page, [[{ x: c.x - 40, y: c.y }, { x: c.x - 130, y: c.y }], [{ x: c.x + 40, y: c.y }, { x: c.x + 130, y: c.y }]]);
      const big = await still(page, large(page));
      expect(big.width).toBeGreaterThan(fitted.width * 2);
      await inBounds(page);

      // Rested on first, as long as opens the menu of a message in the list; then dragged across.
      await fingers(page, [[c, { x: c.x - 100, y: c.y - 120 }]], 700);
      const moved = await still(page, large(page));
      expect(moved.x).toBeLessThan(big.x - 50);
      expect(moved.y).toBeLessThan(big.y - 50);
      await inBounds(page);
      await expect(page.locator('void-drawer.sf-msg-drawer[open]')).toHaveCount(0);
      await expect(count(page)).toHaveText('1 / 2');

      await fingers(page, [[{ x: c.x - 130, y: c.y }, { x: c.x - 15, y: c.y }], [{ x: c.x + 130, y: c.y }, { x: c.x + 15, y: c.y }]]);
      same(await still(page, large(page)), fitted);
      await expect(lightbox(page)).toBeVisible();
    });
  }
});

test("a phone: an enlarged picture makes room for the question's whole text and stays enlarged; answering works", async ({ page }) => {
  await page.setViewportSize(PHONE);
  const channel = await newChannel();
  await ask(channel, await screenshotLike(page, 'picker.png', 780, 1560));
  await open(page, channel);
  await card(page).getByRole('button', { name: /View image/ }).click();
  await imageLoaded(large(page));
  const fitted = await still(page, large(page));
  for (let i = 0; i < 3; i++) await button(page, 'Zoom in').click();
  const big = await still(page, large(page));
  const details = button(page, 'Details');
  await details.click();
  await expect(details).toHaveAttribute('aria-expanded', 'true');
  await expect.poll(async () => (await box(large(page))).width).toBeCloseTo(big.width, 0);
  await inBounds(page);
  // The picture is cut off above the text and the buttons, not drawn over them.
  const s = await box(stage(page));
  expect(s.y + s.height).toBeLessThanOrEqual((await box(caption(page))).y + 1);
  await shot(page, 'details-open');
  await details.click();
  await expect(details).toHaveAttribute('aria-expanded', 'false');
  await inBounds(page);
  await button(page, 'Fit to window').click();
  same(await still(page, large(page)), fitted);

  await button(page, 'Zoom in').click();
  await button(page, 'Approve').click();
  await button(page, 'Send now').click();
  await expect(caption(page).locator('void-badge')).toHaveText('Answered: A');
  await inBounds(page);
});

test("a video has no zoom buttons, and the zoom keys are text in its note", async ({ page }) => {
  await page.setViewportSize(PHONE);
  const channel = await newChannel();
  await ask(channel, { name: 'cut.webm', mimeType: 'video/webm', buffer: fixture('clip.webm'), size: [160, 90] });
  await open(page, channel);
  await card(page).getByRole('button', { name: /Expand/ }).click();
  await button(page, 'Notes').click();
  const field = lightbox(page).getByRole('textbox', { name: 'Notes' });
  await field.click();
  await page.keyboard.type('+1 -0 =');
  await expect(field).toHaveValue('+1 -0 =');
  await expect(button(page, 'Zoom in')).toHaveCount(0);
});
