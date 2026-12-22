// Answering a question from its gallery (#sharkfin#1771), against a real daemon: Select on an option's slide (one
// answer), toggles and Submit (several, in step with the card's checkboxes), an option's video slide, read-only, and
// the gallery's keys with the controls in its caption.
import { test, expect, type Page } from '@playwright/test';
import { mkdirSync } from 'fs';
import { getConfig } from './scope-host';
import { fixture, png, request, type TestFile } from './files';

const tokens = () => getConfig().askGalleryTokens[test.info().project.name]!;
const SHOTS = process.env.QUESTION_SHOTS_DIR;
const CLIP: TestFile = { name: 'fast.webm', mimeType: 'video/webm', buffer: fixture('clip.webm'), size: [160, 90] };

const created: string[] = [];
async function newChannel(): Promise<string> {
  const name = `askg-${Date.now().toString(36)}-${created.length}`;
  await request('channel_create', { name, public: true }, getConfig().adminToken);
  for (const t of Object.values(tokens())) await request('channel_join', { channel: name }, t);
  created.push(name);
  return name;
}
test.afterAll(async () => {
  for (const channel of created.splice(0)) await request('channel_archive', { channel }, getConfig().adminToken);
});

const answerer = () => `askg-answerer-${test.info().project.name}`;

async function upload(channel: string, f: TestFile): Promise<string> {
  const size = f.size ? `&width=${f.size[0]}&height=${f.size[1]}` : '';
  const res = await fetch(
    `http://${getConfig().daemonAddr}/api/v1/channels/${channel}/attachments?filename=${encodeURIComponent(f.name)}${size}`,
    { method: 'POST', headers: { Authorization: `Bearer ${tokens().asker}`, 'Content-Type': f.mimeType }, body: new Uint8Array(f.buffer) },
  );
  expect(res.ok, `upload ${f.name}: ${res.status}`).toBe(true);
  return ((await res.json()) as { attachment: { id: string } }).attachment.id;
}

/** Pictures in distinct colours, uploaded for a question. */
async function pictures(page: Page, channel: string, names: Array<[string, string]>): Promise<string[]> {
  await page.goto('about:blank');
  const ids: string[] = [];
  for (const [i, [name, colour]] of names.entries()) ids.push(await upload(channel, await png(page, name, 640 + i * 10, 400, colour)));
  return ids;
}

async function open(page: Page, channel: string, token = tokens().answerer): Promise<void> {
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${token}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  await expect(page.locator('void-compose-input')).toBeVisible();
}

const card = (page: Page) => page.locator('.sf-question').last();
const lightbox = (page: Page) => page.locator('dialog.void-lightbox-viewer[open]');
/** The controls of the slide on show, in the viewer's caption. */
const bar = (page: Page) => lightbox(page).locator('.void-lightbox-viewer-caption .sf-gallery-actions');

function respondFrames(page: Page): string[] {
  const sent: string[] = [];
  page.on('websocket', (ws) => ws.on('framesent', (f) => String(f.payload).includes('"a2ui_respond"') && sent.push(String(f.payload))));
  return sent;
}

/** Focus is still inside the open viewer (not dropped to the page), so its keys keep working. */
async function focusInViewer(page: Page): Promise<void> {
  await expect
    .poll(() => page.evaluate(() => Boolean(document.activeElement?.closest('dialog.void-lightbox-viewer[open]'))))
    .toBe(true);
}

async function settled(page: Page): Promise<void> {
  await page.evaluate(async () => {
    await new Promise(requestAnimationFrame);
    const finite = document.getAnimations().filter((a) => Number.isFinite(Number(a.effect?.getComputedTiming().endTime)));
    await Promise.all(finite.map((a) => a.finished.catch(() => undefined)));
  });
}

