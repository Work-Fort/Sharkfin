// Long text in a tinted or highlighted row keeps clear of the row's right edge, also where no column is kept free for
// the action bar and in the rows that continue a message (#sharkfin#4664).
import { test, expect, type Locator, type Page } from '@playwright/test';
import { archiveChannel, channelWith, postFiles } from './image-viewer';
import { getConfig, openScopeHost } from './scope-host';

/** The least room between the text and the row's right edge, in px. */
const ROOM = 12;
const LONG = 'the message goes on for long enough to wrap onto more than one line in any window, with `inline-code` in it, '.repeat(4);
// Breaks anywhere, so its lines fill the column to the last character.
const CODE = `\`${'a1'.repeat(150)}\``;

const tokens = () => getConfig().docTokens[test.info().project.name]!;

let channel: string;
test.beforeAll(async () => {
  const project = test.info().project.name;
  const { reader, poster } = tokens();
  channel = await channelWith(getConfig(), 'highlight', [reader, poster]);
  const me = `@doc-reader-${project}`;
  const post = (body: string) => postFiles(getConfig(), poster, channel, body, []);
  await post(`Plain: ${LONG}`);
  const res = await fetch(`http://${getConfig().daemonAddr}/api/v1/channels/${channel}/messages`, {
    method: 'POST',
    headers: { Authorization: 'ApiKey-v1 bridge-key', 'Content-Type': 'application/json' },
    body: JSON.stringify({ body: `Bot: ${LONG}\n\n- ${CODE}` }),
  });
  expect(res.ok, await res.text()).toBe(true);
  await post(`Mention: ${me} ${LONG}\n\n- ${LONG}\n- ${CODE}`);
  await post(`Continued: ${me} ${LONG}\n\n- ${CODE}`);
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

const row = (page: Page, text: string) => page.locator('.sf-msg', { hasText: text });

/** The free space in the row around the drawn text (not its box), in px. */
const room = (msg: Locator) =>
  msg.evaluate((el) => {
    const range = document.createRange();
    range.selectNodeContents(el.querySelector('.sf-msg__text')!);
    const lines = [...range.getClientRects()].filter((r) => r.width > 0);
    const box = el.getBoundingClientRect();
    const style = getComputedStyle(el);
    return {
      right: box.right - Math.max(...lines.map((r) => r.right)),
      paddings: [style.paddingLeft, style.paddingRight],
      top: parseFloat(style.paddingTop),
      bottom: parseFloat(style.paddingBottom),
    };
  });

const SCREENS = [
  { name: 'desktop', width: 1400, height: 1000, compact: false },
  { name: 'portrait', width: 1080, height: 1500, compact: true },
  { name: 'narrow', width: 700, height: 1000, compact: true },
  { name: 'phone', width: 390, height: 844, compact: true },
] as const;

for (const mount of ['standalone', 'scope'] as const) {
  for (const { name, width, height, compact } of SCREENS) {
    test(`long text keeps clear of a highlighted row's right edge, ${mount}, ${name}`, async ({ page }) => {
      await page.setViewportSize({ width, height });
      await MOUNTS[mount](page);
      await expect(row(page, 'Continued:')).toBeVisible();
      await expect(page.locator('.sf-messages[data-compact-actions]')).toHaveCount(compact ? 1 : 0);
      await expect(row(page, 'Mention:')).toHaveClass(/sf-msg--mentioned/);
      await expect(row(page, 'Mention:')).not.toHaveClass(/sf-msg--cont/);
      await expect(row(page, 'Continued:')).toHaveClass(/sf-msg--mentioned.*sf-msg--cont|sf-msg--cont.*sf-msg--mentioned/);
      await expect(row(page, 'Bot:')).toHaveClass(/sf-msg--bot/);

      for (const text of ['Plain:', 'Mention:', 'Continued:', 'Bot:']) {
        const msg = row(page, text);
        await msg.scrollIntoViewIfNeeded();
        await page.mouse.move(1, 1);
        const rest = await room(msg);
        expect.soft(rest.right, `${text} right`).toBeGreaterThanOrEqual(ROOM);
        expect.soft(rest.top, `${text} the same above and below`).toBe(rest.bottom);
        expect.soft(rest.top, `${text} above`).toBeGreaterThan(0);

        await msg.locator('.sf-msg__text').hover({ position: { x: 20, y: 8 } });
        const bar = msg.locator('.sf-msg__actions');
        await expect(bar).toHaveCSS('opacity', '1');
        expect.soft(await room(msg), `${text} nothing moves under the pointer`).toEqual(rest);
        const box = (await msg.boundingBox())!;
        const barBox = (await bar.boundingBox())!;
        const beside = box.x + box.width - barBox.x - barBox.width;
        expect.soft(beside, `${text} the bar keeps off the row's edge`).toBeGreaterThanOrEqual(6);
        expect.soft(beside, `${text} the bar is at the row's right end`).toBeLessThanOrEqual(ROOM);

        await msg.evaluate((el) => el.classList.add('sf-msg--highlighted'));
        expect.soft((await room(msg)).right, `${text} jumped to`).toBeGreaterThanOrEqual(ROOM);
        await msg.evaluate((el) => el.classList.remove('sf-msg--highlighted'));
      }
      // A row that continues a mention lines up with it.
      expect((await room(row(page, 'Continued:'))).paddings).toEqual((await room(row(page, 'Mention:'))).paddings);
      expect(await page.locator('.sf-messages').evaluate((el) => el.scrollWidth <= el.clientWidth), 'no sideways scrolling').toBe(true);
    });

    test(`screenshots of highlighted rows, ${mount}, ${name}`, async ({ page }) => {
      const dir = process.env.SF_SHOTS;
      test.skip(!dir, 'set SF_SHOTS to a directory');
      await page.setViewportSize({ width, height });
      await MOUNTS[mount](page);
      await row(page, 'Mention:').evaluate((el) => el.scrollIntoView({ block: 'start' }));
      await row(page, 'Continued:').locator('.sf-msg__text').hover({ position: { x: 20, y: 30 } });
      for (const theme of ['dark', 'light'] as const) {
        await page.emulateMedia({ colorScheme: theme });
        await page.evaluate((t) => document.documentElement.setAttribute('data-theme', t), theme);
        await page.waitForTimeout(400);
        await page.screenshot({ path: `${dir}/${mount}-${name}-${theme}-${test.info().project.name}.png` });
      }
    });
  }
}
