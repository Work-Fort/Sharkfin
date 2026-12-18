// Links to a renamed channel keep working (#sharkfin#1756): #old-name, #old-name#seq and
// /c/<old-name>/<seq> resolve to the live channel, render exactly like any channel link and
// say where they lead; a live rename updates links already on screen.
import { test, expect, type Page } from '@playwright/test';
import WebSocket from 'ws';
import { getConfig, openScopeHost } from './scope-host';

// Unique per worker: a retry restarts the worker and seeds again.
const run = Date.now().toString(36);
const OLD = `ca-old-${run}`;
const NEW = `ca-new-${run}`;
const HOME = `ca-home-${run}`;
const LIVE = `ca-live-${run}`;
const LIVE2 = `ca-live2-${run}`;
const TARGET_BODY = `the message before the rename ${run}`;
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
      const id = `ca-${++ref}`;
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

test.beforeAll(async () => {
  const { adminToken, aliceToken } = getConfig();
  const admin = await session(adminToken);
  const alice = await session(aliceToken);
  for (const name of [OLD, HOME, LIVE]) {
    await admin.request('channel_create', { name, public: true });
    await alice.request('channel_join', { channel: name });
  }
  targetSeq = (await admin.request('send_message', { channel: OLD, body: TARGET_BODY })).seq;
  await admin.request('send_message', { channel: OLD, body: `old tail ${run}` });
  await admin.request('send_message', {
    channel: HOME,
    body: `links ${run}: #${OLD} and #${OLD}#${targetSeq} next to #${HOME}, live #${LIVE}`,
  });
  // Written as #OLD above; renamed afterwards, as happens to historical messages.
  await admin.request('channel_rename', { channel: OLD, name: NEW });
  admin.close();
  alice.close();
});

const homeMsg = (page: Page) => page.locator('.sf-msg', { hasText: `links ${run}` });
const link = (page: Page, text: string) => homeMsg(page).locator('.sf-channel-ref--link', { hasText: new RegExp(`^${text}$`) });
const selected = (page: Page, channel: string) =>
  page.locator(`.sf-sidebar void-list-item[selected][data-channel="${channel}"]`).first();

async function open(page: Page, path: string) {
  const { daemonAddr, aliceToken } = getConfig();
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${aliceToken}` });
  await page.goto(`http://${daemonAddr}${path}`);
  await expect(page.locator('void-compose-input')).toBeVisible();
}

async function expectHighlighted(page: Page, seq: number) {
  const target = page.locator(`.sf-msg[data-message-seq="${seq}"]`);
  await expect(target).toHaveClass(/sf-msg--highlighted/);
  await expect(target).toContainText(TARGET_BODY);
}

test('aliases are not listed as channels in the sidebar', async ({ page }) => {
  await open(page, `/ui/?channel=${HOME}`);
  await expect(page.locator(`.sf-sidebar void-list-item[data-channel="${NEW}"]`).first()).toBeAttached();
  await expect(page.locator(`.sf-sidebar void-list-item[data-channel="${OLD}"]`)).toHaveCount(0);
});

test('#old-name opens the renamed channel, titled with its new name', async ({ page }) => {
  await open(page, `/ui/?channel=${HOME}`);
  const old = link(page, `#${OLD}`);
  await expect(old).toHaveAttribute('title', `Renamed to #${NEW}`);
  await expect(link(page, `#${HOME}`)).not.toHaveAttribute('title', /.*/);
  await old.click();
  await expect(selected(page, NEW)).toBeAttached();
  await expect(page.getByText(`old tail ${run}`)).toBeVisible();
});

test('#old-name#seq opens the renamed channel at that message', async ({ page }) => {
  await open(page, `/ui/?channel=${HOME}`);
  const ref = link(page, `#${OLD}#${targetSeq}`);
  await expect(ref).toHaveAttribute('title', `Renamed to #${NEW}`);
  await ref.click();
  await expect(selected(page, NEW)).toBeAttached();
  await expectHighlighted(page, targetSeq);
  expect(page.url()).not.toContain(OLD);
});

