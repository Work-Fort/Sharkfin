// A channel or DM list taller than the window scrolls inside the sidebar, below the search and the tabs.
import { test, expect, type Locator, type Page } from '@playwright/test';
import { mkdirSync } from 'fs';
import { join } from 'path';
import type { Channel, DM } from '@workfort/sharkfin-client';
import { getConfig, openScopeHost } from './scope-host';

const COUNT = 200;
const pad = (i: number) => String(i).padStart(3, '0');
const channelName = (i: number) => `scroll-${pad(i)}`;
const peerName = (i: number) => `scroll-peer-${pad(i)}`;
const LAST = channelName(COUNT);
/** Set to a directory to save pictures of the long lists, top and bottom, in both color schemes. */
const SHOTS = process.env.SIDEBAR_SHOTS;

const CHANNELS: Channel[] = Array.from({ length: COUNT }, (_, i) => ({
  id: 900_000 + i,
  name: channelName(i + 1),
  public: true,
  member: true,
})) as unknown as Channel[];
const DMS: DM[] = Array.from({ length: COUNT }, (_, i) => ({
  channel: `scroll-dm-${pad(i + 1)}`,
  participants: ['alice', peerName(i + 1)],
}));

interface Frame {
  type?: string;
  d?: any;
  ref?: string;
  ok?: boolean;
}

/**
 * Adds the long lists to what the daemon answers, so 400 rows do not stay behind for the other specs, and
 * answers for those conversations itself.
 */
async function addLongLists(page: Page, unread?: string) {
  await page.routeWebSocket(/\/ws(\?|$)/, (ws) => {
    const server = ws.connectToServer();
    const asked = new Map<string, string>();
    ws.onMessage((raw) => {
      const msg = JSON.parse(String(raw)) as Frame;
      if (msg.ref && msg.type) asked.set(msg.ref, msg.type);
      if (String(msg.d?.channel ?? '').startsWith('scroll-')) {
        const d = msg.type === 'history' ? { messages: [] } : {};
        ws.send(JSON.stringify({ ref: msg.ref, ok: true, type: msg.type, d }));
        return;
      }
      server.send(raw);
    });
    server.onMessage((raw) => {
      const msg = JSON.parse(String(raw)) as Frame;
      const type = msg.ref ? asked.get(msg.ref) : undefined;
      if (msg.ok && type === 'channel_list') msg.d.channels = [...(msg.d.channels ?? []), ...CHANNELS];
      if (msg.ok && type === 'dm_list') msg.d.dms = [...(msg.d.dms ?? []), ...DMS];
      if (msg.ok && type === 'unread_counts' && unread) {
        msg.d.counts = [...(msg.d.counts ?? []), { channel: unread, type: 'channel', unread_count: 3, mention_count: 1 }];
      }
      ws.send(JSON.stringify(msg));
    });
  });
}

const shown = (scope: Page | Locator, selector: string) => scope.locator(selector).filter({ visible: true });
const row = (scope: Page | Locator, name: string) => shown(scope, `[data-channel="${name}"]`);
const dmRow = (scope: Page | Locator, name: string) => shown(scope, '.sf-dm-item').filter({ hasText: name });
const sidebarOf = (page: Page) => shown(page, '.sf-standalone__sidebar .sf-sidebar');

