// Channels grouped in team sections, with 1,200 users and agents, 100 teams and 700+ channels.
import { test, expect, type Locator, type Page } from '@playwright/test';
import { mkdirSync } from 'fs';
import { join } from 'path';
import type { Channel } from '@workfort/sharkfin-client';
import { NO_TEAM_CHANNELS, teamData } from '../team-data';
import { getConfig, openScopeHost } from './scope-host';
import { textX } from './sidebar-metrics';

/** Set to a directory to save pictures of the sidebar in both color schemes. */
const SHOTS = process.env.TEAM_SHOTS;
const data = teamData();
const generated = new Set(data.channels.map((c) => c.name));
const idOf = (slug: string) => data.teams.find((t) => t.slug === slug)?.id ?? slug;

type Counts = Record<string, [unread: number, mentions: number]>;
interface World {
  channels: Channel[];
  counts: Counts;
  /** Leaves out the daemon's lounge, which has no team. */
  noLounge?: boolean;
}
interface Frame {
  type?: string;
  d?: any;
  ref?: string;
  ok?: boolean;
}

/** Answers for the generated teams, channels and users in place of the daemon, which keeps none of them. */
async function addTeams(page: Page, world: Partial<World> = {}): Promise<World> {
  const state: World = { channels: data.channels, counts: {}, ...world };
  await page.routeWebSocket(/\/ws(\?|$)/, (ws) => {
    const server = ws.connectToServer();
    const asked = new Map<string, string>();
    ws.onMessage((raw) => {
      const msg = JSON.parse(String(raw)) as Frame;
      if (msg.ref && msg.type) asked.set(msg.ref, msg.type);
      const channel = String(msg.d?.channel ?? '');
      if (generated.has(channel)) {
        if (msg.type === 'mark_read') delete state.counts[channel];
        const d = msg.type === 'history' ? { messages: [] } : {};
        ws.send(JSON.stringify({ ref: msg.ref, ok: true, type: msg.type, d }));
        return;
      }
      server.send(raw);
    });
    server.onMessage((raw) => {
      const msg = JSON.parse(String(raw)) as Frame;
      const type = msg.ref ? asked.get(msg.ref) : undefined;
      if (msg.ok && type === 'capabilities') msg.d.teams = data.myTeams;
      if (msg.ok && type === 'user_list') msg.d.users = [...(msg.d.users ?? []), ...data.users];
      if (msg.ok && type === 'channel_list') {
        // The daemon's own channels depend on which specs ran before: leave only the lounge.
        const lounge = (msg.d.channels ?? []).filter((c: Channel) => c.name === 'lounge' && !state.noLounge);
        msg.d.channels = [...lounge, ...state.channels.map(({ parentName, ...c }) => ({ ...c, parent_name: parentName }))];
      }
      if (msg.ok && type === 'unread_counts') {
        msg.d.counts = Object.entries(state.counts).map(([channel, [unread_count, mention_count]]) => ({
          channel,
          type: 'channel',
          unread_count,
          mention_count,
        }));
      }
      ws.send(JSON.stringify(msg));
    });
  });
  return state;
}

/** Fetches everything again, as coming back to the window does. */
async function refresh(page: Page) {
  // Two of these within half a second count as one.
  await page.waitForTimeout(600);
  await page.evaluate(() => window.dispatchEvent(new Event('focus')));
}

const shown = (scope: Page | Locator, selector: string) => scope.locator(selector).filter({ visible: true });
const sidebarOf = (page: Page) => shown(page, '.sf-standalone__sidebar .sf-sidebar');
const team = (scope: Locator, slug: string) => scope.locator(`[data-team="${idOf(slug)}"]`);
const chevron = (scope: Locator, slug: string) => team(scope, slug).locator('.sf-team__head .sf-channel__chevron');
const row = (scope: Locator, name: string) => scope.locator(`[data-channel="${name}"]`);
const titles = (scope: Locator) => scope.locator('.sf-team__head h3').allTextContents();
const isOpen = (scope: Locator, slug: string, open: boolean) =>
  expect(chevron(scope, slug)).toHaveAttribute('aria-expanded', String(open));
const search = (scope: Locator, term: string) => scope.locator('void-input input').first().fill(term);

async function openStandalone(page: Page, channel = 'cobalt-1-dev') {
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${getConfig().aliceToken}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  await expect(page.locator(`.sf-standalone__sidebar [data-channel="${channel}"]`)).toBeAttached({ timeout: 15_000 });
  return sidebarOf(page);
}

async function shoot(page: Page, file: string) {
  if (!SHOTS) return;
  mkdirSync(SHOTS, { recursive: true });
  for (const theme of ['dark', 'light'] as const) {
    await page.emulateMedia({ colorScheme: theme });
    await page.evaluate((t) => (document.documentElement.dataset.theme = t), theme);
    // Past the color transitions.
    await page.waitForTimeout(500);
    await page.screenshot({ path: join(SHOTS, `${test.info().project.name}-${file}-${theme}.png`) });
  }
}

