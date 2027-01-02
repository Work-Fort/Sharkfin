// Decisions (/chat/decisions): the sidebar badge, answering in place, checklists, the jump to the channel, the tabs,
// withdrawing what the reader sent, live updates, and scrolling as in a chat. With DECISIONS_SHOTS_DIR set, also screenshots, dark and light, desktop and phone.
import { test, expect, type Locator, type Page } from '@playwright/test';
import { mkdirSync } from 'fs';
import { fixture, imageLoaded, png, request, saveNewestFirst, type TestFile } from './files';
import { getConfig, openScopeHost } from './scope-host';

const SHOTS = process.env.DECISIONS_SHOTS_DIR;
const VIEWPORTS = { desktop: { width: 1280, height: 860 }, phone: { width: 390, height: 780 } };

const me = () => getConfig().superAdminToken;
const asker = () => getConfig().aliceToken;
// The order is saved for the reader: one test, or an attempt that failed, must not change the next.
test.beforeEach(() => saveNewestFirst(true, me()));
test.afterAll(() => saveNewestFirst(true, me()));
const badge = (page: Page) => page.locator('.sf-sidebar__decisions-count:visible');
const entry = (page: Page) => page.locator('.sf-sidebar__decisions-item:visible');
const items = (page: Page) => page.locator('.sf-decisions__item:not([data-leaving])');
const item = (page: Page, text: string) => page.locator('.sf-decisions__item', { hasText: text });

/** With `menu`, a phone's conversation drawer is open. */
async function shots(page: Page, name: string, menu = false): Promise<void> {
  if (!SHOTS) return;
  mkdirSync(SHOTS, { recursive: true });
  const before = page.viewportSize()!;
  for (const [vp, size] of Object.entries(VIEWPORTS)) {
    await page.setViewportSize(size);
    const toggle = page.locator('void-hamburger.sf-standalone__menu-btn:visible');
    const opened = menu && vp === 'phone' && (await toggle.count()) > 0;
    if (opened) await toggle.click();
    // The host page has its sidebar off screen, and no button for it.
    const host = page.locator('#sidebar');
    const slid = menu && vp === 'phone' && (await host.count()) > 0;
    if (slid) await host.evaluate((el) => (el.style.cssText = 'transform: none; z-index: 10; background: var(--void-color-bg)'));
    for (const theme of ['dark', 'light']) {
      await page.evaluate((t) => {
        document.documentElement.dataset.theme = t;
      }, theme);
      await page.mouse.move(0, 0);
      await page.waitForTimeout(400);
      await page.screenshot({ path: `${SHOTS}/${test.info().project.name}-${name}-${vp}-${theme}.png` });
    }
    if (slid) await host.evaluate((el) => (el.style.cssText = ''));
    if (opened) {
      await page.keyboard.press('Escape');
      await expect(page.locator('void-drawer.sf-standalone__drawer')).not.toHaveAttribute('open', '');
    }
  }
  await page.setViewportSize(before);
  // The phone's drawer has a sidebar of its own, which stays until it has slid out.
  await expect(entry(page)).toHaveCount(1);
}

const decisions = async (token: string, query = '') => {
  const res = await fetch(`http://${getConfig().daemonAddr}/api/v1/me/decisions${query}`, { headers: { Authorization: `Bearer ${token}` } });
  expect(res.ok).toBe(true);
  return (await res.json()) as { decisions?: { message: { id: string } }[]; open_count?: number };
};

/** Closes what other tests left open for the reader, so that counts are exact. */
async function closeAll(): Promise<void> {
  for (const scope of ['for_me', 'untargeted', 'sent']) {
    for (const d of (await decisions(me(), `?limit=200&scope=${scope}`)).decisions ?? []) {
      await fetch(`http://${getConfig().daemonAddr}/api/v1/messages/${d.message.id}/a2ui-resolve`, {
        method: 'POST',
        headers: { Authorization: `Bearer ${me()}`, 'Content-Type': 'application/json' },
        body: JSON.stringify({ resolved_by: 'overseer', summary: 'done' }),
      });
    }
  }
}

