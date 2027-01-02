// The strip that resizes the sidebar never covers the controls beside it (#sharkfin#3691, #sharkfin#3705): with a
// coarse pointer among the pointers (a phone, also a touch laptop used with a mouse) it once took the last 44px of
// every row, so neither a row's star nor the Settings button could be pressed.
import { test, expect, type Locator, type Page } from '@playwright/test';
import { mkdirSync } from 'fs';
import { join } from 'path';
import { archiveChannel, channelWith } from './image-viewer';
import { routeUntilClosed } from './route';
import { getConfig } from './scope-host';
import { profileMenuButton } from './profile-menu';

/** Set to a directory to save a picture of the sidebar with a hovered row, in both color schemes. */
const SHOTS = process.env.SIDEBAR_SHOTS;
const tokens = () => getConfig().docTokens[test.info().project.name]!;

let channel: string;
test.beforeAll(async () => {
  channel = await channelWith(getConfig(), 'separator', [tokens().reader, tokens().poster]);
});
test.afterAll(async () => {
  await archiveChannel(getConfig(), channel);
});

const sidebar = (page: Page) => page.locator('.sf-standalone__sidebar');
const separator = (page: Page) => page.getByRole('separator', { name: 'Resize sidebar' });
const row = (page: Page) => sidebar(page).locator(`[data-channel="${channel}"]`).filter({ visible: true }).first();
const menuButton = (page: Page) => profileMenuButton(sidebar(page));

const COARSE = /\(\s*any-pointer\s*:\s*coarse\s*\)/g;

/**
 * Opens the app. With `coarse`, the style sheets' own rules for a coarse pointer apply while the mouse stays the
 * pointer, as on a touch laptop: Playwright cannot emulate that pointer in WebKit, so the media query is rewritten.
 */
async function open(page: Page, coarse: boolean): Promise<void> {
  let rewritten = 0;
  if (coarse) {
    await routeUntilClosed(page, '**/*.css*', async (route) => {
      const response = await route.fetch();
      const css = await response.text();
      rewritten += css.match(COARSE)?.length ?? 0;
      await route.fulfill({ response, body: css.replace(COARSE, 'all') });
    });
  }
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${tokens().reader}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  await expect(row(page)).toBeVisible();
  await expect(separator(page)).toBeVisible();
  if (coarse) {
    expect(rewritten, 'the style sheets have rules for a coarse pointer').toBeGreaterThan(0);
    const strip = await separator(page).evaluate((el) => getComputedStyle(el, '::after').content);
    expect(strip, "the separator's coarse-pointer strip is drawn").not.toBe('none');
  }
}

/** The points of a grid over the button's whole box where a press would reach something else, and what. */
async function occluded(button: Locator): Promise<string[]> {
  return button.evaluate((el) => {
    const box = el.getBoundingClientRect();
    const out: string[] = [];
    for (const fx of [0, 0.25, 0.5, 0.75, 1])
      for (const fy of [0.25, 0.5, 0.75]) {
        const x = box.left + 1 + fx * (box.width - 2);
        const hit = document.elementFromPoint(x, box.top + fy * box.height);
        if (!hit || !(hit === el || el.contains(hit))) out.push(`${fx},${fy}: ${hit?.localName ?? 'nothing'}`);
      }
    return out;
  });
}

const paneWidth = (page: Page) => sidebar(page).evaluate((el) => Math.round(el.getBoundingClientRect().width));

for (const coarse of [false, true]) {
  test.describe(coarse ? 'with a coarse pointer among the pointers' : 'with only a mouse', () => {
    test("a click on a row's star stars the channel", async ({ page }) => {
      await open(page, coarse);
      await row(page).hover();
      const star = row(page).locator('.sf-channel__star');
      await expect(star).toBeVisible();
      expect(await occluded(star), 'covered parts of the star').toEqual([]);

      // Near its right edge, the side the separator is on. Raw mouse events, so nothing scrolls or waits for a hit.
      const press = async () => {
        await row(page).hover();
        const box = (await star.boundingBox())!;
        await page.mouse.click(box.x + box.width - 3, box.y + box.height / 2);
      };
      await press();
      await expect(star).toHaveAttribute('aria-pressed', 'true');
      await press();
      await expect(star).toHaveAttribute('aria-pressed', 'false');
    });

    test("a click on the profile menu's button opens it, and Settings opens the settings", async ({ page }) => {
      await open(page, coarse);
      expect(await occluded(menuButton(page)), "covered parts of the menu's button").toEqual([]);
      const box = (await menuButton(page).boundingBox())!;
      await page.mouse.click(box.x + box.width - 3, box.y + box.height / 2);
      await sidebar(page).getByRole('menuitem', { name: 'Settings' }).click();
      await expect(page.getByRole('dialog').filter({ visible: true }).first()).toBeVisible();
    });

    test('the separator still resizes the sidebar from its edge', async ({ page }) => {
      await open(page, coarse);
      const before = await paneWidth(page);
      const edge = (await sidebar(page).boundingBox())!;
      // Beside a row, where the strip and the row's star are closest.
      const at = (await row(page).boundingBox())!;
      const x = edge.x + edge.width - 3;
      const y = at.y + at.height / 2;
      await page.mouse.move(x, y);
      await page.mouse.down();
      await page.mouse.move(x + 80, y, { steps: 4 });
      await page.mouse.up();
      await expect.poll(() => paneWidth(page)).toBe(before + 80);
      await expect(separator(page)).toHaveAttribute('aria-valuenow', String(before + 80));
    });
  });
}

test('review pictures', async ({ page }) => {
  test.skip(!SHOTS, 'only with SIDEBAR_SHOTS');
  mkdirSync(SHOTS!, { recursive: true });
  await open(page, true);
  for (const theme of ['dark', 'light']) {
    await page.evaluate((t) => (document.documentElement.dataset.theme = t), theme);
    await row(page).hover();
    await page.waitForTimeout(400); // the color transitions
    await sidebar(page).screenshot({ path: join(SHOTS!, `separator-${test.info().project.name}-${theme}.png`) });
  }
});
