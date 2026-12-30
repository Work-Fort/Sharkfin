// Which agents a person's post wakes: an operator changes it from the channel's header.
// Set WAKE_AGENTS_SHOTS_DIR to save pictures.
import { join } from 'path';
import { test, expect, type Page } from '@playwright/test';
import WebSocket from 'ws';
import { getConfig, openScopeHost } from './scope-host';

const SHOTS = process.env.WAKE_AGENTS_SHOTS_DIR;

async function request(token: string, type: string, d: object) {
  const ws = new WebSocket(`ws://${getConfig().daemonAddr}/ws`, { headers: { Authorization: `Bearer ${token}` } });
  await new Promise<void>((resolve, reject) => {
    ws.once('open', () => resolve());
    ws.once('error', reject);
  });
  await new Promise<void>((resolve, reject) => {
    ws.on('message', (raw) => {
      const msg = JSON.parse(String(raw));
      if (msg.ref !== 'r') return;
      if (msg.ok) resolve();
      else reject(new Error(`${type}: ${JSON.stringify(msg.d)}`));
    });
    ws.send(JSON.stringify({ type, d, ref: 'r' }));
  });
  ws.close();
}

async function open(page: Page, where: 'standalone' | 'scope', token: string, channel: string, theme: 'dark' | 'light') {
  await page.emulateMedia({ colorScheme: theme });
  await page.addInitScript((t) => {
    const apply = () => document.documentElement?.setAttribute('data-theme', t);
    apply();
    document.addEventListener('DOMContentLoaded', apply);
  }, theme);
  if (where === 'scope') await openScopeHost(page, { token, channel });
  else {
    await page.setExtraHTTPHeaders({ Authorization: `Bearer ${token}` });
    await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  }
  await expect(page.locator('.sf-main__header .sf-main__channel-name')).toHaveText(channel);
}

const headerButton = (page: Page) =>
  page.locator('.sf-main__header void-button', { hasText: /^\s*Wake agents\s*$/ });

for (const where of ['standalone', 'scope'] as const) {
  for (const size of ['desktop', 'phone'] as const) {
    for (const theme of ['dark', 'light'] as const) {
      test(`an operator adds and removes agents (${where}, ${size}, ${theme})`, async ({ page }, info) => {
        const { adminToken, agentToken, askTokens } = getConfig();
        const shot = async (state: string) => {
          if (!SHOTS) return;
          await page.waitForTimeout(500); // past the opening of the menu or dialog
          await page.screenshot({ path: join(SHOTS, `${info.project.name}-${where}-${size}-${theme}-${state}.png`) });
        };
        // Both agents exist once they have signed in.
        const asker = `asker-${info.project.name}`;
        await request(agentToken, 'ping', {}).catch(() => {});
        await request(askTokens[info.project.name]!.asker, 'ping', {}).catch(() => {});
        const channel = `wake-${where[1]}${size[0]}${theme[0]}-${Date.now().toString(36)}`;
        await request(adminToken, 'channel_create', { name: channel, public: true });
        await page.setViewportSize(size === 'phone' ? { width: 390, height: 844 } : { width: 1440, height: 900 });
        await open(page, where, adminToken, channel, theme);

        const header = page.locator('.sf-main__header');
        const dialog = page.locator('void-dialog.sf-wake-agents');
        const openDialog = async () => {
          if (size === 'phone') {
            await header.getByRole('button', { name: 'Channel actions' }).click();
            await header.locator('void-menu-item', { hasText: 'Wake agents' }).click();
          } else await headerButton(page).click();
          await expect(dialog.getByText('Wake sleeping agents when a person posts here')).toBeVisible();
        };
        if (size === 'phone') {
          await header.getByRole('button', { name: 'Channel actions' }).click();
          await expect(header.locator('void-menu-item', { hasText: 'Wake agents' })).toBeInViewport({ ratio: 1 });
          await shot('1-action');
          await page.keyboard.press('Escape');
        } else {
          await expect(headerButton(page)).toBeInViewport({ ratio: 1 });
          await shot('1-action');
        }
        await openDialog();
        await expect(dialog.getByText('No agents wake on messages here.')).toBeVisible();
        await shot('2-empty');

        const rows = dialog.locator('.sf-wake-agents__row');
        const field = dialog.locator('void-input');
        const add = dialog.locator('void-button', { hasText: /^\s*Add\s*$/ });
        await add.click();
        await expect(dialog.getByText('Choose an agent first.')).toBeVisible();
        await field.locator('input').fill(asker.slice(0, -2));
        await dialog.locator('.sf-wake-agents__matches void-list-item', { hasText: asker }).first().click();
        await add.click();
        await expect(rows).toHaveCount(1);
        await field.locator('input').fill('helper');
        await add.click();
        await expect(rows).toHaveCount(2);
        await expect(dialog.getByText('No longer eligible')).toHaveCount(0);

        // Private now, with one of the two invited: the other can't read it any more.
        await request(adminToken, 'channel_set_visibility', { channel, public: false });
        await request(adminToken, 'channel_invite', { channel, username: asker });
        await dialog.locator('void-button', { hasText: 'Close' }).click();
        await openDialog();
        await expect(rows.filter({ hasText: 'helper' }).getByText('No longer eligible')).toBeVisible();
        await expect(dialog.getByText('No longer eligible')).toHaveCount(1);
        await shot('3-agents');

        await rows.filter({ hasText: 'helper' }).locator('void-button').click();
        await expect(rows).toHaveCount(1);
        await expect(rows).toContainText(asker);
      });
    }
  }
}

test('someone who may not manage roles gets no control', async ({ page }) => {
  await open(page, 'standalone', getConfig().aliceToken, 'lounge', 'dark');
  await expect(page.locator('.sf-main__header .sf-main__notify')).toBeVisible();
  await expect(headerButton(page)).toHaveCount(0);
});
