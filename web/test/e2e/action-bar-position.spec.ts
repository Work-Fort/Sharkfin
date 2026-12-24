// The hover action bar belongs to one message: at every width it sits at that message's top right, never below it and
// never pinned somewhere else in the list.
import { test, expect, type Locator, type Page } from '@playwright/test';
import { channelWith, archiveChannel, postFiles } from './image-viewer';
import { getConfig } from './scope-host';

/** How far below its message's top edge the bar may start, when there is no room above. */
const INSET = 8;

const tokens = () => getConfig().docTokens[test.info().project.name]!;

const channels: string[] = [];
test.afterAll(async () => {
  for (const channel of channels.splice(0)) await archiveChannel(getConfig(), channel);
});

async function openLongChannel(page: Page): Promise<void> {
  const { reader, poster } = tokens();
  const channel = await channelWith(getConfig(), 'barpos', [reader, poster]);
  channels.push(channel);
  for (let i = 1; i <= 24; i++) {
    const long = i % 4 === 0 ? ' that is long enough to wrap onto a second line in a narrow window, as many real messages do' : '';
    await postFiles(getConfig(), i % 6 < 3 ? poster : reader, channel, `Message number ${i}${long}.`, []);
  }
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${reader}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  await expect(page.locator('.sf-msg', { hasText: 'Message number 24' })).toBeVisible();
  await expect.poll(() => page.locator('.sf-messages').evaluate((el) => el.scrollHeight > el.clientHeight)).toBe(true);
}

const nextFrames = (page: Page) =>
  page.evaluate(() => new Promise<void>((r) => requestAnimationFrame(() => requestAnimationFrame(() => r()))));

/** Hovers the message's text and checks where its bar is. */
async function expectBarAtTopRight(page: Page, msg: Locator, where: string): Promise<void> {
  const list = page.locator('.sf-messages');
  await page.mouse.move(1, 1);
  await nextFrames(page);
  const scrollTop = await list.evaluate((el) => el.scrollTop);
  const before = (await msg.boundingBox())!;
  await page.mouse.move(before.x + 60, before.y + before.height / 2, { steps: 3 });
  await nextFrames(page);
  const actions = msg.locator('.sf-msg__actions');
  await expect(actions).toBeVisible();
  await expect(actions).toHaveCSS('opacity', '1');

  const bar = (await actions.boundingBox())!;
  const box = (await msg.boundingBox())!;
  const view = (await list.boundingBox())!;
  expect(box, `${where}: the message does not move or grow`).toEqual(before);
  expect(await list.evaluate((el) => el.scrollTop), `${where}: the list does not scroll`).toBe(scrollTop);
  expect.soft(bar.y, `${where}: the bar's top is not below the message`).toBeLessThan(box.y + box.height);
  expect.soft(bar.y, `${where}: the bar starts at the message's top`).toBeLessThanOrEqual(box.y + INSET);
  expect.soft(bar.y + bar.height, `${where}: the bar touches its message`).toBeGreaterThan(box.y);
  expect.soft(bar.x + bar.width, `${where}: the bar ends inside the message`).toBeLessThanOrEqual(box.x + box.width + 0.5);
  expect.soft(bar.x + bar.width, `${where}: the bar is right-aligned`).toBeGreaterThanOrEqual(box.x + box.width - INSET);
  expect.soft(bar.x, `${where}: the bar is not cut off on the left`).toBeGreaterThanOrEqual(view.x);
  expect.soft(bar.y, `${where}: the bar is not cut off at the top`).toBeGreaterThanOrEqual(view.y);
  expect.soft(bar.y + bar.height, `${where}: the bar is not cut off at the bottom`).toBeLessThanOrEqual(view.y + view.height);
  expect.soft(await list.evaluate((el) => el.scrollWidth <= el.clientWidth), `${where}: no horizontal scrollbar`).toBe(true);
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

for (const width of [1280, 760, 640, 480, 320]) {
  test(`the action bar is at the top right of its message at ${width}px wide`, async ({ page }) => {
    await page.setViewportSize({ width, height: 520 });
    await openLongChannel(page);
    const list = page.locator('.sf-messages');
    const message = (n: number) => page.locator('.sf-msg', { hasText: `Message number ${n}` });

    await expectBarAtTopRight(page, message(24), 'newest message');

    // Message 12 starts exactly at the list's top edge; 16 is then in the middle.
    const top = await message(12).evaluate((el) => {
      const scroller = el.closest('.sf-messages')!;
      scroller.scrollTop += el.getBoundingClientRect().top - scroller.getBoundingClientRect().top;
      return el.getBoundingClientRect().top - scroller.getBoundingClientRect().top;
    });
    expect(Math.abs(top)).toBeLessThan(1);
    await expect(list).toBeVisible();
    await expectBarAtTopRight(page, message(16), 'middle message');
    await shoot(page, `middle-${width}`);
    await expectBarAtTopRight(page, message(12), 'first visible message');
    await shoot(page, `first-${width}`);
  });
}

test('the reply menu and the reaction picker open from the bar in a narrow window', async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 520 });
  await openLongChannel(page);
  const msg = page.locator('.sf-msg', { hasText: 'Message number 24' });
  await msg.hover({ position: { x: 60, y: 12 } });
  await msg.getByRole('button', { name: 'Reply options' }).click();
  const item = msg.getByText('Copy link to clipboard');
  await expect(item).toBeInViewport({ ratio: 1 });
  await page.keyboard.press('Escape');
  await expect(item).toBeHidden();

  await msg.hover({ position: { x: 60, y: 12 } });
  await msg.locator('.sf-msg__actions .sf-msg__react-popover void-button').first().click();
  await expect(msg.locator('.sf-msg__actions .sf-msg__react-popover void-popover-content')).toBeInViewport({ ratio: 0.99 });
});
