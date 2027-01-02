// The sidebar works at every width from 180 to 480 px, standalone and in Scope (#sharkfin#2190).
import { test, expect, type Locator, type Page } from '@playwright/test';
import { mkdirSync, readFileSync } from 'fs';
import { tmpdir } from 'os';
import { join } from 'path';
import WebSocket from 'ws';
import { openScopeHost } from './scope-host';
import { sweepHover } from './sidebar-metrics';
import { installPreferences } from './host-bridges';

test.beforeEach(({ page }) => installPreferences(page));

interface Config {
  daemonAddr: string;
  adminToken: string;
  widthTokens: Record<string, { viewer: string; peer: string }>;
}

const WIDTHS = [180, 240, 264, 480];
/** Set to a directory to save a picture of the sidebar at each width, in both color schemes. */
const SHOTS = process.env.SIDEBAR_SHOTS;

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
      const id = `width-${++ref}`;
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

const run = Date.now().toString(36);
const HOME = `w${run}`;
const SUB = `${HOME}-a-sub-channel-with-quite-a-long-name`;
const LONG = `${HOME}-kazatronics-showrunner-writersroom-archive`;
const created: string[] = [];
let tokens: { viewer: string; peer: string };

test.beforeAll(async ({}, info) => {
  tokens = getConfig().widthTokens[info.project.name];
  const admin = await session(getConfig().adminToken);
  const peer = await session(tokens.peer); // the first connection registers the user
  const viewer = await session(tokens.viewer);
  const create = async (name: string, payload: object) => {
    await admin.request('channel_create', { public: true, ...payload });
    created.push(name);
    await viewer.request('channel_join', { channel: name });
    await peer.request('channel_join', { channel: name });
  };
  await create(HOME, { name: HOME });
  await create(SUB, { name: SUB.slice(HOME.length + 1), parent: HOME });
  await create(LONG, { name: LONG });
  const viewerName = `width-viewer-${info.project.name}`;
  // Both badges on the long rows: unread messages and mentions.
  for (const channel of [SUB, LONG]) {
    for (let i = 0; i < 12; i++) await peer.request('send_message', { channel, body: `update ${i}` });
    await peer.request('send_message', { channel, body: `@${viewerName} please look` });
  }
  const dm = await peer.request('dm_open', { username: viewerName });
  await peer.request('send_message', { channel: dm.channel, body: 'hello' });
  for (const s of [admin, peer, viewer]) s.close();
});

test.afterAll(async () => {
  const admin = await session(getConfig().adminToken);
  // Sub-channels first.
  for (const channel of created.splice(0).reverse()) await admin.request('channel_archive', { channel });
  admin.close();
});

const shown = (scope: Page | Locator, selector: string) => scope.locator(selector).filter({ visible: true });
const separator = (page: Page) => page.getByRole('separator', { name: 'Resize sidebar' });

