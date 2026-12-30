// Making a public channel a default one from its header: only people with the permission see the
// control, and the change shows at once in Settings and in other open sessions.
import { test, expect, type Page } from '@playwright/test';
import WebSocket from 'ws';
import { getConfig } from './scope-host';

// Wide enough for the channel's actions to be buttons in its header, not one menu.
test.use({ viewport: { width: 1440, height: 720 } });

const SHOTS = process.env.CHANNEL_DEFAULT_SHOTS_DIR;

async function createPublicChannel(name: string) {
  const { daemonAddr, adminToken } = getConfig();
  const ws = new WebSocket(`ws://${daemonAddr}/ws`, { headers: { Authorization: `Bearer ${adminToken}` } });
  await new Promise<void>((resolve, reject) => {
    ws.once('open', () => resolve());
    ws.once('error', reject);
  });
  await new Promise<void>((resolve, reject) => {
    ws.on('message', (raw) => {
      const msg = JSON.parse(String(raw));
      if (msg.ref !== 'create') return;
      if (msg.ok) resolve();
      else reject(new Error(JSON.stringify(msg.d)));
    });
    ws.send(JSON.stringify({ type: 'channel_create', d: { name, public: true }, ref: 'create' }));
  });
  ws.close();
}

async function open(page: Page, token: string, channel: string, theme: 'dark' | 'light') {
  await page.emulateMedia({ colorScheme: theme });
  await page.addInitScript((t) => {
    const apply = () => document.documentElement?.setAttribute('data-theme', t);
    apply();
    document.addEventListener('DOMContentLoaded', apply);
  }, theme);
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${token}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  await expect(page.locator('.sf-main__header .sf-main__channel-name')).toHaveText(channel);
}

const button = (root: ReturnType<Page['locator']>, name: string) =>
  root.locator('void-button', { hasText: new RegExp(`^\\s*${name}\\s*$`) });

for (const theme of ['dark', 'light'] as const) {
  const shot = async (page: Page, state: string) => {
    if (!SHOTS) return;
    await page.waitForTimeout(500); // let the dialog finish opening or closing
    await page.screenshot({ path: `${SHOTS}/${test.info().project.name}-${state}-${theme}.png` });
  };

  test(`an admin makes a channel default and removes it again (${theme})`, async ({ page, browser }) => {
    const { adminToken } = getConfig();
    const channel = `def-${theme}-${Date.now().toString(36)}`;
    await createPublicChannel(channel);
    await open(page, adminToken, channel, theme);
    const other = await browser.newContext();
    try {
      const second = await other.newPage();
      await open(second, adminToken, channel, theme);

      const header = page.locator('.sf-main__header');
      const dialog = page.locator('.sf-default-dialog');
      await button(header, 'Make default').click();
      await expect(dialog.getByText('New users and agents will join this channel')).toBeVisible();
      await shot(page, 'desktop-dialog');
      await button(dialog, 'Cancel').click();
      await expect(button(header, 'Make default')).toBeVisible();

      await button(header, 'Make default').click();
      await button(dialog, 'Make default').click();
      await expect(button(header, 'Remove default')).toBeVisible();
      await expect(button(second.locator('.sf-main__header'), 'Remove default')).toBeVisible();
      await shot(page, 'desktop-header');

      await page.getByRole('button', { name: 'Settings', exact: true }).click();
      await page.getByRole('tab', { name: 'Server' }).click();
      await expect(page.locator('.sf-settings__row', { hasText: `#${channel}` })).toBeVisible();
      await expect(page.locator('void-input[name="media_max_upload"]')).toBeVisible();
      await page.locator('void-input[name="media_max_upload"]').scrollIntoViewIfNeeded();
      await shot(page, 'desktop-settings');
      await page.keyboard.press('Escape');

      await button(header, 'Remove default').click();
      await button(dialog, 'Remove default').click();
      await expect(button(header, 'Make default')).toBeVisible();
    } finally {
      await other.close();
    }
  });

  test.describe('on a phone', () => {
    test.use({ viewport: { width: 390, height: 844 } });
    test(`the control is in the channel menu (${theme})`, async ({ page }) => {
      const channel = `defp-${theme}-${Date.now().toString(36)}`;
      await createPublicChannel(channel);
      await open(page, getConfig().adminToken, channel, theme);
      const header = page.locator('.sf-main__header');
      const more = header.getByRole('button', { name: 'Channel actions' });
      await more.click();
      const item = header.locator('void-menu-item', { hasText: 'Make default' });
      await expect(item).toBeInViewport({ ratio: 1 });
      await shot(page, 'phone-menu');
      await item.click();
      await expect(header.locator('void-menu-item')).toHaveCount(0);
      const dialog = page.locator('.sf-default-dialog');
      await expect(dialog.getByText('New users and agents will join this channel')).toBeVisible();
      await shot(page, 'phone-dialog');
      await button(dialog, 'Make default').click();
      await more.click();
      await expect(header.locator('void-menu-item', { hasText: 'Remove default' })).toBeVisible();
    });
  });
}

test('someone without the permission gets no control', async ({ page }) => {
  await open(page, getConfig().aliceToken, 'lounge', 'dark');
  await expect(page.locator('.sf-main__header .sf-main__notify')).toBeVisible();
  await expect(button(page.locator('.sf-main__header'), 'Make default')).toHaveCount(0);
});