test('a /c/<old-name>/<seq> link opens the renamed channel at that message and names it in the URL', async ({ page }) => {
  await open(page, `/ui/?channel=${HOME}`);
  await page.evaluate((route) => {
    window.dispatchEvent(new CustomEvent('workfort:deep-link', { detail: { rawRoute: route } }));
  }, `/c/${OLD}/${targetSeq}`);
  await expect(selected(page, NEW)).toBeAttached();
  await expectHighlighted(page, targetSeq);
  await expect.poll(() => page.url()).toContain(NEW);
  expect(page.url()).not.toContain(OLD);
});

test('in Scope, ?channel=<old-name>&seq= opens the renamed channel at that message', async ({ page }) => {
  const errors = await openScopeHost(page, { channel: OLD, seq: targetSeq });
  await expect(selected(page, NEW)).toBeAttached();
  await expectHighlighted(page, targetSeq);
  expect(errors).toEqual([]);
});

test('?channel=<old-name> opens the renamed channel', async ({ page }) => {
  await open(page, `/ui/?channel=${OLD}`);
  await expect(selected(page, NEW)).toBeAttached();
  await expect(page.getByText(`old tail ${run}`)).toBeVisible();
});

test('alias links render exactly like channel links', async ({ page }) => {
  await open(page, `/ui/?channel=${HOME}`);
  const style = (text: string) =>
    link(page, text).evaluate((el) => {
      const s = getComputedStyle(el);
      return [
        s.fontFamily, s.fontSize, s.fontWeight, s.lineHeight, s.color, s.backgroundColor,
        s.paddingTop, s.paddingRight, s.paddingBottom, s.paddingLeft,
        s.borderTopWidth, s.borderTopStyle, s.borderTopColor, s.borderRadius, s.textDecorationLine, s.cursor,
      ].join('|');
    });
  const normal = await style(`#${HOME}`);
  expect(await style(`#${OLD}`)).toBe(normal);
  expect(await style(`#${OLD}#${targetSeq}`)).toBe(normal);
});

test('a live rename turns links on screen into alias links', async ({ page }) => {
  await open(page, `/ui/?channel=${HOME}`);
  const live = link(page, `#${LIVE}`);
  await expect(live).not.toHaveAttribute('title', /.*/);
  const admin = await session(getConfig().adminToken);
  await admin.request('channel_rename', { channel: LIVE, name: LIVE2 });
  admin.close();
  await expect(page.locator(`.sf-sidebar void-list-item[data-channel="${LIVE2}"]`).first()).toBeAttached();
  await expect(page.locator(`.sf-sidebar void-list-item[data-channel="${LIVE}"]`)).toHaveCount(0);
  await expect(live).toHaveAttribute('title', `Renamed to #${LIVE2}`);
  await live.click();
  await expect(selected(page, LIVE2)).toBeAttached();
});

for (const theme of ['dark', 'light'] as const) {
  test(`alias links next to a channel link in the ${theme} theme`, async ({ page, browserName }) => {
    test.skip(browserName !== 'chromium', 'screenshots once');
    await open(page, `/ui/?channel=${HOME}`);
    await page.evaluate((t) => {
      document.documentElement.dataset.theme = t;
      document.documentElement.dataset.voidTheme = 'aurora';
    }, theme);
    await page.mouse.move(0, 0);
    await page.waitForTimeout(500);
    const msg = homeMsg(page);
    await expect(msg).toBeVisible();
    await page.screenshot({ path: `/tmp/sf-channel-aliases-${theme}.png` });
    await msg.screenshot({ path: `/tmp/sf-channel-aliases-${theme}-msg.png` });
    await link(page, `#${OLD}#${targetSeq}`).hover();
    await page.waitForTimeout(1200);
    await msg.screenshot({ path: `/tmp/sf-channel-aliases-${theme}-hover.png` });
  });
}
