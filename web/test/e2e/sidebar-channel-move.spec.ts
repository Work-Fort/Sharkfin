// A channel moved under a parent, and a renamed parent, show up in an open
// sidebar without a reload.
import { test, expect, type Page } from '@playwright/test';
import { readFileSync } from 'fs';
import { tmpdir } from 'os';
import { join } from 'path';
import WebSocket from 'ws';

interface Config {
  daemonAddr: string;
  adminToken: string;
}

function getConfig(): Config {
  const path = process.env.SHARKFIN_E2E_CONFIG || join(tmpdir(), 'sharkfin-e2e-config.json');
  return JSON.parse(readFileSync(path, 'utf-8'));
}

async function adminSession() {
  const { daemonAddr, adminToken } = getConfig();
  const ws = new WebSocket(`ws://${daemonAddr}/ws`, { headers: { Authorization: `Bearer ${adminToken}` } });
  await new Promise<void>((resolve, reject) => {
    ws.once('open', () => resolve());
    ws.once('error', reject);
  });
  let ref = 0;
  const request = (type: string, d: object) =>
    new Promise<any>((resolve, reject) => {
      const id = `move-${++ref}`;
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

let parent = '';
// Other specs count the rows of the admin's sidebar, so archive these by any name they had.
const created: string[] = [];

test.beforeEach(async ({}, testInfo) => {
  parent = `mv${testInfo.project.name.slice(0, 2)}${Date.now().toString(36)}`;
  const admin = await adminSession();
  await admin.request('channel_create', { name: parent, public: true });
  await admin.request('channel_create', { name: 'editor', public: true, parent });
  // Created at the top level by mistake.
  await admin.request('channel_create', { name: `${parent}-writers`, public: true });
  created.push(parent, `${parent}-editor`, `${parent}-writers`);
  admin.close();
});

test.afterEach(async () => {
  const admin = await adminSession();
  for (const channel of created.splice(0).reverse()) await admin.request('channel_archive', { channel });
  admin.close();
});

// The sidebar renders in both the desktop pane and the mobile drawer; use the visible one.
const row = (page: Page, name: string) => page.locator(`[data-channel="${name}"]`).filter({ visible: true });
const children = (page: Page, name: string) =>
  page.locator(`.sf-channel-item--child[data-channel^="${name}-"]`).filter({ visible: true }).locator('.sf-channel__name');

for (const colorScheme of ['dark', 'light'] as const) {
  test(`a moved channel and a renamed parent update the open sidebar (${colorScheme})`, async ({ page }, testInfo) => {
    const { daemonAddr, adminToken } = getConfig();
    await page.emulateMedia({ colorScheme });
    await page.setExtraHTTPHeaders({ Authorization: `Bearer ${adminToken}` });
    await page.goto(`http://${daemonAddr}/ui/?channel=${parent}-writers`);
    await expect(row(page, `${parent}-writers`)).toBeVisible();
    await expect(children(page, parent)).toHaveText(['editor']);
    await page.screenshot({ path: testInfo.outputPath(`before-${colorScheme}.png`) });

    const admin = await adminSession();
    await admin.request('channel_move', { channel: `${parent}-writers`, parent });
    await expect(children(page, parent)).toHaveText(['editor', 'writers']);
    await page.screenshot({ path: testInfo.outputPath(`moved-${colorScheme}.png`) });

    const renamed = `${parent}x`;
    await admin.request('channel_rename', { channel: parent, name: renamed });
    await expect(row(page, renamed)).toBeVisible();
    await expect(children(page, renamed)).toHaveText(['editor', 'writers']);
    await expect(row(page, parent)).toHaveCount(0);

    await admin.request('channel_move', { channel: `${renamed}-writers`, parent: '' });
    await expect(children(page, renamed)).toHaveText(['editor']);
    await expect(row(page, `${renamed}-writers`)).toBeVisible();
    admin.close();
  });
}
