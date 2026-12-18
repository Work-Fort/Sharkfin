// Videos in questions (A2UI cards), against a real daemon: a single-cut review with the question's own video, and
// options with videos and pictures browsed as one gallery.
import { test, expect, type Locator, type Page } from '@playwright/test';
import { mkdirSync } from 'fs';
import { getConfig } from './scope-host';
import { fixture, png, request, type TestFile } from './files';
import { LONG_VIDEO, STEP, expectPaused, focusedIn, loaded, pauseAt, position, pressPlay } from './seek-keys';

const tokens = () => getConfig().askVideoTokens[test.info().project.name]!;
const SHOTS = process.env.QUESTION_SHOTS_DIR;

const LANDSCAPE: TestFile = { name: 'cut-16x9.webm', mimeType: 'video/webm', buffer: fixture('clip.webm'), size: [160, 90] };
const PORTRAIT: TestFile = { name: 'cut-9x16.webm', mimeType: 'video/webm', buffer: fixture('portrait.webm'), size: [1080, 1920] };

const created: string[] = [];
async function newChannel(): Promise<string> {
  const name = `askv-${Date.now().toString(36)}-${created.length}`;
  await request('channel_create', { name, public: true }, getConfig().adminToken);
  for (const t of Object.values(tokens())) await request('channel_join', { channel: name }, t);
  created.push(name);
  return name;
}
test.afterAll(async () => {
  for (const channel of created.splice(0)) await request('channel_archive', { channel }, getConfig().adminToken);
});

const answerer = () => `askv-answerer-${test.info().project.name}`;

async function upload(channel: string, f: TestFile): Promise<string> {
  const { daemonAddr } = getConfig();
  const size = f.size ? `&width=${f.size[0]}&height=${f.size[1]}` : '';
  const res = await fetch(`http://${daemonAddr}/api/v1/channels/${channel}/attachments?filename=${encodeURIComponent(f.name)}${size}`, {
    method: 'POST',
    headers: { Authorization: `Bearer ${tokens().asker}`, 'Content-Type': f.mimeType },
    body: new Uint8Array(f.buffer),
  });
  expect(res.ok, `upload ${f.name}: ${res.status}`).toBe(true);
  return ((await res.json()) as { attachment: { id: string } }).attachment.id;
}

async function open(page: Page, channel: string): Promise<void> {
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${tokens().answerer}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  await expect(page.locator('void-compose-input')).toBeVisible();
}

const card = (page: Page) => page.locator('.sf-question').last();
const row = (page: Page) => card(page).locator('xpath=ancestor::*[contains(concat(" ", @class, " "), " sf-msg ")][1]');
const lightbox = (page: Page) => page.locator('dialog.void-lightbox-viewer[open]');
const ready = (video: Locator) =>
  expect.poll(() => video.evaluate((v: HTMLVideoElement) => v.readyState >= 1 && Number.isFinite(v.duration))).toBe(true);
const paused = (video: Locator) => video.evaluate((v: HTMLVideoElement) => v.paused);
const play = (video: Locator) =>
  video.evaluate(async (v: HTMLVideoElement) => {
    v.muted = true;
    v.loop = true;
    await v.play();
  });

/** The page's own horizontal overflow: nothing in the card may stick out of the message list. */
async function noOverflow(page: Page, what: string): Promise<void> {
  const over = await card(page).evaluate((el) => {
    const list = el.closest('.sf-messages') ?? document.documentElement;
    const box = el.getBoundingClientRect();
    const outer = list.getBoundingClientRect();
    return { cardRight: box.right, listRight: outer.right, scroll: list.scrollWidth - list.clientWidth };
  });
  expect(over.cardRight, `${what}: card inside the list`).toBeLessThanOrEqual(over.listRight + 1);
  expect(over.scroll, `${what}: no horizontal scroll`).toBeLessThanOrEqual(1);
}