for (const host of ['standalone', 'scope'] as const) {
  test(`lists open cards and closes them live (${host})`, async ({ page }) => {
    await closeAll();
    const channel = `dec-${host}-${Date.now().toString(36)}`;
    await request('channel_create', { name: channel, public: true }, me());
    await request('channel_join', { channel }, asker());
    const ask = (question: string, more: object = {}) =>
      request('ask', { channel, question, options: [{ label: 'Yes' }, { label: 'No' }], for: ['overseer'], ...more }, asker());
    await ask('Ship the release?');
    await ask('Release steps', { checklist: true, options: [{ label: 'Tag the release' }, { label: 'Deploy' }] });
    await ask('Who takes the review?', { for: undefined });

    if (host === 'scope') {
      await openScopeHost(page, { token: me(), channel });
    } else {
      await page.setExtraHTTPHeaders({ Authorization: `Bearer ${me()}` });
      await page.goto(`http://${getConfig().daemonAddr}/?channel=${channel}`);
    }
    await expect(badge(page)).toHaveText('2');
    // Above everything else in the sidebar.
    await expect(page.locator('.sf-sidebar__feed > a:visible').first()).toContainText('Decisions');
    await shots(page, `${host}-1-badge`, true);

    await entry(page).click();
    await expect(page).toHaveURL(host === 'scope' ? /\/forts\/home\/chat\/decisions$/ : /\/chat\/decisions$/);
    await expect(page.getByRole('heading', { name: 'Decisions' })).toBeVisible();
    await expect(items(page)).toHaveCount(2);
    await expect(items(page).first()).toContainText(`#${channel}`);
    await expect(item(page, 'Release steps').locator('void-checkbox')).toHaveCount(2);
    await shots(page, `${host}-2-open`);

    // A new card arrives without a reload.
    const late = await ask('Late question?');
    await expect(items(page)).toHaveCount(3);
    await expect(badge(page)).toHaveText('3');

    await item(page, 'Ship the release?').getByRole('button', { name: /Yes/ }).click();
    await item(page, 'Ship the release?').getByRole('button', { name: 'Send now' }).click();
    await expect(item(page, 'Ship the release?')).toHaveCount(0);
    await expect(badge(page)).toHaveText('2');
    await shots(page, `${host}-3-answered`);

    // Closed elsewhere, without a message.
    await fetch(`http://${getConfig().daemonAddr}/api/v1/messages/${late.id}/a2ui-resolve`, {
      method: 'POST',
      headers: { Authorization: `Bearer ${asker()}`, 'Content-Type': 'application/json' },
      body: JSON.stringify({ resolved_by: 'alice', summary: 'settled' }),
    });
    await expect(item(page, 'Late question?')).toHaveCount(0);
    await expect(badge(page)).toHaveText('1');

    const steps = item(page, 'Release steps');
    await steps.locator('void-checkbox').nth(0).click();
    await expect(steps.locator('void-checkbox[checked]')).toHaveCount(1);
    await expect(badge(page)).toHaveText('1');
    await steps.locator('void-checkbox').nth(1).click();
    await expect(steps).toHaveCount(0);
    await expect(badge(page)).toHaveCount(0);
    await expect(page.getByText('No open decisions waiting on you.')).toBeVisible();
    await shots(page, `${host}-4-empty`);

    await page.locator('void-tabs-trigger', { hasText: 'Open in your channels' }).click();
    await expect(items(page)).toHaveCount(1);
    await expect(items(page)).toContainText('Who takes the review?');
    await expect(badge(page)).toHaveCount(0);
    await shots(page, `${host}-5-channels`);

    await items(page).getByRole('button', { name: 'View in channel' }).click();
    await expect(page.locator('.sf-msg--highlighted')).toContainText('Who takes the review?');
    await expect(page.locator('.sf-decisions')).toHaveCount(0);
    await page.goBack();
    await expect(page.getByText('No open decisions waiting on you.')).toBeVisible();
    // The Scope host's route handler fails on a request that a reload or the end of the test cuts off.
    await page.waitForLoadState('networkidle');
    await page.reload();
    await expect(page.getByText('No open decisions waiting on you.')).toBeVisible();
    await page.waitForLoadState('networkidle');
  });
}

