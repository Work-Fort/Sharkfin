// At most one message shows its action bar while a mouse is in use (#sharkfin#3396): a click leaves focus in its
// message, and that bar must not stay up beside the hovered message's. Keyboard focus still shows the bar.
import { test, expect, type Locator, type Page } from '@playwright/test';
import { channelWith, archiveChannel, postFiles } from './image-viewer';
import { getConfig } from './scope-host';

const tokens = () => getConfig().docTokens[test.info().project.name]!;

const channels: string[] = [];
test.afterAll(async () => {
  for (const channel of channels.splice(0)) await archiveChannel(getConfig(), channel);
});

const message = (page: Page, n: number) => page.locator('.sf-msg', { hasText: `Message number ${n}.` });

async function openChannel(page: Page, width: number): Promise<void> {
  const { reader, poster } = tokens();
  const channel = await channelWith(getConfig(), 'onebar', [reader, poster]);
  channels.push(channel);
  for (let i = 1; i <= 8; i++) await postFiles(getConfig(), i % 2 ? poster : reader, channel, `Message number ${i}.`, []);
  await page.setViewportSize({ width, height: 640 });
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${reader}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  await expect(message(page, 8)).toBeVisible();
}

/** The numbers of the messages whose bar can be seen. */
const visibleBars = (page: Page) =>
  page.locator('.sf-msg').evaluateAll((msgs) =>
    msgs
      .filter((m) => {
        // Not there until the message is first hovered or focused.
        const bar = m.querySelector('.sf-msg__actions');
        if (!bar) return false;
        const s = getComputedStyle(bar);
        return bar.getClientRects().length > 0 && s.visibility === 'visible' && s.opacity !== '0';
      })
      .map((m) => Number(/Message number (\d+)/.exec(m.textContent!)![1])),
  );

const expectBars = (page: Page, numbers: number[], when: string) =>
  expect.poll(() => visibleBars(page), { message: when, timeout: 3000 }).toEqual(numbers);

const hoverText = (msg: Locator) => msg.locator('.sf-msg__text').hover({ position: { x: 20, y: 8 } });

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

for (const width of [480, 1280]) {
  test.describe(`at ${width}px wide`, () => {
    test('a clicked message gives up its bar when another one is hovered', async ({ page }) => {
      await openChannel(page, width);
      await hoverText(message(page, 3));
      await message(page, 3).getByRole('button', { name: 'Copy message text' }).click();
      await hoverText(message(page, 6));
      await expectBars(page, [6], 'after Copy');
      await shoot(page, `one-bar-${width}`);

      await page.mouse.move(1, 1);
      await expectBars(page, [], 'the pointer left the list');
    });

    test('a message whose menu or picker was closed gives up its bar', async ({ page }) => {
      await openChannel(page, width);
      for (const trigger of ['.sf-msg__reply-popover', '.sf-msg__react-popover']) {
        await hoverText(message(page, 3));
        await message(page, 3).locator(`.sf-msg__actions ${trigger} void-button`).first().click();
        await expect(message(page, 3)).toHaveClass(/sf-msg--picker-open/);
        // Open, it keeps its bar, and the message under the pointer shows none beside it.
        await page.mouse.move(1, 1);
        await expectBars(page, [3], `${trigger} is open`);
        const other = (await message(page, 1).boundingBox())!;
        await page.mouse.move(other.x + 60, other.y + other.height / 2, { steps: 3 });
        await expectBars(page, [3], `${trigger} is open and another message hovered`);

        await page.keyboard.press('Escape');
        await expect(message(page, 3)).not.toHaveClass(/sf-msg--picker-open/);
        await hoverText(message(page, 6));
        await expectBars(page, [6], `${trigger} was closed`);
      }
    });

    test('keyboard focus shows the bar, also with the pointer resting on another message', async ({ page }) => {
      await openChannel(page, width);
      await hoverText(message(page, 3));
      await message(page, 3).getByRole('button', { name: 'Copy message text' }).click();
      await hoverText(message(page, 6));
      await expectBars(page, [6], 'the mouse is in use');

      await page.keyboard.press('Tab');
      await expect(message(page, 3).getByRole('button', { name: 'Reply options' })).toBeFocused();
      await expectBars(page, [3], 'Tab inside message 3');
      // On to the next message.
      for (let i = 0; i < 6 && !(await message(page, 4).evaluate((m) => m.contains(document.activeElement))); i++)
        await page.keyboard.press('Tab');
      await expectBars(page, [4], 'Tab into message 4');

      await hoverText(message(page, 7));
      await expectBars(page, [7], 'the mouse is in use again');
    });
  });
}
