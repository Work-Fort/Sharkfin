// Channels created or shared by another client show up in an open session's sidebar by themselves.
import { test, expect, type Page } from '@playwright/test';
import WebSocket from 'ws';
import { getConfig } from './scope-host';

const unique = (base: string) => `${base}-${test.info().project.name}-${Date.now().toString(36)}`;
const item = (page: Page, channel: string) =>
  page.locator(`.sf-sidebar void-list-item[data-channel="${channel}"]`).first();

async function createOverREST(body: object, token = getConfig().adminToken) {
  const { daemonAddr } = getConfig();
  const res = await fetch(`http://${daemonAddr}/api/v1/channels`, {
    method: 'POST',
    headers: { Authorization: `Bearer ${token}`, 'Content-Type': 'application/json' },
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

/** Opens the app and counts the focus and visibility events, which also refresh the list. A reload loses the count. */
async function openAs(page: Page, token: string) {
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${token}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=lounge`);
  await expect(page.locator('.sf-sidebar void-list-item[data-channel="lounge"]').first()).toBeVisible();
  await page.evaluate(() => {
    const w = window as unknown as { wakeups?: number };
    w.wakeups = 0;
    const count = (e: Event) => {
      if (e.target === window || e.target === document) w.wakeups!++;
    };
    window.addEventListener('focus', count, true);
    document.addEventListener('visibilitychange', count, true);
  });
}
const wakeups = (page: Page) => page.evaluate(() => (window as unknown as { wakeups?: number }).wakeups);

test('a channel created elsewhere appears without a reload or focus', async ({ page }) => {
  await openAs(page, getConfig().aliceToken);
  await expect(page.locator('void-compose-input')).toBeVisible();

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

  expect(await wakeups(page)).toBe(0);
});

test('a private channel an agent creates shows up in the quick switcher of connected admins and super admins only', async ({ browser }) => {
  const { superAdminToken, adminToken, aliceToken, agentToken } = getConfig();
  const contexts = await Promise.all([superAdminToken, adminToken, aliceToken].map(() => browser.newContext()));
  try {
    const [overseer, admin, alice] = await Promise.all(contexts.map((c) => c.newPage()));
    await openAs(overseer!, superAdminToken);
    await openAs(admin!, adminToken);
    await openAs(alice!, aliceToken);

    const secret = unique('agent-secret');
    await createOverREST({ name: secret, public: false }, agentToken);
    // A later public channel shows that the private one's event would have arrived by now.
    const marker = unique('agent-marker');
    await createOverREST({ name: marker, public: true }, agentToken);

    const row = (page: Page, channel: string) =>
      page.locator('.sf-quick-switcher__list void-list-item').filter({ hasText: channel });
    const search = async (page: Page, channel: string) => {
      const input = page.locator('void-dialog[open] void-input input');
      if (!(await input.isVisible())) await page.keyboard.press('Control+k');
      await input.fill(channel);
    };
    for (const page of [overseer!, admin!]) {
      await search(page, secret);
      await expect(row(page, secret)).toBeVisible();
    }
    await search(alice!, marker);
    await expect(row(alice!, marker)).toBeVisible();
    await search(alice!, secret);
    await expect(row(alice!, marker)).toHaveCount(0);
    await expect(row(alice!, secret)).toHaveCount(0);
    for (const page of [overseer!, admin!, alice!]) expect(await wakeups(page)).toBe(0);
  } finally {
    await Promise.all(contexts.map((c) => c.close()));
  }
});
