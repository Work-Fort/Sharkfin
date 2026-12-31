// The width of a message pane goes to its messages: only a wide pane in a landscape window, used with a mouse, keeps a
// column free for the action bar. Elsewhere the bar floats over the message (#sharkfin#4545).
import { test, expect, type Page } from '@playwright/test';
import { imageLoaded, png } from './files';
import { archiveChannel, channelWith, postFiles } from './image-viewer';
import { getConfig, openScopeHost } from './scope-host';

const tokens = () => getConfig().docTokens[test.info().project.name]!;
const LONG = 'the message goes on for long enough to wrap onto more than one line in any window '.repeat(5);
/** The column kept for the bar, in rem (which is smaller in Scope). */
const COLUMN = 11.5;

let channel: string;
test.beforeAll(async ({ browser }) => {
  const { reader, poster } = tokens();
  channel = await channelWith(getConfig(), 'portrait', [reader, poster]);
  const page = await browser.newPage();
  const picture = await png(page, 'screenshot.png', 1600, 1000);
  await page.close();
  for (let i = 1; i <= 14; i++) await postFiles(getConfig(), i % 4 < 2 ? poster : reader, channel, `Long ${i}: ${LONG}`, []);
  await postFiles(getConfig(), poster, channel, 'A picture', [picture]);
  await postFiles(getConfig(), reader, channel, `Hovered: ${LONG}`, []);
});
test.afterAll(async () => {
  if (channel) await archiveChannel(getConfig(), channel);
});

const MOUNTS = {
  standalone: async (page: Page) => {
    await page.setExtraHTTPHeaders({ Authorization: `Bearer ${tokens().reader}` });
    await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  },
  scope: (page: Page) => openScopeHost(page, { token: tokens().reader, channel }),
};

const list = (page: Page) => page.locator('.sf-messages');
const hovered = (page: Page) => page.locator('.sf-msg', { hasText: 'Hovered:' });
const picture = (page: Page) => page.locator('.sf-msg void-image');

async function open(page: Page, mount: keyof typeof MOUNTS): Promise<void> {
  await MOUNTS[mount](page);
  await expect(hovered(page)).toBeVisible();
  await imageLoaded(picture(page).locator('> img'));
}

const nextFrames = (page: Page) =>
  page.evaluate(() => new Promise<void>((r) => requestAnimationFrame(() => requestAnimationFrame(() => r()))));

/** What is free between the text's column and the pane's content edge, and other sizes, read in one go. */
const measure = (page: Page) =>
  list(page).evaluate((el, column) => {
    const style = getComputedStyle(el);
    const edge = el.getBoundingClientRect().left + el.clientLeft + el.clientWidth - parseFloat(style.paddingRight);
    const text = [...el.querySelectorAll('.sf-msg__text')].find((t) => t.textContent!.startsWith('Hovered:'))!;
    return {
      free: edge - text.getBoundingClientRect().right,
      column: column * parseFloat(getComputedStyle(document.documentElement).fontSize),
      paddings: [style.paddingLeft, style.paddingRight],
      pane: el.clientWidth,
      image: el.querySelector('void-image')!.getBoundingClientRect().width,
      body: el.querySelector('.sf-msg__files')!.getBoundingClientRect().width,
      sideways: el.scrollWidth - el.clientWidth,
    };
  }, COLUMN);

/** Hovers a message: its bar shows at its top right, and nothing moves. */
async function expectFloatingBar(page: Page): Promise<void> {
  const msg = hovered(page);
  await page.mouse.move(1, 1);
  await nextFrames(page);
  const place = async () => ({ box: await msg.boundingBox(), top: await list(page).evaluate((el) => el.scrollTop) });
  const before = await place();
  await page.mouse.move(before.box!.x + 80, before.box!.y + before.box!.height / 2, { steps: 3 });
  const bar = msg.locator('.sf-msg__actions');
  await expect(bar).toHaveCSS('opacity', '1');
  expect(await place(), 'nothing moves').toEqual(before);
  const at = (await bar.boundingBox())!;
  const box = before.box!;
  const beside = box.x + box.width - (at.x + at.width);
  expect(beside, 'the bar keeps off the right edge').toBeGreaterThanOrEqual(6);
  expect(beside, 'the bar is at the right end').toBeLessThanOrEqual(12);
  expect(at.y, 'the bar is at the top').toBeLessThanOrEqual(box.y + 8);
  expect(at.y + at.height).toBeGreaterThan(box.y);
  await expect(bar).toBeInViewport({ ratio: 1 });
}