async function openStandalone(page: Page) {
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${tokens.viewer}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${HOME}`);
  await expect(shown(page, `[data-channel="${LONG}"]`).first()).toBeVisible();
}

const paneWidth = (page: Page) =>
  page.locator('.sf-standalone__sidebar').evaluate((el) => Math.round(el.getBoundingClientRect().width));

async function expectWidth(page: Page, width: number) {
  await expect(separator(page)).toHaveAttribute('aria-valuenow', String(width));
  await expect.poll(() => paneWidth(page)).toBe(width);
}

async function dragTo(page: Page, width: number) {
  const box = (await separator(page).boundingBox())!;
  const x = box.x + box.width / 2;
  const now = await paneWidth(page);
  await page.mouse.move(x, 300);
  await page.mouse.down();
  await page.mouse.move(x + width - now, 300, { steps: 4 });
  await page.mouse.up();
}

/** What is wrong with the visible sidebar's layout: anything cut off, wrapped or overlapping. */
async function layoutProblems(sidebar: Locator): Promise<string[]> {
  return sidebar.evaluate((nav) => {
    const problems: string[] = [];
    const frame = nav.getBoundingClientRect();
    const name = (el: Element) =>
      `${el.tagName.toLowerCase()}.${el.className} "${el.getAttribute('aria-label') ?? el.textContent?.trim().slice(0, 30)}"`;
    const visible = (el: Element) => (el as HTMLElement).offsetParent !== null;
    if (nav.scrollWidth > nav.clientWidth) problems.push(`scrolls sideways: ${nav.scrollWidth} > ${nav.clientWidth}`);
    // Hidden hover actions keep their place, so they are measured too.
    const parts = 'void-button, void-input, void-tabs-list, void-tabs-trigger, void-list-item, .sf-sidebar__feed-item, void-badge, void-status-dot, void-avatar, h3';
    for (const el of [...nav.querySelectorAll(parts)].filter(visible)) {
      const box = el.getBoundingClientRect();
      if (box.left < frame.left - 0.5 || box.right > frame.right + 0.5) {
        problems.push(`${name(el)} sticks out: ${box.left}..${box.right} in ${frame.left}..${frame.right}`);
      }
    }
    // The title and the buttons share one line, and the filter box stays usable.
    const head = [...nav.querySelectorAll('.sf-sidebar__head > *')].filter(visible).map((el) => el.getBoundingClientRect());
    for (const box of head) {
      const middle = box.top + box.height / 2;
      if (Math.abs(middle - (head[0]!.top + head[0]!.height / 2)) > 2) problems.push('the header wraps');
    }
    const search = [...nav.querySelectorAll('void-input')].find(visible)!.getBoundingClientRect();
    if (search.width < 80) problems.push(`search is only ${search.width}px wide`);
    for (const el of [...nav.querySelectorAll('void-tabs-trigger, .sf-sidebar__new-btn')].filter(visible)) {
      if (el.scrollWidth > el.clientWidth + 1) problems.push(`${name(el)} is cut off`);
    }
    const rows = [...nav.querySelectorAll('.sf-channel-item, .sf-dm-item')].filter(visible);
    for (const row of rows) {
      // Hidden actions lie over the end of the name; what shows must not. The name's text ends at its padding.
      const items = [...row.children].filter(
        (c) => c.getBoundingClientRect().width > 0 && getComputedStyle(c).visibility === 'visible',
      );
      const end = (c: Element) => c.getBoundingClientRect().right - parseFloat(getComputedStyle(c).paddingInlineEnd);
      for (let i = 1; i < items.length; i++) {
        const last = items[i - 1]!;
        const edge = last.matches('.sf-channel__name, .sf-dm__name') ? end(last) : last.getBoundingClientRect().right;
        if (items[i]!.getBoundingClientRect().left < edge - 2.5) problems.push(`${name(items[i]!)} overlaps ${name(items[i - 1]!)}`);
      }
      for (const badge of row.querySelectorAll<HTMLElement>('void-badge')) {
        const width = badge.getBoundingClientRect().width;
        badge.style.flexShrink = '0';
        const natural = badge.getBoundingClientRect().width;
        badge.style.flexShrink = '';
        if (width < natural - 0.5) problems.push(`${name(badge)} is squeezed from ${natural} to ${width}px`);
      }
      const label = row.querySelector('.sf-channel__name, .sf-dm__name')!;
      if (label.getBoundingClientRect().width < 24) {
        problems.push(`${name(label)} has only ${label.getBoundingClientRect().width}px`);
      }
      if (Math.abs(row.getBoundingClientRect().height - rows[0]!.getBoundingClientRect().height) > 0.5) {
        problems.push(`${name(row)} is taller than the other rows`);
      }
    }
    return problems;
  });
}

async function shoot(page: Page, sidebar: Locator, file: string) {
  if (!SHOTS) return;
  mkdirSync(SHOTS, { recursive: true });
  for (const theme of ['dark', 'light']) {
    await page.evaluate((t) => (document.documentElement.dataset.theme = t), theme);
    await sidebar.screenshot({ path: join(SHOTS, `${file}-${theme}.png`) });
  }
}

async function checkSidebar(page: Page, sidebar: Locator, width: number, file: string) {
  // Hovers every row, which takes WebKit over 20 seconds in CI.
  test.slow();
  expect(await layoutProblems(sidebar), `channels at ${width}px`).toEqual([]);
  await sweepHover(page, sidebar, `channels at ${width}px`);
  await shown(sidebar, `[data-channel="${LONG}"]`).first().hover();
  expect(await layoutProblems(sidebar), `hovered channel at ${width}px`).toEqual([]);
  await shoot(page, sidebar, `${file}-${width}-channels`);
  await sidebar.getByRole('tab', { name: 'DMs' }).click();
  const dm = shown(sidebar, '.sf-dm-item').first();
  await expect(dm).toBeVisible();
  expect(await layoutProblems(sidebar), `DMs at ${width}px`).toEqual([]);
  await dm.hover();
  await expect(dm.locator('.sf-channel__star')).toBeVisible();
  expect(await layoutProblems(sidebar), `hovered DM at ${width}px`).toEqual([]);
  await shoot(page, sidebar, `${file}-${width}-dms`);
  await sidebar.getByRole('tab', { name: 'Channels' }).click();
}

for (const width of WIDTHS) {
  test(`the standalone sidebar fits at ${width}px`, async ({ page }) => {
    await openStandalone(page);
    await dragTo(page, width);
    await expectWidth(page, width);
    await checkSidebar(page, shown(page, '.sf-sidebar'), width, 'standalone');
  });

  test(`the sidebar in Scope fills ${width}px`, async ({ page }) => {
    await openScopeHost(page, { token: tokens.viewer, channel: HOME });
    await page.addStyleTag({ content: `#app { grid-template-columns: ${width}px minmax(0, 1fr) !important; }` });
    const sidebar = shown(page, '#sidebar .sf-sidebar');
    await expect(shown(sidebar, `[data-channel="${LONG}"]`).first()).toBeVisible();
    // The host's border is inside its column.
    expect(await sidebar.evaluate((el) => el.getBoundingClientRect().width)).toBeGreaterThanOrEqual(width - 1.5);
    await checkSidebar(page, sidebar, width, 'scope');
  });
}