const BUSY: Counts = {
  'harbor-1-general': [7, 0],
  'onyx-1-dev-triage': [3, 2],
  'cobalt-1-design': [4, 0],
  everyone: [2, 0],
};

test('the current team is open, the others closed with their counts, and choices are remembered', async ({ page }) => {
  await addTeams(page, { counts: { ...BUSY } });
  const sidebar = await openStandalone(page);
  await expect.poll(() => titles(sidebar)).toEqual([
    'Onyx 1', 'Cobalt 1', 'Harbor 1', 'Atlas 1', 'Beacon 1', 'Delta 1', 'Ember 1', 'Fjord 1', 'Other channels',
  ]);
  await expect(sidebar.locator('.sf-team .sf-channel__chevron[aria-expanded="true"]').first()).toBeVisible();
  await expect(sidebar.locator('.sf-team__head .sf-channel__chevron[aria-expanded="true"]')).toHaveCount(1);
  await isOpen(sidebar, 'cobalt-1', true);
  await expect(team(sidebar, 'onyx-1').locator('void-badge')).toHaveText('@2');
  await expect(team(sidebar, 'harbor-1').locator('void-badge')).toHaveText('7');
  await expect(team(sidebar, 'none').locator('void-badge')).toHaveText('2');
  await shoot(page, 'desktop');

  await chevron(sidebar, 'atlas-1').click();
  await expect(row(sidebar, 'atlas-1-dev-triage')).toBeVisible();
  // The heading works too, not only its small chevron.
  await team(sidebar, 'cobalt-1').locator('h3').click();
  await expect(row(sidebar, 'cobalt-1-dev')).toHaveCount(0);
  await page.reload();
  await isOpen(sidebar, 'atlas-1', true);
  await isOpen(sidebar, 'cobalt-1', false);
  await isOpen(sidebar, 'harbor-1', false);
});

test('a link and the quick switcher open the section of their channel and show it', async ({ page }) => {
  await addTeams(page);
  const sidebar = await openStandalone(page, 'quartz-4-releases');
  await isOpen(sidebar, 'quartz-4', true);
  await expect(row(sidebar, 'quartz-4-releases')).toHaveAttribute('aria-current', 'page');
  await expect(row(sidebar, 'quartz-4-releases')).toBeInViewport({ ratio: 0.95 });

  await page.keyboard.press('Control+k');
  await page.locator('void-dialog[open] input').first().fill('meridian-1-dev-nightly');
  await page.keyboard.press('Enter');
  await isOpen(sidebar, 'meridian-1', true);
  await expect(row(sidebar, 'meridian-1-dev-nightly')).toBeInViewport({ ratio: 0.95 });
});

test('"Show more" starts where the channel rows do', async ({ page }) => {
  await addTeams(page);
  const sidebar = await openStandalone(page, 'atlas-1-dev');
  const hashX = (await row(sidebar, 'atlas-1-dev').locator('.sf-channel__hash').boundingBox())!.x;
  for (const name of ['Show 42 more channels', 'Show 95 more teams']) {
    const button = sidebar.getByRole('button', { name });
    await expect(button).toBeVisible();
    expect(Math.abs((await textX(button)) - hashX), name).toBeLessThanOrEqual(1);
  }
});

test('"Show more" reaches the other channels and teams', async ({ page }) => {
  await addTeams(page);
  const sidebar = await openStandalone(page, 'atlas-1-dev');
  await expect(row(sidebar, 'atlas-1-topic-40')).toHaveCount(0);
  await sidebar.getByRole('button', { name: 'Show 42 more channels' }).click();
  await expect(row(sidebar, 'atlas-1-topic-40')).toBeVisible();
  await sidebar.getByRole('button', { name: 'Show 95 more teams' }).click();
  await expect(sidebar.locator('.sf-team')).toHaveCount(101);
  await expect(sidebar.getByRole('button', { name: /more teams/ })).toHaveCount(0);
  expect((await titles(sidebar)).at(-1)).toBe('Other channels');
});

test('search finds every channel, grouped by team', async ({ page }) => {
  await addTeams(page);
  const sidebar = await openStandalone(page);
  await search(sidebar, 'releases');
  await expect(sidebar.locator('.sf-team')).toHaveCount(100);
  await expect(sidebar.locator('.sf-team [data-channel]')).toHaveCount(100);
  await shoot(page, 'search');
  await search(sidebar, 'tundra-5-dev-n');
  await expect(sidebar.locator('.sf-team [data-channel]')).toHaveCount(2);
  await row(sidebar, 'tundra-5-dev-nightly').click();
  await search(sidebar, '');
  await expect(row(sidebar, 'tundra-5-dev-nightly')).toHaveAttribute('aria-current', 'page');
  await isOpen(sidebar, 'tundra-5', true);
  await isOpen(sidebar, 'atlas-1', false);
});