/** As dark behind the open lightbox as a message's gallery: the conversation doesn't read through. */
async function opaqueScrim(page: Page): Promise<void> {
  const scrim = await lightbox(page).evaluate((el) => ({
    strength: getComputedStyle(el).getPropertyValue('--void-scrim-strength').trim(),
    parent: el.parentElement?.tagName.toLowerCase() + '.' + (el.parentElement?.className ?? ''),
  }));
  expect(scrim.strength, `scrim (dialog in ${scrim.parent})`).toBe('1');
}

/** The element is inside the viewport, whole. */
async function inViewport(page: Page, el: Locator, what: string): Promise<void> {
  const box = (await el.boundingBox())!;
  const vp = page.viewportSize()!;
  expect(box.x, `${what} left`).toBeGreaterThanOrEqual(-1);
  expect(box.y, `${what} top`).toBeGreaterThanOrEqual(-1);
  expect(box.x + box.width, `${what} right`).toBeLessThanOrEqual(vp.width + 1);
  expect(box.y + box.height, `${what} bottom`).toBeLessThanOrEqual(vp.height + 1);
}

async function settled(page: Page): Promise<void> {
  await page.evaluate(async () => {
    await new Promise(requestAnimationFrame);
    const finite = document.getAnimations().filter((a) => Number.isFinite(Number(a.effect?.getComputedTiming().endTime)));
    await Promise.all(finite.map((a) => a.finished.catch(() => undefined)));
  });
}

/** Screenshots in both themes (QUESTION_SHOTS_DIR), of the message or, with the lightbox open, of the page. */
async function shot(page: Page, name: string, whole = false): Promise<void> {
  if (!SHOTS) return;
  mkdirSync(SHOTS, { recursive: true });
  if (!whole) await page.mouse.move(0, 0);
  for (const theme of ['dark', 'light']) {
    await page.evaluate((t) => {
      document.documentElement.dataset.theme = t;
      document.documentElement.dataset.voidTheme = 'aurora';
    }, theme);
    await settled(page);
    const path = `${SHOTS}/${test.info().project.name}-${name}-${theme}.png`;
    if (whole) await page.screenshot({ path });
    else await row(page).screenshot({ path });
  }
}

for (const [shape, clip] of [['16:9', LANDSCAPE], ['9:16', PORTRAIT]] as const) {
  test(`single-cut review (${shape}): video above Approve, Notes answers, lightbox fits`, async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 860 });
    const channel = await newChannel();
    const id = await upload(channel, clip);
    await request(
      'ask',
      {
        channel,
        question: `Review this cut (${shape})`,
        options: [{ id: 'A', label: 'Approve' }],
        other: true,
        other_label: 'Notes',
        media: id,
        attachment_ids: [id],
        for: [answerer()],
      },
      tokens().asker,
    );
    await open(page, channel);
    const video = card(page).locator('.sf-question__player void-player video');
    await expect(video).toHaveCount(1);
    await ready(video);
    // The video sits in the card, not again in the message's file list below it.
    await expect(row(page).locator('.sf-media-player, .sf-attachments void-player')).toHaveCount(0);
    // Between the question and the option.
    const [q, v, approve] = [
      await card(page).getByText(`Review this cut (${shape})`).first().boundingBox(),
      await video.boundingBox(),
      await card(page).getByRole('button', { name: 'A: Approve', exact: true }).boundingBox(),
    ];
    expect(v!.y).toBeGreaterThan(q!.y);
    expect(approve!.y).toBeGreaterThan(v!.y + v!.height - 1);
    // Height capped (20rem = 320px), with the clip's own proportions: no bars, no clipping.
    expect(v!.height).toBeLessThanOrEqual(321);
    expect(Math.abs(v!.width / v!.height - clip.size![0] / clip.size![1])).toBeLessThan(0.05);
    if (shape === '9:16') expect(v!.height).toBeGreaterThan(300);
    await noOverflow(page, 'inline');

    // Playing it in the card answers nothing.
    await play(video);
    await expect.poll(() => paused(video)).toBe(false);
    await page.waitForTimeout(200);
    await expect(card(page)).toHaveAttribute('data-question-state', 'open');
    await shot(page, `question-video-review-${shape === '16:9' ? 'landscape' : 'portrait'}`);

    // The expand button shows it large: whole, in the viewport, with the question as caption.
    await card(page).getByRole('button', { name: /Expand/ }).click();
    await expect(lightbox(page)).toBeVisible();
    const big = lightbox(page).locator('video');
    await expect(big).toHaveCount(1);
    await settled(page);
    await inViewport(page, big, 'video in the lightbox');
    await opaqueScrim(page);
    await expect(lightbox(page)).toContainText(`Review this cut (${shape})`);
    // The same element, still playing (moved, not reloaded).
    expect(await paused(big)).toBe(false);
    await shot(page, `question-video-review-${shape === '16:9' ? 'landscape' : 'portrait'}-lightbox`, true);
    await page.keyboard.press('Escape');
    await expect(lightbox(page)).toHaveCount(0);
    await expect.poll(() => paused(video)).toBe(true);

    // Notes: the free text answer under its own name, which locks the card.
    await card(page).getByRole('textbox', { name: 'Notes' }).fill('Trim the first second');
    await card(page).getByRole('button', { name: 'Send' }).click();
    await expect(card(page)).toHaveAttribute('data-question-state', 'answered');
    await expect(card(page).getByRole('status')).toContainText('Notes: Trim the first second');
    // The video stays on the answered card.
    await expect(card(page).locator('.sf-question__player video')).toHaveCount(1);
  });
}

