// On a narrow desktop window (mouse, not touch), pressing a button inside the newest message must land: the
// message's hover action bar may not move the list or the button under the pointer.
import { test, expect, type Page } from '@playwright/test';
import { channelWith, archiveChannel, postFiles, type ViewerFile } from './image-viewer';
import { getConfig } from './scope-host';

const NOTES: ViewerFile = {
  name: 'notes.md',
  mimeType: 'text/markdown',
  buffer: Buffer.from('# Notes\n\nNarrow window.\n'),
};

const tokens = () => getConfig().docTokens[test.info().project.name]!;

const channels: string[] = [];
test.afterAll(async () => {
  for (const channel of channels.splice(0)) await archiveChannel(getConfig(), channel);
});

/** A channel long enough to scroll, whose newest message carries a file card. */
async function channelEndingWithFile(): Promise<string> {
  const { reader, poster } = tokens();
  const channel = await channelWith(getConfig(), 'narrow', [reader, poster]);
  channels.push(channel);
  for (let i = 1; i <= 12; i++) await postFiles(getConfig(), poster, channel, `Earlier message ${i}`, []);
  await postFiles(getConfig(), poster, channel, 'Notes for the review', [NOTES]);
  return channel;
}

async function openStandalone(page: Page, channel: string): Promise<void> {
  const { daemonAddr } = getConfig();
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${tokens().reader}` });
  await page.goto(`http://${daemonAddr}/ui/?channel=${channel}`);
  await expect(page.locator('void-compose-input')).toBeVisible();
}

const nextFrames = (page: Page) =>
  page.evaluate(() => new Promise<void>((r) => requestAnimationFrame(() => requestAnimationFrame(() => r()))));

// 600 is under the 640px compact breakpoint; 760 is a narrow desktop above it.
for (const width of [600, 760]) {
  test(`pressing a file card button in the newest message lands at ${width}px wide`, async ({ page }) => {
    await page.setViewportSize({ width, height: 640 });
    await openStandalone(page, await channelEndingWithFile());

    const list = page.locator('.sf-messages');
    const newest = page.locator('.sf-msg').last();
    const view = newest.getByRole('button', { name: `View ${NOTES.name}` });
    await expect(view).toBeVisible();
    // The list is scrolled to the newest message, the pointer is away from it.
    await expect.poll(() => list.evaluate((el) => el.scrollHeight > el.clientHeight)).toBe(true);
    await page.mouse.move(1, 1);
    await nextFrames(page);

    const scrollTop = await list.evaluate((el) => el.scrollTop);
    const msgHeight = (await newest.boundingBox())!.height;
    const box = (await view.boundingBox())!;
    const x = box.x + box.width / 2;
    const y = box.y + box.height / 2;

    // Like a person: the pointer comes to rest on the button, then presses at that same spot.
    await page.mouse.move(x, y, { steps: 4 });
    await nextFrames(page);
    await expect(newest.locator('.sf-msg__actions')).toBeVisible();
    expect(await list.evaluate((el) => el.scrollTop), 'the list does not scroll').toBe(scrollTop);
    expect((await newest.boundingBox())!.height, 'the message keeps its height').toBe(msgHeight);
    expect(await view.boundingBox(), 'the button stays under the pointer').toEqual(box);

    await page.mouse.down();
    await page.mouse.up();
    await expect(page.getByRole('dialog', { name: NOTES.name })).toBeVisible();
  });
}

/** The bar's box lies inside the list's visible box. */
async function expectBarInsideList(page: Page, msg: ReturnType<Page['locator']>): Promise<void> {
  const list = (await page.locator('.sf-messages').boundingBox())!;
  const bar = (await msg.locator('.sf-msg__actions').boundingBox())!;
  expect(bar.y, 'the bar is not clipped at the top').toBeGreaterThanOrEqual(list.y);
  expect(bar.y + bar.height, 'the bar is not clipped at the bottom').toBeLessThanOrEqual(list.y + list.height);
  expect(bar.x).toBeGreaterThanOrEqual(list.x);
  expect(bar.x + bar.width).toBeLessThanOrEqual(list.x + list.width);
}

for (const width of [320, 600]) {
  test(`hovering a message in the middle of the list doesn't move it at ${width}px wide`, async ({ page }) => {
    await page.setViewportSize({ width, height: 640 });
    await openStandalone(page, await channelEndingWithFile());

    const list = page.locator('.sf-messages');
    await expect.poll(() => list.evaluate((el) => el.scrollHeight > el.clientHeight)).toBe(true);
    await page.mouse.move(1, 1);
    await nextFrames(page);

    for (const msg of [page.locator('.sf-msg', { hasText: 'Earlier message 10' }), page.locator('.sf-msg').last()]) {
      const scrollTop = await list.evaluate((el) => el.scrollTop);
      const before = (await msg.boundingBox())!;
      await msg.hover({ position: { x: 40, y: 8 } });
      await nextFrames(page);
      await expect(msg.locator('.sf-msg__actions')).toBeVisible();
      expect(await list.evaluate((el) => el.scrollTop), 'the list does not scroll').toBe(scrollTop);
      expect(await msg.boundingBox(), 'the message does not move or grow').toEqual(before);
      await expectBarInsideList(page, msg);
      expect(await list.evaluate((el) => el.scrollWidth <= el.clientWidth), 'no horizontal scrollbar').toBe(true);
    }
  });
}

test.describe('on a touch screen', () => {
  test.use({ hasTouch: true });

  test('tapping a message shows its bar and tapping a card button still works', async ({ page }) => {
    await page.setViewportSize({ width: 600, height: 640 });
    await openStandalone(page, await channelEndingWithFile());

    const newest = page.locator('.sf-msg').last();
    await newest.locator('.sf-msg__text').tap();
    await expect(newest.locator('.sf-msg__actions')).toBeVisible();
    await expectBarInsideList(page, newest);

    await newest.getByRole('button', { name: `View ${NOTES.name}` }).tap();
    await expect(page.getByRole('dialog', { name: NOTES.name })).toBeVisible();
  });
});
