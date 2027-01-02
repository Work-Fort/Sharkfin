// Videos in questions (A2UI cards), against a real daemon: a single-cut review with the question's own video, and
// options with videos and pictures browsed as one gallery.
import { test, expect, type Locator, type Page } from '@playwright/test';
import { mkdirSync } from 'fs';
import { getConfig } from './scope-host';
import { fixture, png, request, type TestFile } from './files';
import { LONG_VIDEO, STEP, expectPaused, focusedIn, loaded, pauseAt, position, pressPlay } from './seek-keys';
import { installPreferences, savedDrafts } from './host-bridges';

test.beforeEach(({ page }) => installPreferences(page));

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

async function upload(channel: string, f: TestFile, token = tokens().asker): Promise<string> {
  const { daemonAddr } = getConfig();
  const size = f.size ? `&width=${f.size[0]}&height=${f.size[1]}` : '';
  const res = await fetch(`http://${daemonAddr}/api/v1/channels/${channel}/attachments?filename=${encodeURIComponent(f.name)}${size}`, {
    method: 'POST',
    headers: { Authorization: `Bearer ${token}`, 'Content-Type': f.mimeType },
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
  const scrim = await lightbox(page).evaluate((el) => {
    const probe = el.appendChild(document.createElement('span'));
    probe.style.opacity = 'var(--void-scrim-alpha)';
    const alpha = Number(getComputedStyle(probe).opacity);
    probe.remove();
    return { alpha, parent: el.parentElement?.tagName.toLowerCase() + '.' + (el.parentElement?.className ?? '') };
  });
  expect(scrim.alpha, `scrim (dialog in ${scrim.parent})`).toBeGreaterThanOrEqual(0.94);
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

/** On a phone the viewer's note waits behind a button (gallery-phone.spec.ts); a wide window shows it at once. */
async function unfoldNote(page: Page): Promise<void> {
  if (page.viewportSize()!.width > 640) return;
  await lightbox(page).getByRole('button', { name: 'Notes', exact: true }).click();
  await expect(lightbox(page).getByRole('textbox', { name: 'Notes' })).toBeVisible();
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
    // The video, then the question and the option.
    const [q, v, approve] = [
      await card(page).locator('p[data-a2ui-id="question"]').boundingBox(),
      await video.boundingBox(),
      await card(page).getByRole('button', { name: 'A: Approve', exact: true }).boundingBox(),
    ];
    expect(q!.y).toBeGreaterThan(v!.y + v!.height - 1);
    expect(approve!.y).toBeGreaterThan(q!.y + q!.height - 1);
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
    // The video stays on the answered card, once it is opened.
    await card(page).getByRole('button', { name: 'Details' }).click();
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
  await card(page).getByRole('button', { name: 'Send now' }).click();
  await expect(card(page)).toHaveAttribute('data-question-state', 'answered');
  await expect(card(page).getByRole('status')).toContainText('B: Tall');
  await card(page).getByRole('button', { name: 'Details' }).click();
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

test('ArrowLeft and ArrowRight seek a question video in the lightbox after a click on its play button', async ({ page }) => {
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

// --- Insert timestamp: the video's current time into the note ---

async function askNote(page: Page, question: string, extra: Record<string, unknown> = {}): Promise<string> {
  const channel = await newChannel();
  const id = await upload(channel, LONG_VIDEO, tokens().noteAsker);
  await request(
    'ask',
    {
      channel,
      question,
      options: [{ id: 'A', label: 'Approve' }],
      other: true,
      other_label: 'Notes',
      media: id,
      attachment_ids: [id],
      for: [answerer()],
      ...extra,
    },
    tokens().noteAsker,
  );
  return channel;
}
const noteField = (page: Page) => card(page).getByRole('textbox', { name: 'Notes' });
const insertButton = (page: Page) => card(page).getByRole('button', { name: 'Insert timestamp' });
const fieldState = (field: Locator) =>
  field.evaluate((el) => {
    const input = (el instanceof HTMLTextAreaElement ? el : (el.shadowRoot?.querySelector('textarea') ?? el)) as HTMLTextAreaElement;
    return { value: input.value, start: input.selectionStart, end: input.selectionEnd, focused: input === document.activeElement || input.getRootNode() instanceof ShadowRoot && (input.getRootNode() as ShadowRoot).activeElement === input };
  });

test('Insert timestamp: the time at the caret, again later, playback untouched, Send delivers the text', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 860 });
  const channel = await askNote(page, 'Review the cut with timestamps');
  await open(page, channel);
  const video = card(page).locator('.sf-question__player void-player video');
  await ready(video);
  await expect(insertButton(page)).toBeVisible();

  // Send sits inside the field, Insert timestamp in the row under it.
  const [ts, send, own] = [
    await insertButton(page).boundingBox(),
    await card(page).getByRole('button', { name: 'Send', exact: true }).boundingBox(),
    await noteField(page).boundingBox(),
  ];
  expect(send!.y).toBeGreaterThanOrEqual(own!.y);
  expect(send!.y + send!.height).toBeLessThanOrEqual(own!.y + own!.height + 1);
  expect(ts!.y).toBeGreaterThanOrEqual(own!.y + own!.height - 1);

  await noteField(page).fill('cut here, fix');
  await pauseAt(video, 7.9);
  await page.evaluate(() => {
    const v = document.querySelector('.sf-question__player video') as HTMLVideoElement;
    (window as unknown as { __pauses: number }).__pauses = 0;
    v.addEventListener('pause', () => ((window as unknown as { __pauses: number }).__pauses += 1));
  });
  // Caret after "cut here, ": the time goes there, with a space where one is missing.
  await noteField(page).evaluate((el) => {
    const input = (el instanceof HTMLTextAreaElement ? el : el.shadowRoot!.querySelector('textarea')!);
    input.focus();
    input.setSelectionRange(10, 10);
  });
  await insertButton(page).click();
  let st = await fieldState(noteField(page));
  expect(st.value).toBe('cut here, 0:07 fix');
  expect(st.start).toBe('cut here, 0:07'.length);
  expect(st.end).toBe(st.start);
  expect(st.focused).toBe(true);

  // Playing: seek and insert again at the caret (the end of the text, after typing).
  await play(video);
  await video.evaluate((v: HTMLVideoElement) => (v.currentTime = 12));
  await page.keyboard.type(' and');
  await insertButton(page).click();
  st = await fieldState(noteField(page));
  expect(st.value).toMatch(/^cut here, 0:07 and 0:1[2-4] fix$/);
  expect(st.focused).toBe(true);
  expect(await paused(video)).toBe(false);
  expect(await page.evaluate(() => (window as unknown as { __pauses: number }).__pauses)).toBe(0);
  const sent = st.value;

  await card(page).getByRole('button', { name: 'Send', exact: true }).click();
  await expect(card(page)).toHaveAttribute('data-question-state', 'answered');
  await expect(card(page).getByRole('status')).toContainText(`Notes: ${sent}`);
  // Answered: nothing left to insert into, and no draft kept.
  await expect(insertButton(page)).toHaveCount(0);
  expect(JSON.stringify(await savedDrafts(page))).not.toContain('0:07');
});

test('Insert timestamp: a selection is replaced, an unfocused field is appended to', async ({ page }) => {
  const channel = await askNote(page, 'Selection and append');
  await open(page, channel);
  const video = card(page).locator('.sf-question__player void-player video');
  await ready(video);
  await pauseAt(video, 3725 > 1e9 ? 0 : 5);
  // Never focused: appended.
  await insertButton(page).click();
  expect((await fieldState(noteField(page))).value).toBe('0:05');
  await pauseAt(video, 9);
  await noteField(page).evaluate((el) => {
    const input = (el instanceof HTMLTextAreaElement ? el : el.shadowRoot!.querySelector('textarea')!);
    input.focus();
    input.setSelectionRange(0, 4);
  });
  await insertButton(page).click();
  expect((await fieldState(noteField(page))).value).toBe('0:09');
});

/** Puts the caret in the note, as a click there does. */
const caretAt = (page: Page, at: number) =>
  noteField(page).evaluate((el, pos) => {
    const input = (el instanceof HTMLTextAreaElement ? el : el.shadowRoot!.querySelector('textarea')!);
    input.focus();
    input.setSelectionRange(pos, pos);
  }, at);

/**
 * Presses Insert timestamp and, before the next frame, does `then` in the note; returns the note's state two frames
 * later. In one task, so a slow frame can't decide the result.
 */
const insertThen = (scope: Locator, then: 'nothing' | 'select' | 'leave') =>
  scope.getByRole('button', { name: 'Insert timestamp' }).evaluate(async (button: HTMLElement, what) => {
    const deepActive = () => {
      let a = document.activeElement;
      while (a?.shadowRoot?.activeElement) a = a.shadowRoot.activeElement;
      return a;
    };
    button.click();
    const input = deepActive() as HTMLTextAreaElement;
    if (what === 'select') input.setSelectionRange(0, 3);
    if (what === 'leave') input.blur();
    for (let i = 0; i < 2; i++) await new Promise((r) => requestAnimationFrame(r));
    return { value: input.value, start: input.selectionStart, end: input.selectionEnd, focused: deepActive() === input };
  }, then);

for (const where of ['card', 'viewer']) {
  test(`Insert timestamp in the ${where} leaves the caret after the time, and what the person does next alone`, async ({ page }) => {
    const channel = await askNote(page, `Caret after insert ${where}`);
    await open(page, channel);
    const video = card(page).locator('.sf-question__player void-player video');
    await ready(video);
    await pauseAt(video, 5);
    await noteField(page).fill('one two');
    let scope = card(page);
    if (where === 'viewer') {
      await card(page).getByRole('button', { name: /Expand/ }).click();
      await expect(lightbox(page)).toBeVisible();
      await settled(page);
      scope = lightbox(page);
    }
    const note = scope.getByRole('textbox', { name: 'Notes' });
    await expect.poll(async () => (await fieldState(note)).value).toBe('one two');
    await note.evaluate((el: HTMLTextAreaElement) => {
      el.focus();
      el.setSelectionRange(3, 3);
    });
    expect(await insertThen(scope, 'nothing')).toEqual({ value: 'one 0:05 two', start: 8, end: 8, focused: true });
    // A selection made right after the insertion stays, and the next time replaces it.
    expect(await insertThen(scope, 'select')).toMatchObject({ value: 'one 0:05 0:05 two', start: 0, end: 3, focused: true });
    // The field isn't focused again once the person has left it.
    expect(await insertThen(scope, 'leave')).toMatchObject({ value: '0:05 0:05 0:05 two', focused: false });
  });
}

for (const key of ['Enter', 'Space']) {
  test(`Insert timestamp with ${key} uses the caret of now, not of an earlier mouse press`, async ({ page }) => {
    const channel = await askNote(page, `Keyboard timestamp ${key}`);
    await open(page, channel);
    const video = card(page).locator('.sf-question__player void-player video');
    await ready(video);
    await pauseAt(video, 5);
    await noteField(page).fill('one two');
    await caretAt(page, 3);
    await insertButton(page).click();
    expect((await fieldState(noteField(page))).value).toBe('one 0:05 two');

    // More text, the caret moved, then the button by keyboard.
    await page.keyboard.press('End');
    await page.keyboard.type(' three four');
    await caretAt(page, 'one 0:05 two three'.length);
    await pauseAt(video, 9);
    // Past Send, which is inside the field.
    await page.keyboard.press('Tab');
    await page.keyboard.press('Tab');
    await expect(insertButton(page)).toBeFocused();
    await page.keyboard.press(key);
    const st = await fieldState(noteField(page));
    expect(st.value).toBe('one 0:05 two three 0:09 four');
    expect(st.start).toBe('one 0:05 two three 0:09'.length);
    expect(st.focused).toBe(true);
  });
}

test('Insert timestamp by keyboard after a mouse press that was let go elsewhere uses the caret of now', async ({ page }) => {
  const channel = await askNote(page, 'Abandoned press');
  await open(page, channel);
  const video = card(page).locator('.sf-question__player void-player video');
  await ready(video);
  await pauseAt(video, 5);
  await noteField(page).fill('one two');
  await caretAt(page, 0);
  const box = (await insertButton(page).boundingBox())!;
  await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
  await page.mouse.down();
  await page.mouse.move(2, 2);
  await page.mouse.up();
  expect((await fieldState(noteField(page))).value).toBe('one two');

  await caretAt(page, 3);
  await page.keyboard.press('Tab');
  await page.keyboard.press('Tab');
  await expect(insertButton(page)).toBeFocused();
  await page.keyboard.press('Enter');
  expect((await fieldState(noteField(page))).value).toBe('one 0:05 two');
});

test('the note draft survives a reload and a failed send, and goes once the answer is accepted', async ({ page }) => {
  const channel = await askNote(page, 'Draft question');
  let failNext = true;
  await page.routeWebSocket(/\/ws/, (ws) => {
    const server = ws.connectToServer();
    ws.onMessage((raw) => {
      const msg = JSON.parse(String(raw));
      if (msg.type === 'a2ui_respond' && failNext) {
        failNext = false;
        ws.send(JSON.stringify({ type: 'a2ui_respond', ref: msg.ref, ok: false, d: { message: 'boom' } }));
        return;
      }
      server.send(raw);
    });
    server.onMessage((raw) => ws.send(raw));
  });
  await open(page, channel);
  const video = card(page).locator('.sf-question__player void-player video');
  await ready(video);
  await pauseAt(video, 192);
  await noteField(page).fill('too slow at');
  await insertButton(page).click();
  const text = 'too slow at 0:' + String(Math.floor((await video.evaluate((v: HTMLVideoElement) => v.currentTime)) % 60)).padStart(2, '0');
  expect((await fieldState(noteField(page))).value.startsWith('too slow at 0:')).toBe(true);
  const typed = (await fieldState(noteField(page))).value;

  // A failed send: the card is rebuilt (sending toggles), and the text is still there.
  await card(page).getByRole('button', { name: 'Send', exact: true }).click();
  await expect(card(page).getByRole('alert')).toContainText('boom');
  await expect(card(page)).toHaveAttribute('data-question-state', 'open');
  await expect.poll(async () => (await fieldState(noteField(page))).value).toBe(typed);
  void text;

  // A reload.
  await page.reload();
  await expect(page.locator('void-compose-input')).toBeVisible();
  await expect.poll(async () => (await fieldState(noteField(page))).value).toBe(typed);

  // Accepted: cleared.
  await card(page).getByRole('button', { name: 'Send', exact: true }).click();
  await expect(card(page)).toHaveAttribute('data-question-state', 'answered');
  expect(JSON.stringify(await savedDrafts(page))).not.toContain('too slow at');
});

test('the viewer shares the note with the card; typing there does not play, seek or browse', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 860 });
  const channel = await askNote(page, 'Viewer note question');
  await open(page, channel);
  const video = card(page).locator('.sf-question__player void-player video');
  await ready(video);
  await noteField(page).fill('card text');
  await pauseAt(video, 10);
  await card(page).getByRole('button', { name: /Expand/ }).click();
  await expect(lightbox(page)).toBeVisible();
  await settled(page);
  const big = lightbox(page).locator('video');
  const viewerNote = lightbox(page).getByRole('textbox', { name: 'Notes' });
  await expect(viewerNote).toBeVisible();
  // The card's text is there.
  await expect.poll(async () => (await fieldState(viewerNote)).value).toBe('card text');
  await inViewport(page, viewerNote, 'viewer note');
  await inViewport(page, lightbox(page).getByRole('button', { name: 'Insert timestamp' }), 'viewer insert');
  await inViewport(page, lightbox(page).getByRole('button', { name: 'Send', exact: true }), 'viewer send');

  const before = await big.evaluate((v: HTMLVideoElement) => v.currentTime);
  // Typing: space, arrows, Home/End edit the text and do nothing else.
  await viewerNote.evaluate((el) => (el instanceof HTMLTextAreaElement ? el : el.shadowRoot!.querySelector('textarea')!).focus());
  await page.keyboard.press('End');
  await page.keyboard.type(' a b');
  await page.keyboard.press('ArrowLeft');
  await page.keyboard.press('ArrowLeft');
  await page.keyboard.press('Home');
  await page.keyboard.press('ArrowRight');
  await page.keyboard.press('End');
  expect((await fieldState(viewerNote)).value).toBe('card text a b');
  expect(await paused(big)).toBe(true);
  expect(await big.evaluate((v: HTMLVideoElement) => v.currentTime), `was ${before}`).toBe(before);
  await expect(lightbox(page)).toBeVisible();
  await shot(page, 'question-video-note-lightbox', true);

  await lightbox(page).getByRole('button', { name: 'Insert timestamp' }).click();
  expect((await fieldState(viewerNote)).value).toBe('card text a b 0:10');
  expect((await fieldState(viewerNote)).focused).toBe(true);

  await page.keyboard.press('Escape');
  await expect(lightbox(page)).toHaveCount(0);
  await expect.poll(async () => (await fieldState(noteField(page))).value).toBe('card text a b 0:10');
  await shot(page, 'question-video-note');

  // And the other way: typing on the card shows in the viewer.
  await noteField(page).fill('from the card');
  await card(page).getByRole('button', { name: /Expand/ }).click();
  await expect(lightbox(page)).toBeVisible();
  await expect.poll(async () => (await fieldState(lightbox(page).getByRole('textbox', { name: 'Notes' }))).value).toBe('from the card');
  // Send from the viewer answers.
  await lightbox(page).getByRole('button', { name: 'Send', exact: true }).click();
  await expect(card(page)).toHaveAttribute('data-question-state', 'answered');
});

