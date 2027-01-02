// Mobile standalone: the conversations <void-drawer> closes on a swipe toward its edge, and closing
// any overlay (drawer, dialog) never moves browser history back to the previous channel
// (#sharkfin#1979, #sharkfin#1982; Voidable 0.44.0 swipe-to-dismiss and per-document overlay stack).
import { test, expect, type Page } from '@playwright/test';
import WebSocket from 'ws';
import { getConfig } from './scope-host';
import { openSettings } from './profile-menu';

const run = Date.now().toString(36);
const FIRST = `md-first-${run}`;
const SECOND = `md-second-${run}`;

async function session(token: string) {
  const ws = new WebSocket(`ws://${getConfig().daemonAddr}/ws`, { headers: { Authorization: `Bearer ${token}` } });
  await new Promise<void>((resolve, reject) => {
    ws.once('open', () => resolve());
    ws.once('error', reject);
  });
  let ref = 0;
  const request = (type: string, d: object) =>
    new Promise<any>((resolve, reject) => {
      const id = `md-${++ref}`;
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
  for (const name of [FIRST, SECOND]) {
    await admin.request('channel_create', { name, public: true });
    await alice.request('channel_join', { channel: name });
    await admin.request('send_message', { channel: name, body: `hello ${name}` });
  }
  admin.close();
  alice.close();
});

test.use({ viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: false });

const drawer = (page: Page) => page.locator('void-drawer.sf-standalone__drawer');
const selected = (page: Page, channel: string) =>
  page.locator(`.sf-sidebar void-list-item[selected][data-channel="${channel}"]`).first();
const drawerItem = (page: Page, channel: string) =>
  drawer(page).locator(`void-list-item[data-channel="${channel}"]`).first();

/**
 * The row's box once it is scrolled into view. The lists are A-Z, so a row may sit below the drawer's
 * fold, where `elementFromPoint` finds nothing to touch.
 */
async function drawerItemBox(page: Page, channel: string) {
  const item = drawerItem(page, channel);
  await item.scrollIntoViewIfNeeded();
  await expect(item).toBeInViewport({ ratio: 0.9 });
  return (await item.boundingBox())!;
}

/**
 * Voidable keeps one overlay stack per document, shared by every copy of the library on the page; these
 * mirror its public `openOverlayCount(document)` and `dismissTopOverlay(document)` (tooltips and hover
 * cards aside, Escape-like close request).
 */
const openOverlayCount = (page: Page) =>
  page.evaluate(() => {
    const reg = (document as any)[Symbol.for('@voidable/ui:overlays')];
    return reg ? (reg.count as number) : 0;
  });
const dismissTopOverlay = (page: Page) =>
  page.evaluate(() => {
    const reg = (document as any)[Symbol.for('@voidable/ui:overlays')];
    const top = reg?.top((o: { kind: string }) => o.kind !== 'tooltip' && o.kind !== 'hover');
    if (!top) return false;
    top.requestClose('escape');
    return true;
  });

async function openStandalone(page: Page, channel: string) {
  const { daemonAddr, aliceToken } = getConfig();
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${aliceToken}` });
  await page.goto(`http://${daemonAddr}/ui/?channel=${channel}`);
  await expect(page.locator('void-compose-input')).toBeVisible();
  await expect(selected(page, channel)).toBeAttached();
}

async function openDrawer(page: Page) {
  await page.locator('void-hamburger.sf-standalone__menu-btn').click();
  await expect(drawer(page)).toHaveAttribute('open', '');
  await expect(drawerItem(page, SECOND)).toBeVisible();
  // Let the slide-in transition finish so measured boxes are where a finger would land.
  await page.waitForFunction(() => {
    const host = document.querySelector('void-drawer.sf-standalone__drawer');
    const surface = host?.shadowRoot?.querySelector('dialog');
    if (!host || !surface) return false;
    // Only the surface's own slide/fade: content may run endless decorative animations.
    const sliding = surface.getAnimations().some((a) => a.playState === 'running');
    return !sliding && surface.getBoundingClientRect().left >= 0;
  });
}

async function expectDrawerClosed(page: Page) {
  await expect(drawer(page)).not.toHaveAttribute('open');
  await expect.poll(() => openOverlayCount(page)).toBe(0);
}

/**
 * A one-finger drag from (fromX, y) to (toX, y) over the element at the start point, as touch events
 * (`touchstart` -> `touchmove`s -> `touchend`) spread over real time so the release velocity is sane.
 * Engines without the Touch constructor (desktop WebKit) get plain events carrying the same `touches`.
 */
async function swipe(page: Page, fromX: number, toX: number, y: number) {
  await page.evaluate(
    async ({ fromX, toX, y }) => {
      let target = document.elementFromPoint(fromX, y) as Element | null;
      while (target?.shadowRoot) {
        const inner = target.shadowRoot.elementFromPoint(fromX, y);
        if (!inner || inner === target) break;
        target = inner;
      }
      if (!target) throw new Error('nothing under the start point');
      const fire = (type: string, x: number | null) => {
        const point = x == null ? null : { identifier: 1, clientX: x, clientY: y, pageX: x, pageY: y, screenX: x, screenY: y };
        let touch: unknown = point;
        let event: Event;
        try {
          touch = point && new Touch({ ...point, target: target! });
          const list = touch ? [touch as Touch] : [];
          event = new TouchEvent(type, {
            bubbles: true,
            cancelable: true,
            composed: true,
            touches: list,
            targetTouches: list,
            changedTouches: list,
          });
        } catch {
          event = new Event(type, { bubbles: true, cancelable: true, composed: true });
          const list = touch ? [touch] : [];
          for (const key of ['touches', 'targetTouches', 'changedTouches']) {
            Object.defineProperty(event, key, { value: list });
          }
        }
        target!.dispatchEvent(event);
      };
      const wait = () => new Promise((r) => setTimeout(r, 16));
      fire('touchstart', fromX);
      const steps = 10;
      for (let i = 1; i <= steps; i++) {
        await wait();
        fire('touchmove', fromX + ((toX - fromX) * i) / steps);
      }
      await wait();
      fire('touchend', null);
    },
    { fromX, toX, y },
  );
}

test('the conversations drawer closes on a swipe toward its edge and stays on the channel', async ({ page }) => {
  await openStandalone(page, SECOND);
  await openDrawer(page);
  const closes: string[] = [];
  await page.exposeFunction('__mdClose', (reason: string) => closes.push(reason));
  await drawer(page).evaluate((el) =>
    el.addEventListener('void-close', (e) => (window as any).__mdClose((e as CustomEvent).detail?.reason)),
  );

  const box = await drawerItemBox(page, FIRST);
  const y = box.y + box.height / 2;
  // Start well inside the drawer and drag left past its edge.
  await swipe(page, box.x + box.width - 20, 10, y);

  await expectDrawerClosed(page);
  expect(closes).toEqual(['swipe']);
  await expect(page).toHaveURL(new RegExp(`[?&]channel=${SECOND}$`));
  await expect(selected(page, SECOND)).toBeAttached();
  // The hamburger follows the drawer, so it opens again with one press.
  await openDrawer(page);
});

test('a vertical drag in the drawer scrolls the list instead of closing it', async ({ page }) => {
  await openStandalone(page, SECOND);
  await openDrawer(page);
  const box = await drawerItemBox(page, FIRST);
  await page.evaluate(() => {
    (window as any).__mdClosed = false;
    document.querySelector('void-drawer.sf-standalone__drawer')!.addEventListener('void-close', () => {
      (window as any).__mdClosed = true;
    });
  });
  // Mostly vertical: Voidable leaves it to the browser.
  await page.evaluate(
    async ({ x, y }) => {
      const target = document.elementFromPoint(x, y)!;
      const fire = (type: string, dy: number | null) => {
        const ev = new Event(type, { bubbles: true, cancelable: true, composed: true });
        const list = dy == null ? [] : [{ identifier: 2, clientX: x - 5, clientY: y + dy, target }];
        for (const key of ['touches', 'targetTouches', 'changedTouches']) Object.defineProperty(ev, key, { value: list });
        target.dispatchEvent(ev);
      };
      fire('touchstart', 0);
      for (let i = 1; i <= 8; i++) {
        await new Promise((r) => setTimeout(r, 16));
        fire('touchmove', -20 * i);
      }
      fire('touchend', null);
    },
    { x: box.x + box.width / 2, y: box.y + box.height / 2 },
  );
  await page.waitForTimeout(300);
  expect(await page.evaluate(() => (window as any).__mdClosed)).toBe(false);
  await expect(drawer(page)).toHaveAttribute('open', '');
});

test('closing overlays never goes back a channel; Back afterwards still does', async ({ page }) => {
  await openStandalone(page, FIRST);
  await openDrawer(page);
  await drawerItem(page, SECOND).click();
  await expectDrawerClosed(page);
  await expect(page).toHaveURL(new RegExp(`[?&]channel=${SECOND}$`));
  await expect(selected(page, SECOND)).toBeAttached();
  const historyLength = await page.evaluate(() => window.history.length);
  await page.evaluate(() => {
    (window as any).__mdPops = 0;
    window.addEventListener('popstate', () => (window as any).__mdPops++);
  });

  // The drawer is in the overlay stack and dismissTopOverlay closes it.
  await openDrawer(page);
  expect(await openOverlayCount(page)).toBeGreaterThan(0);
  expect(await dismissTopOverlay(page)).toBe(true);
  await expectDrawerClosed(page);
  expect(await dismissTopOverlay(page)).toBe(false);

  // Escape closes it too.
  await openDrawer(page);
  await page.keyboard.press('Escape');
  await expectDrawerClosed(page);

  // A dialog opened from the drawer (Settings) replaces it in the stack and closes the same way.
  await openDrawer(page);
  await openSettings(drawer(page));
  const settings = page.locator('void-dialog[open]');
  await expect(settings).toBeVisible();
  await expect(drawer(page)).not.toHaveAttribute('open');
  expect(await openOverlayCount(page)).toBeGreaterThan(0);
  expect(await dismissTopOverlay(page)).toBe(true);
  await expect(settings).toHaveCount(0);
  await expect.poll(() => openOverlayCount(page)).toBe(0);

  // None of it touched history.
  expect(await page.evaluate(() => (window as any).__mdPops)).toBe(0);
  expect(await page.evaluate(() => window.history.length)).toBe(historyLength);
  await expect(page).toHaveURL(new RegExp(`[?&]channel=${SECOND}$`));
  await expect(selected(page, SECOND)).toBeAttached();

  await page.goBack();
  await expect(page).toHaveURL(new RegExp(`[?&]channel=${FIRST}$`));
  await expect(selected(page, FIRST)).toBeAttached();
  await expect(page.locator('.sf-msg', { hasText: `hello ${FIRST}` })).toBeVisible();
});