/** The open gallery, whole page, in both schemes, on a desktop and a narrow phone-sized viewport (QUESTION_SHOTS_DIR). */
async function shot(page: Page, name: string): Promise<void> {
  if (!SHOTS) return;
  mkdirSync(SHOTS, { recursive: true });
  const size = page.viewportSize()!;
  for (const theme of ['dark', 'light']) {
    await page.evaluate((t) => {
      document.documentElement.dataset.theme = t;
      document.documentElement.dataset.voidTheme = 'aurora';
    }, theme);
    for (const [label, width, height] of [['desktop', size.width, size.height], ['narrow', 390, 844]] as const) {
      await page.setViewportSize({ width, height });
      await settled(page);
      await expect(lightbox(page)).toBeVisible();
      await page.screenshot({ path: `${SHOTS}/${test.info().project.name}-gallery-${name}-${theme}-${label}.png` });
    }
  }
  await page.setViewportSize(size);
}

/** The bar sits inside the viewport, below the picture, and doesn't overflow it sideways. */
async function barFits(page: Page): Promise<void> {
  const vp = page.viewportSize()!;
  const box = (await bar(page).boundingBox())!;
  expect(box.x).toBeGreaterThanOrEqual(-1);
  expect(box.x + box.width).toBeLessThanOrEqual(vp.width + 1);
  expect(box.y + box.height).toBeLessThanOrEqual(vp.height + 1);
}

test('one answer: Select on a slide answers, the gallery stays open with a locked badge, keys still browse', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 860 });
  const channel = await newChannel();
  const ids = await pictures(page, channel, [['red.png', 'rgb(239,68,68)'], ['blue.png', 'rgb(59,130,246)']]);
  await request('ask', {
    channel,
    question: 'Which cover?',
    options: [{ label: 'Red', image: ids[0] }, { label: 'Blue', image: ids[1] }],
    attachment_ids: ids,
    for: [answerer()],
  }, tokens().asker);
  const sent = respondFrames(page);
  await open(page, channel);
  // On the page the gallery's controls are never shown: only the card's own buttons are there.
  await expect(card(page).getByRole('button', { name: 'Select A' })).toHaveCount(0);
  await card(page).getByRole('button', { name: /View image/ }).first().click();
  await expect(lightbox(page)).toBeVisible();
  await expect(lightbox(page)).toContainText('A: Red');
  await expect(bar(page).getByRole('button', { name: 'Select A' })).toBeVisible();
  await barFits(page);
  await shot(page, 'single-open');

  // The keys browse with the controls in the caption, and the controls follow the slide.
  await page.keyboard.press('ArrowRight');
  await expect(lightbox(page)).toContainText('B: Blue');
  await expect(bar(page).getByRole('button', { name: 'Select B' })).toBeVisible();
  await page.keyboard.press('ArrowLeft');
  await expect(bar(page).getByRole('button', { name: 'Select A' })).toBeVisible();
  // Focus on a control in the caption: the arrow keys still browse.
  await bar(page).getByRole('button', { name: 'Select A' }).focus();
  await page.keyboard.press('ArrowRight');
  await expect(bar(page).getByRole('button', { name: 'Select B' })).toBeVisible();
  await lightbox(page).getByRole('button', { name: 'Previous' }).click();

  await bar(page).getByRole('button', { name: 'Select A' }).click();
  await expect(bar(page)).toContainText('Answering: A: Red');
  await expect(bar(page).getByRole('button', { name: 'Undo' })).toBeFocused();
  await barFits(page);
  await shot(page, 'single-waiting');
  await bar(page).getByRole('button', { name: 'Undo' }).click();
  await expect(bar(page).getByRole('button', { name: 'Select A' })).toBeFocused();
  expect(sent).toHaveLength(0);
  await bar(page).getByRole('button', { name: 'Select A' }).click();
  await bar(page).getByRole('button', { name: 'Send now' }).click();
  await expect(bar(page).locator('void-badge')).toHaveText('Answered: A');
  await expect(lightbox(page)).toBeVisible();
  await expect(bar(page).getByRole('button')).toHaveCount(0);
  expect(sent).toHaveLength(1);
  await barFits(page);
  await shot(page, 'single-answered');
  await page.keyboard.press('ArrowRight');
  await expect(bar(page).locator('void-badge')).toHaveText('Answered');
  await page.keyboard.press('Escape');
  await expect(lightbox(page)).toHaveCount(0);
  // The card shows the answer once the gallery has closed.
  await expect(card(page)).toHaveAttribute('data-question-state', 'answered');
  await expect(card(page).getByRole('status')).toContainText('A: Red');
  await expect(card(page)).toContainText('A: Red (chosen)');
});