test('options with videos: the last played clip, prefixed with its option', async ({ page }) => {
  const channel = await newChannel();
  const ids = [await upload(channel, { ...LONG_VIDEO, name: 'one.webm' }), await upload(channel, { ...LONG_VIDEO, name: 'two.webm' })];
  await request(
    'ask',
    {
      channel,
      question: 'Which take?',
      options: [
        { id: 'A', label: 'One', media: ids[0] },
        { id: 'B', label: 'Two', media: ids[1] },
      ],
      other: true,
      other_label: 'Notes',
      attachment_ids: ids,
      for: [answerer()],
    },
    tokens().asker,
  );
  await open(page, channel);
  const second = card(page).locator('.sf-question__player void-player video').nth(1);
  await ready(second);
  await pauseAt(second, 11);
  await insertButton(page).click();
  expect((await fieldState(noteField(page))).value).toBe('B 0:11');
});

test('no Insert timestamp on a question without a video', async ({ page }) => {
  const channel = await newChannel();
  await request(
    'ask',
    { channel, question: 'No video here', options: [{ id: 'A', label: 'Yes' }], other: true, other_label: 'Notes', for: [answerer()] },
    tokens().asker,
  );
  await open(page, channel);
  await expect(noteField(page)).toBeVisible();
  await expect(insertButton(page)).toHaveCount(0);
});

