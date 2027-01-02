// A touch that scrolls the channel or DM list, or stops it, opens nothing and marks nothing read (#sharkfin#4506).
import { test, expect, type Locator, type Page } from '@playwright/test';
import type { Channel, DM } from '@workfort/sharkfin-client';
import { getConfig, openScopeHost } from './scope-host';
import { profileMenuButton } from './profile-menu';

test.use({ hasTouch: true });

const COUNT = 80;
const pad = (i: number) => String(i).padStart(2, '0');
const CHANNELS = Array.from({ length: COUNT }, (_, i) => ({
  id: 700_000 + i, name: `taps-list-${pad(i)}`, public: true, member: true,
})) as unknown as Channel[];
const DMS: DM[] = Array.from({ length: COUNT }, (_, i) => ({
  channel: `taps-list-dm-${pad(i)}`, participants: ['alice', `taps-peer-${pad(i)}`],
}));

/** Adds the lists to what the daemon answers. The returned list fills with the requests about them. */
async function addLists(page: Page): Promise<string[]> {
  const sent: string[] = [];
  await page.routeWebSocket(/\/ws(\?|$)/, (ws) => {
    const server = ws.connectToServer();
    const asked = new Map<string, string>();
    ws.onMessage((raw) => {
      const msg = JSON.parse(String(raw));
      if (msg.ref && msg.type) asked.set(msg.ref, msg.type);
      const channel = String(msg.d?.channel ?? '');
      if (channel.startsWith('taps-list-')) {
        sent.push(`${msg.type} ${channel}`);
        ws.send(JSON.stringify({ ref: msg.ref, ok: true, type: msg.type, d: msg.type === 'history' ? { messages: [] } : {} }));
        return;
      }
      server.send(raw);
    });
    server.onMessage((raw) => {
      const msg = JSON.parse(String(raw));
      const type = msg.ok && msg.ref ? asked.get(msg.ref) : undefined;
      if (type === 'channel_list') msg.d.channels = [...(msg.d.channels ?? []), ...CHANNELS];
      if (type === 'dm_list') msg.d.dms = [...(msg.d.dms ?? []), ...DMS];
      ws.send(JSON.stringify(msg));
    });
  });
  return sent;
}

interface Place {
  name: string;
  /** What scrolls the list there. */
  scroller: string;
  open: (page: Page) => Promise<Locator>;
}