for (const host of ['standalone', 'scope'] as const) {
  test(`lists the cards that the reader sent and withdraws them (${host})`, async ({ page }) => {
    await closeAll();
    const channel = `sent-${host}-${Date.now().toString(36)}`;
    await request('channel_create', { name: channel, public: true }, me());
    await request('channel_join', { channel }, asker());
    const ask = (question: string, more: object = {}) =>
      request('ask', { channel, question, options: [{ label: 'Yes' }, { label: 'No' }], for: ['alice'], ...more }, me());
    await ask('Ship the release?');
    await ask('Release steps', { checklist: true, options: [{ label: 'Tag the release' }, { label: 'Deploy' }] });
    const third = await ask('Who takes the review?', { for: undefined });

    if (host === 'scope') {
      await openScopeHost(page, { token: me(), channel });
    } else {
      await page.setExtraHTTPHeaders({ Authorization: `Bearer ${me()}` });
      await page.goto(`http://${getConfig().daemonAddr}/?channel=${channel}`);
    }
    await entry(page).click();
    await expect(page.getByText('No open decisions waiting on you.')).toBeVisible();
    await expect(page.getByRole('button', { name: 'Withdraw' })).toHaveCount(0);

    await page.locator('void-tabs-trigger', { hasText: 'Sent by you' }).click();
    await expect(items(page)).toHaveCount(3);
    await expect(items(page).getByRole('button', { name: 'Withdraw' })).toHaveCount(3);
    // Sending a card doesn't count.
    await expect(badge(page)).toHaveCount(0);
    await shots(page, `${host}-6-sent`);

    // Posted and closed elsewhere, both without a reload.
    await ask('Late question?');
    await expect(items(page)).toHaveCount(4);
    await request('a2ui_respond', { message_id: third.id, choices: ['A'] }, asker());
    await expect(item(page, 'Who takes the review?')).toHaveCount(0);

    // Refused for another reason than that it is closed: the card stays.
    const resolve = '**/a2ui-resolve';
    await page.route(resolve, (route) => route.fulfill({ status: 403, body: 'forbidden by policy' }));
    await item(page, 'Late question?').getByRole('button', { name: 'Withdraw' }).click();
    await expect(item(page, 'Late question?').getByRole('alert')).toHaveText('Could not withdraw decision.');
    await page.unroute(resolve);

    for (const text of ['Late question?', 'Ship the release?', 'Release steps']) {
      await item(page, text).getByRole('button', { name: 'Withdraw' }).click();
      await expect(item(page, text)).toHaveCount(0);
    }
    await expect(page.getByText('No open decisions sent by you.')).toBeVisible();
    await shots(page, `${host}-7-sent-empty`);
    expect((await decisions(asker())).decisions ?? []).toHaveLength(0);
    await page.waitForLoadState('networkidle');
  });
}

const scroller = (page: Page) => page.locator('.sf-decisions__scroll:visible');
const fromBottom = (page: Page) => scroller(page).evaluate((el) => Math.round(el.scrollHeight - el.scrollTop - el.clientHeight));
/** How far below the top of the list a card is. */
const topOf = (page: Page, text: string) =>
  item(page, text).evaluate((el) => el.getBoundingClientRect().top - el.closest('.sf-decisions__scroll')!.getBoundingClientRect().top);
/** The room between the last card and the end of the list. */
const under = (page: Page) =>
  scroller(page).evaluate((el) => {
    const last = [...el.querySelectorAll('.sf-decisions__item')].at(-1)!;
    return Math.round(el.getBoundingClientRect().bottom - last.getBoundingClientRect().bottom);
  });