test('the note row and the viewer controls fit a phone', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 800 });
  const channel = await askNote(page, 'Phone note');
  await open(page, channel);
  const video = card(page).locator('.sf-question__player void-player video');
  await ready(video);
  await noOverflow(page, 'phone card');
  for (const b of ['Insert timestamp', 'Send']) await inViewport(page, card(page).getByRole('button', { name: b, exact: true }), `card ${b}`);
  const field = await noteField(page).boundingBox();
  expect(field!.width, 'the field is not squeezed').toBeGreaterThan(120);
  await shot(page, 'question-video-note-phone');
  await card(page).getByRole('button', { name: /Expand/ }).click();
  await expect(lightbox(page)).toBeVisible();
  await unfoldNote(page);
  await settled(page);
  for (const el of [
    lightbox(page).getByRole('textbox', { name: 'Notes' }),
    lightbox(page).getByRole('button', { name: 'Insert timestamp' }),
    lightbox(page).getByRole('button', { name: 'Send', exact: true }),
    lightbox(page).locator('video'),
  ]) await inViewport(page, el, 'viewer control');
  await shot(page, 'question-video-note-lightbox-phone', true);
});

// --- Never lose a note (#sharkfin#2360) ---

const TOO_LONG = 'free text must be valid UTF-8 of at most 2000 bytes';
/** Sets a field's text without typing it (a long note), as input events the card follows. */
async function setText(field: Locator, text: string): Promise<void> {
  await field.evaluate((el, value) => {
    const input = (el instanceof HTMLTextAreaElement ? el : el.shadowRoot!.querySelector('textarea')!) as HTMLTextAreaElement;
    input.focus();
    input.value = value;
    input.dispatchEvent(new Event('input', { bubbles: true, composed: true }));
  }, text);
}
const sendButton = (page: Page, scope?: Locator) => (scope ?? card(page)).getByRole('button', { name: 'Send', exact: true });