test('a row with both hover actions fits at 180px', async ({ page }) => {
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${getConfig().adminToken}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${HOME}`);
  const row = shown(page, `[data-channel="${LONG}"]`);
  await expect(row).toBeVisible();
  await dragTo(page, 180);
  await expectWidth(page, 180);
  const sidebar = shown(page, '.sf-sidebar');
  expect(await layoutProblems(sidebar)).toEqual([]);
  await row.hover();
  await expect(row.locator('.sf-channel__add-sub')).toBeVisible();
  await expect(row.locator('.sf-channel__star')).toBeVisible();
  expect(await layoutProblems(sidebar), 'hovered').toEqual([]);
  await shoot(page, sidebar, 'admin-180-channels');
});

test('dragging stops at 180 and 480 px, and the width survives a reload', async ({ page }) => {
  await openStandalone(page);
  await expectWidth(page, 264);
  await expect(separator(page)).toHaveAttribute('aria-valuemin', '180');
  await expect(separator(page)).toHaveAttribute('aria-valuemax', '480');
  await dragTo(page, 700);
  await expectWidth(page, 480);
  await dragTo(page, 100);
  await expectWidth(page, 180);
  await dragTo(page, 333);
  await expectWidth(page, 333);
  await page.reload();
  await expectWidth(page, 333);
});

for (const how of ['double-click', 'Enter'] as const) {
  test(`${how} goes back to 264 px, also from a width restored on load`, async ({ page }) => {
    const reset = () => (how === 'Enter' ? separator(page).press('Enter') : separator(page).dblclick());
    await openStandalone(page);
    await dragTo(page, 400);
    await expectWidth(page, 400);
    await reset();
    await expectWidth(page, 264);

    await dragTo(page, 400);
    await expectWidth(page, 400);
    await page.reload();
    await expectWidth(page, 400);
    await reset();
    await expectWidth(page, 264);
    await page.reload();
    await expectWidth(page, 264);
  });
}

test('the keyboard resizes the sidebar', async ({ page }) => {
  await openStandalone(page);
  await separator(page).focus();
  await page.keyboard.press('End');
  await expectWidth(page, 480);
  await page.keyboard.press('Home');
  await expectWidth(page, 180);
  await page.keyboard.press('ArrowRight');
  await expectWidth(page, 190);
  await page.reload();
  await expectWidth(page, 190);
});