for (const host of ['standalone', 'scope'] as const) {
  test(`scrolls as a chat does: newest at the bottom, older ones above (${host})`, async ({ page }) => {
    test.setTimeout(90_000);
    await closeAll();
    const channel = `scroll-${host}-${Date.now().toString(36)}`;
    await request('channel_create', { name: channel, public: true }, me());
    await request('channel_join', { channel }, asker());
    const ask = (question: string, more: object = {}) =>
      request('ask', { channel, question, options: [{ label: 'Yes' }, { label: 'No' }], for: ['overseer'], ...more }, asker());
    const name = (n: number) => `Decision ${String(n).padStart(2, '0')}?`;
    // One page is 50.
    for (let n = 1; n <= 58; n++) await ask(name(n));

    if (host === 'scope') {
      await openScopeHost(page, { token: me(), channel });
    } else {
      await page.setExtraHTTPHeaders({ Authorization: `Bearer ${me()}` });
      await page.goto(`http://${getConfig().daemonAddr}/?channel=${channel}`);
    }
    await expect(badge(page)).toHaveText('58');
    await entry(page).click();
    await expect(items(page)).toHaveCount(50);
    await expect(items(page).last()).toContainText(name(58));
    await expect(item(page, name(58))).toBeInViewport({ ratio: 1 });
    await expect.poll(() => fromBottom(page)).toBe(0);
    await shots(page, `${host}-8-bottom`);
    await expect.poll(() => fromBottom(page)).toBe(0);
    // Opening it loads one page only.
    await expect(items(page)).toHaveCount(50);

    // At the bottom it follows: a new card shows, and closed ones let those above come down.
    await ask('Newest?');
    await expect(item(page, 'Newest?')).toBeInViewport({ ratio: 1 });
    await expect.poll(() => fromBottom(page)).toBe(0);
    const room = await under(page);
    for (const [gone, next] of [['Newest?', name(58)], [name(58), name(57)]] as const) {
      await item(page, gone).getByRole('button', { name: /Yes/ }).click();
      await item(page, gone).getByRole('button', { name: 'Send now' }).click();
      await expect(item(page, gone)).toHaveCount(0);
      await expect(items(page).last()).toContainText(next);
      await expect(item(page, next)).toBeInViewport({ ratio: 1 });
      await expect.poll(() => fromBottom(page)).toBe(0);
      // Scope's rem is 14px, so a card's height can end in a fraction: the rounded room may differ by one.
      expect(Math.abs((await under(page)) - room)).toBeLessThanOrEqual(1);
    }
    await expect(badge(page)).toHaveText('57');

    // Older cards come in above without moving those in view.
    const tabs = page.locator('void-tabs-list:visible', { hasText: 'Sent by you' });
    const tabsAt = await tabs.boundingBox();
    const first = (await items(page).first().locator('.sf-question').innerText()).match(/Decision \d\d\?/)![0];
    let release!: () => void;
    const held = new Promise<void>((resolve) => (release = resolve));
    await page.route('**/me/decisions?*cursor=*', async (route) => {
      await held;
      await route.fallback();
    });
    const count = await items(page).count();
    await scroller(page).hover();
    await page.mouse.wheel(0, -1_000_000);
    await expect(page.getByRole('button', { name: 'Loading older…' })).toBeVisible();
    await expect.poll(() => scroller(page).evaluate((el) => el.scrollTop)).toBe(0);
    await shots(page, `${host}-9-loading`);
    await expect.poll(() => scroller(page).evaluate((el) => el.scrollTop)).toBeLessThan(5);
    const at = await topOf(page, first);
    release();
    await expect(items(page)).toHaveCount(57);
    expect(count).toBeLessThan(57);
    await expect(items(page).first()).toContainText(name(1));
    await expect(page.getByRole('button', { name: /older/ })).toHaveCount(0);
    expect(Math.abs((await topOf(page, first)) - at)).toBeLessThanOrEqual(2);
    expect(await tabs.boundingBox()).toEqual(tabsAt);
    await page.unroute('**/me/decisions?*cursor=*');

    // Up here nothing moves as cards come and go below or above.
    const place = await topOf(page, first);
    const late = await ask('While reading?');
    await expect(items(page)).toHaveCount(58);
    expect(Math.abs((await topOf(page, first)) - place)).toBeLessThanOrEqual(2);
    const ids = (await decisions(me(), '?limit=1')).decisions!;
    for (const id of [late.id, ids[0]!.message.id]) {
      await fetch(`http://${getConfig().daemonAddr}/api/v1/messages/${id}/a2ui-resolve`, {
        method: 'POST',
        headers: { Authorization: `Bearer ${me()}`, 'Content-Type': 'application/json' },
        body: JSON.stringify({ resolved_by: 'overseer', summary: 'done' }),
      });
    }
    await expect(page.locator('.sf-decisions__item')).toHaveCount(56);
    expect(Math.abs((await topOf(page, first)) - place)).toBeLessThanOrEqual(2);

    // Another tab starts at its bottom, where a few cards are, not at its top.
    await request('ask', { channel, question: 'Mine?', options: [{ label: 'Yes' }, { label: 'No' }], for: ['alice'] }, me());
    await tabs.locator('void-tabs-trigger', { hasText: 'Sent by you' }).click();
    await expect(items(page)).toHaveCount(1);
    await expect.poll(() => under(page)).toBe(room);
    await shots(page, `${host}-10-few`);
    await item(page, 'Mine?').getByRole('button', { name: 'Withdraw' }).click();
    await expect(page.getByText('No open decisions sent by you.')).toBeVisible();
    await tabs.locator('void-tabs-trigger', { hasText: 'For you' }).click();
    await expect(items(page)).toHaveCount(50);
    await expect.poll(() => fromBottom(page)).toBe(0);
    await closeAll();
    await page.waitForLoadState('networkidle');
  });
}