test('several: toggles in the gallery and the card checkboxes stay in step; Submit (N) answers from the gallery', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 860 });
  const channel = await newChannel();
  const ids = await pictures(page, channel, [['red.png', 'rgb(239,68,68)'], ['blue.png', 'rgb(59,130,246)'], ['green.png', 'rgb(34,197,94)']]);
  await request('ask', {
    channel,
    question: 'Which covers may ship?',
    options: [{ label: 'Red', image: ids[0] }, { label: 'Blue', image: ids[1] }, { label: 'Green', image: ids[2] }],
    attachment_ids: ids,
    multi: true,
    for: [answerer()],
  }, tokens().asker);
  const sent = respondFrames(page);
  await open(page, channel);
  const box = (name: string) => card(page).getByRole('checkbox', { name });
  await expect(box('A: Red')).toBeVisible();
  // A pick on the card shows in the gallery.
  await box('B: Blue').click();
  await expect(box('B: Blue')).toBeChecked();

  await card(page).getByRole('button', { name: /View image/ }).first().click();
  await expect(lightbox(page)).toBeVisible();
  const toggle = () => bar(page).locator('void-button[aria-pressed]');
  const submit = () => bar(page).getByRole('button', { name: /^Submit/ });
  await expect(toggle()).toHaveText('Select A');
  await expect(toggle()).toHaveAttribute('aria-pressed', 'false');
  await expect(submit()).toHaveText('Submit (1)');
  await shot(page, 'multi-open');
  await toggle().click();
  await expect(toggle()).toHaveAttribute('aria-pressed', 'true');
  await expect(toggle()).toHaveText('Selected');
  await expect(submit()).toHaveText('Submit (2)');
  await lightbox(page).getByRole('button', { name: 'Next' }).click();
  await expect(lightbox(page)).toContainText('B: Blue');
  await expect(toggle()).toHaveAttribute('aria-pressed', 'true');
  await lightbox(page).getByRole('button', { name: 'Next' }).click();
  await expect(lightbox(page)).toContainText('C: Green');
  await toggle().click();
  await expect(submit()).toHaveText('Submit (3)');
  await expect(toggle()).toHaveText('Selected');
  await barFits(page);
  await shot(page, 'multi-picked');
  await page.keyboard.press('ArrowLeft');
  await expect(lightbox(page)).toContainText('B: Blue');
  await toggle().click();
  await expect(toggle()).toHaveAttribute('aria-pressed', 'false');
  await expect(submit()).toHaveText('Submit (2)');

  // Closing before submitting keeps the gallery's picks on the card.
  await page.keyboard.press('Escape');
  await expect(lightbox(page)).toHaveCount(0);
  await expect(box('A: Red')).toBeChecked();
  await expect(box('B: Blue')).not.toBeChecked();
  await expect(box('C: Green')).toBeChecked();
  expect(sent).toHaveLength(0);

  // Slide 3 through the first picture's viewer: its caption is lent to that viewer.
  await card(page).getByRole('button', { name: /View image/ }).first().click();
  await expect(lightbox(page)).toContainText('A: Red');
  await page.keyboard.press('ArrowRight');
  await page.keyboard.press('ArrowRight');
  await expect(lightbox(page)).toContainText('C: Green');
  await submit().focus();
  await expect(toggle()).toHaveAttribute('aria-pressed', 'true');
  await page.keyboard.press('Enter');
  await expect(bar(page).locator('void-badge')).toHaveText('Answered: C');
  await expect(lightbox(page)).toBeVisible();
  expect(sent).toHaveLength(1);
  expect(JSON.parse(sent[0]!).d.choices).toEqual(['A', 'C']);
  // Submitted from a slide lent to another picture's viewer: focus stays in it and the keys browse straight away.
  await focusInViewer(page);
  await shot(page, 'multi-answered');
  await page.keyboard.press('ArrowLeft');
  await expect(lightbox(page)).toContainText('B: Blue');
  await expect(bar(page).locator('void-badge')).toHaveText('Answered');
  await page.keyboard.press('ArrowRight');
  await expect(lightbox(page)).toContainText('C: Green');
  await expect(bar(page).locator('void-badge')).toHaveText('Answered: C');
  await page.keyboard.press('Escape');
  await expect(card(page).getByRole('status')).toContainText('A: Red, C: Green');
});

