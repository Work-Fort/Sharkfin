// The gallery on a phone (#voidable#1933): a question's picture or video gets the window, its long question and its
// note wait behind one button, and two fingers on the picture reach the browser. A desktop shows everything at once.
import { test, expect, type Locator, type Page } from '@playwright/test';
import { mkdirSync } from 'fs';
import { getConfig } from './scope-host';
import { fixture, imageLoaded, post, request, type TestFile } from './files';

const tokens = () => getConfig().askGalleryTokens[test.info().project.name]!;
const SHOTS = process.env.QUESTION_SHOTS_DIR;
const PHONE = { width: 390, height: 780 };
const CLIP: TestFile = { name: 'cut.webm', mimeType: 'video/webm', buffer: fixture('clip.webm'), size: [160, 90] };
const QUESTION =
  'New sticker picker: is this look OK to publish? Dark is on the left and light on the right. The first row shows the ' +
  'recent stickers, the second the ones of the pack, and one of them failed to load, so it shows its name. The state ' +
  'without any stickers is at the end. This replaces the card from this morning. I recommend approving.';

const created: string[] = [];
async function newChannel(): Promise<string> {
  const name = `phone-${Date.now().toString(36)}-${created.length}`;
  await request('channel_create', { name, public: true }, getConfig().adminToken);
  for (const t of Object.values(tokens())) await request('channel_join', { channel: name }, t);
  created.push(name);
  return name;
}
test.afterAll(async () => {
  for (const channel of created.splice(0)) await request('channel_archive', { channel }, getConfig().adminToken);
});

async function upload(channel: string, f: TestFile): Promise<string> {
  const size = f.size ? `&width=${f.size[0]}&height=${f.size[1]}` : '';
  const res = await fetch(
    `http://${getConfig().daemonAddr}/api/v1/channels/${channel}/attachments?filename=${encodeURIComponent(f.name)}${size}`,
    { method: 'POST', headers: { Authorization: `Bearer ${tokens().asker}`, 'Content-Type': f.mimeType }, body: new Uint8Array(f.buffer) },
  );
  expect(res.ok, `upload ${f.name}: ${res.status}`).toBe(true);
  return ((await res.json()) as { attachment: { id: string } }).attachment.id;
}

/** A picture like a phone's screenshot: a grid of tiles, so a crushed or cropped one is easy to see. */
async function screenshotLike(page: Page, name: string, width: number, height: number): Promise<TestFile> {
  await page.goto('about:blank');
  const data = await page.evaluate(
    ([w, h]) => {
      const canvas = document.createElement('canvas');
      canvas.width = w!;
      canvas.height = h!;
      const ctx = canvas.getContext('2d')!;
      ctx.fillStyle = '#1e293b';
      ctx.fillRect(0, 0, w!, h!);
      const tile = w! / 6;
      for (let y = 0, i = 0; y < h!; y += tile)
        for (let x = 0; x < w!; x += tile, i++) {
          ctx.fillStyle = `hsl(${(i * 37) % 360} 60% 60%)`;
          ctx.fillRect(x + 8, y + 8, tile - 16, tile - 16);
        }
      return canvas.toDataURL('image/png').split(',')[1]!;
    },
    [width, height],
  );
  return { name, mimeType: 'image/png', buffer: Buffer.from(data, 'base64'), size: [width, height] };
}

async function open(page: Page, channel: string): Promise<void> {
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${tokens().answerer}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  await expect(page.locator('void-compose-input')).toBeVisible();
}

const answerer = () => `askg-answerer-${test.info().project.name}`;
/** A question about one file, answered with Approve or a note, as #voidable#1907 was. */
async function ask(channel: string, f: TestFile, question = QUESTION): Promise<void> {
  const id = await upload(channel, f);
  await request('ask', {
    channel,
    question,
    options: [{ id: 'A', label: 'Approve' }],
    other: true,
    other_label: 'Notes',
    media: id,
    attachment_ids: [id],
    for: [answerer()],
  }, tokens().asker);
}

const card = (page: Page) => page.locator('.sf-question').last();
const lightbox = (page: Page) => page.locator('dialog.void-lightbox-viewer[open]');
const caption = (page: Page) => lightbox(page).locator('.void-lightbox-viewer-caption');
const text = (page: Page) => caption(page).locator('.sf-viewer-caption__text');
const large = (page: Page) => lightbox(page).locator('.void-lightbox-viewer-stage > img');
const button = (page: Page, name: string) => lightbox(page).getByRole('button', { name, exact: true });
const box = async (l: Locator) => (await l.boundingBox())!;
/** Whether the whole text shows, without a clamp or a scroll. */
const cut = (l: Locator) => l.evaluate((el) => el.scrollHeight > el.clientHeight + 1);

async function settled(page: Page): Promise<void> {
  await page.evaluate(async () => {
    await new Promise(requestAnimationFrame);
    const finite = document.getAnimations().filter((a) => Number.isFinite(Number(a.effect?.getComputedTiming().endTime)));
    await Promise.all(finite.map((a) => a.finished.catch(() => undefined)));
  });
}

