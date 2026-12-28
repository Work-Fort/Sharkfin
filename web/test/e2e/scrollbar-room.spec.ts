// The sideways scrollbar of a wide Markdown table or code block never lies on its last line, so that text can be
// selected over its whole height, also where scrollbars are drawn over the content (macOS, touch screens, WebKitGTK).
//
// Playwright hides Chromium's scrollbars, so this spec shows them, in Chromium's own overlay mode: up to 15px tall
// under the pointer, and they take the press. WebKit's are overlay bars as it is, but take no mouse in Playwright.
import { test as base, expect, type Locator, type Page } from '@playwright/test';
import { archiveChannel, channelWith, postFiles } from './image-viewer';
import { getConfig } from './scope-host';

const test = base.extend({
  launchOptions: [
    async ({ launchOptions, browserName }, use) => {
      if (browserName !== 'chromium') return use(launchOptions);
      // The last --enable-features wins; the first of these is Playwright's own.
      const args = [...(launchOptions.args ?? []), '--enable-features=CDPScreenshotNewSurface,OverlayScrollbar:mode/overlay'];
      await use({ ...launchOptions, ignoreDefaultArgs: ['--hide-scrollbars'], args });
    },
    { scope: 'worker' },
  ],
});

/** How tall an overlay scrollbar gets, rounded up: Voidable's --void-scrollbar-room. */
const ROOM = 16;

const COLUMNS = Array.from({ length: 12 }, (_, i) => i + 1);
const tableRow = (cell: (i: number) => string) => `| ${COLUMNS.map(cell).join(' | ')} |`;
const TABLE = [
  'Wide table:',
  '',
  tableRow((i) => `Column heading ${i}`),
  tableRow(() => '---'),
  tableRow((i) => `first row value ${i}`),
  tableRow((i) => `last row value ${i}`),
].join('\n');
const SMALL_TABLE = 'Small table:\n\n| Name | State |\n| --- | --- |\n| api | up |\n| web | up |';
const CODE = ['Wide code:', '', '```sh', 'echo first line', `echo last line ${'--with-a-long-option=value '.repeat(20)}`, '```'].join('\n');

let channel: string;

test.beforeAll(async () => {
  const { reader, poster } = getConfig().docTokens[test.info().project.name]!;
  channel = await channelWith(getConfig(), 'barroom', [reader, poster]);
  for (const body of [TABLE, CODE, SMALL_TABLE]) await postFiles(getConfig(), poster, channel, body, []);
});
test.afterAll(async () => {
  if (channel) await archiveChannel(getConfig(), channel);
});

/** Each sideways scroller: the box that scrolls, and the element that holds its last line. */
const CASES = [
  { name: 'table', text: 'Wide table:', scroller: 'void-table', last: 'tbody tr:last-child td', whole: 'void-table' },
  { name: 'code', text: 'Wide code:', scroller: '.void-scroll-area-viewport', last: 'pre code', whole: '.void-code-block' },
];

const row = (page: Page, text: string) => page.locator('.sf-msg', { hasText: text });

async function open(page: Page): Promise<void> {
  await page.setViewportSize({ width: 1100, height: 900 });
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${getConfig().docTokens[test.info().project.name]!.reader}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  await expect(row(page, 'Small table:').locator('void-table')).toBeVisible();
}

/** The box of the element's text, without the padding around it. */
const textBox = (el: Locator) =>
  el.evaluate((node) => {
    const range = document.createRange();
    range.selectNodeContents(node);
    const { x, bottom } = range.getBoundingClientRect();
    return { x, bottom };
  });

/** Presses `up` px above the lower edge of the text and drags along it; returns what that selected. */
async function dragAlong(page: Page, text: Locator, up: number): Promise<string> {
  const box = await textBox(text);
  const y = box.bottom - up;
  await page.mouse.move(box.x + 30, y - 12);
  await page.mouse.move(box.x + 1, y, { steps: 3 });
  await page.mouse.down();
  await page.mouse.move(box.x + 100, y, { steps: 6 });
  await page.mouse.up();
  return page.evaluate(() => {
    const selected = String(getSelection());
    getSelection()!.removeAllRanges();
    return selected.trim();
  });
}

for (const { name, text, scroller: scrollerCss, last: lastCss, whole } of CASES) {
  test(`${name}: the last line ends above the scrollbar and is selected over its whole height`, async ({ page }) => {
    await open(page);
    const scroller = row(page, text).locator(scrollerCss);
    const last = row(page, text).locator(lastCss).first();
    await scroller.scrollIntoViewIfNeeded();

    const { overflow, bar } = await scroller.evaluate((el) => {
      const { borderTopWidth, borderBottomWidth } = getComputedStyle(el);
      return {
        overflow: el.scrollWidth - el.clientWidth,
        bar: el.offsetHeight - el.clientHeight - parseFloat(borderTopWidth) - parseFloat(borderBottomWidth),
      };
    });
    expect(overflow, 'it scrolls sideways').toBeGreaterThan(100);
    expect(bar, 'this browser draws overlay scrollbars').toBeLessThan(2);

    const below = async () => {
      const edge = await scroller.evaluate((el) => el.getBoundingClientRect().bottom - parseFloat(getComputedStyle(el).borderBottomWidth));
      return edge - (await textBox(last)).bottom;
    };
    await expect.poll(below, 'room under the last line').toBeGreaterThanOrEqual(ROOM);

    for (const up of [1, 2, 4, 8]) {
      expect(await dragAlong(page, last, up), `${up}px above the lower edge of the text`).toMatch(/last/);
    }
    expect(await scroller.evaluate((el) => el.scrollLeft), 'the drags did not take the scrollbar').toBe(0);

    // Screenshots for the visual review, with the pointer on the scrollbar, when SF_SHOTS names a directory.
    const dir = process.env.SF_SHOTS;
    if (!dir) return;
    for (const theme of ['dark', 'light'] as const) {
      await page.emulateMedia({ colorScheme: theme });
      await page.evaluate((t) => document.documentElement.setAttribute('data-theme', t), theme);
      const box = (await scroller.boundingBox())!;
      await page.mouse.move(box.x + 60, box.y + box.height - 20);
      await page.mouse.move(box.x + 60, box.y + box.height - 5, { steps: 4 });
      await page.waitForTimeout(500);
      const clip = (await row(page, text).locator(whole).boundingBox())!;
      await page.screenshot({
        path: `${dir}/scrollbar-room-${name}-${theme}-${test.info().project.name}.png`,
        clip: { x: clip.x - 8, y: clip.y - 8, width: Math.min(clip.width, 700) + 16, height: clip.height + 16 },
      });
    }
  });
}

test('a table that fits gets no room under its last row', async ({ page }) => {
  await open(page);
  // The wide table has its room by now, so the small one had the time to get it too.
  await expect(row(page, 'Wide table:').locator('void-table')).toHaveCSS('padding-bottom', `${ROOM}px`);
  await expect(row(page, 'Small table:').locator('void-table')).toHaveCSS('padding-bottom', '0px');
});