test("an option's video slide answers as a picture's does", async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 860 });
  const channel = await newChannel();
  const [still] = await pictures(page, channel, [['still.png', 'rgb(59,130,246)']]);
  const clip = await upload(channel, CLIP);
  await request('ask', {
    channel,
    question: 'Which intro?',
    options: [{ id: 'A', label: 'Fast', media: clip }, { id: 'B', label: 'Still', image: still }],
    attachment_ids: [clip, still],
    for: [answerer()],
  }, tokens().asker);
  const sent = respondFrames(page);
  await open(page, channel);
  await card(page).getByRole('button', { name: /Expand/ }).first().click();
  await expect(lightbox(page)).toContainText('A: Fast');
  await expect(lightbox(page).locator('video')).toHaveCount(1);
  await expect(bar(page).getByRole('button', { name: 'Select A' })).toBeVisible();
  await barFits(page);
  await shot(page, 'video-open');
  await page.keyboard.press('ArrowRight');
  await expect(bar(page).getByRole('button', { name: 'Select B' })).toBeVisible();
  await page.keyboard.press('ArrowLeft');
  await bar(page).getByRole('button', { name: 'Select A' }).click();
  await bar(page).getByRole('button', { name: 'Send now' }).click();
  await expect(bar(page).locator('void-badge')).toHaveText('Answered: A');
  expect(sent).toHaveLength(1);
  // The answered button goes away, but focus stays in the viewer: the keys browse straight away.
  await focusInViewer(page);
  await page.keyboard.press('ArrowRight');
  await expect(lightbox(page)).toContainText('B: Still');
  await expect(bar(page).locator('void-badge')).toHaveText('Answered');
  await page.keyboard.press('ArrowLeft');
  await expect(lightbox(page)).toContainText('A: Fast');
  await page.keyboard.press('Escape');
  await expect(card(page).getByRole('status')).toContainText('A: Fast');
});

test('read-only: someone the question is not for sees the caption and no controls in the gallery', async ({ page }) => {
  const channel = await newChannel();
  const ids = await pictures(page, channel, [['red.png', 'rgb(239,68,68)'], ['blue.png', 'rgb(59,130,246)']]);
  await request('ask', {
    channel,
    question: 'Which cover?',
    options: [{ label: 'Red', image: ids[0] }, { label: 'Blue', image: ids[1] }],
    attachment_ids: ids,
    for: [answerer()],
  }, tokens().asker);
  await open(page, channel, tokens().bystander);
  await expect(card(page)).toHaveAttribute('data-question-state', 'readonly');
  await card(page).getByRole('button', { name: /View image/ }).first().click();
  await expect(lightbox(page)).toContainText('A: Red');
  await expect(bar(page)).toHaveCount(0);
  await expect(lightbox(page).locator('.void-lightbox-viewer-caption void-button')).toHaveCount(0);
  await page.keyboard.press('ArrowRight');
  await expect(lightbox(page)).toContainText('B: Blue');
  await page.keyboard.press('Escape');
  await expect(lightbox(page)).toHaveCount(0);
});
