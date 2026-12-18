// A Latest feed message's "View in channel" (shown as "View") button opens its channel at that message (#sharkfin#1338).
import { test, expect, type Locator, type Page } from '@playwright/test';
import WebSocket from 'ws';
import { getConfig, openScopeHost } from './scope-host';

// Unique per worker: a retry restarts the worker and seeds again.
const run = Date.now().toString(36);
const HOME = `vic-home-${run}`;
const TARGET = `vic-target-${run}`;
const BODY = `jump here ${run}`;
let targetSeq: number;

async function session(token: string) {
  const ws = new WebSocket(`ws://${getConfig().daemonAddr}/ws`, { headers: { Authorization: `Bearer ${token}` } });
  await new Promise<void>((resolve, reject) => {
    ws.once('open', () => resolve());
    ws.once('error', reject);
  });
  let ref = 0;
  const request = (type: string, d: object) =>
    new Promise<any>((resolve, reject) => {
      const id = `vic-${++ref}`;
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

// Alice reads; the admin writes, so the target sits among older messages of its channel.
test.beforeAll(async () => {
  const { adminToken, aliceToken } = getConfig();
  const admin = await session(adminToken);
  const alice = await session(aliceToken);
  for (const name of [HOME, TARGET]) {
    await admin.request('channel_create', { name, public: true });
    await alice.request('channel_join', { channel: name });
  }
  for (let i = 1; i <= 30; i++) await admin.request('send_message', { channel: TARGET, body: `before ${i}` });
  targetSeq = (await admin.request('send_message', { channel: TARGET, body: BODY })).seq;
  for (let i = 1; i <= 30; i++) await admin.request('send_message', { channel: TARGET, body: `after ${i}` });
  await admin.request('send_message', { channel: HOME, body: `home ${run}` });
  admin.close();
  alice.close();
});

async function openFeed(page: Page): Promise<Locator> {
  await page.locator('void-list-item').filter({ hasText: 'Latest feed', visible: true }).click();
  await expect(page.locator('.sf-feed__header')).toBeVisible();
  const msg = page.locator('.sf-msg', { hasText: BODY });
  await msg.scrollIntoViewIfNeeded();
  await msg.hover();
  return msg;
}

async function expectJumped(page: Page, inScope = false) {
  const target = page.locator(`.sf-msg[data-message-seq="${targetSeq}"]`);
  await expect(page.locator('.sf-feed__header')).toHaveCount(0);
  if (inScope) {
    // Under Scope only ?channel= stays: a message link left there would replay on reload (#scope#924, #sharkfin#1686).
    await expect(page).toHaveURL(new RegExp(`/forts/[^/?#]+/chat\\?channel=${TARGET}$`));
  } else {
    await expect(page).toHaveURL(new RegExp(`[?&]channel=${TARGET}&seq=${targetSeq}`));
  }
  // On a narrow window the sidebar is in a closed drawer.
  await expect(page.locator('.sf-sidebar void-list-item[selected]', { hasText: TARGET }).first()).toBeAttached();
  await expect(target).toHaveClass(/sf-msg--highlighted/);
  await expect(target).toContainText(BODY);
  await expect(target).toBeInViewport();
}

test('View opens the message in its channel, highlighted', async ({ page }) => {
  const { daemonAddr, aliceToken } = getConfig();
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${aliceToken}` });
  await page.goto(`http://${daemonAddr}/ui/?channel=${HOME}`);
  await expect(page.locator('void-compose-input')).toBeVisible();

  const msg = await openFeed(page);
  const actions = msg.locator('.sf-msg__actions');
  await expect(actions.getByRole('button', { name: 'Reply options' })).toBeVisible();
  await actions.getByRole('button', { name: 'View in channel' }).click();

  await expectJumped(page);
  // A normal channel view has no such button.
  await page.locator(`.sf-msg[data-message-seq="${targetSeq}"]`).hover();
  await expect(page.getByRole('button', { name: 'View in channel' })).toHaveCount(0);
});

test('View is reachable from the keyboard', async ({ page }) => {
  const { daemonAddr, aliceToken } = getConfig();
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${aliceToken}` });
  await page.goto(`http://${daemonAddr}/ui/?channel=${HOME}`);
  await expect(page.locator('void-compose-input')).toBeVisible();

  const msg = await openFeed(page);
  const view = msg.locator('.sf-msg__actions').getByRole('button', { name: 'View in channel' });
  await view.focus();
  await page.keyboard.press('Enter');
  await expectJumped(page);
});

test('View works in the Scope mount', async ({ page }) => {
  const errors = await openScopeHost(page, { channel: HOME });
  const msg = await openFeed(page);
  await msg.locator('.sf-msg__actions').getByRole('button', { name: 'View in channel' }).click();
  await expectJumped(page, true);
  expect(errors).toEqual([]);
});

// 600 is the floating narrow bar (#71); 320 is the narrowest phone. "Wider fonts" stands in for fonts that set the
// toolbar wider than this machine's (CI's did, by a few pixels): the bar must still end inside the window.
for (const [width, widerFonts] of [[600, false], [400, false], [320, false], [320, true], [360, true]] as const) {
  test(`the action bar with View fits a ${width}px window${widerFonts ? ' with wider fonts' : ''}`, async ({ page }) => {
    await page.setViewportSize({ width, height: 700 });
    if (widerFonts) await page.addInitScript(() => {
      document.addEventListener('DOMContentLoaded', () => {
        const style = document.createElement('style');
        style.textContent = '.sf-msg__actions { letter-spacing: 0.25em; }';
        document.head.append(style);
      });
    });
    const { daemonAddr, aliceToken } = getConfig();
    await page.setExtraHTTPHeaders({ Authorization: `Bearer ${aliceToken}` });
    await page.goto(`http://${daemonAddr}/ui/?channel=${HOME}`);
    await expect(page.locator('void-compose-input')).toBeVisible();
    // A narrow window hides the sidebar behind a button.
    if (await page.locator('void-list-item').filter({ hasText: 'Latest feed', visible: true }).count() === 0) {
      await page.locator('void-hamburger[aria-label="Toggle conversations"]').click();
    }

    const msg = await openFeed(page);
    const view = msg.locator('.sf-msg__actions').getByRole('button', { name: /^View in channel$/ });
    await expect(view).toBeVisible();
    // One word at every width (Kaz, #sharkfin#1341); the full name is for screen readers.
    await expect(view).toHaveText('View');
    const bar = (await msg.locator('.sf-msg__actions').boundingBox())!;
    expect(bar.x, 'the bar starts inside the window').toBeGreaterThanOrEqual(0);
    expect(bar.x + bar.width, 'the bar ends inside the window').toBeLessThanOrEqual(width);
    await view.click();
    await expectJumped(page);
  });
}