test('options with videos and a picture: one grid, one gallery, inline play never chooses', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 860 });
  const channel = await newChannel();
  await page.goto('about:blank');
  const picture = await png(page, 'still.png', 640, 400, 'rgb(59,130,246)');
  const ids = [
    await upload(channel, { ...LANDSCAPE, name: 'fast.webm' }),
    await upload(channel, { ...PORTRAIT, name: 'tall.webm' }),
    await upload(channel, picture),
    await upload(channel, { ...LANDSCAPE, name: 'slow.webm' }),
  ];
  await request(
    'ask',
    {
      channel,
      question: 'Which intro?',
      options: [
        { id: 'A', label: 'Fast', media: ids[0] },
        { id: 'B', label: 'Tall', media: ids[1] },
        { id: 'C', label: 'Still', image: ids[2] },
        { id: 'D', label: 'Slow', media: ids[3] },
      ],
      attachment_ids: ids,
      for: [answerer()],
    },
    tokens().asker,
  );
  await open(page, channel);
  const grid = card(page).locator('void-card-grid.sf-question__options');
  await expect(grid).toHaveCount(1);
  const videos = grid.locator('void-player video');
  await expect(videos).toHaveCount(3);
  await expect(grid.locator('void-image img')).toHaveCount(1);
  for (let i = 0; i < 3; i++) await ready(videos.nth(i));
  await expect(row(page).locator('.sf-media-player')).toHaveCount(0);
  // Two columns, aligned: A and B side by side, C and D below; each video above its own button, inside its column.
  const cells = grid.locator(':scope > *');
  await expect(cells).toHaveCount(4);
  const boxes = await Promise.all([0, 1, 2, 3].map(async (i) => (await cells.nth(i).boundingBox())!));
  expect(Math.abs(boxes[0]!.y - boxes[1]!.y)).toBeLessThan(2);
  expect(Math.abs(boxes[0]!.x - boxes[2]!.x)).toBeLessThan(2);
  for (let i = 0; i < 3; i++) {
    const v = (await videos.nth(i).boundingBox())!;
    expect(v.height, `video ${i} height cap (14rem)`).toBeLessThanOrEqual(225);
    const cell = boxes[[0, 1, 3][i]!]!;
    expect(v.x).toBeGreaterThanOrEqual(cell.x - 1);
    expect(v.x + v.width).toBeLessThanOrEqual(cell.x + cell.width + 1);
  }
  // The option buttons of a row line up, whatever the shape of the video or picture above them.
  const buttons = await Promise.all(
    ['A: Fast', 'B: Tall', 'C: Still', 'D: Slow'].map(async (name) => (await card(page).getByRole('button', { name, exact: true }).boundingBox())!),
  );
  expect(Math.abs(buttons[0]!.y - buttons[1]!.y), 'A and B buttons aligned').toBeLessThan(2);
  expect(Math.abs(buttons[2]!.y - buttons[3]!.y), 'C and D buttons aligned').toBeLessThan(2);
  await noOverflow(page, 'grid');

  // Playing a video inline does not pick its option.
  await play(videos.first());
  await expect.poll(() => paused(videos.first())).toBe(false);
  await page.waitForTimeout(200);
  await expect(card(page)).toHaveAttribute('data-question-state', 'open');
  await shot(page, 'question-video-options');

  // One gallery: A, then B (a video), then C (the picture), then D; the video browsed away from pauses.
  await grid.getByRole('button', { name: /Expand/ }).first().click();
  await expect(lightbox(page)).toBeVisible();
  await expect(lightbox(page)).toContainText('A: Fast');
  await expect(lightbox(page)).toContainText('1 / 4');
  // The header: who asked, and the file.
  await expect(lightbox(page)).toContainText(`askv-asker-${test.info().project.name}`);
  await expect(lightbox(page)).toContainText('fast.webm');
  expect(await paused(lightbox(page).locator('video'))).toBe(false);
  await settled(page);
  await inViewport(page, lightbox(page).locator('video'), 'A in the lightbox');
  await opaqueScrim(page);
  await shot(page, 'question-video-gallery', true);
  await lightbox(page).getByRole('button', { name: 'Next' }).click();
  await expect(lightbox(page)).toContainText('B: Tall');
  await expect.poll(() => paused(videos.first())).toBe(true);
  await settled(page);
  await inViewport(page, lightbox(page).locator('video'), 'B (9:16) in the lightbox');
  await shot(page, 'question-video-gallery-portrait', true);
  await lightbox(page).getByRole('button', { name: 'Next' }).click();
  await expect(lightbox(page)).toContainText('C: Still');
  await expect(lightbox(page).locator('img')).toHaveCount(1);
  await lightbox(page).getByRole('button', { name: 'Next' }).click();
  await expect(lightbox(page)).toContainText('D: Slow');
  await page.keyboard.press('Escape');
  await expect(lightbox(page)).toHaveCount(0);
  // Every video is back in its place in the card.
  await expect(grid.locator('void-player video')).toHaveCount(3);
  await expect(card(page)).toHaveAttribute('data-question-state', 'open');

  await card(page).getByRole('button', { name: 'B: Tall', exact: true }).click();
  await expect(card(page)).toHaveAttribute('data-question-state', 'answered');
  await expect(card(page).getByRole('status')).toContainText('B: Tall');
  await expect(grid.locator('void-player video')).toHaveCount(3);
  await shot(page, 'question-video-options-answered');
});