test('sections stay put under the pointer and the focus, and move once both are gone', async ({ page }) => {
  const world = await addTeams(page);
  const sidebar = await openStandalone(page);
  const before = await titles(sidebar);
  const target = team(sidebar, 'ember-1').locator('.sf-team__head');
  await target.hover();
  const at = await target.boundingBox();
  world.counts = { 'nimbus-1-dev': [3, 1], 'ember-1-dev': [2, 0], 'cobalt-1-general': [1, 0] };
  await refresh(page);
  await expect(target.locator('void-badge'), 'the counts are current').toHaveText('2');
  expect(await titles(sidebar)).toEqual(before);
  expect(await target.boundingBox()).toEqual(at);
  await target.click();
  await isOpen(sidebar, 'ember-1', true);
  expect(await titles(sidebar)).toEqual(before);

  // The pointer leaves, the keyboard focus is still there.
  await chevron(sidebar, 'ember-1').focus();
  await page.mouse.move(900, 300);
  world.counts = { ...world.counts, 'delta-1-dev': [5, 5] };
  await refresh(page);
  await expect(team(sidebar, 'delta-1').locator('void-badge')).toHaveText('@5');
  expect(await titles(sidebar)).toEqual(before);

  await page.locator('void-compose-input').first().click();
  await expect.poll(async () => (await titles(sidebar)).slice(0, 4)).toEqual(['Delta 1', 'Nimbus 1', 'Cobalt 1', 'Ember 1']);
});

test('the keyboard opens and closes sections and shows more', async ({ page }) => {
  await addTeams(page);
  const sidebar = await openStandalone(page);
  await chevron(sidebar, 'atlas-1').focus();
  await page.keyboard.press('Enter');
  await isOpen(sidebar, 'atlas-1', true);
  await expect(chevron(sidebar, 'atlas-1')).toBeFocused();
  await page.keyboard.press('Space');
  await isOpen(sidebar, 'atlas-1', false);
  await page.keyboard.press('Enter');
  await isOpen(sidebar, 'atlas-1', true);

  const more = sidebar.getByRole('button', { name: 'Show 42 more channels' });
  await more.focus();
  await page.keyboard.press('Enter');
  await expect(row(sidebar, 'atlas-1-ops'), 'the focus goes on at the first new channel').toBeFocused();

  await sidebar.getByRole('button', { name: 'Show 95 more teams' }).focus();
  await page.keyboard.press('Enter');
  await expect(sidebar.locator('.sf-team')).toHaveCount(101);
  await expect(chevron(sidebar, 'fjord-1'), 'and at the first new team').toBeFocused();
});

test('Alt+Down goes on to the next team', async ({ page }) => {
  await addTeams(page);
  const sidebar = await openStandalone(page, 'cobalt-1-releases');
  // Cobalt was opened last, so it is first; then A to Z.
  for (const slug of ['atlas-1', 'beacon-1']) {
    const last = slug === 'atlas-1' ? 47 : 7;
    await page.keyboard.press('Alt+ArrowDown');
    await expect(row(sidebar, `${slug}-design`)).toHaveAttribute('aria-current', 'page');
    for (let i = 1; i < last; i++) await page.keyboard.press('Alt+ArrowDown');
  }
  await expect(row(sidebar, 'beacon-1-releases')).toHaveAttribute('aria-current', 'page');
});

const atlas = data.channels.filter((c) => c.team?.slug === 'atlas-1');

test('one team next to channels without a team: a section for each', async ({ page }) => {
  const channels = data.channels.filter((c) => !c.team || c.team.slug === 'atlas-1');
  await addTeams(page, { channels, counts: { everyone: [2, 0] } });
  const sidebar = await openStandalone(page, 'atlas-1-general');
  await expect(sidebar.locator('.sf-team__head h3')).toHaveText(['Atlas 1', 'Other channels']);
  await expect(sidebar.getByRole('heading', { name: 'Channels', exact: true })).toHaveCount(0);
  await isOpen(sidebar, 'atlas-1', true);
  await isOpen(sidebar, 'none', false);
  await expect(team(sidebar, 'none').locator('.sf-team__head void-badge')).toHaveText('2');

  await chevron(sidebar, 'none').click();
  for (const name of [...NO_TEAM_CHANNELS, 'lounge']) await expect(row(team(sidebar, 'none'), name)).toBeVisible();
  await expect(team(sidebar, 'none').locator('[data-channel^="atlas-"]')).toHaveCount(0);
  await shoot(page, 'one-team-and-other');

  await chevron(sidebar, 'atlas-1').click();
  await isOpen(sidebar, 'atlas-1', false);
  await expect(row(sidebar, 'atlas-1-general')).toHaveCount(0);
});

