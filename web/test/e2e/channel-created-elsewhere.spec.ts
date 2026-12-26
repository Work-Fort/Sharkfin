// Channels created or shared by another client show up in an open session's sidebar by themselves.
import { test, expect, type Page } from '@playwright/test';
import WebSocket from 'ws';
import { getConfig } from './scope-host';

const unique = (base: string) => `${base}-${test.info().project.name}-${Date.now().toString(36)}`;
const item = (page: Page, channel: string) =>
  page.locator(`.sf-sidebar void-list-item[data-channel="${channel}"]`).first();

async function createOverREST(body: object) {
  const { daemonAddr, adminToken } = getConfig();
  const res = await fetch(`http://${daemonAddr}/api/v1/channels`, {
    method: 'POST',
    headers: { Authorization: `Bearer ${adminToken}`, 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  });
  expect(res.ok, await res.text()).toBe(true);
}

async function invite(channel: string, username: string) {
  const { daemonAddr, adminToken } = getConfig();
  const ws = new WebSocket(`ws://${daemonAddr}/ws`, { headers: { Authorization: `Bearer ${adminToken}` } });
  try {
    await new Promise<void>((resolve, reject) => {
      ws.once('error', reject);
      ws.once('open', () => ws.send(JSON.stringify({ type: 'channel_invite', d: { channel, username }, ref: 'i' })));
      ws.on('message', (raw) => {
        const msg = JSON.parse(String(raw));
        if (msg.ref !== 'i') return;
        if (msg.ok) resolve();
        else reject(new Error(JSON.stringify(msg.d)));
      });
    });
  } finally {
    ws.close();
  }
}

test('a channel created elsewhere appears without a reload or focus', async ({ page }) => {
  const { daemonAddr, aliceToken } = getConfig();
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${aliceToken}` });
  await page.goto(`http://${daemonAddr}/ui/?channel=lounge`);
  await expect(page.locator('void-compose-input')).toBeVisible();
  await expect(item(page, 'lounge')).toBeVisible();
  // Lost on a reload. Focus and visibility events, which also refresh the list, are counted.
  await page.evaluate(() => {
    const w = window as unknown as { wakeups?: number };
    w.wakeups = 0;
    const count = (e: Event) => {
      if (e.target === window || e.target === document) w.wakeups!++;
    };
    window.addEventListener('focus', count, true);
    document.addEventListener('visibilitychange', count, true);
  });

  const open = unique('made');
  await createOverREST({ name: open, public: true });
  await expect(item(page, open)).toBeVisible();

  const secret = unique('shared');
  await createOverREST({ name: secret, public: false });
  // A later public channel shows that the private one's event would have arrived by now.
  const marker = unique('marker');
  await createOverREST({ name: marker, public: true });
  await expect(item(page, marker)).toBeVisible();
  await expect(item(page, secret)).toHaveCount(0);
  await invite(secret, 'alice');
  await expect(item(page, secret)).toBeVisible();

  expect(await page.evaluate(() => (window as unknown as { wakeups?: number }).wakeups)).toBe(0);
});
