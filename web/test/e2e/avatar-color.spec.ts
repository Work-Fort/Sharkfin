// Somebody's avatar has one colour, picked from their username, wherever Chat draws it: with and without their name on it.
// With AVATAR_COLOR_SHOTS_DIR set, also screenshots, dark and light.
import { test, expect, type Locator, type Page } from '@playwright/test';
import { mkdirSync } from 'fs';
import { request } from './files';
import { getConfig } from './scope-host';

const SHOTS = process.env.AVATAR_COLOR_SHOTS_DIR;

async function shots(page: Page, name: string): Promise<void> {
  if (!SHOTS) return;
  mkdirSync(SHOTS, { recursive: true });
  for (const theme of ['dark', 'light'] as const) {
    await page.evaluate((t) => { document.documentElement.dataset.theme = t; }, theme);
    await page.waitForTimeout(400);
    await page.screenshot({ path: `${SHOTS}/${test.info().project.name}-${name}-${theme}.png` });
  }
  await page.evaluate(() => { document.documentElement.dataset.theme = 'dark'; });
}

/** With a status, void-avatar has its color on ::before, where the gap around the dot is cut out. */
const background = (avatar: Locator) =>
  avatar.evaluate((el) => getComputedStyle(el, el.hasAttribute('status') ? '::before' : null).backgroundColor);

test('a person has the same avatar colour everywhere', async ({ page }) => {
  const { daemonAddr, adminToken, aliceToken } = getConfig();
  const channel = `colors-${test.info().project.name}-${Date.now().toString(36)}`;
  await request('channel_create', { name: channel, public: true }, adminToken);
  try {
    await request('channel_join', { channel }, aliceToken);
    await request('send_message', { channel, body: 'The plan is ready' }, aliceToken);
    await request('send_message', { channel, body: 'Thanks, reading it now' }, adminToken);
    const dm = await request('dm_open', { username: 'alice' }, adminToken);

    await page.setExtraHTTPHeaders({ Authorization: `Bearer ${adminToken}` });
    await page.goto(`http://${daemonAddr}/ui/?channel=${channel}`);
    const sender = page.locator('.sf-msg', { hasText: 'The plan is ready' }).locator('.sf-msg__avatar');
    await expect(sender).toHaveAttribute('color', 'auto');
    await expect(sender).toHaveAttribute('data-void-color', /^[1-8]$/);
    await expect(sender).toHaveAttribute('alt', 'Alice');
    const color = await background(sender);
    const same = async (avatar: Locator) => {
      await expect(avatar).toBeVisible();
      await expect(avatar).toHaveAttribute('color-key', 'alice');
      await expect.poll(() => background(avatar)).toBe(color);
    };

    // The DM's row.
    await page.getByRole('tab', { name: 'DMs' }).click();
    await same(page.locator('.sf-dm-item:visible', { hasText: 'alice' }).first().locator('void-avatar'));
    // Someone else has their own key.
    const other = page.locator('.sf-msg', { hasText: 'reading it now' }).locator('.sf-msg__avatar');
    await expect(other).toHaveAttribute('color-key', 'admin');

    // The card of the sender, where the name is beside the avatar.
    await sender.hover();
    await same(page.locator('.sf-user-card:visible void-avatar'));
    await shots(page, 'card');
    await page.mouse.move(0, 0);

    // Mention suggestions.
    await page.locator('void-compose-input textarea').click();
    await page.keyboard.type('@ali');
    await same(page.locator('void-option:visible', { hasText: 'alice' }).first().locator('void-avatar'));
    await shots(page, 'mention');
    await page.keyboard.press('Escape');

    // The quick switcher.
    await page.keyboard.press('Control+k');
    await page.keyboard.type('alice');
    await same(page.locator('.sf-quick-switcher__list void-avatar:visible').first());
    await page.keyboard.press('Escape');

    // The DM's header.
    await page.goto(`http://${daemonAddr}/ui/?channel=${dm.channel}`);
    await same(page.locator('.sf-main__header void-avatar'));
    await shots(page, 'dm');
  } finally {
    await request('channel_archive', { channel }, adminToken);
  }
});
