// Sub-channels are listed A-Z under their parent, whatever their unread state or
// the order they were created in (#sharkfin#1787).
import { test, expect, type Page } from '@playwright/test';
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

async function session(token: string) {
  const ws = new WebSocket(`ws://${getConfig().daemonAddr}/ws`, { headers: { Authorization: `Bearer ${token}` } });
  await new Promise<void>((resolve, reject) => {
    ws.once('open', () => resolve());
    ws.once('error', reject);
  });
  let ref = 0;
  const request = (type: string, d: object) =>
    new Promise<any>((resolve, reject) => {
      const id = `suborder-${++ref}`;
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

// Only the admin may create channels. Other specs count the rows of the admin's
// sidebar, so every channel made here is archived afterwards.
let parent = '';
const created: string[] = [];

test.beforeEach(async ({}, testInfo) => {
  parent = `sr${testInfo.project.name.slice(0, 2)}${Date.now().toString(36)}`;
  const { adminToken, aliceToken } = getConfig();
  const admin = await session(adminToken);
  const alice = await session(aliceToken);
  await admin.request('channel_create', { name: parent, public: true });
  created.push(parent);
  for (const short of ['editor', 'writersroom']) {
    await admin.request('channel_create', { name: short, public: true, parent });
    created.push(`${parent}-${short}`);
  }
  // Someone else posts in writersroom, so it is unread for the admin.
  await alice.request('channel_join', { channel: `${parent}-writersroom` });
  await alice.request('send_message', { channel: `${parent}-writersroom`, body: 'draft two is up' });
  admin.close();
  alice.close();
});

test.afterEach(async () => {
  const admin = await session(getConfig().adminToken);
  // Sub-channels first.
  for (const channel of created.splice(0).reverse()) await admin.request('channel_archive', { channel });
  admin.close();
});

// The sidebar renders in both the desktop pane and the mobile drawer; use the visible one.
const row = (page: Page, name: string) => page.locator(`[data-channel="${name}"]`).filter({ visible: true });
const childLabels = (page: Page) =>
  page.locator(`.sf-channel-item--child[data-channel^="${parent}-"]`).filter({ visible: true }).locator('.sf-channel__name');

test('a new sub-channel is listed A-Z among its siblings, also after a reload', async ({ page }) => {
  const { daemonAddr, adminToken } = getConfig();
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${adminToken}` });
  await page.goto(`http://${daemonAddr}/ui/?channel=${parent}`);
  await expect(row(page, parent)).toBeVisible();
  await expect(row(page, `${parent}-writersroom`).locator('void-badge')).toHaveText('1');

  await row(page, parent).hover();
  await row(page, parent).locator('.sf-channel__add-sub').click();
  const dialog = page.locator('void-dialog[open]').filter({ hasText: `New Sub-Channel in #${parent}` });
  await expect(dialog).toBeVisible();
  await dialog.locator('void-input input').fill('screening-room');
  await dialog.locator('void-button', { hasText: 'Create' }).click();
  created.push(`${parent}-screening-room`);
  await expect(row(page, `${parent}-screening-room`)).toBeVisible();

  const expected = ['editor', 'screening-room', 'writersroom'];
  await expect(childLabels(page)).toHaveText(expected);
  // The unread sibling keeps its badge without moving up.
  await expect(row(page, `${parent}-writersroom`).locator('void-badge')).toHaveText('1');

  await page.reload();
  await expect(row(page, `${parent}-screening-room`)).toBeVisible();
  await expect(childLabels(page)).toHaveText(expected);
});
