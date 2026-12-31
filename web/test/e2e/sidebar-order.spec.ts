// Sorting sub-channels by hand: dragging, the row's menu, the keyboard and touch, kept by the server (#sharkfin#1787).
import { test, expect, type Locator, type Page } from '@playwright/test';
import { mkdirSync } from 'fs';
import { join } from 'path';
import WebSocket from 'ws';
import { getConfig, openScopeHost } from './scope-host';

const SHOTS = process.env.SIDEBAR_ORDER_SHOTS;

async function session(token: string) {
  const ws = new WebSocket(`ws://${getConfig().daemonAddr}/ws`, { headers: { Authorization: `Bearer ${token}` } });
  await new Promise<void>((resolve, reject) => {
    ws.once('open', () => resolve());
    ws.once('error', reject);
  });
  let ref = 0;
  const request = (type: string, d: object) =>
    new Promise<any>((resolve, reject) => {
      const id = `order-${++ref}`;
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

// Only the admin may create channels, and other specs count the rows of the admin's sidebar, so these are archived again.
let parent = '';
const created: string[] = [];

async function addChild(short: string) {
  const admin = await session(getConfig().adminToken);
  await admin.request('channel_create', { name: short, public: true, parent });
  created.push(`${parent}-${short}`);
  admin.close();
}

test.beforeEach(async ({}, testInfo) => {
  parent = `so${testInfo.project.name.slice(0, 2)}${Date.now().toString(36)}`;
  const admin = await session(getConfig().adminToken);
  await admin.request('channel_create', { name: parent, public: true });
  created.push(parent);
  admin.close();
  for (const short of ['budget', 'casting', 'editing', 'music']) await addChild(short);
});

test.afterEach(async () => {
  const admin = await session(getConfig().adminToken);
  // Sub-channels first.
  for (const channel of created.splice(0).reverse()) await admin.request('channel_archive', { channel });
  admin.close();
});

/** Waits until the change is saved. */
const saved = (page: Page) =>
  page.waitForResponse((r) => r.request().method() === 'PUT' && r.url().includes('/api/v1/me/sidebar-order/') && r.ok());
const row = (scope: Page | Locator, short: string) =>
  scope.locator(`.sf-channel-item--child[data-channel="${parent}-${short}"]`).filter({ visible: true });
const labels = (scope: Page | Locator) =>
  scope.locator(`.sf-channel-item--child[data-channel^="${parent}-"]`).filter({ visible: true }).locator('.sf-channel__name');
const item = (scope: Page | Locator, name: string) => scope.locator('void-dropdown-menu-item').filter({ visible: true, hasText: name });

async function open(page: Page) {
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${getConfig().adminToken}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${parent}`);
  await expect(row(page, 'music')).toBeVisible();
}

async function choose(page: Page, short: string, name: string) {
  await row(page, short).hover();
  await row(page, short).locator('.sf-channel__menu void-button').click();
  const done = saved(page);
  await item(page, name).click();
  await done;
}

/** Presses on one row and moves to a place in another (0 is its top, 1 its bottom), without letting go. */
async function dragTo(page: Page, from: Locator, to: Locator, part: number) {
  // Other specs leave channels behind, so the rows can start out of view.
  await from.evaluate((el) => el.scrollIntoView({ block: 'center' }));
  const a = (await from.boundingBox())!;
  const b = (await to.boundingBox())!;
  await page.mouse.move(a.x + 60, a.y + a.height / 2);
  await page.mouse.down();
  await page.mouse.move(a.x + 64, a.y + a.height / 2 + 8, { steps: 2 });
  await page.mouse.move(b.x + 64, b.y + b.height * part, { steps: 4 });
}

/** Makes the next change fail, and returns the notice that says so. */
async function failedMove(page: Page, scope: Page | Locator) {
  await page.route('**/me/sidebar-order/*', (route) => route.fulfill({ status: 500, body: 'no' }));
  await row(scope, 'music').click({ button: 'right' });
  await item(scope, 'Move up').click();
  const notice = scope.locator('.sf-sidebar__order-error').filter({ visible: true });
  await expect(notice.locator('void-alert-description')).toHaveText('Could not save channel order.');
  return notice;
}

/** The notice looks the same wherever the list is scrolled to: no row shows through or above it. */
async function expectNothingShowsThrough(page: Page, notice: Locator) {
  const scrollTo = (y: number) =>
    notice.evaluate((el, top) => {
      let box: HTMLElement | null = el as HTMLElement;
      while (box && !(box.scrollHeight > box.clientHeight + 40 && /auto|scroll/.test(getComputedStyle(box).overflowY))) {
        box = box.parentElement ?? ((box.getRootNode() as ShadowRoot).host as HTMLElement | undefined) ?? null;
      }
      if (!box) throw new Error('nothing scrolls');
      box.scrollTop = top;
      return box.scrollTop;
    }, y);
  await page.mouse.move(0, 0);
  const end = await scrollTo(100_000);
  expect(end, 'the list scrolls').toBeGreaterThan(40);
  const looks: string[] = [];
  for (const y of [end, end - 9, end - 17, end - 26]) {
    await scrollTo(y);
    const box = (await notice.boundingBox())!;
    // With what is right above it, where no row may show either.
    const top = Math.max(0, Math.floor(box.y) - 24);
    const clip = { x: box.x, y: top, width: box.width, height: Math.floor(box.y + box.height) - top };
    looks.push((await page.screenshot({ animations: 'disabled', clip })).toString('base64'));
  }
  expect(new Set(looks).size, 'looks of the notice').toBe(1);
}

async function shot(page: Page, name: string) {
  if (!SHOTS) return;
  mkdirSync(SHOTS, { recursive: true });
  for (const theme of ['dark', 'light'] as const) {
    await page.emulateMedia({ colorScheme: theme });
    await page.evaluate((t) => document.documentElement.setAttribute('data-theme', t), theme);
    await page.waitForTimeout(250);
    await page.screenshot({ path: join(SHOTS, `${name}-${theme}-${test.info().project.name}.png`) });
  }
}

test('the menu moves a sub-channel up and down and resets the order, which survives a reload', async ({ page }) => {
  await open(page);
  await expect(labels(page)).toHaveText(['budget', 'casting', 'editing', 'music']);

  await row(page, 'budget').hover();
  await row(page, 'budget').locator('.sf-channel__menu void-button').click();
  const items = page.locator('void-dropdown-menu-item').filter({ visible: true });
  await expect(items).toHaveText(['Move up', 'Move down', 'Reset order']);
  await expect(items.nth(0)).toHaveAttribute('disabled');
  await expect(items.nth(1)).not.toHaveAttribute('disabled');
  await expect(items.nth(2)).toHaveAttribute('disabled');
  await shot(page, 'standalone-desktop-menu');
  await page.keyboard.press('Escape');
  await expect(items).toHaveCount(0);

  await choose(page, 'music', 'Move up');
  await expect(labels(page)).toHaveText(['budget', 'casting', 'music', 'editing']);
  await choose(page, 'budget', 'Move down');
  const sorted = ['casting', 'budget', 'music', 'editing'];
  await expect(labels(page)).toHaveText(sorted);
  // None of that opened a channel.
  await expect(page).toHaveURL(new RegExp(`${parent}$`));

  await page.reload();
  await expect(labels(page)).toHaveText(sorted);
  // Alt+Down follows it.
  await page.keyboard.press('Alt+ArrowDown');
  await expect(row(page, 'casting')).toHaveAttribute('selected');
  await page.keyboard.press('Alt+ArrowDown');
  await expect(row(page, 'budget')).toHaveAttribute('selected');

  await choose(page, 'casting', 'Reset order');
  await expect(labels(page)).toHaveText(['budget', 'casting', 'editing', 'music']);
  await page.reload();
  await expect(labels(page)).toHaveText(['budget', 'casting', 'editing', 'music']);
});

test('dragging sorts sub-channels and opens none; Escape and other places change nothing', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 1000 });
  await open(page);
  await dragTo(page, row(page, 'music'), row(page, 'budget'), 0.2);
  await expect(row(page, 'budget')).toHaveAttribute('data-drop', 'before');
  await expect(row(page, 'music')).toHaveAttribute('data-dragging');
  await shot(page, 'standalone-desktop-drag');
  let done = saved(page);
  await page.mouse.up();
  await done;
  await expect(labels(page)).toHaveText(['music', 'budget', 'casting', 'editing']);
  await expect(page.locator('[data-drop], [data-dragging]')).toHaveCount(0);

  await dragTo(page, row(page, 'music'), row(page, 'editing'), 0.9);
  await expect(row(page, 'editing')).toHaveAttribute('data-drop', 'after');
  done = saved(page);
  await page.mouse.up();
  await done;
  const sorted = ['budget', 'casting', 'editing', 'music'];
  await expect(labels(page)).toHaveText(sorted);

  let puts = 0;
  page.on('request', (r) => (puts += Number(r.method() === 'PUT' && r.url().includes('sidebar-order'))));
  await dragTo(page, row(page, 'music'), row(page, 'budget'), 0.2);
  await page.keyboard.press('Escape');
  await page.mouse.up();
  // Out of the sidebar.
  await dragTo(page, row(page, 'music'), page.locator('void-compose-input').filter({ visible: true }), 0.5);
  await page.mouse.up();
  await expect(page.locator('[data-drop], [data-dragging]')).toHaveCount(0);
  await expect(labels(page)).toHaveText(sorted);
  expect(puts).toBe(0);
  await expect(page).toHaveURL(new RegExp(`${parent}$`));
  // A plain click still opens a channel.
  await row(page, 'casting').click();
  await expect(row(page, 'casting')).toHaveAttribute('selected');
});

test('dragging to the edge of the list scrolls it to sub-channels out of view', async ({ page }) => {
  // Low, yet with room between the strips at the list's top and bottom that scroll it.
  await page.setViewportSize({ width: 1280, height: 548 });
  await open(page);
  const list = page.locator('.sf-standalone__sidebar void-tabs-content[value="channels"]');
  // The last sub-channel at the bottom of the list, however many channels of other specs follow it.
  await row(page, 'music').evaluate((el) => el.scrollIntoView({ block: 'end' }));
  const box = (await list.boundingBox())!;
  const from = (await row(page, 'music').boundingBox())!;
  expect((await row(page, 'budget').boundingBox())!.y, 'budget starts out of reach').toBeLessThan(box.y + 60);
  await page.mouse.move(from.x + 60, from.y + from.height / 2);
  await page.mouse.down();
  await page.mouse.move(from.x + 60, box.y + 10, { steps: 6 });
  // Held still there, the list goes on scrolling until the pointer is past the first sub-channel.
  await expect.poll(async () => (await row(page, 'budget').boundingBox())!.y).toBeGreaterThan(box.y + 40);
  const budget = (await row(page, 'budget').boundingBox())!;
  await page.mouse.move(from.x + 60, Math.max(box.y + 36, budget.y + 2));
  await expect(row(page, 'budget')).toHaveAttribute('data-drop', 'before');
  const done = saved(page);
  await page.mouse.up();
  await done;
  await expect(labels(page)).toHaveText(['music', 'budget', 'casting', 'editing']);
});

test('the keyboard reaches the menu and keeps its place after a move', async ({ page }) => {
  await open(page);
  // With Tab: from the row above, over its star.
  await row(page, 'editing').locator('.sf-channel__menu void-button').focus();
  await page.keyboard.press('Tab');
  await page.keyboard.press('Tab');
  const trigger = row(page, 'music').locator('.sf-channel__menu void-button');
  await expect(trigger).toBeFocused();
  await expect(row(page, 'music').locator('.sf-channel__menu')).toHaveCSS('opacity', '1');
  await page.keyboard.press('Enter');
  await expect(item(page, 'Move up')).toBeFocused();
  let done = saved(page);
  await page.keyboard.press('Enter');
  await done;
  await expect(labels(page)).toHaveText(['budget', 'casting', 'music', 'editing']);
  await expect(trigger).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(item(page, 'Move up')).toBeFocused();
  done = saved(page);
  await page.keyboard.press('Enter');
  await done;
  await expect(labels(page)).toHaveText(['budget', 'music', 'casting', 'editing']);
  await expect(page).toHaveURL(new RegExp(`${parent}$`));
});

test('unread messages, mentions, stars and new sub-channels leave the sorted ones in place', async ({ page }) => {
  await open(page);
  await choose(page, 'music', 'Move up');
  await choose(page, 'music', 'Move up');
  await choose(page, 'music', 'Move up');
  const sorted = ['music', 'budget', 'casting', 'editing'];
  await expect(labels(page)).toHaveText(sorted);

  const alice = await session(getConfig().aliceToken);
  await alice.request('channel_join', { channel: `${parent}-editing` });
  await alice.request('send_message', { channel: `${parent}-editing`, body: 'cut two is up' });
  await alice.request('send_message', { channel: `${parent}-editing`, body: '@admin please look' });
  alice.close();
  await expect(row(page, 'editing').locator('void-badge', { hasText: '@1' })).toBeVisible();
  const mentions = page.locator('[data-section="mentions"]').filter({ visible: true });
  await expect(mentions.locator(`[data-channel="${parent}-editing"]`)).toBeVisible();
  await expect(labels(page)).toHaveText(sorted);

  // New ones follow A-Z.
  await addChild('zoo');
  await addChild('art');
  await page.reload();
  await expect(labels(page)).toHaveText([...sorted, 'art', 'zoo']);

  // A starred one moves to its section, and comes back to its place.
  await row(page, 'budget').hover();
  await row(page, 'budget').locator('.sf-channel__star').click();
  await expect(labels(page)).toHaveText(['music', 'casting', 'editing', 'art', 'zoo']);
  await choose(page, 'art', 'Move up');
  const starred = page.locator('[data-section="starred"]').filter({ visible: true }).locator(`[data-channel="${parent}-budget"]`);
  await starred.hover();
  await starred.locator('.sf-channel__star').click();
  await expect(labels(page)).toHaveText(['music', 'budget', 'casting', 'art', 'editing', 'zoo']);
});

test('an open menu stays open when someone creates a sub-channel next to it', async ({ page }) => {
  await open(page);
  await row(page, 'casting').click({ button: 'right' });
  await expect(item(page, 'Move up')).toBeFocused();
  await addChild('art');
  await expect(labels(page)).toHaveText(['art', 'budget', 'casting', 'editing', 'music']);
  await expect(item(page, 'Move up')).toBeFocused();
  const done = saved(page);
  await page.keyboard.press('Enter');
  await done;
  await expect(labels(page)).toHaveText(['art', 'casting', 'budget', 'editing', 'music']);
});

test('a change on another device is kept, and a failed one is undone with a notice', async ({ page, context }) => {
  await open(page);
  const other = await context.newPage();
  await open(other);
  await choose(other, 'music', 'Move up');
  // This page still has the old order and revision.
  await choose(page, 'casting', 'Move up');
  const both = ['casting', 'budget', 'music', 'editing'];
  await expect(labels(page)).toHaveText(both);

  await page.setViewportSize({ width: 1280, height: 560 });
  const notice = await failedMove(page, page);
  await expect(labels(page)).toHaveText(both);
  await expectNothingShowsThrough(page, notice);
  await shot(page, 'standalone-desktop-error');
  await notice.getByRole('button', { name: 'Dismiss' }).click();
  await expect(notice).toHaveCount(0);
});

test.describe('on a phone', () => {
  test.use({ hasTouch: true, viewport: { width: 390, height: 844 } });

  test('a long press opens the menu, and scrolling with a finger drags nothing', async ({ page }) => {
    await page.setExtraHTTPHeaders({ Authorization: `Bearer ${getConfig().adminToken}` });
    await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${parent}`);
    await page.locator('.sf-standalone__menu-btn').tap();
    const drawer = page.locator('void-drawer .sf-sidebar');
    await row(drawer, 'music').scrollIntoViewIfNeeded();
    const touch = (type: string) =>
      row(drawer, 'music').evaluate((el, t) => {
        const box = el.getBoundingClientRect();
        el.dispatchEvent(
          new PointerEvent(t, {
            bubbles: true, composed: true, cancelable: true, isPrimary: true, pointerId: 7, pointerType: 'touch',
            clientX: box.x + 60, clientY: box.y + box.height / 2,
          }),
        );
      }, type);
    await touch('pointerdown');
    await expect(item(drawer, 'Move up')).toBeVisible();
    await touch('pointerup');
    await expect(drawer.locator('[data-dragging]')).toHaveCount(0);
    await shot(page, 'standalone-phone-menu');
    const done = saved(page);
    await item(drawer, 'Move up').tap();
    await done;
    await expect(labels(drawer)).toHaveText(['budget', 'casting', 'music', 'editing']);
    // The drawer stays: no channel was opened.
    await expect(row(drawer, 'music')).toBeVisible();

    await page.setViewportSize({ width: 390, height: 520 });
    const notice = await failedMove(page, drawer);
    await expectNothingShowsThrough(page, notice);
    await shot(page, 'standalone-phone-error');
  });
});