for (const host of ['standalone', 'scope'] as const) {
  test(`DecisionsNewestFirstToggleReversesOrder (${host})`, async ({ page }) => {
    test.setTimeout(90_000);
    await closeAll();
    const channel = `order-${host}-${Date.now().toString(36)}`;
    await request('channel_create', { name: channel, public: true }, me());
    await request('channel_join', { channel }, asker());
    const ask = (question: string, more: object = {}, token = asker()) =>
      request('ask', { channel, question, options: [{ label: 'Yes' }, { label: 'No' }], for: ['overseer'], ...more }, token);
    const name = (n: number) => `Decision ${String(n).padStart(2, '0')}?`;
    // One page is 50.
    for (let n = 1; n <= 53; n++) await ask(name(n));
    for (const n of [1, 2]) await ask(`Anyone ${n}?`, { for: undefined });
    for (const n of [1, 2]) await ask(`Mine ${n}?`, { for: ['alice'] }, me());

    const orders: (string | null)[] = [];
    page.on('request', (r) => {
      const url = new URL(r.url());
      if (url.pathname.endsWith('/me/decisions') && url.searchParams.has('scope')) orders.push(url.searchParams.get('order'));
    });
    if (host === 'scope') {
      await openScopeHost(page, { token: me(), channel });
    } else {
      await page.setExtraHTTPHeaders({ Authorization: `Bearer ${me()}` });
      await page.goto(`http://${getConfig().daemonAddr}/?channel=${channel}`);
    }
    await entry(page).click();
    const toggle = page.getByRole('switch', { name: 'Newest first', exact: true });
    await expect(toggle).toBeChecked();
    await expect(items(page)).toHaveCount(50);
    await expect(items(page).last()).toContainText(name(53));
    await expect(item(page, name(53))).toBeInViewport({ ratio: 1 });
    expect(new Set(orders)).toEqual(new Set(['desc']));
    await shots(page, `${host}-11-newest-first`);

    // Also from further up: the other order starts at its bottom.
    await page.mouse.move(640, 500);
    await page.mouse.wheel(0, -600);
    await expect.poll(() => fromBottom(page)).toBeGreaterThan(100);
    orders.length = 0;
    await toggle.click();
    await expect(toggle).not.toBeChecked();
    await expect(items(page).last()).toContainText(name(1));
    await expect(items(page)).toHaveCount(50);
    await expect(item(page, name(1))).toBeInViewport({ ratio: 1 });
    await expect.poll(() => fromBottom(page)).toBe(0);
    expect(new Set(orders)).toEqual(new Set(['asc']));
    await shots(page, `${host}-12-oldest-first`);

    // Newer cards load above.
    await scroller(page).hover();
    await page.mouse.wheel(0, -1_000_000);
    await expect(items(page)).toHaveCount(53);
    await expect(items(page).first()).toContainText(name(53));
    await page.mouse.wheel(0, 1_000_000);
    await expect.poll(() => fromBottom(page)).toBe(0);

    // A new card goes to the top; the oldest one stays where it is.
    const place = await topOf(page, name(1));
    await ask('Just in?');
    await expect(items(page)).toHaveCount(54);
    await expect(items(page).first()).toContainText('Just in?');
    await expect(items(page).last()).toContainText(name(1));
    await expect(item(page, name(1))).toBeInViewport({ ratio: 1 });
    expect(Math.abs((await topOf(page, name(1))) - place)).toBeLessThanOrEqual(2);

    // The other tabs have the same order.
    for (const [tab, text] of [['Open in your channels', 'Anyone'], ['Sent by you', 'Mine']] as const) {
      await page.locator('void-tabs-trigger', { hasText: tab }).click();
      await expect(items(page).filter({ hasText: text })).toHaveCount(2);
      await expect(toggle).not.toBeChecked();
      await expect(items(page).last()).toContainText(`${text} 1?`);
    }

    await page.waitForLoadState('networkidle');
    await page.reload();
    await expect(toggle).not.toBeChecked();
    await expect(items(page).last()).toContainText(name(1));
    await expect(item(page, name(1))).toBeInViewport({ ratio: 1 });
    await toggle.click();
    await expect(toggle).toBeChecked();
    await expect(items(page).last()).toContainText('Just in?');
    await closeAll();
    await page.waitForLoadState('networkidle');
  });
}