async function openStandalone(page: Page, query = '?channel=lounge') {
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${getConfig().aliceToken}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/${query}`);
  await expect(page.locator(`.sf-standalone__sidebar [data-channel="${LAST}"]`)).toBeAttached();
}

/** Elements around the rows that have something to scroll and do so for the user. */
const scrollers = (anyRow: Locator) =>
  anyRow.evaluate((el) => {
    const found: string[] = [];
    // Through slots and shadow roots too.
    for (let n: Node | null = el; n; n = (n as Element).assignedSlot ?? n.parentNode ?? (n as ShadowRoot).host ?? null) {
      if (!(n instanceof Element)) continue;
      if (/auto|scroll/.test(getComputedStyle(n).overflowY) && n.scrollHeight > n.clientHeight) found.push(n.localName);
    }
    return found;
  });

/** Turns the wheel over the list until it stops moving, or the row is on screen. */
async function wheelTo(page: Page, over: Locator, target: Locator) {
  const box = (await over.boundingBox())!;
  await page.mouse.move(box.x + box.width / 2, page.viewportSize()!.height - 60);
  await expect(async () => {
    await page.mouse.wheel(0, 2000);
    await expect(target).toBeInViewport({ ratio: 0.95, timeout: 200 });
  }).toPass({ timeout: 10_000 });
}

/** Where the parts above the list are. */
const headBoxes = async (sidebar: Locator) =>
  Promise.all(
    ['void-input', '.sf-mark-all-read', '.sf-sidebar__feed', 'void-tabs-list'].map((s) => shown(sidebar, s).boundingBox()),
  );

async function shoot(page: Page, file: string) {
  if (!SHOTS) return;
  mkdirSync(SHOTS, { recursive: true });
  for (const theme of ['dark', 'light']) {
    await page.evaluate((t) => (document.documentElement.dataset.theme = t), theme);
    // Past the color transitions.
    await page.waitForTimeout(500);
    await page.screenshot({ path: join(SHOTS, `${test.info().project.name}-${file}-${theme}.png`) });
  }
}

test('the wheel reaches the last of 200 channels, below the search and the tabs', async ({ page }) => {
  await addLongLists(page);
  await openStandalone(page);
  const sidebar = sidebarOf(page);
  const head = await headBoxes(sidebar);
  await shoot(page, 'channels-top');
  await wheelTo(page, sidebar, row(sidebar, LAST));
  await shoot(page, 'channels-bottom');
  expect(await headBoxes(sidebar), 'the parts above the list stay in place').toEqual(head);
  expect(await scrollers(row(sidebar, LAST)), 'one scrollbar').toEqual(['void-tabs-content']);
  await row(sidebar, LAST).click();
  await expect(row(sidebar, LAST)).toHaveAttribute('aria-current', 'page');
});

test('the wheel reaches the last of 200 DMs', async ({ page }) => {
  await addLongLists(page);
  await openStandalone(page);
  const sidebar = sidebarOf(page);
  await sidebar.getByRole('tab', { name: 'DMs' }).click();
  const last = dmRow(sidebar, peerName(COUNT));
  const head = await headBoxes(sidebar);
  await shoot(page, 'dms-top');
  await wheelTo(page, sidebar, last);
  await shoot(page, 'dms-bottom');
  expect(await headBoxes(sidebar), 'the parts above the list stay in place').toEqual(head);
  await last.click();
  await expect(last).toHaveAttribute('aria-current', 'page');
});

test('the keyboard scrolls the list', async ({ page }) => {
  await addLongLists(page);
  await openStandalone(page);
  const sidebar = sidebarOf(page);
  await sidebar.getByRole('tabpanel').focus();
  await page.keyboard.press('End');
  await expect(row(sidebar, LAST)).toBeInViewport({ ratio: 0.95 });
  await page.keyboard.press('Home');
  await expect(row(sidebar, 'lounge')).toBeInViewport({ ratio: 0.95 });
});

test.describe('on a touch screen', () => {
  test.use({ hasTouch: true });

  test('a finger scrolls the list', async ({ page, browserName }) => {
    test.skip(browserName !== 'chromium', 'only Chromium can be sent a touch drag');
    await addLongLists(page);
    await openStandalone(page);
    const sidebar = sidebarOf(page);
    const cdp = await page.context().newCDPSession(page);
    const touch = (type: 'touchStart' | 'touchMove' | 'touchEnd', y?: number) =>
      cdp.send('Input.dispatchTouchEvent', { type, touchPoints: y === undefined ? [] : [{ x: 100, y }] });
    await expect(async () => {
      await touch('touchStart', 680);
      for (let y = 640; y >= 240; y -= 40) await touch('touchMove', y);
      await touch('touchEnd');
      await expect(row(sidebar, LAST)).toBeInViewport({ ratio: 0.95, timeout: 100 });
    }).toPass({ timeout: 20_000 });
  });
});

test('a channel opened by link, quick switcher or keyboard is scrolled into view', async ({ page }) => {
  await addLongLists(page);
  await openStandalone(page, `?channel=${channelName(150)}`);
  const sidebar = sidebarOf(page);
  await expect(row(sidebar, channelName(150))).toHaveAttribute('aria-current', 'page');
  await expect(row(sidebar, channelName(150)), 'by link').toBeInViewport({ ratio: 0.95 });

  await page.keyboard.press('Control+k');
  await page.locator('void-dialog[open] input').first().fill(channelName(20));
  await page.keyboard.press('Enter');
  await expect(row(sidebar, channelName(20))).toHaveAttribute('aria-current', 'page');
  await expect(row(sidebar, channelName(20)), 'by quick switcher').toBeInViewport({ ratio: 0.95 });

  for (let i = 0; i < 40; i++) await page.keyboard.press('Alt+ArrowDown');
  await expect(row(sidebar, channelName(60))).toHaveAttribute('aria-current', 'page');
  await expect(row(sidebar, channelName(60)), 'by keyboard').toBeInViewport({ ratio: 0.95 });
});

test('a DM opened by link is scrolled into view', async ({ page }) => {
  await addLongLists(page);
  await openStandalone(page, `?channel=scroll-dm-${pad(150)}`);
  const dm = dmRow(sidebarOf(page), peerName(150));
  await expect(dm).toHaveAttribute('aria-current', 'page');
  await expect(dm).toBeInViewport({ ratio: 0.95 });
});

test('an unread channel opened by link is in view once it is read and back in its place', async ({ page }) => {
  await addLongLists(page, channelName(150));
  await openStandalone(page, `?channel=${channelName(150)}`);
  const sidebar = sidebarOf(page);
  await expect(row(sidebar, channelName(150)).locator('void-badge')).toHaveCount(0);
  await expect(row(sidebar, channelName(150))).toBeInViewport({ ratio: 0.95 });
});

test('clicking an unread channel leaves the list where it is', async ({ page }) => {
  await addLongLists(page, channelName(150));
  await openStandalone(page);
  const sidebar = sidebarOf(page);
  await expect(row(sidebar, channelName(150)).locator('void-badge').first()).toBeVisible();
  await row(sidebar, channelName(150)).click();
  await expect(row(sidebar, channelName(150))).toHaveAttribute('aria-current', 'page');
  await expect(row(sidebar, channelName(150)).locator('void-badge')).toHaveCount(0);
  await page.evaluate(() => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r))));
  await expect(row(sidebar, 'lounge')).toBeInViewport({ ratio: 0.95 });
});

test('in Scope the list keeps the one scrollbar of its host', async ({ page }) => {
  await addLongLists(page);
  await openScopeHost(page, { channel: channelName(150) });
  const sidebar = shown(page, '#sidebar .sf-sidebar');
  await expect(row(sidebar, channelName(150))).toBeInViewport({ ratio: 0.95 });
  await wheelTo(page, sidebar, row(sidebar, LAST));
  expect(await scrollers(row(sidebar, LAST))).toEqual(['aside']);
});

test('the phone drawer keeps its one scrollbar', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await addLongLists(page);
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${getConfig().aliceToken}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=lounge`);
  await page.locator('.sf-standalone__menu-btn').click();
  const sidebar = shown(page, 'void-drawer .sf-sidebar');
  await wheelTo(page, sidebar, row(sidebar, LAST));
  expect(await scrollers(row(sidebar, LAST))).toEqual(['void-drawer-body']);
});
