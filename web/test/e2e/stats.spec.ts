// The Stats page (#sharkfin#998): opened from the sidebar and by its own path, standalone and in Scope.
import { test, expect, type Page } from '@playwright/test';
import { request } from './files';
import { routeUntilClosed } from './route';
import { getConfig, openScopeHost } from './scope-host';
import { busyStats, PEAK_LABEL } from './stats-fixture';

const run = Date.now().toString(36);
const BUSY = `stats-busy-${run}`;
let dm: string;
const tokens = () => getConfig().statsTokens[test.info().project.name]!;

// The server keeps counts for a minute per time zone. A retry seeds again in a new worker, so it asks for another zone.
const ZONES = ['America/Edmonton', 'Asia/Kathmandu', 'Europe/Oslo', 'Asia/Tokyo', 'America/New_York', 'Australia/Sydney'];
test.use({ timezoneId: async ({}, use, info) => use(ZONES[info.workerIndex % ZONES.length]) });

/** How many messages the last channel on the page has, or 0 while there is room for another. */
async function tenthBusiest(): Promise<number> {
  // Not a zone of the tests: they would get these counts again.
  const zone = `Etc/GMT%2B${(test.info().workerIndex % 12) + 1}`;
  const res = await fetch(`http://${getConfig().daemonAddr}/api/v1/stats/messages?days=30&tz=${zone}`, {
    headers: { Authorization: `Bearer ${tokens().reader}` },
  });
  expect(res.ok, `message stats: ${res.status}`).toBe(true);
  const { channels = [] } = (await res.json()) as { channels?: { count: number | string }[] };
  return Number(channels[9]?.count ?? 0);
}

test.beforeAll(async () => {
  const { writer } = tokens();
  await request('user_list', {}, tokens().reader); // signs the reader up
  await request('channel_create', { name: BUSY, public: true }, getConfig().adminToken);
  await request('channel_join', { channel: BUSY }, writer);
  dm = (await request('dm_open', { username: `stats-reader-${test.info().project.name}` }, writer)).channel;
  // The page lists the ten busiest channels, and the specs before this one share the server.
  const more = Math.max(0, (await tenthBusiest()) + 5 - 40);
  for (let i = 0; i < more; i++) await request('send_message', { channel: BUSY, body: `more ${i}` }, writer);
  // Last, as the tests look for the newest one.
  for (let i = 0; i < 40; i++) await request('send_message', { channel: BUSY, body: `busy ${i}` }, writer);
  for (let i = 0; i < 41; i++) await request('send_message', { channel: dm, body: `direct ${i}` }, writer);
});

const stats = (page: Page) => page.getByRole('region', { name: 'Message statistics' });
const statsItem = (page: Page) => page.locator('.sf-sidebar__stats-item:visible');

async function openStandalone(page: Page, path: string, token = tokens().reader) {
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${token}` });
  await page.goto(`http://${getConfig().daemonAddr}${path}`);
}

/** What screen readers get from a chart: its data table. */
async function chartTotal(page: Page, name: RegExp): Promise<number> {
  const cells = stats(page).getByRole('table', { name }).locator('tbody td');
  await expect(cells.first()).toBeAttached();
  const values = await cells.allTextContents();
  return values.reduce((sum, v) => sum + (Number(v.replace(/\D/g, '')) || 0), 0);
}

test('opens from the sidebar, counts messages, and links to a channel', async ({ page }) => {
  await openStandalone(page, '/?channel=lounge');
  await expect(page.getByText('Welcome', { exact: false }).first()).toBeVisible();
  await statsItem(page).click();
  await expect(page).toHaveURL(/\/stats$/);
  await expect(statsItem(page)).toHaveAttribute('aria-current', 'page');
  await expect(page.locator('void-compose-input')).toHaveCount(0);

  const today = stats(page).locator('void-stat[label="Today"]');
  await expect(today).toBeVisible();
  const shown = Number((await today.getAttribute('value'))!.replace(/\D/g, ''));
  expect(shown).toBeGreaterThanOrEqual(81);
  for (const name of [/^Messages per day/, /^Messages per hour/]) {
    expect(await chartTotal(page, name), String(name)).toBeGreaterThanOrEqual(81);
  }
  const senders = await stats(page).getByRole('list', { name: /^Messages from people/ }).locator('.sf-stats__sender-count').allTextContents();
  expect(senders.reduce((sum, v) => sum + Number(v.replace(/\D/g, '')), 0)).toBeGreaterThanOrEqual(81);
  // Direct messages count, but are never listed.
  await expect(stats(page).getByRole('link', { name: `#${BUSY}` })).toBeVisible();
  await expect(stats(page).locator(`a[href*="${dm}"]`)).toHaveCount(0);

  await page.getByRole('radio', { name: '7 days' }).click();
  await expect(stats(page).getByRole('table', { name: 'Messages per day, last 7 days' }).locator('tbody tr')).toHaveCount(7);

  await stats(page).getByRole('link', { name: `#${BUSY}` }).click();
  await expect(page).toHaveURL(new RegExp(`\\?channel=${BUSY}`));
  await expect(page.getByText('busy 39')).toBeVisible();
  await page.goBack();
  await expect(stats(page)).toBeVisible();
});

test('opens from its own address, also after a reload', async ({ page }) => {
  await openStandalone(page, '/stats');
  await expect(stats(page).getByRole('link', { name: `#${BUSY}` })).toBeVisible();
  await page.reload();
  await expect(stats(page).getByRole('link', { name: `#${BUSY}` })).toBeVisible();
});