for (const host of ['standalone', 'scope'] as const) {
  test(`Newest first is the same on every device (${host})`, async ({ page, browser }) => {
    await closeAll();
    const channel = `devices-${host}-${Date.now().toString(36)}`;
    await request('channel_create', { name: channel, public: true }, me());
    await request('channel_join', { channel }, asker());
    for (const question of ['First?', 'Second?']) {
      await request('ask', { channel, question, options: [{ label: 'Yes' }, { label: 'No' }], for: ['overseer'] }, asker());
    }
    const open = async (p: Page) => {
      if (host === 'scope') {
        await openScopeHost(p, { token: me(), channel });
      } else {
        await p.setExtraHTTPHeaders({ Authorization: `Bearer ${me()}` });
        await p.goto(`http://${getConfig().daemonAddr}/?channel=${channel}`);
      }
      await entry(p).click();
      await expect(items(p)).toHaveCount(2);
    };
    const toggle = (p: Page) => p.getByRole('switch', { name: 'Newest first', exact: true });
    await open(page);
    await expect(toggle(page)).toBeChecked();
    await expect(items(page).last()).toContainText('Second?');
    const saved = page.waitForResponse((r) => r.url().endsWith('/me/preferences') && r.request().method() === 'PATCH');
    await toggle(page).click();
    const answer = await saved;
    expect(answer.status()).toBe(200);
    expect(answer.headers()['cache-control']).toBe('no-store');

    // A device that was never used before: its browser storage is empty.
    const device = await browser.newContext();
    try {
      const other = await device.newPage();
      const orders: (string | null)[] = [];
      other.on('request', (r) => {
        const url = new URL(r.url());
        if (url.pathname.endsWith('/me/decisions') && url.searchParams.has('scope')) orders.push(url.searchParams.get('order'));
      });
      await open(other);
      await expect(toggle(other)).not.toBeChecked();
      await expect(items(other).last()).toContainText('First?');
      expect(new Set(orders), 'the cards never show in the other order first').toEqual(new Set(['asc']));
      for (const p of [page, other]) {
        expect(await p.evaluate(() => Object.keys({ ...localStorage, ...sessionStorage }).filter((k) => k.includes('decisions')))).toEqual([]);
      }

      // Both are open: a change on either shows on the other at once.
      await toggle(other).click();
      await expect(toggle(page)).toBeChecked();
      await expect(items(page).last()).toContainText('Second?');
      await toggle(page).click();
      await expect(toggle(other)).not.toBeChecked();
      await expect(items(other).last()).toContainText('First?');

      // One that can't be saved goes back.
      await other.route('**/me/preferences', (route) => (route.request().method() === 'PATCH' ? route.abort() : route.fallback()));
      await toggle(other).click();
      await expect(toggle(other)).not.toBeChecked();
      await expect(items(other).last()).toContainText('First?');
      await expect(toggle(page)).not.toBeChecked();
      await other.unroute('**/me/preferences');
      await other.waitForLoadState('networkidle');
    } finally {
      await device.close();
    }
    await closeAll();
    await page.waitForLoadState('networkidle');
  });
}

for (const host of ['standalone', 'scope'] as const) {
  test(`has large tabs, with short names that fit on a phone (${host})`, async ({ page }) => {
    await closeAll();
    const channel = `tabs-${host}-${Date.now().toString(36)}`;
    await request('channel_create', { name: channel, public: true }, me());
    await request('channel_join', { channel }, asker());
    await request('ask', { channel, question: 'Anyone?', options: [{ label: 'Yes' }, { label: 'No' }] }, asker());
    if (host === 'scope') {
      await openScopeHost(page, { token: me(), channel });
    } else {
      await page.setExtraHTTPHeaders({ Authorization: `Bearer ${me()}` });
      await page.goto(`http://${getConfig().daemonAddr}/?channel=${channel}`);
    }
    const look = (tab: Element) => [getComputedStyle(tab).fontSize, tab.getBoundingClientRect().height];
    const sidebarTab = await page.locator('.sf-sidebar__tabs void-tabs-trigger:visible').first().evaluate(look);
    await entry(page).click();
    const tabs = page.locator('.sf-decisions void-tabs-trigger');
    const list = page.locator('.sf-decisions void-tabs-list');
    const full = ['For you', 'Open in your channels', 'Sent by you'];
    const short = ['For you', 'Channels', 'Sent'];
    // The names change at 768px.
    for (const [width, names] of [[1280, full], [768, full], [767, short], [390, short], [320, short]] as const) {
      await page.setViewportSize({ width, height: 780 });
      // What is seen: a label hidden from view only is 1px wide.
      const seen = () => tabs.evaluateAll((all) => all.map((tab) => {
        const spans = [...tab.querySelectorAll('span')];
        return spans.length ? spans.filter((s) => s.getBoundingClientRect().width > 1).map((s) => s.textContent).join('|') : tab.textContent;
      }));
      await expect.poll(seen).toEqual(names);
      for (const name of full) await expect(list.getByRole('tab', { name, exact: true })).toHaveCount(1);
      expect(await list.evaluate((el) => el.scrollWidth - el.clientWidth)).toBe(0);
      // Even shares of the whole row on a phone; on a desktop each is as wide as its name.
      const widths = await tabs.evaluateAll((all) => all.map((tab) => tab.getBoundingClientRect().width));
      const row = (await list.boundingBox())!.width;
      if (names === short) {
        for (const w of widths) expect(Math.abs(w - row / 3)).toBeLessThan(1);
        // No label is wider than its tab.
        expect(await tabs.evaluateAll((all) => all.every((tab) => tab.scrollWidth <= tab.clientWidth))).toBe(true);
      } else {
        expect(widths[1]).toBeGreaterThan(widths[0] + 20);
        expect(widths.reduce((a, b) => a + b)).toBeLessThan(row - 20);
      }
      for (const tab of await tabs.all()) {
        // The same size as the sidebar's, so also one line high.
        expect(await tab.evaluate(look)).toEqual(sidebarTab);
        await tab.click();
        await expect(tab).toHaveAttribute('active', '');
        await expect(tab).toBeInViewport({ ratio: 1 });
      }
    }
    await closeAll();
    await page.waitForLoadState('networkidle');
  });
}