/** Screenshots for the visual review, in both colour schemes, when SF_SHOTS names a directory. */
async function shoot(page: Page, name: string): Promise<void> {
  const dir = process.env.SF_SHOTS;
  if (!dir) return;
  for (const colorScheme of ['dark', 'light'] as const) {
    await page.emulateMedia({ colorScheme });
    await page.evaluate((t) => document.documentElement.setAttribute('data-theme', t), colorScheme);
    await page.waitForTimeout(300);
    await page.screenshot({ path: `${dir}/${name}-${test.info().project.name}-${colorScheme}.png` });
  }
}

for (const mount of ['standalone', 'scope'] as const) {
  for (const [width, height] of [[768, 1024], [900, 1440], [1080, 1920], [1400, 1600], [900, 700]] as const) {
    test(`messages use the whole pane at ${width} x ${height}: ${mount}`, async ({ page }) => {
      await page.setViewportSize({ width, height });
      await open(page, mount);
      const m = await measure(page);
      expect(m.free, 'no gutter beside the text').toBeLessThanOrEqual(12);
      expect(m.paddings[0], 'the same padding on both sides').toBe(m.paddings[1]);
      expect(m.sideways).toBe(0);
      // The message's body has the pane but for the avatar's column and the paddings.
      expect(m.body).toBeGreaterThanOrEqual(m.pane - 7 * (m.column / COLUMN));
      // As wide as its share, unless the body or its height is what limits it.
      expect(Math.abs(m.image - Math.min(0.8 * m.pane, m.body, 0.3 * height * 1.6))).toBeLessThanOrEqual(4);
      await expectFloatingBar(page);
      await shoot(page, `pane-${mount}-${width}x${height}`);
    });
  }

  test(`a wide landscape window keeps the bar beside the text: ${mount}`, async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    await open(page, mount);
    const m = await measure(page);
    expect(m.free).toBeGreaterThanOrEqual(m.column);
    expect(Math.abs(m.image - Math.min(0.4 * m.pane, 0.3 * 900 * 1.6))).toBeLessThanOrEqual(4);
    await expectFloatingBar(page);
    await shoot(page, `pane-${mount}-1440x900`);
  });
}

test('follows the pane as the window and the message info change its width', async ({ page }) => {
  await page.setViewportSize({ width: 1240, height: 800 });
  await open(page, 'standalone');
  const free = async () => (await measure(page)).free;
  const { column } = await measure(page);
  await expect.poll(free).toBeGreaterThanOrEqual(column);
  // What the info drawer takes of the pane.
  await page.addStyleTag({ content: '.sf-chat-body { padding-inline-end: 18rem; }' });
  await expect.poll(free).toBeLessThanOrEqual(12);
  await page.addStyleTag({ content: '.sf-chat-body { padding-inline-end: 0; }' });
  await expect.poll(free).toBeGreaterThanOrEqual(column);
  await page.setViewportSize({ width: 1240, height: 1400 });
  await expect.poll(free).toBeLessThanOrEqual(12);
  await expect.poll(() => list(page).evaluate((el) => el.scrollHeight - el.clientHeight - el.scrollTop)).toBeLessThanOrEqual(1);
});

test('a finger in a wide window gets the whole pane, once it is lifted', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await open(page, 'standalone');
  const free = async () => (await measure(page)).free;
  const { column } = await measure(page);
  const image = (await measure(page)).image;
  const text = hovered(page).locator('.sf-msg__text');
  await text.dispatchEvent('pointerdown', { pointerType: 'touch', bubbles: true });
  await expect(page.locator('.sf-messages[data-touch]')).toBeVisible();
  await nextFrames(page);
  expect(await free(), 'nothing moves under the finger').toBeGreaterThanOrEqual(column);
  await text.dispatchEvent('pointerup', { pointerType: 'touch', bubbles: true });
  await expect.poll(free).toBeLessThanOrEqual(12);
  expect(Math.abs((await measure(page)).image - image), 'images keep their landscape size').toBeLessThanOrEqual(1);
});
