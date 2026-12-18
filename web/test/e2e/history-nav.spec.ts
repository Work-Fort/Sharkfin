// Browser Back/Forward across channels, message links and the Latest feed (#sharkfin#1684), standalone
// and in the Scope mount (#sharkfin#1686).
import { test, expect, type Page } from '@playwright/test';
import WebSocket from 'ws';
import { getConfig, openScopeHost } from './scope-host';

// Unique per worker: a retry restarts the worker and seeds again.
const run = Date.now().toString(36);
const HOME = `hn-home-${run}`;
const AWAY = `hn-away-${run}`;
const LONG = `hn-long-${run}`;
const TARGET_BODY = `the linked message ${run}`;
const TAIL_BODY = `the newest message ${run}`;
let awaySeq: number;
let longSeq: number;

async function session(token: string) {
  const ws = new WebSocket(`ws://${getConfig().daemonAddr}/ws`, { headers: { Authorization: `Bearer ${token}` } });
  await new Promise<void>((resolve, reject) => {
    ws.once('open', () => resolve());
    ws.once('error', reject);
  });
  let ref = 0;
  const request = (type: string, d: object) =>
    new Promise<any>((resolve, reject) => {
      const id = `hn-${++ref}`;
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

// Alice reads; the admin writes. LONG holds an older message with a full page after it, so a
// jump there leaves the live tail; its newest message links back to that older one.
test.beforeAll(async () => {
  const { adminToken, aliceToken } = getConfig();
  const admin = await session(adminToken);
  const alice = await session(aliceToken);
  for (const name of [HOME, AWAY, LONG]) {
    await admin.request('channel_create', { name, public: true });
    await alice.request('channel_join', { channel: name });
  }
  awaySeq = (await admin.request('send_message', { channel: AWAY, body: TARGET_BODY })).seq;
  await admin.request('send_message', { channel: AWAY, body: `away tail ${run}` });
  for (let i = 1; i <= 30; i++) await admin.request('send_message', { channel: LONG, body: `before ${i}` });
  longSeq = (await admin.request('send_message', { channel: LONG, body: TARGET_BODY })).seq;
  for (let i = 1; i <= 60; i++) await admin.request('send_message', { channel: LONG, body: `after ${i}` });
  await admin.request('send_message', { channel: LONG, body: `${TAIL_BODY} see #${LONG}#${longSeq}` });
  await admin.request('send_message', { channel: HOME, body: `home ${run} see #${AWAY}#${awaySeq}` });
  admin.close();
  alice.close();
});

const link = (page: Page, text: string) => page.locator('.sf-channel-ref--link', { hasText: text }).first();
const selected = (page: Page, channel: string) =>
  page.locator(`.sf-sidebar void-list-item[selected][data-channel="${channel}"]`).first();

async function expectHighlighted(page: Page, seq: number) {
  const target = page.locator(`.sf-msg[data-message-seq="${seq}"]`);
  await expect(target).toHaveClass(/sf-msg--highlighted/);
  await expect(target).toContainText(TARGET_BODY);
  await expect(target).toBeInViewport();
}

async function openStandalone(page: Page, channel: string) {
  const { daemonAddr, aliceToken } = getConfig();
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${aliceToken}` });
  await page.goto(`http://${daemonAddr}/ui/?channel=${channel}`);
  await expect(page.locator('void-compose-input')).toBeVisible();
  await expect(selected(page, channel)).toBeAttached();
}

test.describe('standalone', () => {
  test('Back after a #channel#seq link returns to the first channel, Forward to the message', async ({ page }) => {
    await openStandalone(page, HOME);
    await link(page, `#${AWAY}#${awaySeq}`).click();
    await expectHighlighted(page, awaySeq);
    await expect(page).toHaveURL(new RegExp(`[?&]channel=${AWAY}&seq=${awaySeq}$`));

    await page.goBack();
    await expect(page).toHaveURL(new RegExp(`[?&]channel=${HOME}$`));
    await expect(selected(page, HOME)).toBeAttached();
    await expect(page.locator('.sf-msg', { hasText: `home ${run}` })).toBeVisible();

    await page.goForward();
    await expect(page).toHaveURL(new RegExp(`[?&]channel=${AWAY}&seq=${awaySeq}$`));
    await expect(selected(page, AWAY)).toBeAttached();
    await expectHighlighted(page, awaySeq);
  });

  test('Back from a jump within the channel returns to the live tail', async ({ page }) => {
    await openStandalone(page, LONG);
    const tail = page.locator('.sf-msg', { hasText: TAIL_BODY });
    await expect(tail).toBeInViewport();
    await link(page, `#${LONG}#${longSeq}`).click();
    await expectHighlighted(page, longSeq);
    await expect(tail).toHaveCount(0);

    await page.goBack();
    await expect(page).toHaveURL(new RegExp(`[?&]channel=${LONG}$`));
    await expect(tail).toBeInViewport();
    await expect(page.locator('.sf-msg--highlighted')).toHaveCount(0);

    await page.goForward();
    await expectHighlighted(page, longSeq);
  });

  test('Back from a message opened from the Latest feed returns to the feed', async ({ page }) => {
    await openStandalone(page, AWAY);
    await page.locator('void-list-item').filter({ hasText: 'Latest feed', visible: true }).click();
    await expect(page.locator('.sf-feed__header')).toBeVisible();
    await expect(page).toHaveURL(/[?&]view=feed$/);
    const ref = page.locator('.sf-msg', { hasText: `home ${run}` }).locator('.sf-channel-ref--link', { hasText: `#${AWAY}#${awaySeq}` });
    await ref.scrollIntoViewIfNeeded();
    await ref.click();
    await expect(page.locator('.sf-feed__header')).toHaveCount(0);
    await expectHighlighted(page, awaySeq);

    await page.goBack();
    await expect(page.locator('.sf-feed__header')).toBeVisible();
    await expect(page).toHaveURL(/[?&]view=feed$/);

    await page.goBack();
    await expect(page.locator('.sf-feed__header')).toHaveCount(0);
    await expect(selected(page, AWAY)).toBeAttached();
  });
});

test.describe('Scope mount', () => {
  test("keeps Scope's history state and only ?channel= in the URL, and Back/Forward restore the message", async ({ page }) => {
    const errors = await openScopeHost(page, { channel: HOME });
    await expect(page).toHaveURL(new RegExp(`/forts/home/chat\\?channel=${HOME}$`));
    // Scope's router keeps its own state on the entry.
    await page.evaluate(() => window.history.replaceState({ ...window.history.state, scopeKey: 'k1' }, ''));

    await link(page, `#${AWAY}#${awaySeq}`).click();
    await expectHighlighted(page, awaySeq);
    await expect(page).toHaveURL(new RegExp(`/forts/home/chat\\?channel=${AWAY}$`));
    expect(await page.evaluate(() => window.history.state)).toMatchObject({
      scopeKey: 'k1',
      __sharkfinNav: { view: 'channel', channel: AWAY, seq: awaySeq },
    });

    await page.goBack();
    await expect(page).toHaveURL(new RegExp(`/forts/home/chat\\?channel=${HOME}$`));
    await expect(selected(page, HOME)).toBeAttached();
    await page.goForward();
    await expect(selected(page, AWAY)).toBeAttached();
    await expectHighlighted(page, awaySeq);
    await expect(page).toHaveURL(new RegExp(`/forts/home/chat\\?channel=${AWAY}$`));
    expect(errors).toEqual([]);
  });

  test('ignores Back/Forward outside /forts/<fort>/chat and after unmount', async ({ page }) => {
    const errors = await openScopeHost(page, { channel: HOME });
    await page.locator(`#sidebar void-list-item[data-channel="${AWAY}"]`).click();
    await expect(page).toHaveURL(new RegExp(`/forts/home/chat\\?channel=${AWAY}$`));

    // Scope moves to another service and on; Back lands outside the chat mount.
    await page.evaluate(() => {
      window.history.pushState({}, '', '/forts/home/files');
      window.history.pushState({}, '', '/forts/home/files/2');
    });
    await page.goBack();
    await expect(page).toHaveURL(/\/forts\/home\/files$/);
    await page.waitForTimeout(300);
    await expect(selected(page, AWAY)).toBeAttached();

    // Chat unmounts (the sidebar stays): Back between chat entries no longer moves it.
    await page.goBack();
    await expect(page).toHaveURL(new RegExp(`/forts/home/chat\\?channel=${AWAY}$`));
    await page.evaluate(() => {
      const w = window as unknown as { __sharkfinRemote: { unmount(el: HTMLElement): void } };
      w.__sharkfinRemote.unmount(document.getElementById('chat')!);
    });
    await page.goBack();
    await expect(page).toHaveURL(new RegExp(`/forts/home/chat\\?channel=${HOME}$`));
    await page.waitForTimeout(300);
    await expect(selected(page, AWAY)).toBeAttached();
    expect(errors).toEqual([]);
  });
});