async function shot(page: Page, name: string): Promise<void> {
  if (!SHOTS) return;
  mkdirSync(SHOTS, { recursive: true });
  for (const theme of ['dark', 'light']) {
    await page.evaluate((t) => {
      document.documentElement.dataset.theme = t;
      document.documentElement.dataset.voidTheme = 'aurora';
    }, theme);
    await settled(page);
    await page.screenshot({ path: `${SHOTS}/${test.info().project.name}-phone-${name}-${theme}.png` });
  }
}

async function inside(page: Page, l: Locator, what: string): Promise<void> {
  const b = await box(l);
  const vp = page.viewportSize()!;
  expect(b.x, `${what} left`).toBeGreaterThanOrEqual(-1);
  expect(b.y, `${what} top`).toBeGreaterThanOrEqual(-1);
  expect(b.x + b.width, `${what} right`).toBeLessThanOrEqual(vp.width + 1);
  expect(b.y + b.height, `${what} bottom`).toBeLessThanOrEqual(vp.height + 1);
}

test("a question's picture gets the window; the whole question opens and closes; answering works", async ({ page }) => {
  await page.setViewportSize(PHONE);
  const channel = await newChannel();
  await ask(channel, await screenshotLike(page, 'picker.png', 780, 1560));
  await open(page, channel);
  await card(page).getByRole('button', { name: /View image/ }).click();
  await expect(lightbox(page)).toBeVisible();
  await imageLoaded(large(page));
  await settled(page);
  await shot(page, 'picture-collapsed');

  const full = await box(large(page));
  expect(full.height / full.width, "the picture's own shape").toBeCloseTo(2, 1);
  expect(full.height, 'the picture has most of the window').toBeGreaterThan(PHONE.height * 0.8);
  expect((await box(caption(page))).height, 'one line of controls').toBeLessThan(64);
  await inside(page, button(page, 'Approve'), 'Approve');

  const details = button(page, 'Details');
  await expect(details).toHaveAttribute('aria-expanded', 'false');
  await details.click();
  await expect(details).toHaveAttribute('aria-expanded', 'true');
  await settled(page);
  await shot(page, 'picture-expanded');
  expect(await cut(text(page)), 'the whole question shows').toBe(false);
  await inside(page, text(page), 'question');
  await inside(page, button(page, 'Approve'), 'Approve');
  await inside(page, large(page), 'picture');
  expect((await box(large(page))).height, 'the picture stays in view').toBeGreaterThan(PHONE.height * 0.4);

  await details.click();
  await settled(page);
  expect((await box(large(page))).height, 'closed again').toBeCloseTo(full.height, 0);

  await button(page, 'Approve').click();
  await expect(button(page, 'Undo')).toBeFocused();
  await settled(page);
  for (const name of ['Undo', 'Send now']) await inside(page, button(page, name), name);
  await shot(page, 'picture-waiting');
  await button(page, 'Undo').click();
  await expect(button(page, 'Approve')).toBeFocused();
  await button(page, 'Approve').click();
  await button(page, 'Send now').click();
  await expect(caption(page).locator('void-badge')).toHaveText('Answered: A');
});

test('a phone on its side gives the picture most of its height too', async ({ page }) => {
  await page.setViewportSize({ width: PHONE.height, height: PHONE.width });
  const channel = await newChannel();
  await ask(channel, await screenshotLike(page, 'side.png', 1560, 780));
  await open(page, channel);
  await card(page).getByRole('button', { name: /View image/ }).click();
  await imageLoaded(large(page));
  await settled(page);
  expect((await box(large(page))).height).toBeGreaterThan(PHONE.width * 0.6);
  await inside(page, button(page, 'Approve'), 'Approve');
  await shot(page, 'landscape');
});

test("a desktop shows a question's tall picture as tall as the window allows, in its own shape", async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 860 });
  const channel = await newChannel();
  await ask(channel, await screenshotLike(page, 'tall.png', 780, 1560));
  await open(page, channel);
  await card(page).getByRole('button', { name: /View image/ }).click();
  await imageLoaded(large(page));
  await settled(page);
  const b = await box(large(page));
  // Not the 3:2 box its small one has on the card.
  expect(b.height / b.width).toBeCloseTo(2, 1);
  expect(b.height).toBeGreaterThan(860 * 0.6);
  await expect(button(page, 'Details')).toHaveCount(0);
  await shot(page, 'desktop-picture');
});

test('a wide picture reaches both edges of the window', async ({ page }) => {
  await page.setViewportSize(PHONE);
  const channel = await newChannel();
  await post(channel, 'A wide one', [await screenshotLike(page, 'wide.png', 1600, 900)], tokens().asker);
  await open(page, channel);
  await page.getByRole('button', { name: 'View image: wide.png' }).click();
  await imageLoaded(large(page));
  await settled(page);
  const b = await box(large(page));
  expect(b.x).toBeLessThanOrEqual(1);
  expect(b.width).toBeGreaterThanOrEqual(PHONE.width - 1);
  await shot(page, 'wide-message');
});

