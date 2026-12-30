// A top-level channel can have a display name with any characters. People see it in the
// sidebar, header, quick switcher and Latest feed; the name stays the address (#infrastructure#5953).
import { test, expect, type Page } from '@playwright/test';
import { readFileSync } from 'fs';
import { tmpdir } from 'os';
import { join } from 'path';
import WebSocket from 'ws';
import { chooseAction } from './channel-actions';

// Wide enough for the channel's actions to be buttons in its header, not one menu.
test.use({ viewport: { width: 1440, height: 720 } });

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
      const id = `display-${++ref}`;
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

let name = '';
// Other specs count the rows of the admin's sidebar, so these are archived afterwards.
const created: string[] = [];

test.beforeEach(async ({}, testInfo) => {
  name = `tangledcubed${testInfo.project.name.slice(0, 2)}${Date.now().toString(36)}`;
  const admin = await session(getConfig().adminToken);
  await admin.request('channel_create', { name, public: true, display_name: 'Tangled³' });
  await admin.request('channel_create', { name: 'editor', public: true, parent: name });
  created.push(name, `${name}-editor`);
  const alice = await session(getConfig().aliceToken);
  await alice.request('channel_join', { channel: name });
  await alice.request('send_message', { channel: name, body: `Build notes are in #${name} now` });
  admin.close();
  alice.close();
});

test.afterEach(async () => {
  const admin = await session(getConfig().adminToken);
  for (const channel of created.splice(0).reverse()) await admin.request('channel_archive', { channel });
  admin.close();
});

// The sidebar renders in both the desktop pane and the mobile drawer; use the visible one.
const row = (page: Page, channel: string) => page.locator(`[data-channel="${channel}"]`).filter({ visible: true });
const headerName = (page: Page) => page.locator('.sf-main__channel-name');

async function open(page: Page) {
  const { daemonAddr, adminToken } = getConfig();
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${adminToken}` });
  await page.goto(`http://${daemonAddr}/ui/?channel=${name}`);
  await expect(row(page, name)).toBeVisible();
}

for (const colorScheme of ['dark', 'light'] as const) {
  test(`the display name shows in the sidebar, header, switcher and feed (${colorScheme})`, async ({ page }, testInfo) => {
    await page.emulateMedia({ colorScheme });
    await open(page);

    await expect(row(page, name).locator('.sf-channel__name')).toHaveText('Tangled³');
    await expect(row(page, `${name}-editor`).locator('.sf-channel__name')).toHaveText('editor');
    await expect(headerName(page)).toHaveText('Tangled³');
    // The link in the message, and the page address, keep the name.
    await expect(page.locator('.sf-messages .sf-channel-ref').filter({ hasText: `#${name}` })).toBeVisible();
    expect(page.url()).toContain(name);
    await page.screenshot({ path: testInfo.outputPath(`channel-${colorScheme}.png`) });

    await page.keyboard.press('ControlOrMeta+k');
    const switcher = page.locator('void-dialog[open]').filter({ hasText: 'Jump to Conversation' });
    const items = switcher.locator('void-list-item');
    for (const query of ['tangled³', name]) {
      await switcher.locator('void-input input').fill(query);
      await expect(items.first().locator('.sf-picker__name')).toHaveText('Tangled³');
    }
    await page.screenshot({ path: testInfo.outputPath(`switcher-${colorScheme}.png`) });
    await items.first().click();
    await expect(headerName(page)).toHaveText('Tangled³');

    await page.goto(`http://${getConfig().daemonAddr}/ui/?view=feed`);
    const tag = page.locator('.sf-msg__channel-tag').filter({ hasText: /^#Tangled³#\d+$/ }).last();
    await expect(tag).toBeVisible();
    await page.screenshot({ path: testInfo.outputPath(`feed-${colorScheme}.png`) });
    await tag.click();
    await expect(headerName(page)).toHaveText('Tangled³');
    expect(page.url()).toContain(name);
  });
}

test('the display name is edited and cleared in the rename dialog, and keeps the address', async ({ page }, testInfo) => {
  await open(page);
  const dialog = page.locator('void-dialog[open]').filter({ hasText: 'Rename Channel' });
  const field = dialog.locator('void-field').filter({ hasText: 'Display name' }).locator('input');
  const rename = async (value: string) => {
    await chooseAction(page, 'Rename');
    await field.fill(value);
    await page.screenshot({ path: testInfo.outputPath(`rename-${value ? 'set' : 'clear'}.png`) });
    await dialog.locator('void-dialog-actions void-button').last().click();
    await expect(dialog).toHaveCount(0);
  };
  await rename('Tangled Cubed ✨');
  await expect(row(page, name).locator('.sf-channel__name')).toHaveText('Tangled Cubed ✨');
  await expect(headerName(page)).toHaveText('Tangled Cubed ✨');
  await rename('');
  await expect(row(page, name).locator('.sf-channel__name')).toHaveText(name);
  await expect(headerName(page)).toHaveText(name);
});
