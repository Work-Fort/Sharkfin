// A channel or DM list taller than the window scrolls inside the sidebar, below the search and the tabs.
import { test, expect, type Locator, type Page } from '@playwright/test';
import { mkdirSync } from 'fs';
import { join } from 'path';
import type { Channel, DM } from '@workfort/sharkfin-client';
import { installColorHelpers } from './color';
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
/**
 * Channels sorted before and after those, half of the first ones with mentions. The other specs leave such channels on the
 * shared daemon, so a run of this spec alone has them too: no test here may count on what is first or last.
 */
const crowdName = (i: number) => `${i < 40 ? 'aa' : 'zz'}-crowd-${pad(i)}`;
const CROWD: Channel[] = Array.from({ length: 80 }, (_, i) => ({
  id: 800_000 + i,
  name: crowdName(i),
  public: true,
  member: true,
})) as unknown as Channel[];
const CROWD_UNREADS = Array.from({ length: 20 }, (_, i) => crowdName(i));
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
async function addLongLists(page: Page, unread?: string, starred?: string) {
  await page.routeWebSocket(/\/ws(\?|$)/, (ws) => {
    const server = ws.connectToServer();
    const asked = new Map<string, string>();
    ws.onMessage((raw) => {
      const msg = JSON.parse(String(raw)) as Frame;
      if (msg.ref && msg.type) asked.set(msg.ref, msg.type);
      if (/^(scroll|aa-crowd|zz-crowd)-/.test(String(msg.d?.channel ?? ''))) {
        const d = msg.type === 'history' ? { messages: [] } : {};
        ws.send(JSON.stringify({ ref: msg.ref, ok: true, type: msg.type, d }));
        return;
      }
      server.send(raw);
    });
    server.onMessage((raw) => {
      const msg = JSON.parse(String(raw)) as Frame;
      const type = msg.ref ? asked.get(msg.ref) : undefined;
      if (msg.ok && type === 'channel_list') msg.d.channels = [...(msg.d.channels ?? []), ...CROWD, ...CHANNELS.map((c) => (c.name === starred ? { ...c, starred: true } : c))];
      if (msg.ok && type === 'dm_list') msg.d.dms = [...(msg.d.dms ?? []), ...DMS];
      if (msg.ok && type === 'unread_counts') {
        const counts = [...CROWD_UNREADS, ...(unread ? [unread] : [])].map((channel) => ({
          channel,
          type: 'channel',
          unread_count: 3,
          mention_count: 1,
        }));
        msg.d.counts = [...(msg.d.counts ?? []), ...counts];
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
  await expect(page.locator(`.sf-standalone__sidebar [data-channel="${LAST}"]`)).toBeAttached({ timeout: 15_000 }); // hundreds of rows, on a busy machine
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

/** The box that scrolls the row: how far it is scrolled, and how far the row is outside it. */
const scrollState = (anyRow: Locator) =>
  anyRow.evaluate((el) => {
    let n: Node | null = el;
    while (n && !(n instanceof Element && /auto|scroll/.test(getComputedStyle(n).overflowY) && n.scrollHeight > n.clientHeight)) {
      n = (n as Element).assignedSlot ?? n.parentNode ?? (n as ShadowRoot).host ?? null;
    }
    if (!n) return { top: 0, off: 0 };
    const box = n as Element;
    const [view, at] = [box.getBoundingClientRect(), el.getBoundingClientRect()];
    const [above, below] = [at.top - view.top, at.bottom - view.bottom];
    const off = above < 0 ? Math.floor(above) : below > 0 ? Math.ceil(below) : 0;
    return { top: box.scrollTop, off };
  });

/** Waits until the list stands still, and returns how far it is scrolled. */
async function settled(anyRow: Locator) {
  let last = '';
  await expect(async () => {
    const before = last;
    last = JSON.stringify(await scrollState(anyRow));
    expect(last).toBe(before);
  }).toPass({ intervals: [150], timeout: 10_000 });
  return scrollState(anyRow);
}

/** Where each channel row of the standalone sidebar is. A channel with mentions has two, so the keys name the section. */
const rowBoxes = (sidebar: Locator) =>
  shown(sidebar, 'void-tabs-content').evaluate((list) => {
    const view = list.getBoundingClientRect();
    return [...list.querySelectorAll<HTMLElement>('[data-channel]')].map((el) => {
      const { top, bottom } = el.getBoundingClientRect();
      const section = el.closest('[data-section="mentions"]') ? 'mentions' : 'permanent';
      return { key: `${section} ${el.dataset.channel}`, top, inView: top >= view.top && bottom <= view.bottom };
    });
  });
const rowsInView = async (sidebar: Locator) => (await rowBoxes(sidebar)).filter((r) => r.inView);
const rowTops = async (sidebar: Locator): Promise<Record<string, number>> =>
  Object.fromEntries((await rowBoxes(sidebar)).map((r) => [r.key, r.top]));

/** Where the list ends on screen: above the Stats item, which does not scroll it. */
async function listBottom(page: Page, sidebar: Locator) {
  const list = (await shown(sidebar, 'void-tabs-content').boundingBox())!;
  return Math.min(list.y + list.height, page.viewportSize()!.height);
}

/** Turns the wheel over the list, by what is still missing, until the row is on screen. */
async function wheelTo(page: Page, over: Locator, target: Locator) {
  await expect(async () => {
    // Each time: the phone drawer may still be sliding in, and a mouse left where it was then is off the screen.
    const box = (await over.boundingBox())!;
    await page.mouse.move(box.x + box.width / 2, (await listBottom(page, over)) - 60);
    await page.mouse.wheel(0, (await settled(target)).off);
    await expect(target).toBeInViewport({ ratio: 0.95, timeout: 500 });
  }).toPass({ timeout: 15_000 });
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
  const rows = shown(sidebar, '.sf-channel-item');
  await expect(rows.last(), 'the last row').toBeInViewport({ ratio: 0.95 });
  await expect(rows.first()).not.toBeInViewport();
  await page.keyboard.press('Home');
  await expect(rows.first(), 'the first row').toBeInViewport({ ratio: 0.95 });
  await expect(rows.last()).not.toBeInViewport();
});

test.describe('on a touch screen', () => {
  test.use({ hasTouch: true });

  for (const [where, viewport] of [['laptop', { width: 1440, height: 900 }], ['phone', { width: 390, height: 844 }]] as const) {
    test(`on a ${where} a row has an arrow and a menu a finger can hit, and the names line up`, async ({ page }) => {
      await page.setViewportSize(viewport);
      const starred = channelName(3);
      await addLongLists(page, undefined, starred);
      await openStandalone(page);
      let sidebar = sidebarOf(page);
      if (where === 'phone') {
        await page.locator('.sf-standalone__menu-btn').tap();
        sidebar = shown(page, 'void-drawer .sf-sidebar');
      }
      const parent = sidebar.locator('[data-section="channels"] [data-channel="lounge"]');
      const plain = sidebar.locator('[data-section="channels"] [data-channel="general"]');
      await parent.scrollIntoViewIfNeeded();
      // Past the slide of the drawer.
      await settled(parent);
      const box = async (of: Locator) => (await of.boundingBox())!;
      const [item, arrow, menu] = [
        await box(parent),
        await box(parent.locator('.sf-channel__chevron')),
        await box(parent.locator('.sf-channel__menu void-button')),
      ];
      for (const [name, part] of Object.entries({ arrow, menu })) {
        expect(part.width, `${name} width`).toBeGreaterThanOrEqual(43.5);
        expect(part.height, `${name} height`).toBeGreaterThanOrEqual(item.height - 3);
        expect(part.x, `${name} inside the row`).toBeGreaterThanOrEqual(item.x - 0.5);
        expect(part.x + part.width, `${name} inside the row`).toBeLessThanOrEqual(item.x + item.width + 0.5);
      }
      await expect(sidebar.locator('.sf-channel__star, .sf-channel__add-sub')).toHaveCount(0);
      const nameX = async (of: Locator) => (await box(of.locator('.sf-channel__name'))).x;
      const starredRow = sidebar.locator(`[data-section="starred"] [data-channel="${starred}"]`);
      for (const other of [plain, starredRow]) expect(Math.abs((await nameX(parent)) - (await nameX(other)))).toBeLessThanOrEqual(1);

      // A count has room in its pill, and the names in both lists are one size.
      const counts = await shown(sidebar, '[data-channel] > void-badge').evaluateAll((all) =>
        all.map((el) => el.getBoundingClientRect().height - parseFloat(getComputedStyle(el).fontSize)));
      expect(counts.length).toBeGreaterThan(0);
      for (const room of counts) expect(room).toBeGreaterThanOrEqual(5);
      const nameSize = (of: Locator) => of.first().evaluate((el) => getComputedStyle(el).fontSize);
      expect(await nameSize(sidebar.locator('.sf-dm__name'))).toBe(await nameSize(sidebar.locator('.sf-channel__name')));

      await shoot(page, `touch-${where}`);
      const arrowButton = parent.locator('.sf-channel__chevron');
      await arrowButton.tap({ position: { x: 40, y: arrow.height / 2 } });
      await expect(arrowButton).toHaveAttribute('aria-expanded', 'false');
      await arrowButton.tap();
      await expect(arrowButton).toHaveAttribute('aria-expanded', 'true');
      await parent.locator('.sf-channel__menu void-button').tap();
      await expect(parent.locator('void-dropdown-menu-item').filter({ hasText: /^Star$/ })).toBeInViewport({ ratio: 1 });
      await shoot(page, `touch-${where}-menu`);
    });
  }

  test('a finger scrolls the list', async ({ page, browserName }) => {
    test.skip(browserName !== 'chromium', 'only Chromium can be sent a touch drag');
    await addLongLists(page);
    await openStandalone(page);
    const sidebar = sidebarOf(page);
    const cdp = await page.context().newCDPSession(page);
    const touch = (type: 'touchStart' | 'touchMove' | 'touchEnd', y?: number) =>
      cdp.send('Input.dispatchTouchEvent', { type, touchPoints: y === undefined ? [] : [{ x: 100, y }] });
    const target = row(sidebar, channelName(20));
    const bottom = await listBottom(page, sidebar);
    const top = (await shown(sidebar, 'void-tabs-content').boundingBox())!.y;
    await expect(target).not.toBeInViewport();
    await expect(async () => {
      // By what is still missing and a row more, as far as a finger gets in one go: a drag of a few pixels is a tap.
      const { off } = await settled(target);
      const by = Math.sign(off) * Math.min(400, Math.abs(off) + 40);
      const from = by > 0 ? bottom - 20 : top + 20;
      await touch('touchStart', from);
      for (let i = 1; i <= 10; i++) await touch('touchMove', from - (by * i) / 10);
      await touch('touchEnd');
      await expect(target).toBeInViewport({ ratio: 0.95, timeout: 300 });
    }).toPass({ intervals: [50], timeout: 20_000 });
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

  // More rows than fit on screen.
  for (let i = 0; i < 20; i++) await page.keyboard.press('Alt+ArrowDown');
  await expect(row(sidebar, channelName(40))).toHaveAttribute('aria-current', 'page');
  await expect(row(sidebar, channelName(40)), 'by keyboard').toBeInViewport({ ratio: 0.95 });
});

test('a DM opened by link is scrolled into view', async ({ page }) => {
  await addLongLists(page);
  await openStandalone(page, `?channel=scroll-dm-${pad(150)}`);
  const dm = dmRow(sidebarOf(page), peerName(150));
  await expect(dm).toHaveAttribute('aria-current', 'page');
  await expect(dm).toBeInViewport({ ratio: 0.95 });
});

test('a channel with mentions opened by link is in view once it is read', async ({ page }) => {
  await addLongLists(page, channelName(150));
  await openStandalone(page, `?channel=${channelName(150)}`);
  const sidebar = sidebarOf(page);
  await expect(row(sidebar, channelName(150)).locator('void-badge')).toHaveCount(0);
  await expect(row(sidebar, channelName(150))).toBeInViewport({ ratio: 0.95 });
});

for (const where of ['Mentions', 'its permanent place'] as const) {
  test(`clicking a channel with mentions in ${where} leaves the list where it is`, async ({ page }) => {
    await addLongLists(page, channelName(150));
    await openStandalone(page);
    const sidebar = sidebarOf(page);
    const inMentions = shown(sidebar, `[data-section="mentions"] [data-channel="${channelName(150)}"]`);
    const permanent = shown(sidebar, `[data-channel="${channelName(150)}"]:not([data-section="mentions"] *)`);
    const clicked = where === 'Mentions' ? inMentions : permanent;
    await expect(inMentions.locator('void-badge').first()).toBeVisible();
    await wheelTo(page, sidebar, clicked);
    await settled(clicked);
    const height = (await clicked.boundingBox())!.height;
    const before = await rowsInView(sidebar);
    expect(before.length).toBeGreaterThan(5);
    await clicked.click();
    await expect(permanent).toHaveAttribute('aria-current', 'page');
    await expect(inMentions).toHaveCount(0);
    await expect(permanent.locator('void-badge')).toHaveCount(0);
    if (where === 'Mentions') await expect(permanent, 'far down, and not scrolled to').not.toBeInViewport();
    else await expect(permanent).toBeInViewport({ ratio: 0.95 });
    await settled(permanent);
    // The rows on one side of the one gone from Mentions close the gap it left; nothing else moves.
    const after = await rowTops(sidebar);
    for (const { key, top } of before.filter((b) => b.key !== `mentions ${channelName(150)}`)) {
      expect(Math.abs(after[key]! - top), `${key} stays where it was`).toBeLessThanOrEqual(height + 1);
    }
  });
}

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

/** How far the Settings button ends from the right edge of the sidebar, where an overlay scrollbar is drawn. */
const settingsInset = async (sidebar: Locator) => {
  const [frame, gear] = await Promise.all([
    sidebar.boundingBox(),
    sidebar.locator('.sf-sidebar__head').getByRole('button', { name: 'Settings', exact: true }).boundingBox(),
  ]);
  return frame!.x + frame!.width - (gear!.x + gear!.width);
};
/** Wider than WebKitGTK's overlay scrollbar, 12 to 14 px. */
const SCROLLBAR_CLEARANCE = 18;

test('in Scope the Settings button is clear of an overlay scrollbar', async ({ page }) => {
  await addLongLists(page);
  await openScopeHost(page);
  const sidebar = shown(page, '#sidebar .sf-sidebar');
  await expect(row(sidebar, channelName(1))).toBeAttached();
  // The list opened at the current channel; back up to the buttons.
  await page.locator('#sidebar').evaluate((el) => (el.scrollTop = 0));
  await shoot(page, 'scope-head');
  expect(await settingsInset(sidebar)).toBeGreaterThanOrEqual(SCROLLBAR_CLEARANCE);
});

test('standalone the Settings button is clear of an overlay scrollbar', async ({ page }) => {
  await addLongLists(page);
  await openStandalone(page);
  await shoot(page, 'standalone-head');
  expect(await settingsInset(sidebarOf(page))).toBeGreaterThanOrEqual(SCROLLBAR_CLEARANCE);
});

/** The Stats and Storage items cover the rows scrolled below them, in the color of what the sidebar lies on. */
async function expectFooterOnItsSurface(page: Page, sidebar: Locator) {
  const footer = shown(sidebar, '.sf-sidebar__stats');
  await installColorHelpers(page);
  for (const theme of ['dark', 'light']) {
    await page.evaluate((t) => (document.documentElement.dataset.theme = t), theme);
    // Polled: the colors may still be changing over.
    await expect(async () => {
      const { own, under } = await footer.evaluate((el) => ({
        own: window.__color.rgba(getComputedStyle(el).backgroundColor),
        under: window.__color.bgOf(window.__color.parentOf(el)),
      }));
      expect(own[3], `${theme}: opaque`).toBe(1);
      expect(own, `${theme}: the color around it`).toEqual(under);
    }).toPass({ timeout: 5_000 });
  }
}

test('the Stats and Storage items match the standalone sidebar', async ({ page }) => {
  await addLongLists(page);
  await openStandalone(page);
  await shoot(page, 'footer-standalone');
  await expectFooterOnItsSurface(page, sidebarOf(page));
});

test('the Stats and Storage items match the phone drawer', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await addLongLists(page);
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${getConfig().aliceToken}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=lounge`);
  await page.locator('.sf-standalone__menu-btn').click();
  const sidebar = shown(page, 'void-drawer .sf-sidebar');
  await expect(row(sidebar, LAST)).toBeAttached();
  await shoot(page, 'footer-phone');
  await expectFooterOnItsSurface(page, sidebar);
  // Nothing of the list below them either, to see or to tap.
  const footer = shown(sidebar, '.sf-sidebar__stats');
  const below = await footer.evaluate((el) => {
    const { left, bottom, width } = el.getBoundingClientRect();
    const hits: boolean[] = [];
    for (let y = bottom + 1; y < innerHeight - 1; y += 2) hits.push(el.contains(document.elementFromPoint(left + width / 2, y)));
    return hits;
  });
  expect(below.length).toBeGreaterThan(5);
  expect(below).not.toContain(false);
  // Scrolled to its end, the list has its last row above them.
  await wheelTo(page, sidebar, row(sidebar, LAST));
  await page.locator('void-drawer-body:visible').evaluate((el) => (el.scrollTop = el.scrollHeight));
  await shoot(page, 'footer-phone-end');
  const [last, items] = [(await row(sidebar, LAST).boundingBox())!, (await footer.boundingBox())!];
  expect(last.y + last.height).toBeLessThanOrEqual(items.y);
});

test('the Stats and Storage items match the Scope sidebar', async ({ page }) => {
  await addLongLists(page);
  await openScopeHost(page);
  const sidebar = shown(page, '#sidebar .sf-sidebar');
  await expect(row(sidebar, LAST)).toBeAttached();
  await shoot(page, 'footer-scope');
  await expectFooterOnItsSurface(page, sidebar);
});