test('a refused send keeps the whole note, and a second Send delivers it', async ({ page }) => {
  const channel = await askNote(page, 'Long note question');
  let refuse = true;
  await page.routeWebSocket(/\/ws/, (ws) => {
    const server = ws.connectToServer();
    ws.onMessage((raw) => {
      const msg = JSON.parse(String(raw));
      if (msg.type === 'a2ui_respond' && refuse) {
        refuse = false;
        ws.send(JSON.stringify({ type: 'a2ui_respond', ref: msg.ref, ok: false, d: { message: TOO_LONG } }));
        return;
      }
      server.send(raw);
    });
    server.onMessage((raw) => ws.send(raw));
  });
  await open(page, channel);
  await ready(card(page).locator('.sf-question__player void-player video'));
  const note = Array.from({ length: 150 }, (_, i) => `line ${i} at 0:${String(i % 60).padStart(2, '0')} needs a cut`).join(' ');
  expect(note.length).toBeGreaterThan(4000);
  await setText(noteField(page), note);
  await sendButton(page).click();
  await expect(card(page).getByRole('alert')).toContainText(TOO_LONG);
  await expect(card(page)).toHaveAttribute('data-question-state', 'open');
  await expect.poll(async () => (await fieldState(noteField(page))).value).toBe(note);
  // Editable, and sent again.
  await noteField(page).press('End');
  await page.keyboard.type(' end');
  await sendButton(page).click();
  await expect(card(page)).toHaveAttribute('data-question-state', 'answered');
  await expect(card(page).getByRole('status')).toContainText('end');
  await expect(card(page).getByRole('status')).toContainText('line 149 at 0:29 needs a cut');
});

