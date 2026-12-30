// Shift+Escape marks every channel and DM read (#sharkfin#4366).
import { test, expect } from '@playwright/test';
import { readFileSync } from 'fs';
import { tmpdir } from 'os';
import { join } from 'path';
import WebSocket from 'ws';

interface Config {
  daemonAddr: string;
  adminToken: string;
  aliceToken: string;
}

function getConfig(): Config {
  const path = process.env.SHARKFIN_E2E_CONFIG || join(tmpdir(), 'sharkfin-e2e-config.json');
  return JSON.parse(readFileSync(path, 'utf-8'));
}

async function session(daemonAddr: string, token: string) {
  const ws = new WebSocket(`ws://${daemonAddr}/ws`, { headers: { Authorization: `Bearer ${token}` } });
  await new Promise<void>((resolve, reject) => {
    ws.once('open', () => resolve());
    ws.once('error', reject);
  });
  let ref = 0;
  const request = (type: string, d: object) =>
    new Promise<any>((resolve, reject) => {
      const id = `mark-all-${++ref}`;
      const onMessage = (raw: unknown) => {
        const msg = JSON.parse(String(raw));
        if (msg.ref !== id) return;
        ws.off('message', onMessage);
        if (msg.ok) resolve(msg.d);
        else reject(new Error(`${type}: ${JSON.stringify(msg.d)}`));
      };
      ws.on('message', onMessage);
      ws.send(JSON.stringify({ type, d, ref: id }));
    });
  return { request, close: () => ws.close() };
}

// Unique per worker: a retry restarts the worker and seeds again.
const run = Date.now().toString(36);
const HOME = `mar-home-${run}`;
const ONE = `mar-one-${run}`;
const TWO = `mar-two-${run}`;

// Alice is the viewer so the admin's seeded unreads, which other specs render, stay untouched.
test.beforeAll(async () => {
  const { daemonAddr, adminToken, aliceToken } = getConfig();
  const admin = await session(daemonAddr, adminToken);
  const alice = await session(daemonAddr, aliceToken);
  for (const name of [HOME, ONE, TWO]) {
    await admin.request('channel_create', { name, public: true });
    await alice.request('channel_join', { channel: name });
  }
  await admin.request('send_message', { channel: ONE, body: 'first unread' });
  await admin.request('send_message', { channel: ONE, body: 'second unread' });
  await admin.request('send_message', { channel: TWO, body: 'hey @alice' });
  admin.close();
  alice.close();
});

test('Shift+Escape clears every unread badge and the server keeps them cleared', async ({ page }) => {
  const { daemonAddr, aliceToken } = getConfig();
  const errors: string[] = [];
  page.on('pageerror', (err) => errors.push(err.message));

  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${aliceToken}` });
  await page.goto(`http://${daemonAddr}/ui/?channel=${HOME}`);

  // The sidebar renders in both the desktop pane and the mobile drawer; use the visible one.
  const row = (name: string) => page.locator(`void-list-item[data-channel="${name}"]:not([data-section="mentions"] *)`).filter({ visible: true });
  const badges = (name: string) => row(name).locator('void-badge');
  await expect(badges(ONE)).toHaveText('2');
  await expect(badges(TWO)).toHaveText('@1');

  await page.keyboard.press('Shift+Escape');
  await expect(badges(ONE)).toHaveCount(0);
  await expect(badges(TWO)).toHaveCount(0);

  // Badges clear before the mark_read calls finish; wait for the server cursors.
  const alice = await session(daemonAddr, aliceToken);
  try {
    await expect
      .poll(async () => {
        const counts: Array<{ channel: string; unread_count: number }> =
          (await alice.request('unread_counts', {})).counts ?? [];
        return counts
          .filter((c) => c.channel === ONE || c.channel === TWO)
          .reduce((n, c) => n + c.unread_count, 0);
      })
      .toBe(0);
  } finally {
    alice.close();
  }

  await page.reload();
  await expect(row(ONE)).toBeVisible();
  await expect(badges(ONE)).toHaveCount(0);
  await expect(badges(TWO)).toHaveCount(0);
  expect(errors).toEqual([]);
});

test('Latest feed keeps badges until Shift+Escape clears them', async ({ page }) => {
  const { daemonAddr, adminToken, aliceToken } = getConfig();
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${aliceToken}` });
  await page.goto(`http://${daemonAddr}/ui/?channel=${HOME}`);

  const badges = (name: string) =>
    page.locator(`void-list-item[data-channel="${name}"]:not([data-section="mentions"] *)`).filter({ visible: true }).locator('void-badge');
  await expect(page.locator('.sf-main__channel-name')).toContainText(HOME);
  await page.locator('void-list-item').filter({ hasText: 'Latest feed', visible: true }).click();
  await expect(page.locator('.sf-feed__header')).toBeVisible();

  const admin = await session(daemonAddr, adminToken);
  try {
    // HOME is the conversation remembered behind the feed.
    await admin.request('send_message', { channel: HOME, body: 'while in feed' });
    await admin.request('send_message', { channel: ONE, body: 'feed @alice' });
  } finally {
    admin.close();
  }
  await expect(badges(HOME)).toHaveText('1');
  await expect(badges(ONE)).toHaveText('@1');
  await page.keyboard.press('Escape');
  await expect(badges(HOME)).toHaveText('1');

  await page.keyboard.press('Shift+Escape');
  await expect(badges(HOME)).toHaveCount(0);
  await expect(badges(ONE)).toHaveCount(0);
  await expect(page.locator('.sf-feed__header')).toBeVisible();
});