async function openStandalone(page: Page) {
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${getConfig().aliceToken}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=lounge`);
}

const PLACES: Place[] = [
  {
    name: 'standalone',
    scroller: 'void-tabs-content',
    open: async (page) => {
      await openStandalone(page);
      return page.locator('.sf-standalone__sidebar .sf-sidebar');
    },
  },
  {
    name: 'the phone drawer',
    scroller: 'void-drawer-body',
    open: async (page) => {
      await page.setViewportSize({ width: 390, height: 844 });
      await openStandalone(page);
      await page.locator('.sf-standalone__menu-btn').tap();
      return page.locator('void-drawer .sf-sidebar');
    },
  },
  {
    name: 'Scope',
    scroller: 'aside',
    open: async (page) => {
      await openScopeHost(page);
      return page.locator('#sidebar .sf-sidebar');
    },
  },
];

const LISTS = [
  { name: 'channels', tab: 'Channels', row: (s: Locator, i: number) => s.locator(`[data-channel="taps-list-${pad(i)}"]`), channel: (i: number) => `taps-list-${pad(i)}` },
  { name: 'DMs', tab: 'DMs', row: (s: Locator, i: number) => s.locator('.sf-dm-item').filter({ hasText: `taps-peer-${pad(i)}` }), channel: (i: number) => `taps-list-dm-${pad(i)}` },
];

const scrollTop = (row: Locator, scroller: string) => row.evaluate((el, s) => el.closest(s)!.scrollTop, scroller);

/** Puts the row in the middle of its list, as the app does; its scroll event has been sent when this returns. */
const center = (row: Locator) =>
  row.evaluate(async (el) => {
    el.scrollIntoView({ block: 'center', behavior: 'instant' });
    await new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)));
  });

/** Waits until the list has stood still for longer than the guard remembers a touch that scrolled it. */
const standsStill = (row: Locator, scroller: string) =>
  row.evaluate(async (el, s) => {
    const box = el.closest(s)!;
    let last = box.scrollTop;
    for (let since = performance.now(); performance.now() - since < 500; ) {
      await new Promise((r) => requestAnimationFrame(r));
      if (box.scrollTop !== last) since = performance.now();
      last = box.scrollTop;
    }
  }, scroller);

/** A touch on `target` that moves `dy` px and still ends in a click. */
const dragWithClick = (target: Locator, dy: number) =>
  target.evaluate((el, dy) => {
    const r = el.getBoundingClientRect();
    const [x, y] = [r.x + r.width / 2, r.y + r.height / 2];
    const at = (top: number) => ({ bubbles: true, composed: true, cancelable: true, pointerId: 5, pointerType: 'touch', isPrimary: true, clientX: x, clientY: top });
    el.dispatchEvent(new PointerEvent('pointerdown', at(y)));
    el.dispatchEvent(new PointerEvent('pointermove', at(y + dy)));
    el.dispatchEvent(new PointerEvent('pointerup', at(y + dy)));
    el.dispatchEvent(new MouseEvent('click', { bubbles: true, composed: true, cancelable: true, detail: 1, clientX: x, clientY: y + dy }));
  }, dy);

for (const place of PLACES) {
  for (const list of LISTS) {
    test(`${place.name}, ${list.name}: scrolling opens nothing, a tap opens its row`, async ({ page, browserName }) => {
      const sent = await addLists(page);
      const sidebar = await place.open(page);
      await sidebar.getByRole('tab', { name: list.tab }).click();
      const row = list.row(sidebar, 40);
      await expect(row).toBeVisible();
      await center(row);

      // A short drag that the browser still ends in a click.
      await dragWithClick(row, 14);

      // A tap that stops a list still moving after a finger scrolled it.
      const before = await scrollTop(row, place.scroller);
      const at = await row.evaluate(async (el, s) => {
        const touch = { bubbles: true, composed: true, pointerId: 6, pointerType: 'touch', isPrimary: true };
        el.dispatchEvent(new PointerEvent('pointerdown', touch));
        el.dispatchEvent(new PointerEvent('pointercancel', touch));
        el.dispatchEvent(new Event('touchend', { bubbles: true, composed: true }));
        el.closest(s)!.scrollTop += 30;
        await new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)));
        const r = el.getBoundingClientRect();
        return { x: r.x + r.width / 2, y: r.y + r.height / 2 };
      }, place.scroller);
      expect(await scrollTop(row, place.scroller)).not.toBe(before);
      await page.touchscreen.tap(at.x, at.y);
      await page.waitForTimeout(500);

      // Only Chromium can be sent a real touch drag.
      if (browserName === 'chromium') {
        await center(row);
        const start = await scrollTop(row, place.scroller);
        const box = (await row.boundingBox())!;
        const [x, y] = [box.x + box.width / 2, box.y + box.height / 2];
        const cdp = await page.context().newCDPSession(page);
        await cdp.send('Input.dispatchTouchEvent', { type: 'touchStart', touchPoints: [{ x, y }] });
        for (let i = 1; i <= 8; i++) await cdp.send('Input.dispatchTouchEvent', { type: 'touchMove', touchPoints: [{ x, y: y - i * 15 }] });
        await cdp.send('Input.dispatchTouchEvent', { type: 'touchEnd', touchPoints: [] });
        await expect.poll(() => scrollTop(row, place.scroller), { message: 'the finger scrolled the list' }).toBeGreaterThan(start + 50);
        await standsStill(row, place.scroller);
      }
      expect(sent, 'nothing was opened or marked read').toEqual([]);
      await expect(row).not.toHaveAttribute('aria-current', 'page');

      // The app moved the list just now, no finger did: the tap counts.
      await row.evaluate((el, s) => (el.closest(s)!.scrollTop = 0), place.scroller);
      await center(row);
      expect(await scrollTop(row, place.scroller), 'the app scrolled the list').toBeGreaterThan(0);
      const mid = (await row.boundingBox())!;
      await page.touchscreen.tap(mid.x + mid.width / 2, mid.y + mid.height / 2);
      await expect.poll(() => sent).toContain(`mark_read ${list.channel(40)}`);
      expect(sent.filter((s) => !s.endsWith(` ${list.channel(40)}`)), 'only that row was opened').toEqual([]);
    });
  }
}

test("a drag on a row's menu or a header button presses nothing", async ({ page }) => {
  const sent = await addLists(page);
  const sidebar = await PLACES[0]!.open(page);
  const row = sidebar.locator('[data-channel="taps-list-40"]');
  await expect(row).toBeVisible();
  await center(row);
  await dragWithClick(row.locator('.sf-channel__menu void-button'), 14);
  await dragWithClick(profileMenuButton(sidebar), 14);
  await page.waitForTimeout(400);
  expect(sent).toEqual([]);
  await expect(page.locator('void-dialog[open], .sf-channel__menu[open], .sf-profile__menu[open]')).toHaveCount(0);
});

test('a mouse opens a row while the list still moves', async ({ page }) => {
  const sent = await addLists(page);
  const sidebar = await PLACES[0]!.open(page);
  const row = sidebar.locator('[data-channel="taps-list-40"]');
  await expect(row).toBeVisible();
  await row.evaluate((el) => el.scrollIntoView({ block: 'center' }));
  const box = (await row.boundingBox())!;
  await page.mouse.click(box.x + box.width / 2, box.y + box.height / 2);
  await expect.poll(() => sent).toContain('mark_read taps-list-40');
});