test('the counter shows from 90% of the limit, and over it Send is off and the text stays', async ({ page }) => {
  const channel = await askNote(page, 'Counter question');
  await open(page, channel);
  await ready(card(page).locator('.sf-question__player void-player video'));
  const counter = card(page).locator('p[data-note-counter]');
  await setText(noteField(page), 'x'.repeat(1000));
  await expect(counter).toHaveCount(0);
  await expect(sendButton(page)).toBeEnabled();
  await setText(noteField(page), 'x'.repeat(60000));
  await expect(counter).toContainText('5536 bytes left');
  await expect(sendButton(page)).toBeEnabled();
  // At the limit: still sendable. Bytes, not characters: 'é' is two.
  await setText(noteField(page), 'é'.repeat(32768));
  await expect(counter).toContainText('0 bytes left');
  await expect(sendButton(page)).toBeEnabled();
  const over = 'é'.repeat(32768) + 'x';
  await setText(noteField(page), over);
  await expect(counter).toContainText('1 bytes over');
  await expect(sendButton(page)).toBeDisabled();
  await expect.poll(async () => (await fieldState(noteField(page))).value.length).toBe(over.length);
  // Enter doesn't send it either.
  await noteField(page).press('Enter');
  await expect(card(page)).toHaveAttribute('data-question-state', 'open');
  // The viewer says the same and keeps Send off.
  await card(page).getByRole('button', { name: /Expand/ }).click();
  await expect(lightbox(page)).toBeVisible();
  await expect(lightbox(page).locator('[data-note-counter]')).toContainText('1 bytes over');
  await expect(sendButton(page, lightbox(page))).toBeDisabled();
  await page.keyboard.press('Escape');
  await expect(lightbox(page)).toHaveCount(0);
  // Shortened: Send is on and delivers the exact text.
  const fits = 'é'.repeat(32768);
  await setText(noteField(page), fits);
  await expect(sendButton(page)).toBeEnabled();
  await sendButton(page).click();
  await expect(card(page)).toHaveAttribute('data-question-state', 'answered');
});

test('someone else answered first: the unsent note stays visible and copyable, labelled as not sent', async ({ page }) => {
  const channel = await askNote(page, 'Race question');
  await open(page, channel);
  await ready(card(page).locator('.sf-question__player void-player video'));
  await noteField(page).fill('my careful note at 0:42');
  // The asker resolves it from elsewhere before this person sends.
  const asked = await request('history', { channel }, tokens().answerer);
  const q = [...asked.messages].reverse().find((m: { prompt?: unknown; metadata?: unknown }) => JSON.stringify(m).includes('a2ui_prompt'));
  const res = await fetch(`http://${getConfig().daemonAddr}/api/v1/channels/${channel}/messages/${q.seq}/a2ui-resolve`, {
    method: 'POST',
    headers: { Authorization: `Bearer ${tokens().noteAsker}`, 'Content-Type': 'application/json' },
    body: JSON.stringify({ summary: 'Resolved elsewhere', resolved_by: `askv-note-asker-${test.info().project.name}` }),
  });
  expect(res.ok, `resolve ${res.status}`).toBe(true);
  // The push locks the card; the note is still shown, as not sent.
  await expect(card(page)).toHaveAttribute('data-question-state', 'answered');
  const unsent = card(page).locator('[data-unsent-note]');
  await expect(unsent).toContainText('not sent');
  await expect(unsent.locator('textarea')).toHaveValue('my careful note at 0:42');
  expect(JSON.stringify(await savedDrafts(page))).toContain('my careful note');
});