for (const [name, world] of Object.entries({
  'only one team': { channels: atlas, noLounge: true },
  'no team data': { channels: data.channels.slice(0, 60).map(({ team: _, ...c }) => c) },
})) {
  test(`${name}: the plain list, without team headings`, async ({ page }) => {
    await addTeams(page, { ...world, counts: { 'atlas-1-dev-triage': [2, 1] } });
    const sidebar = await openStandalone(page, 'atlas-1-general');
    await expect(sidebar.locator('.sf-team')).toHaveCount(0);
    await expect(sidebar.getByRole('heading', { name: 'Channels', exact: true })).toBeVisible();
    await expect(sidebar.locator('[data-channel]')).toHaveCount(world.channels.length + ('noLounge' in world ? 0 : 1));
    if (name === 'only one team') await shoot(page, 'single-team');
  });
}

test('at 180 px long names give way to the counts', async ({ page }) => {
  const channels = data.channels.map((c) =>
    c.team?.slug === 'onyx-1' ? { ...c, team: { ...c.team, name: 'Onyx customer support and field operations' } } : c,
  );
  await page.addInitScript(() => localStorage.setItem('sharkfin:sidebar-width', '180'));
  await addTeams(page, { channels, counts: { ...BUSY } });
  const sidebar = await openStandalone(page);
  await expect(team(sidebar, 'onyx-1').locator('void-badge')).toHaveText('@2');
  const box = (await sidebar.boundingBox())!;
  for (const badge of await shown(sidebar, 'void-badge').all()) {
    const b = (await badge.boundingBox())!;
    expect(b.x + b.width).toBeLessThanOrEqual(box.x + box.width);
  }
  expect((await team(sidebar, 'onyx-1').locator('h3').boundingBox())!.height).toBeLessThan(24);
  await shoot(page, '180px');
});

test('the phone drawer has the same sections', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await addTeams(page, { counts: { ...BUSY } });
  await openStandalone(page).catch(() => {});
  await page.locator('.sf-standalone__menu-btn').click();
  const sidebar = shown(page, 'void-drawer .sf-sidebar');
  await isOpen(sidebar, 'cobalt-1', true);
  await chevron(sidebar, 'atlas-1').click();
  await expect(row(sidebar, 'atlas-1-general')).toBeVisible();
  await chevron(sidebar, 'atlas-1').click();
  await expect(row(sidebar, 'atlas-1-general')).toHaveCount(0);
  await shoot(page, '390px');
});

test('Scope\'s sidebar has the same sections', async ({ page }) => {
  await addTeams(page, { counts: { ...BUSY } });
  await openScopeHost(page, { channel: 'cobalt-1-dev' });
  const sidebar = shown(page, '#sidebar .sf-sidebar');
  await isOpen(sidebar, 'cobalt-1', true);
  await isOpen(sidebar, 'harbor-1', false);
  await expect(team(sidebar, 'onyx-1').locator('void-badge')).toHaveText('@2');
  await shoot(page, 'scope');
});

test('loading and searching 700+ channels stays smooth', async ({ page }) => {
  await addTeams(page, { counts: { ...BUSY } });
  const sidebar = await openStandalone(page);
  const loaded = await page.evaluate(() => performance.now());
  /** Time from typing to the frame that shows the results. */
  const searched = (term: string) =>
    sidebar.locator('void-input').first().evaluate(async (el, value) => {
      const input = el.shadowRoot?.querySelector('input') ?? el.querySelector('input')!;
      const start = performance.now();
      input.value = value;
      input.dispatchEvent(new InputEvent('input', { bubbles: true, composed: true }));
      await new Promise((r) => requestAnimationFrame(() => setTimeout(r)));
      return Math.round(performance.now() - start);
    }, term);
  const times: Record<string, number> = { loaded: Math.round(loaded) };
  // One letter matches most channels: the worst case. Then what someone types.
  for (const term of ['e', 're', 'rel', 'releases', '']) {
    times[`search "${term}"`] = await searched(term);
    if (term === 'e') expect(await sidebar.locator('.sf-team [data-channel]').count()).toBeGreaterThan(500);
  }
  const all = sidebar.getByRole('button', { name: /more teams/ });
  const start = Date.now();
  await all.click();
  await expect(sidebar.locator('.sf-team')).toHaveCount(101);
  times['all teams'] = Date.now() - start;
  console.log(`${test.info().project.name}: ${JSON.stringify(times)}`);
  expect(times['search "releases"']).toBeLessThan(500);
  expect(times['search "e"']).toBeLessThan(2000);
});