// Scope brings its own Voidable, now and in older releases.
for (const [name, host] of Object.entries({ 'this Voidable': {}, 'Voidable 0.48': { scopeVoidable: true }, 'Voidable 0.58': { quietGhostVoidable: true } })) {
  test(`in Scope with ${name}, a right click opens the menu and dragging works`, async ({ page }) => {
    const errors = await openScopeHost(page, { token: getConfig().adminToken, channel: parent, ...host });
    const sidebar = page.locator('#sidebar');
    await expect(row(sidebar, 'music')).toBeVisible();
    await row(sidebar, 'music').click({ button: 'right' });
    await expect(item(sidebar, 'Move up')).toBeVisible();
    if (name === 'this Voidable') await shot(page, 'scope-desktop-menu');
    let done = saved(page);
    await item(sidebar, 'Move up').click();
    await done;
    await expect(labels(sidebar)).toHaveText(['budget', 'casting', 'music', 'editing']);
    await dragTo(page, row(sidebar, 'editing'), row(sidebar, 'budget'), 0.2);
    done = saved(page);
    await page.mouse.up();
    await done;
    await expect(labels(sidebar)).toHaveText(['editing', 'budget', 'casting', 'music']);
    expect(errors).toEqual([]);

    await page.setViewportSize({ width: 1280, height: 520 });
    await expectNothingShowsThrough(page, await failedMove(page, sidebar));
    if (name === 'this Voidable') await shot(page, 'scope-desktop-error');
  });
}

test('in Scope on a phone', async ({ page }) => {
  test.skip(!SHOTS, 'only for screenshots');
  await page.setViewportSize({ width: 390, height: 844 });
  await openScopeHost(page, { token: getConfig().adminToken, channel: parent });
  // Scope slides its sidebar in.
  await page.addStyleTag({ content: '#sidebar { transform: none !important; z-index: 5; background: var(--void-color-bg); }' });
  await row(page.locator('#sidebar'), 'casting').click({ button: 'right' });
  await expect(item(page.locator('#sidebar'), 'Move up')).toBeVisible();
  await shot(page, 'scope-phone-menu');
});