test("a video's note waits behind Notes, keeps its text while closed, and sends", async ({ page }) => {
  await page.setViewportSize(PHONE);
  const channel = await newChannel();
  await ask(channel, CLIP);
  await open(page, channel);
  await card(page).getByRole('button', { name: /Expand/ }).click();
  await expect(lightbox(page)).toBeVisible();
  await settled(page);
  const notes = button(page, 'Notes');
  const field = lightbox(page).getByRole('textbox', { name: 'Notes' });
  await expect(notes).toHaveAttribute('aria-expanded', 'false');
  await expect(field).toBeHidden();
  await expect(button(page, 'Send')).toBeHidden();
  await expect(button(page, 'Approve')).toBeVisible();
  expect((await box(caption(page))).height, 'one line of controls').toBeLessThan(64);
  await shot(page, 'video-collapsed');

  await notes.click();
  await expect(field).toBeVisible();
  await field.fill('trim the start');
  await settled(page);
  await shot(page, 'video-expanded');
  for (const l of [field, button(page, 'Insert timestamp'), button(page, 'Send'), button(page, 'Approve'), notes, lightbox(page).locator('video')])
    await inside(page, l, 'control');
  await notes.click();
  await expect(field).toBeHidden();
  await notes.click();
  await expect(field).toHaveValue('trim the start');
  await button(page, 'Send').click();
  await expect(caption(page).locator('void-badge')).toHaveText('Answered');
  await expect(field).toHaveCount(0);
});

test('each slide opens closed up, and a short option needs no Details', async ({ page }) => {
  await page.setViewportSize(PHONE);
  const channel = await newChannel();
  const ids = [
    await upload(channel, await screenshotLike(page, 'a.png', 780, 1560)),
    await upload(channel, await screenshotLike(page, 'b.png', 780, 1560)),
  ];
  await request('ask', {
    channel,
    question: 'Which picker?',
    options: [{ label: QUESTION.slice(0, 180), image: ids[0] }, { label: 'Light', image: ids[1] }],
    attachment_ids: ids,
    for: [answerer()],
  }, tokens().asker);
  await open(page, channel);
  await card(page).getByRole('button', { name: /View image/ }).first().click();
  await button(page, 'Details').click();
  await expect(button(page, 'Details')).toHaveAttribute('aria-expanded', 'true');
  await lightbox(page).getByRole('button', { name: 'Next' }).click();
  await expect(button(page, 'Select B')).toBeVisible();
  await settled(page);
  await expect(button(page, 'Details')).toHaveCount(0);
  await shot(page, 'options');
  await lightbox(page).getByRole('button', { name: 'Previous' }).click();
  await expect(button(page, 'Details')).toHaveAttribute('aria-expanded', 'false');
});

test('two fingers on the large picture are left to the browser and the viewer', async ({ page }) => {
  await page.setViewportSize(PHONE);
  const channel = await newChannel();
  await ask(channel, await screenshotLike(page, 'pinch.png', 780, 1560));
  await open(page, channel);
  await card(page).getByRole('button', { name: /View image/ }).click();
  await imageLoaded(large(page));
  const found = await large(page).evaluate((img) => {
    const blocked: string[] = [];
    // Desktop WebKit has no touch-action: undefined there.
    for (let el: Element | null = img; el; el = el.parentElement) {
      const action = getComputedStyle(el).touchAction;
      if (action && !/auto|manipulation|pinch-zoom/.test(action)) blocked.push(`${el.tagName}: ${action}`);
    }
    let reached = 0;
    const count = () => reached++;
    img.addEventListener('touchmove', count);
    const prevented: string[] = [];
    for (const type of ['touchstart', 'touchmove', 'touchend']) {
      const e = new Event(type, { bubbles: true, cancelable: true, composed: true });
      const touches = [0, 1].map((identifier) => ({ identifier, target: img, clientX: 100 + identifier * 80, clientY: 300 }));
      Object.assign(e, { touches, targetTouches: touches, changedTouches: touches });
      if (!img.dispatchEvent(e)) prevented.push(type);
    }
    return { blocked, prevented, reached };
  });
  expect(found).toEqual({ blocked: [], prevented: [], reached: 1 });
});

test('a desktop keeps the caption, the note and the buttons in view at once', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 860 });
  const channel = await newChannel();
  await ask(channel, CLIP);
  await open(page, channel);
  await card(page).getByRole('button', { name: /Expand/ }).click();
  await settled(page);
  await expect(lightbox(page).getByRole('textbox', { name: 'Notes' })).toBeVisible();
  for (const name of ['Insert timestamp', 'Send', 'Approve']) await expect(button(page, name)).toBeVisible();
  for (const name of ['Notes', 'Details']) await expect(button(page, name)).toHaveCount(0);
  await shot(page, 'desktop');
});
