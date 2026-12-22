// Making a channel public or private from its header: only people with the permission see the
// control, going public warns about the history first, and other open sessions follow live.
import { test, expect, type Page } from '@playwright/test';
import WebSocket from 'ws';
import { getConfig } from './scope-host';

const SHOTS = process.env.CHANNEL_VISIBILITY_SHOTS_DIR;
const WARNING = 'Everyone who can read public channels will see its whole history.';

async function createPrivateChannel(name: string) {
  const { daemonAddr, adminToken } = getConfig();
  const ws = new WebSocket(`ws://${daemonAddr}/ws`, { headers: { Authorization: `Bearer ${adminToken}` } });
  await new Promise<void>((resolve, reject) => {
    ws.once('open', () => resolve());
    ws.once('error', reject);
  });
  const request = (type: string, d: object) =>
    new Promise<void>((resolve, reject) => {
      const onMessage = (raw: unknown) => {
        const msg = JSON.parse(String(raw));
        if (msg.ref !== type) return;
        ws.off('message', onMessage);
        if (msg.ok) resolve();
        else reject(new Error(`${type}: ${JSON.stringify(msg.d)}`));
      };
      ws.on('message', onMessage);
      ws.send(JSON.stringify({ type, d, ref: type }));
    });
  await request('channel_create', { name, public: false });
  await request('send_message', { channel: name, body: `early history of ${name}` });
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
  await expect(page.locator('void-compose-input')).toBeVisible();
}

for (const theme of ['dark', 'light'] as const) {
  test(`an admin makes a channel public and private again, live for others (${theme})`, async ({ page, browser }) => {
    const { adminToken, aliceToken } = getConfig();
    const channel = `vis-${theme}-${Date.now().toString(36)}`;
    await createPrivateChannel(channel);

    const aliceContext = await browser.newContext();
    try {
      const alice = await aliceContext.newPage();
      await open(alice, aliceToken, 'lounge', theme);
      const aliceItem = alice.locator(`.sf-sidebar void-list-item[data-channel="${channel}"]`).first();
      await expect(aliceItem).toHaveCount(0);

      await open(page, adminToken, channel, theme);
      const header = page.locator('.sf-main__header');
      const dialog = page.locator('.sf-visibility-dialog');
      const button = (root: typeof header, name: string) => root.locator('void-button', { hasText: new RegExp(`^\\s*${name}\\s*$`) });

      // Cancelling the warning changes nothing.
      await button(header, 'Make public').click();
      await expect(dialog.getByText(WARNING)).toBeVisible();
      if (SHOTS) await page.screenshot({ path: `${SHOTS}/${test.info().project.name}-make-public-${theme}.png` });
      await button(dialog, 'Cancel').click();
      await expect(dialog.getByText(WARNING)).toBeHidden();
      await expect(button(header, 'Make public')).toBeVisible();
      await expect(aliceItem).toHaveCount(0);

      await button(header, 'Make public').click();
      await button(dialog, 'Make public').click();
      await expect(button(header, 'Make private')).toBeVisible();
      if (SHOTS) await page.screenshot({ path: `${SHOTS}/${test.info().project.name}-now-public-${theme}.png` });

      // Alice's open session gains the channel, its history, and no control.
      await expect(aliceItem).toBeVisible();
      await aliceItem.click();
      await expect(alice.getByText(`early history of ${channel}`)).toBeVisible();
      await expect(button(alice.locator('.sf-main__header'), 'Make private')).toHaveCount(0);

      await button(header, 'Make private').click();
      await button(dialog, 'Make private').click();
      await expect(button(header, 'Make public')).toBeVisible();
      await expect(aliceItem).toHaveCount(0);
      await expect(alice.getByText(`early history of ${channel}`)).toHaveCount(0);
    } finally {
      await aliceContext.close();
    }
  });
}