async function upload(channel: string, f: TestFile): Promise<string> {
  const res = await fetch(`http://${getConfig().daemonAddr}/api/v1/channels/${channel}/attachments?filename=${encodeURIComponent(f.name)}`, {
    method: 'POST',
    headers: { Authorization: `Bearer ${asker()}`, 'Content-Type': f.mimeType },
    body: new Uint8Array(f.buffer),
  });
  expect(res.ok, `upload ${f.name}: ${res.status}`).toBe(true);
  return ((await res.json()) as { attachment: { id: string } }).attachment.id;
}

for (const host of ['standalone', 'scope'] as const) {
  test(`shows the pictures of a card in it and its other files below, in Decisions and in the channel (${host})`, async ({ page }) => {
    await closeAll();
    const channel = `files-${host}-${Date.now().toString(36)}`;
    await request('channel_create', { name: channel, public: true }, me());
    await request('channel_join', { channel }, asker());
    const ask = (question: string, more: object) =>
      request('ask', { channel, question, options: [{ id: 'A', label: 'Approve' }], other: true, for: ['overseer'], ...more }, asker());
    const drawing = await upload(channel, await png(page, 'drawing.png', 1600, 900));
    const phone = await upload(channel, await png(page, 'phone.png', 390, 844, '#22c55e'));
    const notes = await upload(channel, { name: 'notes.md', mimeType: 'text/markdown', buffer: Buffer.from('# Notes') });
    const pdf = await upload(channel, { name: 'plan.pdf', mimeType: 'application/pdf', buffer: fixture('handbook.pdf') });
    const own = await upload(channel, await png(page, 'own.png', 800, 500, '#ef4444'));
    const option = await upload(channel, await png(page, 'option.png', 800, 500, '#a855f7'));
    // The card names none of these files, as a card of a Flow gate with attachments.
    await ask('Approve the drawings?', { attachment_ids: [drawing, phone, notes, pdf] });
    const sheets: string[] = [];
    for (const [i, colour] of ['#f59e0b', '#14b8a6', '#6366f1', '#ec4899'].entries()) {
      sheets.push(await upload(channel, await png(page, `sheet-${i + 1}.png`, i % 2 ? 390 : 1600, i % 2 ? 844 : 900, colour)));
    }
    // As a gate card with four drawings: the card names the first, and the message has them all.
    await ask('Approve the four sheets?', {
      media: sheets[0], options: [{ id: 'A', label: 'Approve' }, { id: 'B', label: 'Send back' }], attachment_ids: sheets,
    });
    await ask('Only its own picture?', { media: own, attachment_ids: [own] });
    await ask('Only the picture of an option?', {
      options: [{ id: 'A', label: 'Approve', image: option }, { id: 'B', label: 'Reject' }], attachment_ids: [option],
    });

    if (host === 'scope') {
      await openScopeHost(page, { token: me(), channel });
    } else {
      await page.setExtraHTTPHeaders({ Authorization: `Bearer ${me()}` });
      await page.goto(`http://${getConfig().daemonAddr}/?channel=${channel}`);
    }
    await entry(page).click();
    await expect(items(page)).toHaveCount(4);

    // What a card shows itself isn't shown again below it.
    for (const text of ['Only its own picture?', 'Only the picture of an option?']) {
      await expect(item(page, text).locator('.sf-question img')).toHaveCount(1);
      await expect(item(page, text).locator('img')).toHaveCount(1);
      await expect(item(page, text).locator('.sf-msg__files')).toHaveCount(0);
    }

    const card = item(page, 'Approve the drawings?');
    const files = card.locator('.sf-msg__files');
    await expect(card.locator('.sf-question void-image > img')).toHaveCount(2);
    await expect(files.locator('void-image')).toHaveCount(0);
    await files.scrollIntoViewIfNeeded();
    for (const img of await card.locator('.sf-question void-image > img').all()) await imageLoaded(img);
    await expect(files).toContainText('notes.md');
    await expect(files).toContainText('plan.pdf');
    await shots(page, `${host}-13-files`);

    const before = page.viewportSize()!;
    for (const size of Object.values(VIEWPORTS)) {
      await page.setViewportSize(size);
      await expect.poll(() => scroller(page).evaluate((el) => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(0);
      const outer = (await card.boundingBox())!;
      for (const el of await files.locator(':scope > *').all()) {
        const box = (await el.boundingBox())!;
        expect(box.width).toBeGreaterThan(40);
        expect(box.x).toBeGreaterThanOrEqual(outer.x - 1);
        expect(box.x + box.width).toBeLessThanOrEqual(outer.x + outer.width + 1);
      }
    }
    await page.setViewportSize(before);

    await card.getByRole('button', { name: 'View image: drawing.png' }).click();
    const viewer = page.locator('dialog.void-lightbox-viewer[open]');
    const large = viewer.locator('.void-lightbox-viewer-stage > img');
    await expect(large).toHaveAttribute('alt', 'drawing.png');
    await imageLoaded(large);
    await viewer.getByRole('button', { name: /^Next/ }).click();
    await expect(large).toHaveAttribute('alt', 'phone.png');
    await page.keyboard.press('Escape');
    await expect(viewer).toHaveCount(0);

    /** Four pictures in the card, above its options: one large, three small in a row that open the viewer. */
    const fourSheets = async (within: Locator, name: string) => {
      const question = within.locator('.sf-question');
      const pictures = question.locator('void-image > img');
      const small = question.locator('.sf-question__strip void-image > img');
      await expect(pictures).toHaveCount(4);
      await expect(small).toHaveCount(3);
      await expect(within.locator('.sf-msg__files')).toHaveCount(0);
      await expect(within.locator('void-image')).toHaveCount(4);
      await question.scrollIntoViewIfNeeded();
      for (const img of await pictures.all()) await imageLoaded(img);
      for (const [vp, size] of Object.entries(VIEWPORTS)) {
        await page.setViewportSize(size);
        // The three share the card's width with the large one, and each shows whole.
        await expect
          .poll(async () => {
            const [l, a, z] = [(await pictures.first().boundingBox())!, (await small.first().boundingBox())!, (await small.last().boundingBox())!];
            return Math.max(Math.abs(a.x - l.x), Math.abs(z.x + z.width - l.x - l.width));
          })
          .toBeLessThan(1.5);
        for (const img of await small.all()) await expect(img).toHaveCSS('object-fit', 'contain');
        const outer = (await question.boundingBox())!;
        const first = (await pictures.first().boundingBox())!;
        expect(first.width).toBeGreaterThan(outer.width * 0.8);
        const top = (await small.first().boundingBox())!.y;
        expect(top).toBeGreaterThanOrEqual(first.y + first.height);
        const option = (await question.getByRole('button', { name: 'A: Approve' }).boundingBox())!;
        for (const img of await small.all()) {
          const box = (await img.boundingBox())!;
          expect(box.y).toBeCloseTo(top, 0);
          expect(box.width / box.height).toBeCloseTo(3 / 2, 1);
          expect(box.x + box.width).toBeLessThanOrEqual(outer.x + outer.width);
          expect(box.y + box.height).toBeLessThanOrEqual(option.y);
        }
      }
      await page.setViewportSize(before);
      for (const n of [2, 3, 4]) {
        const thumb = question.getByRole('button', { name: `View image: sheet-${n}.png` });
        // The last one from the keyboard.
        if (n === 4) await thumb.press('Enter');
        else await thumb.click();
        await expect(large).toHaveAttribute('alt', `sheet-${n}.png`);
        await page.keyboard.press('Escape');
        await expect(viewer).toHaveCount(0);
      }
      if (!SHOTS) return;
      mkdirSync(SHOTS, { recursive: true });
      for (const [vp, size] of Object.entries(VIEWPORTS)) {
        await page.setViewportSize(size);
        for (const theme of ['dark', 'light']) {
          await page.evaluate((t) => (document.documentElement.dataset.theme = t), theme);
          await question.evaluate((el) => el.scrollIntoView({ block: 'center' }));
          await page.mouse.move(0, 0);
          await page.waitForTimeout(400);
          await page.screenshot({ path: `${SHOTS}/${test.info().project.name}-${host}-${name}-${vp}-${theme}.png` });
        }
      }
      await page.setViewportSize(before);
    };
    const sheetsCard = item(page, 'Approve the four sheets?');
    await fourSheets(sheetsCard, '14-sheets-decisions');
    await sheetsCard.getByRole('button', { name: 'View in channel' }).click();
    await fourSheets(page.locator('.sf-msg', { hasText: 'Approve the four sheets?' }), '15-sheets-chat');
    await closeAll();
    await page.waitForLoadState('networkidle');
  });
}
