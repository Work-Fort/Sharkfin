// The channel top bar's action buttons have a visible border at rest (#sharkfin#2957). Buttons that are meant to
// stay bare, such as those in the message action bar, draw nothing until they are hovered.
import { test, expect, type Locator, type Page } from '@playwright/test';
import { installColorHelpers } from './color';
import { archiveChannel, channelWith, postFiles } from './image-viewer';
import { getConfig } from './scope-host';

// Wide enough for the channel's actions to be buttons in its header, not one menu.
test.use({ viewport: { width: 1440, height: 720 } });

const SHOTS = process.env.TOP_BAR_SHOTS_DIR;

test.use({ viewport: { width: 1280, height: 720 }, deviceScaleFactor: 2 });

const channels: string[] = [];
test.afterAll(async () => {
  for (const channel of channels.splice(0)) await archiveChannel(getConfig(), channel);
});

async function open(page: Page, theme: 'dark' | 'light'): Promise<void> {
  const { daemonAddr, adminToken, aliceToken } = getConfig();
  const channel = await channelWith(getConfig(), 'topbar', [aliceToken]);
  channels.push(channel);
  await postFiles(getConfig(), aliceToken, channel, 'A message to hover', []);
  await page.emulateMedia({ colorScheme: theme });
  await page.addInitScript((t) => {
    const apply = () => document.documentElement?.setAttribute('data-theme', t);
    apply();
    document.addEventListener('DOMContentLoaded', apply);
  }, theme);
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${adminToken}` });
  await page.goto(`http://${daemonAddr}/ui/?channel=${channel}`);
  await expect(page.locator('void-compose-input')).toBeVisible();
  await installColorHelpers(page);
}

/** The contrast of each side's border with the surface behind the button; 1 is an invisible border. */
const borderContrast = (button: Locator) =>
  button.evaluate((el) => {
    const { rgba, over, bgOf, parentOf, ratio } = window.__color;
    const style = getComputedStyle(el);
    const behind = bgOf(parentOf(el));
    return (['Top', 'Right', 'Bottom', 'Left'] as const).map((side) => {
      const drawn = style[`border${side}Style`] !== 'none' && parseFloat(style[`border${side}Width`]) > 0;
      return drawn ? ratio(over(rgba(style[`border${side}Color`]), behind), behind) : 1;
    });
  });

for (const theme of ['dark', 'light'] as const) {
  test(`every channel action has a visible border at rest (${theme})`, async ({ page }) => {
    await open(page, theme);
    const header = page.locator('.sf-main__header');
    await expect(header.getByRole('button', { name: 'Archive', exact: true })).toBeVisible();
    await page.mouse.move(640, 400);
    if (SHOTS) {
      const path = (part: string) => `${SHOTS}/${test.info().project.name}-${part}-${theme}.png`;
      await page.screenshot({ path: path('page') });
      await header.screenshot({ path: path('header') });
    }

    for (const name of ['Rename', 'Make private', 'Make default', 'Archive']) {
      const button = header.locator('void-button', { hasText: new RegExp(`^\\s*${name}\\s*$`) });
      for (const contrast of await borderContrast(button)) {
        expect.soft(contrast, `${name}'s border stands out from the top bar`).toBeGreaterThan(1.2);
      }
    }

    const message = page.locator('.sf-msg', { hasText: 'A message to hover' });
    await message.hover();
    const reply = message.locator('void-button[aria-label="Reply options"]');
    await expect(reply).toBeVisible();
    for (const contrast of await borderContrast(reply)) expect(contrast, 'the action bar stays bare').toBe(1);
  });
}