// The sidebar header's Mark all as read button: the same action as Shift+Escape (#sharkfin#1988).
async function seedUnreads() {
  const { daemonAddr, adminToken, aliceToken } = getConfig();
  // Start from read channels so each test sees exactly these unreads, whichever ran before.
  const alice = await session(daemonAddr, aliceToken);
  try {
    for (const channel of [HOME, ONE, TWO]) await alice.request('mark_read', { channel });
  } finally {
    alice.close();
  }
  const admin = await session(daemonAddr, adminToken);
  try {
    await admin.request('send_message', { channel: ONE, body: 'button unread one' });
    await admin.request('send_message', { channel: ONE, body: 'button unread two' });
    await admin.request('send_message', { channel: TWO, body: 'button @alice' });
  } finally {
    admin.close();
  }
}

async function serverUnreads(): Promise<number> {
  const { daemonAddr, aliceToken } = getConfig();
  const alice = await session(daemonAddr, aliceToken);
  try {
    const counts: Array<{ channel: string; unread_count: number; mention_count: number }> =
      (await alice.request('unread_counts', {})).counts ?? [];
    return counts
      .filter((c) => c.channel === ONE || c.channel === TWO)
      .reduce((n, c) => n + c.unread_count + c.mention_count, 0);
  } finally {
    alice.close();
  }
}

const markButton = (page: import('@playwright/test').Page) =>
  page.locator('void-button.sf-mark-all-read').filter({ visible: true });
const tooltipText = (page: import('@playwright/test').Page) =>
  page.locator('void-tooltip-content').filter({ hasText: 'Mark all as read (Shift+Escape)', visible: true });

test('Mark all as read button shows its shortcut, clears badges and then rests caught up', async ({ page }) => {
  const { daemonAddr, aliceToken } = getConfig();
  const errors: string[] = [];
  page.on('pageerror', (err) => errors.push(err.message));
  await seedUnreads();

  await page.setViewportSize({ width: 1280, height: 800 });
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${aliceToken}` });
  await page.goto(`http://${daemonAddr}/ui/?channel=${HOME}`);

  const row = (name: string) => page.locator(`void-list-item[data-channel="${name}"]:not([data-section="mentions"] *)`).filter({ visible: true });
  const badges = (name: string) => row(name).locator('void-badge');
  await expect(badges(ONE)).toHaveText('2');
  await expect(badges(TWO)).toHaveText('@1');

  const button = markButton(page);
  await expect(button).toHaveCount(1);
  await expect(button).not.toHaveAttribute('aria-disabled', 'true');
  await expect(button).not.toHaveAttribute('title', /.*/);

  await button.hover();
  const tip = tooltipText(page);
  await expect(tip).toBeVisible();
  // Not clipped by the viewport's top or left edge.
  const box = (await tip.boundingBox())!;
  expect(box.y).toBeGreaterThanOrEqual(0);
  expect(box.x).toBeGreaterThanOrEqual(0);

  await button.click();
  await expect(badges(ONE)).toHaveCount(0);
  await expect(badges(TWO)).toHaveCount(0);
  await expect(button).toHaveAttribute('aria-disabled', 'true');
  await expect.poll(serverUnreads).toBe(0);

  await page.reload();
  await expect(row(ONE)).toBeVisible();
  await expect(badges(ONE)).toHaveCount(0);
  await expect(badges(TWO)).toHaveCount(0);
  await expect(markButton(page)).toHaveAttribute('aria-disabled', 'true');

  // Caught up, the hint still shows on hover.
  await page.mouse.move(0, 400);
  await markButton(page).hover();
  await expect(tooltipText(page)).toBeVisible();
  expect(errors).toEqual([]);
});

test('Mark all as read in the mobile drawer clears badges and keeps the drawer open', async ({ page }) => {
  const { daemonAddr, aliceToken } = getConfig();
  await seedUnreads();

  await page.setViewportSize({ width: 390, height: 844 });
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${aliceToken}` });
  await page.goto(`http://${daemonAddr}/ui/?channel=${HOME}`);
  await expect(page.locator('.sf-main__channel-name')).toContainText(HOME);

  await page.locator('void-hamburger.sf-standalone__menu-btn').click();
  const drawer = page.locator('void-drawer.sf-standalone__drawer');
  const row = (name: string) => drawer.locator(`void-list-item[data-channel="${name}"]:not([data-section="mentions"] *)`);
  await expect(row(ONE)).toBeVisible();
  await expect(row(ONE).locator('void-badge')).toHaveText('2');
  await expect(row(TWO).locator('void-badge')).toHaveText('@1');

  const button = drawer.locator('void-button.sf-mark-all-read');
  await expect(button).toBeVisible();
  await button.click();

  await expect(row(ONE).locator('void-badge')).toHaveCount(0);
  await expect(row(TWO).locator('void-badge')).toHaveCount(0);
  await expect(button).toHaveAttribute('aria-disabled', 'true');
  await expect(row(ONE)).toBeVisible();
  await expect(drawer).toHaveAttribute('open', /.*/);
  await expect.poll(serverUnreads).toBe(0);
});