/** A question with two long videos as options (one gallery), for the seek keys. */
async function askWithLongVideos(page: Page): Promise<string> {
  await page.setViewportSize({ width: 1280, height: 860 });
  const channel = await newChannel();
  const ids = [await upload(channel, { ...LONG_VIDEO, name: 'first long.webm' }), await upload(channel, { ...LONG_VIDEO, name: 'second long.webm' })];
  await request(
    'ask',
    {
      channel,
      question: 'Which take?',
      options: [
        { id: 'A', label: 'First', media: ids[0] },
        { id: 'B', label: 'Second', media: ids[1] },
      ],
      attachment_ids: ids,
      for: [answerer()],
    },
    tokens().asker,
  );
  await open(page, channel);
  return channel;
}

const playable = (video: Locator) => video.evaluate((v: HTMLVideoElement, type) => v.canPlayType(type) !== '', LONG_VIDEO.mimeType);

/** After a click on the video's own play button, ArrowRight and ArrowLeft seek it 5 s on and back. */
async function seeksAfterPlay(page: Page, video: Locator, player: Locator): Promise<void> {
  await video.evaluate((v: HTMLVideoElement) => {
    v.muted = true;
  });
  await expectPaused(video, false, await pressPlay(video));
  expect(await focusedIn(player), 'the focus stays with the player after a click on its play button').toBe(true);
  await pauseAt(video, 6);
  await page.keyboard.press('ArrowRight');
  await position(video).toBe(6 + STEP);
  await page.keyboard.press('ArrowLeft');
  await position(video).toBe(6);
  await page.keyboard.press('ArrowLeft');
  await position(video).toBe(6 - STEP);
}

