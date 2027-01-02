// Reading in one session clears the same user's badges in their other sessions (#sharkfin#2181).
import { test, expect, type Page } from '@playwright/test';
import { readFileSync } from 'fs';
import { tmpdir } from 'os';
import { join } from 'path';
import WebSocket from 'ws';
import { chooseFromProfileMenu } from './profile-menu';

interface Config {
  daemonAddr: string;
  adminToken: string;
  syncTokens: Record<string, { viewer: string; peer: string }>;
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
      const id = `sync-${++ref}`;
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
const HOME = `mdu-home-${run}`;
const ONE = `mdu-one-${run}`;
const TWO = `mdu-two-${run}`;
let dm = '';

/** Marks everything read for the viewer, then gives them two unread channels and an unread DM. */
async function seed(browser: string) {
  const { daemonAddr, adminToken, syncTokens } = getConfig();
  const tokens = syncTokens[browser];
  const admin = await session(daemonAddr, adminToken);
  const peer = await session(daemonAddr, tokens.peer);
  const viewer = await session(daemonAddr, tokens.viewer);
  try {
    for (const name of [HOME, ONE, TWO]) {
      await admin.request('channel_create', { name, public: true }).catch(() => {});
      await viewer.request('channel_join', { channel: name }).catch(() => {});
      await peer.request('channel_join', { channel: name }).catch(() => {});
    }
    dm = (await peer.request('dm_open', { username: `sync-viewer-${browser}` })).channel;
    for (const channel of [HOME, ONE, TWO, dm]) await viewer.request('mark_read', { channel });
    await peer.request('send_message', { channel: ONE, body: 'unread one' });
    await peer.request('send_message', { channel: ONE, body: 'unread two' });
    await peer.request('send_message', { channel: TWO, body: `hey @sync-viewer-${browser}` });
    await peer.request('send_message', { channel: dm, body: 'a direct hello' });
  } finally {
    for (const s of [admin, peer, viewer]) s.close();
  }
}

const row = (page: Page, name: string) =>
  page.locator(`void-list-item[data-channel="${name}"]:not([data-section="mentions"] *)`).filter({ visible: true });
const badge = (page: Page, name: string) => row(page, name).locator('void-badge');
// DMs sit on their own sidebar tab; from the Channels tab their unreads show on its trigger.
const dmTabBadge = (page: Page) =>
  page.locator('void-tabs-trigger[value="dms"]').filter({ visible: true }).locator('void-badge');

async function openSessions(browser: import('@playwright/test').Browser, token: string) {
  const { daemonAddr } = getConfig();
  const open = async () => {
    const context = await browser.newContext({
      viewport: { width: 1280, height: 800 },
      extraHTTPHeaders: { Authorization: `Bearer ${token}` },
    });
    const page = await context.newPage();
    await page.goto(`http://${daemonAddr}/ui/?channel=${HOME}`);
    await expect(page.locator('.sf-main__channel-name')).toContainText(HOME);
    return { context, page };
  };
  return [await open(), await open()] as const;
}

test('Mark all as read in one session clears every badge and the title count in another', async ({ browser, browserName }) => {
  const { syncTokens } = getConfig();
  await seed(browserName);
  const [a, b] = await openSessions(browser, syncTokens[browserName].viewer);
  try {
    for (const { page } of [a, b]) {
      await expect(badge(page, ONE)).toHaveText('2');
      await expect(badge(page, TWO)).toHaveText('@1');
      await expect(dmTabBadge(page)).toHaveText('1');
      await expect(page).toHaveTitle(/^\(@1\) /);
    }

    await chooseFromProfileMenu(a.page, 'Mark all as read');
    await expect(badge(a.page, ONE)).toHaveCount(0);

    // No reload, focus or visibility change in B.
    for (const name of [ONE, TWO]) {
      await expect(badge(b.page, name)).toHaveCount(0, { timeout: 2000 });
    }
    await expect(dmTabBadge(b.page)).toHaveCount(0, { timeout: 2000 });
    await expect(b.page).not.toHaveTitle(/^\(/, { timeout: 2000 });
  } finally {
    await a.context.close();
    await b.context.close();
  }
});

test('Reading one channel in one session clears only that badge in another', async ({ browser, browserName }) => {
  const { syncTokens } = getConfig();
  await seed(browserName);
  const [a, b] = await openSessions(browser, syncTokens[browserName].viewer);
  try {
    await expect(badge(b.page, ONE)).toHaveText('2');
    await expect(badge(b.page, TWO)).toHaveText('@1');
    await expect(dmTabBadge(b.page)).toHaveText('1');

    await row(a.page, ONE).click();
    await expect(a.page.locator('.sf-main__channel-name')).toContainText(ONE);
    await expect(badge(a.page, ONE)).toHaveCount(0);

    await expect(badge(b.page, ONE)).toHaveCount(0, { timeout: 2000 });
    await expect(badge(b.page, TWO)).toHaveText('@1');
    // Still badged after the debounced refetch has had time to land.
    await b.page.waitForTimeout(1000);
    await expect(badge(b.page, TWO)).toHaveText('@1');
    await expect(dmTabBadge(b.page)).toHaveText('1');
  } finally {
    await a.context.close();
    await b.context.close();
  }
});
