// Sidebar names only get a tooltip while they are cut off (#sharkfin#1045).
import { test, expect, type Locator, type Page } from '@playwright/test';
import { readFileSync } from 'fs';
import { tmpdir } from 'os';
import { join } from 'path';
import WebSocket from 'ws';

interface Config {
  daemonAddr: string;
  adminToken: string;
  aliceToken: string;
  uploaderTokens: { chromium: string };
}

function getConfig(): Config {
  const path = process.env.SHARKFIN_E2E_CONFIG || join(tmpdir(), 'sharkfin-e2e-config.json');
  return JSON.parse(readFileSync(path, 'utf-8'));
}

async function session(token: string) {
  const ws = new WebSocket(`ws://${getConfig().daemonAddr}/ws`, { headers: { Authorization: `Bearer ${token}` } });
  await new Promise<void>((resolve, reject) => {
    ws.once('open', () => resolve());
    ws.once('error', reject);
  });
  let ref = 0;
  const request = (type: string, d: object) =>
    new Promise<any>((resolve, reject) => {
      const id = `tooltip-${++ref}`;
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
const SHORT = `t${run}`;
const SUB = `${SHORT}-debug`;
const LONG = `${SHORT}-writersroom`;
const PEER = 'uploader-chromium';

// Alice is the viewer so the admin's DM list, which other specs count, stays untouched.
test.beforeAll(async () => {
  const { adminToken, aliceToken, uploaderTokens } = getConfig();
  const admin = await session(adminToken);
  const peer = await session(uploaderTokens.chromium); // the first connection registers the user
  const alice = await session(aliceToken);
  await admin.request('channel_create', { name: SHORT, public: true });
  await admin.request('channel_create', { name: 'debug', public: true, parent: SHORT });
  await admin.request('channel_create', { name: LONG, public: true });
  for (const channel of [SHORT, SUB, LONG]) await alice.request('channel_join', { channel });
  await alice.request('dm_open', { username: PEER });
  for (const s of [admin, peer, alice]) s.close();
});

async function open(page: Page) {
  const { daemonAddr, aliceToken } = getConfig();
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${aliceToken}` });
  await page.goto(`http://${daemonAddr}/ui/?channel=${SHORT}`);
  await expect(row(page, SHORT)).toBeVisible();
}

// The sidebar renders in both the desktop pane and the mobile drawer; use the visible one.
const row = (page: Page, name: string) => page.locator(`[data-channel="${name}"]`).filter({ visible: true });

async function resizeSidebar(page: Page, width: number) {
  const handle = page.getByRole('separator', { name: 'Resize sidebar' });
  const box = (await handle.boundingBox())!;
  const x = box.x + box.width / 2;
  const now = Number(await handle.getAttribute('aria-valuenow'));
  await page.mouse.move(x, 300);
  await page.mouse.down();
  await page.mouse.move(x + width - now, 300, { steps: 4 });
  await page.mouse.up();
  await expect(handle).toHaveAttribute('aria-valuenow', String(width));
}

/** The tooltips shown for the row and its name while the pointer is on the name. */
async function tooltips(target: Locator): Promise<string[]> {
  const name = target.locator('.sf-channel__name, .sf-dm__name');
  await name.hover();
  return name.evaluate((el) =>
    [el, el.closest('void-list-item')!].flatMap((e) => e.getAttribute('title') ?? []),
  );
}

test('a channel name has a tooltip only while it is cut off', async ({ page }) => {
  await open(page);
  await resizeSidebar(page, 420);
  for (const name of [SHORT, SUB, LONG]) expect(await tooltips(row(page, name)), name).toEqual([]);

  await resizeSidebar(page, 180);
  expect(await tooltips(row(page, LONG))).toEqual([`#${LONG}`]);
  expect(await tooltips(row(page, SUB))).toEqual([]);

  await resizeSidebar(page, 420);
  expect(await tooltips(row(page, LONG))).toEqual([]);
});

test('a starred channel follows the same rule and buttons keep their tooltips', async ({ page }) => {
  await open(page);
  const star = row(page, LONG).locator('.sf-channel__star');
  await row(page, LONG).hover();
  await star.click();
  await expect(star).toHaveClass(/sf-star--on/);
  await expect(star).toHaveAttribute('title', /.+/);

  await resizeSidebar(page, 420);
  expect(await tooltips(row(page, LONG))).toEqual([]);
  await resizeSidebar(page, 180);
  expect(await tooltips(row(page, LONG))).toEqual([`#${LONG}`]);
});

test('a DM name has a tooltip only while it is cut off', async ({ page }) => {
  await open(page);
  await page.getByRole('tab', { name: 'DMs' }).filter({ visible: true }).click();
  const dm = page.locator('.sf-dm-item').filter({ hasText: PEER, visible: true });
  await resizeSidebar(page, 420);
  expect(await tooltips(dm)).toEqual([]);
  await resizeSidebar(page, 180);
  expect(await tooltips(dm)).toEqual([PEER]);
});

test('screen readers get the full name of a sub-channel', async ({ page }) => {
  await open(page);
  await expect(row(page, SUB).locator('.sf-channel__name')).toHaveText('debug');
  await expect(page.getByRole('listitem', { name: `#${SUB}`, exact: true })).toBeVisible();
});