test('fits a narrow screen', async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 740 });
  await openStandalone(page, '/stats');
  await expect(stats(page).locator('void-stat').first()).toBeVisible();
  const overflow = await stats(page).evaluate((el) => el.scrollWidth - el.clientWidth);
  expect(overflow).toBeLessThanOrEqual(0);
});

test('StatsPageUsesFullAvailableWidth', async ({ page }) => {
  await page.setViewportSize({ width: 1920, height: 1080 });
  for (const [path, selector] of [
    ['/stats', '.sf-stats__content'],
    ['/chat/storage', '.sf-storage__content'],
  ] as const) {
    await openStandalone(page, path);
    const content = page.locator(selector);
    await expect(content).toBeVisible();
    const { width, available } = await content.evaluate((el) => {
      const parent = getComputedStyle(el.parentElement!);
      const padding = parseFloat(parent.paddingLeft) + parseFloat(parent.paddingRight);
      return { width: el.getBoundingClientRect().width, available: el.parentElement!.clientWidth - padding };
    });
    expect(available, `${path} has more room than the old 1280px cap`).toBeGreaterThan(1280);
    expect(Math.abs(width - available), `${path} fills it`).toBeLessThanOrEqual(1);
  }

  // The four charts stay two by two, without a gap in the second row.
  await openStandalone(page, '/stats');
  const cards = stats(page).locator('.sf-stats__grid > void-card:not(.sf-stats__channels)');
  await expect(cards).toHaveCount(4);
  const lefts = await cards.evaluateAll((els) => els.map((el) => Math.round(el.getBoundingClientRect().left)));
  expect(new Set(lefts).size).toBe(2);
});

test('StatsPageShowsPeakDayHorizontalSendersAndUniformGaps', async ({ page }) => {
  let empty = false;
  await routeUntilClosed(page, '**/api/v1/stats/messages**', (route) => {
    const json = busyStats(Number(new URL(route.request().url()).searchParams.get('days') ?? 30));
    if (empty) {
      json.daily = json.daily.map((d) => ({ ...d, count: 0 }));
      json.senders = { people: 0, agents: 0, services: 0 };
    }
    return route.fulfill({ json });
  });
  await page.setViewportSize({ width: 1440, height: 900 });
  await openStandalone(page, '/stats');
  await expect(stats(page).locator('.sf-stats__peak')).toHaveText(PEAK_LABEL);

  // One bar per row, all from the same left edge, as long as its share of the largest, with its count right after it.
  const { senders } = busyStats(30);
  const expected = [['People', senders.people], ['Agents', senders.agents], ['Services', senders.services]] as const;
  const rows = stats(page).getByRole('list', { name: /^Messages from people/ }).getByRole('listitem');
  await expect(rows).toHaveText(expected.map(([name, n]) => `${name}${n.toLocaleString('en-US')}`));
  const bars = await rows.evaluateAll((els) =>
    els.map((el) => {
      const box = (selector: string) => el.querySelector(selector)!.getBoundingClientRect();
      const [name, bar, value] = [box(':scope > span'), box('.sf-stats__sender-bar'), box('.sf-stats__sender-count')];
      const card = el.closest('void-card')!.getBoundingClientRect();
      return { top: bar.top, left: bar.left, width: bar.width, height: bar.height, nameGap: bar.left - name.right, countGap: value.left - bar.right, room: card.right - value.right };
    }),
  );
  const longest = Math.max(...bars.map((b) => b.width));
  expect(longest).toBeGreaterThan(200);
  for (const [i, bar] of bars.entries()) {
    expect(bar.left).toBeCloseTo(bars[0]!.left, 0);
    if (i > 0) expect(bar.top).toBeGreaterThan(bars[i - 1]!.top + bar.height);
    expect(Math.abs(bar.width - (longest * expected[i]![1]) / senders.agents)).toBeLessThanOrEqual(1);
    expect(bar.nameGap).toBeGreaterThan(0);
    expect(bar.countGap).toBeGreaterThan(0);
    expect(bar.countGap).toBeLessThanOrEqual(16);
    expect(bar.room).toBeGreaterThan(0);
  }

  for (const part of ['content', 'totals', 'grid']) {
    const locator = stats(page).locator(`.sf-stats__${part}`);
    await expect(locator, part).toHaveCSS('row-gap', '24px');
    await expect(locator, part).toHaveCSS('column-gap', '24px');
  }

  empty = true;
  await page.getByRole('radio', { name: '7 days' }).click();
  await expect(stats(page).getByRole('table', { name: 'Messages per day, last 7 days' })).toBeAttached();
  await expect(stats(page).locator('.sf-stats__peak')).toHaveCount(0);
  await expect(rows).toHaveText(['People0', 'Agents0', 'Services0']);
});

for (const scopeVoidable of [false, true]) {
  test(`works in Scope${scopeVoidable ? ' on the Voidable it ships' : ''}`, async ({ page }) => {
    const errors = await openScopeHost(page, { scopeVoidable, token: tokens().reader });
    await statsItem(page).click();
    await expect(page).toHaveURL(/\/forts\/home\/chat\/stats$/);
    await expect(stats(page).locator('void-stat[label="Today"]')).toBeVisible();
    expect(await chartTotal(page, /^Messages per day/)).toBeGreaterThanOrEqual(81);
    await page.reload();
    await expect(stats(page).locator('void-stat[label="Today"]')).toBeVisible();
    await stats(page).getByRole('link', { name: `#${BUSY}` }).click();
    await expect(page.getByText('busy 39')).toBeVisible();
    expect(errors).toEqual([]);
  });
}