test('a send that loses the race keeps the note too', async ({ page }) => {
  const channel = await askNote(page, 'Race on send');
  // The push of the other answer is held back: the person's own Send finds the card answered.
  await page.routeWebSocket(/\/ws/, (ws) => {
    const server = ws.connectToServer();
    ws.onMessage((raw) => server.send(raw));
    server.onMessage((raw) => {
      if (String(raw).includes('a2ui.responded')) return;
      ws.send(raw);
    });
  });
  await open(page, channel);
  await ready(card(page).locator('.sf-question__player void-player video'));
  await noteField(page).fill('lost the race');
  const asked = await request('history', { channel }, tokens().answerer);
  const q = [...asked.messages].reverse().find((m: unknown) => JSON.stringify(m).includes('a2ui_prompt'));
  const res = await fetch(`http://${getConfig().daemonAddr}/api/v1/channels/${channel}/messages/${q.seq}/a2ui-resolve`, {
    method: 'POST',
    headers: { Authorization: `Bearer ${tokens().noteAsker}`, 'Content-Type': 'application/json' },
    body: JSON.stringify({ summary: 'Resolved elsewhere', resolved_by: `askv-note-asker-${test.info().project.name}` }),
  });
  expect(res.ok).toBe(true);
  await sendButton(page).click();
  await expect(card(page)).toHaveAttribute('data-question-state', 'answered');
  await expect(card(page).locator('[data-unsent-note] textarea')).toHaveValue('lost the race');
});

test('an answer option called Send is not disabled by an over-limit note; the note\'s Send is', async ({ page }) => {
  const channel = await askNote(page, 'Option named Send', { options: [{ id: 'A', label: 'Send' }] });
  await open(page, channel);
  await ready(card(page).locator('.sf-question__player void-player video'));
  await setText(noteField(page), 'é'.repeat(32768) + 'x');
  await expect(card(page).locator('p[data-note-counter]')).toContainText('1 bytes over');
  // The option renders as "A: Send"; the note's Send is the last button, in the note row.
  await expect(card(page).getByRole('button', { name: 'A: Send' })).toBeEnabled();
  await expect(sendButton(page)).toBeDisabled();
});

// --- A roomier note: several lines, the card's full width ---

const LONG_NOTE = Array.from({ length: 14 }, (_, i) => `0:${String(i * 3).padStart(2, '0')} the cut is late here, trim it`).join('\n');
/** The field's height, whether its text scrolls inside it, and its line height. */
const fieldSize = (field: Locator) =>
  field.evaluate((el) => {
    const t = (el instanceof HTMLTextAreaElement ? el : el.shadowRoot!.querySelector('textarea')!) as HTMLTextAreaElement;
    return { height: t.getBoundingClientRect().height, scrolls: t.scrollHeight > t.clientHeight + 1, line: parseFloat(getComputedStyle(t).lineHeight) };
  });

for (const [name, width, height] of [['desktop', 1280, 860], ['phone', 390, 800]] as const) {
  test(`the note is as wide as the card and grows, then scrolls (${name})`, async ({ page }) => {
    await page.setViewportSize({ width, height });
    const channel = await askNote(page, `Roomy note ${name}`);
    await open(page, channel);
    await ready(card(page).locator('.sf-question__player void-player video'));
    const field = noteField(page);
    // The content box of the card: what the question's own column takes.
    const content = await card(page).locator('.void-a2ui-column').first().evaluate((el) => el.getBoundingClientRect().width);
    expect((await field.boundingBox())!.width, 'as wide as the card').toBeGreaterThan(content - 8);
    const empty = await fieldSize(field);
    await shot(page, `note-empty-${name}`);
    await setText(field, 'one\ntwo\nthree\nfour\nfive\nsix');
    await expect.poll(async () => (await fieldSize(field)).height).toBeGreaterThan(empty.height + empty.line);
    const six = await fieldSize(field);
    expect(six.scrolls, 'six lines all show').toBe(false);
    await shot(page, `note-six-${name}`);
    await setText(field, LONG_NOTE);
    await expect.poll(async () => (await fieldSize(field)).scrolls).toBe(true);
    expect(Math.abs((await fieldSize(field)).height - six.height), 'stops growing at six lines').toBeLessThan(2);
    await noOverflow(page, `${name} long note`);
    // Insert timestamp is in a row under it, and Send inside it, at its end.
    const buttons = async (scope: Locator) => [
      (await scope.getByRole('button', { name: 'Insert timestamp' }).boundingBox())!,
      (await scope.getByRole('button', { name: 'Send', exact: true }).boundingBox())!,
    ];
    // Polled: when a growing note makes the card taller than the list, the list scrolls to its end a frame later, and
    // the two positions could be read on either side of that scroll.
    const rowOffset = async () => {
      const [ts, send] = await buttons(card(page));
      return ts!.y - (send!.y + send!.height);
    };
    await expect.poll(rowOffset, 'Insert timestamp just under Send').toBeGreaterThanOrEqual(0);
    await expect.poll(rowOffset, 'Insert timestamp just under Send').toBeLessThan(24);
    await shot(page, `note-long-${name}`);

    await card(page).getByRole('button', { name: /Expand/ }).click();
    await expect(lightbox(page)).toBeVisible();
    await unfoldNote(page);
    await settled(page);
    const viewer = lightbox(page).getByRole('textbox', { name: 'Notes' });
    await expect.poll(async () => (await fieldState(viewer)).value).toBe(LONG_NOTE);
    const big = await fieldSize(viewer);
    expect(big.height, 'several lines in the viewer').toBeGreaterThan(big.line * 2);
    expect(big.scrolls).toBe(true);
    const [ts, send] = await buttons(lightbox(page));
    expect(Math.abs(ts!.y - send!.y), 'viewer buttons on one row').toBeLessThan(4);
    for (const el of [viewer, lightbox(page).getByRole('button', { name: 'Send', exact: true }), lightbox(page).locator('video')]) await inViewport(page, el, 'viewer');
    // The clip is small (320 by 180): it still shows at its own size, not squeezed by the note.
    const shown = await lightbox(page).locator('video').evaluate((v: HTMLVideoElement) => [v.getBoundingClientRect().height, v.videoHeight]);
    expect(shown[0], 'the video keeps its room').toBeGreaterThanOrEqual(shown[1]! - 1);
    await shot(page, `note-long-lightbox-${name}`, true);
    await setText(viewer, 'one\ntwo\nthree\nfour');
    await expect.poll(async () => (await fieldSize(viewer)).scrolls, 'four lines all show in the viewer').toBe(false);
    await shot(page, `note-four-lightbox-${name}`, true);
  });
}