test('ArrowLeft and ArrowRight seek an inline question video 5 s after a click on its play button', async ({ page }) => {
  await askWithLongVideos(page);
  const grid = card(page).locator('void-card-grid.sf-question__options');
  const player = grid.locator('void-player').first();
  const video = player.locator('video');
  await expect(video).toHaveCount(1);
  test.skip(!(await playable(video)), 'this browser build has no codec for it');
  await loaded(video);
  await seeksAfterPlay(page, video, player);
  // Seeking answers nothing.
  await expect(card(page)).toHaveAttribute('data-question-state', 'open');
});

/** Opens the gallery on option A's video, in the lightbox, once it can seek. */
async function expandFirst(page: Page): Promise<{ box: Locator; video: Locator }> {
  const grid = card(page).locator('void-card-grid.sf-question__options');
  await expect(grid.locator('void-player video')).toHaveCount(2);
  test.skip(!(await playable(grid.locator('void-player video').first())), 'this browser build has no codec for it');
  await grid.getByRole('button', { name: /Expand/ }).first().click();
  const box = lightbox(page);
  await expect(box).toBeVisible();
  await expect(box).toContainText('1 / 2');
  await expect(box).toContainText('A: First');
  const video = box.locator('video');
  await expect(video).toHaveCount(1);
  await loaded(video);
  await expect.poll(() => box.evaluate((d) => getComputedStyle(d).opacity)).toBe('1');
  return { box, video };
}

test('ArrowLeft and ArrowRight seek a question video in the lightbox after a click on its play button', async ({ page, browserName }) => {
  // Chromium paints no control bar on a paused clip that <void-player> has moved into its lightbox, also on hover,
  // until its controls attribute is set again: there is no play button to click. Seeking itself works there.
  test.fixme(browserName === 'chromium', "Voidable: Chromium hides the native controls of a clip <void-player> moved into its lightbox");
  await askWithLongVideos(page);
  const { box, video } = await expandFirst(page);
  await video.evaluate((v: HTMLVideoElement) => v.pause());
  // The arrows seek the video and stay on its slide. The dialog is inside the player.
  await seeksAfterPlay(page, video, page.locator('void-player').filter({ has: box }));
  await expect(box).toContainText('1 / 2');
  await expect(box).toContainText('A: First');
});

test('from the lightbox buttons of a question, ArrowLeft and ArrowRight browse its videos', async ({ page }) => {
  await askWithLongVideos(page);
  const { box } = await expandFirst(page);
  await box.getByRole('button', { name: 'Close' }).focus();
  await page.keyboard.press('ArrowRight');
  await expect(box).toContainText('2 / 2');
  await expect(box).toContainText('B: Second');
  await page.keyboard.press('ArrowLeft');
  await expect(box).toContainText('1 / 2');
  await expect(box).toContainText('A: First');
  await page.keyboard.press('Escape');
  await expect(lightbox(page)).toHaveCount(0);
  await expect(card(page)).toHaveAttribute('data-question-state', 'open');
});