for (const where of ['card', 'viewer'] as const) {
  test(`Shift+Enter adds a line and Enter sends, breaks kept in the answer and the reply (${where})`, async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 860 });
    const channel = await askNote(page, `Lines from the ${where}`);
    await open(page, channel);
    await ready(card(page).locator('.sf-question__player void-player video'));
    if (where === 'viewer') {
      await card(page).getByRole('button', { name: /Expand/ }).click();
      await expect(lightbox(page)).toBeVisible();
    }
    const field = where === 'card' ? noteField(page) : lightbox(page).getByRole('textbox', { name: 'Notes' });
    await field.click();
    await page.keyboard.type('0:07 too slow');
    await page.keyboard.press('Shift+Enter');
    await page.keyboard.type('0:12 good');
    await expect(card(page)).toHaveAttribute('data-question-state', 'open');
    expect((await fieldState(field)).value).toBe('0:07 too slow\n0:12 good');
    await page.keyboard.press('Enter');
    await expect(card(page)).toHaveAttribute('data-question-state', 'answered');
    const { messages } = await request('history', { channel }, tokens().answerer);
    expect(JSON.stringify(messages)).toContain('"0:07 too slow\\n0:12 good"');
    expect(messages.map((m: { body: string }) => m.body).join('|')).toContain('Notes - 0:07 too slow\n0:12 good');
    if (where === 'viewer') await page.keyboard.press('Escape');
    // Two lines on the locked card too.
    const text = await card(page).getByRole('status').evaluate((el) => (el as HTMLElement).innerText);
    expect(text).toMatch(/0:07 too slow\n0:12 good/);
    await shot(page, `note-lines-answered-${where}`);
  });
}

test('while an answer waits in the viewer the note is off there and on the card, and Enter in it sends nothing', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 860 });
  const channel = await askNote(page, 'Waiting with a note');
  await open(page, channel);
  await ready(card(page).locator('.sf-question__player void-player video'));
  await card(page).getByRole('button', { name: /Expand/ }).click();
  await expect(lightbox(page)).toBeVisible();
  const note = lightbox(page).getByRole('textbox', { name: 'Notes' });
  await setText(note, 'first\nsecond');
  await lightbox(page).getByRole('button', { name: 'Approve' }).click();
  // With a note typed, Approve is refused in the viewer, and the note stays.
  await expect(lightbox(page).getByRole('alert')).toContainText('You typed text in Notes.');
  await expect(card(page)).toHaveAttribute('data-question-state', 'open');
  expect((await fieldState(note)).value).toBe('first\nsecond');
  await setText(note, '');
  await expect(lightbox(page).getByRole('alert')).toHaveCount(0);
  await lightbox(page).getByRole('button', { name: 'Approve' }).click();
  await expect(card(page)).toHaveAttribute('data-question-state', 'waiting');
  await expect(note).toBeDisabled();
  for (const name of ['Send', 'Insert timestamp']) await expect(lightbox(page).getByRole('button', { name, exact: true })).toBeDisabled();
  await note.dispatchEvent('keydown', { key: 'Enter', bubbles: true, composed: true, cancelable: true });
  await expect(card(page)).toHaveAttribute('data-question-state', 'waiting');
  await lightbox(page).getByRole('button', { name: 'Undo' }).click();
  await expect(note).toBeEnabled();
  const { messages } = await request('history', { channel }, tokens().answerer);
  expect(messages, 'only the question').toHaveLength(1);
});

// --- The viewer's controls as one composed area: the note at full width, one bar of buttons under it (#sharkfin#3569) ---

type Box = { x: number; y: number; width: number; height: number };
const right = (b: Box) => b.x + b.width;
const bottom = (b: Box) => b.y + b.height;
const overlap = (a: Box, b: Box) => a.x < right(b) - 0.5 && b.x < right(a) - 0.5 && a.y < bottom(b) - 0.5 && b.y < bottom(a) - 0.5;

/** The open viewer's note field and buttons, each whole inside the viewport and the caption, none over another. */
async function viewerControls(page: Page, names: string[]): Promise<{ field: Box; caption: Box; buttons: Box[] }> {
  const box = async (l: Locator) => (await l.boundingBox())!;
  const caption = await box(lightbox(page).locator('.void-lightbox-viewer-caption'));
  const note = lightbox(page).getByRole('textbox', { name: 'Notes' });
  const controls: [string, Locator][] = [
    ['Notes', note],
    ...names.map((name): [string, Locator] => [name, lightbox(page).getByRole('button', { name, exact: true })]),
  ];
  const all: Box[] = [];
  for (const [name, el] of controls) {
    await inViewport(page, el, name);
    const b = await box(el);
    expect(b.x, `${name} not clipped at the caption's start`).toBeGreaterThanOrEqual(caption.x - 1);
    expect(right(b), `${name} not clipped at the caption's end`).toBeLessThanOrEqual(right(caption) + 1);
    expect(b.y, `${name} not clipped at the caption's top`).toBeGreaterThanOrEqual(caption.y - 1);
    expect(bottom(b), `${name} not clipped at the caption's bottom`).toBeLessThanOrEqual(bottom(caption) + 1);
    all.push(b);
  }
  for (let i = 0; i < all.length; i++)
    for (let j = i + 1; j < all.length; j++) expect(overlap(all[i]!, all[j]!), `${controls[i]![0]} and ${controls[j]![0]} apart`).toBe(false);
  const [field, ...buttons] = all;
  return { field: field!, caption, buttons };
}

for (const [name, width, height] of [['desktop', 1280, 860], ['phone', 390, 800], ['small-phone', 320, 700]] as const) {
  test(`the viewer's note is full width over a bar of equally tall buttons (${name})`, async ({ page }) => {
    await page.setViewportSize({ width, height });
    const channel = await askNote(page, 'Review the final cut before it is published');
    await open(page, channel);
    await ready(card(page).locator('.sf-question__player void-player video'));
    await card(page).getByRole('button', { name: /Expand/ }).click();
    await expect(lightbox(page)).toBeVisible();
    await unfoldNote(page);
    await settled(page);
    await shot(page, `viewer-controls-${name}`, true);

    const { field, caption, buttons } = await viewerControls(page, ['Insert timestamp', 'Send', 'Approve']);
    const [insert, send, approve] = buttons as [Box, Box, Box];
    expect(field.width, 'the note takes the whole caption').toBeGreaterThan(caption.width - 40);
    for (const b of buttons) {
      expect(b.y, 'the buttons sit under the note').toBeGreaterThanOrEqual(bottom(field));
      // The smallest phone has no room for all three: the answer has a line of its own, from edge to edge.
      if (name !== 'small-phone' || b !== approve) expect(Math.abs(b.y - insert.y), 'one row').toBeLessThanOrEqual(1);
      expect(Math.abs(b.height - insert.height), 'one height').toBeLessThanOrEqual(1);
    }
    // Two groups: what belongs to the note at its start edge, the answer at its end edge.
    expect(Math.abs(insert.x - field.x), 'the note actions start where the note does').toBeLessThanOrEqual(1);
    // On a phone the arrow that folds the note away comes after the answer.
    const fold = name === 'desktop' ? null : (await lightbox(page).getByRole('button', { name: 'Notes', exact: true }).boundingBox())!;
    expect(Math.abs(right(fold ?? approve) - right(field)), 'the answer ends where the note does').toBeLessThanOrEqual(1);
    if (fold) expect(fold.width, 'the arrow takes no room from the answer').toBeLessThan(56);
    if (name === 'small-phone') expect(fold!.x - approve.x, 'the answer fills its line').toBeCloseTo(approve.width + 8, 0);
    else expect(approve.x - right(send), 'the groups are further apart than the buttons in one').toBeGreaterThan(send.x - right(insert) + 4);

    // Choosing doesn't move the note or its buttons sideways; Undo and Send now are as tall as the rest.
    await lightbox(page).getByRole('button', { name: 'Approve' }).click();
    await expect(card(page)).toHaveAttribute('data-question-state', 'waiting');
    await settled(page);
    await shot(page, `viewer-controls-waiting-${name}`, true);
    const waiting = await viewerControls(page, ['Insert timestamp', 'Send', 'Undo', 'Send now']);
    expect(Math.abs(waiting.field.width - field.width), 'the note keeps its width').toBeLessThanOrEqual(1);
    for (const b of waiting.buttons) expect(Math.abs(b.height - insert.height), 'one height while waiting').toBeLessThanOrEqual(1);
    await lightbox(page).getByRole('button', { name: 'Undo' }).click();
    await expect(card(page)).toHaveAttribute('data-question-state', 'open');
  });
}

for (const [name, width, height] of [['desktop', 1280, 860], ['phone', 390, 800]] as const) {
  test(`a long question and a full note leave the viewer's buttons in view (${name})`, async ({ page }) => {
    await page.setViewportSize({ width, height });
    const channel = await askNote(page, 'The second cut moves the title card and trims the opening. '.repeat(6).trim());
    await open(page, channel);
    await ready(card(page).locator('.sf-question__player void-player video'));
    await card(page).getByRole('button', { name: /Expand/ }).click();
    await expect(lightbox(page)).toBeVisible();
    await unfoldNote(page);
    await setText(lightbox(page).getByRole('textbox', { name: 'Notes' }), 'note '.repeat(12000));
    await expect(lightbox(page).locator('[data-note-counter]')).toBeVisible();
    await settled(page);
    await shot(page, `viewer-controls-full-${name}`, true);
    await viewerControls(page, ['Insert timestamp', 'Send', 'Approve']);
    await inViewport(page, lightbox(page).locator('video'), 'video');
  });
}
