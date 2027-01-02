// Channels grouped in team sections, with 1,200 users and agents, 100 teams and 700+ channels.
import { test, expect, type Locator, type Page } from '@playwright/test';
import { mkdirSync } from 'fs';
import { join } from 'path';
import type { Channel, DM } from '@workfort/sharkfin-client';
import { NO_TEAM_CHANNELS, teamData } from '../team-data';
import { getConfig, openScopeHost } from './scope-host';
import { textX } from './sidebar-metrics';
import { installPreferences } from './host-bridges';

/** Set to a directory to save pictures of the sidebar in both color schemes. */
const SHOTS = process.env.TEAM_SHOTS;
const data = teamData();
const generated = new Set(data.channels.map((c) => c.name));
const idOf = (slug: string) => data.teams.find((t) => t.slug === slug)?.id ?? slug;

type Counts = Record<string, [unread: number, mentions: number]>;
interface World {
  channels: Channel[];
  counts: Counts;
  /** In place of the daemon's direct messages. */
  dms?: DM[];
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
      if (generated.has(channel) || state.dms?.some((d) => d.channel === channel)) {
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
      if (msg.ok && type === 'dm_list' && state.dms) msg.d.dms = state.dms;
      if (msg.ok && type === 'unread_counts') {
        msg.d.counts = Object.entries(state.counts).map(([channel, [unread_count, mention_count]]) => ({
          channel,
          type: generated.has(channel) ? 'channel' : 'dm',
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
const mentions = (scope: Locator) => scope.locator('[data-section="mentions"]');
const names = (scope: Locator) =>
  scope.locator('[data-channel]').evaluateAll((rows) => rows.map((r) => (r as HTMLElement).dataset.channel));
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
  await installPreferences(page);
  await addTeams(page, { counts: { ...BUSY } });
  const sidebar = await openStandalone(page);
  await expect.poll(() => titles(sidebar)).toEqual([
    'Atlas 1', 'Beacon 1', 'Cobalt 1', 'Delta 1', 'Ember 1', 'Harbor 1', 'Onyx 1', 'Other channels',
  ]);
  await expect(sidebar.locator('.sf-team .sf-channel__chevron[aria-expanded="true"]').first()).toBeVisible();
  await expect(sidebar.locator('.sf-team__head .sf-channel__chevron[aria-expanded="true"]')).toHaveCount(1);
  await isOpen(sidebar, 'cobalt-1', true);
  expect(await names(mentions(sidebar))).toEqual(['onyx-1-dev-triage']);
  await expect(row(sidebar, 'onyx-1-dev-triage').locator('void-badge')).toHaveText(['3', '@2']);
  await expect(team(sidebar, 'onyx-1').locator('void-badge'), 'its closed team counts it too').toHaveText('3');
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

test('new messages and opened channels move no team and no channel, mentions are repeated on top until read', async ({ page }) => {
  const world = await addTeams(page);
  const sidebar = await openStandalone(page);
  const before = await titles(sidebar);
  const cobalt = await names(team(sidebar, 'cobalt-1'));
  await expect(mentions(sidebar)).toHaveCount(0);

  world.counts = { 'ember-1-dev': [2, 0], 'cobalt-1-releases': [1, 0], 'cobalt-1-dev-triage': [6, 0] };
  await refresh(page);
  await expect(team(sidebar, 'ember-1').locator('void-badge')).toHaveText('2');
  await expect(row(sidebar, 'cobalt-1-dev-triage').locator('void-badge')).toHaveText('6');
  expect(await titles(sidebar)).toEqual(before);
  // An unread channel that was behind "Show more" is listed at its place, here the last.
  expect(await names(team(sidebar, 'cobalt-1'))).toEqual([...cobalt, 'cobalt-1-releases']);

  world.counts = { ...world.counts, 'nimbus-1-dev-triage': [3, 1], 'cobalt-1-general': [1, 1] };
  await refresh(page);
  await expect(mentions(sidebar).locator('[data-channel]')).toHaveCount(2);
  expect(await names(mentions(sidebar))).toEqual(['cobalt-1-general', 'nimbus-1-dev-triage']);
  expect(await names(team(sidebar, 'cobalt-1')), 'still in its team').toEqual([...cobalt, 'cobalt-1-releases']);
  // Another team with something unread is listed after the person's own.
  const withNimbus = [...before.slice(0, -1), 'Nimbus 1', 'Other channels'];
  expect(await titles(sidebar)).toEqual(withNimbus);

  // Reading one takes away only its row in Mentions.
  await row(mentions(sidebar), 'cobalt-1-general').click();
  await expect(row(team(sidebar, 'cobalt-1'), 'cobalt-1-general')).toHaveAttribute('aria-current', 'page');
  await expect(mentions(sidebar).locator('[data-channel]')).toHaveCount(1);
  expect(await names(mentions(sidebar))).toEqual(['nimbus-1-dev-triage']);
  expect(await names(team(sidebar, 'cobalt-1'))).toEqual([...cobalt, 'cobalt-1-releases']);
  await row(mentions(sidebar), 'nimbus-1-dev-triage').click();
  await expect(mentions(sidebar)).toHaveCount(0);
  await isOpen(sidebar, 'nimbus-1', true);
  expect(await titles(sidebar)).toEqual(withNimbus);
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
  const sidebar = await openStandalone(page, 'atlas-1-topic-40');
  for (const slug of ['beacon-1', 'cobalt-1']) {
    await page.keyboard.press('Alt+ArrowDown');
    await expect(row(sidebar, `${slug}-design`)).toHaveAttribute('aria-current', 'page');
    for (let i = 1; i < 7; i++) await page.keyboard.press('Alt+ArrowDown');
    await expect(row(sidebar, `${slug}-releases`)).toHaveAttribute('aria-current', 'page');
  }
});

const PEERS = ['zoe', 'milo', 'Bea', 'ana', 'theo', 'kim'];
const dmOf = (peer: string): DM => ({ channel: `order-dm-${peer}`, participants: ['alice', peer], starred: peer === 'theo' });
/** Mentions, stars and unread messages in channels, and unread DMs. */
const orderWorld = (): Partial<World> => ({
  channels: data.channels.map((c) =>
    ['delta-1-ops', 'beacon-1-design', 'atlas-1-dev'].includes(c.name) ? { ...c, starred: true } : c,
  ),
  dms: PEERS.map(dmOf),
  counts: {
    ...BUSY,
    'beacon-1-design': [2, 1],
    'delta-1-ops': [5, 0],
    'order-dm-zoe': [1, 0],
    'order-dm-Bea': [3, 1],
  },
});

async function checkOrder(page: Page, sidebar: Locator, shot: string) {
  await expect(mentions(sidebar).locator('[data-channel]')).toHaveCount(2);
  expect(await names(mentions(sidebar))).toEqual(['beacon-1-design', 'onyx-1-dev-triage']);
  expect(await names(sidebar.locator('[data-section="starred"]'))).toEqual([
    'atlas-1-dev', 'beacon-1-design', 'delta-1-ops',
  ]);
  await expect(row(sidebar, 'delta-1-ops').locator('void-badge')).toHaveText('5');
  expect(await names(team(sidebar, 'cobalt-1'))).toEqual([
    'cobalt-1-design', 'cobalt-1-dev', 'cobalt-1-dev-nightly', 'cobalt-1-dev-triage', 'cobalt-1-general',
  ]);
  const permanent = await names(sidebar.locator('[data-section="starred"], [data-section="teams"]'));
  expect(new Set(permanent).size, 'every channel once below the mentions').toBe(permanent.length);
  await shoot(page, `${shot}-channels`);

  await sidebar.getByRole('tab', { name: 'DMs' }).click();
  const section = (key: string) => sidebar.locator(`[data-section="${key}"]`);
  await expect(section('unread-dms').locator('.sf-dm__name')).toHaveText(['Bea', 'zoe']);
  await expect(section('dms').locator('.sf-dm__name')).toHaveText(['ana', 'kim', 'milo', 'theo']);
  for (const key of ['unread-dms', 'dms']) {
    const heading = await section(key).locator('h3').evaluate((h) => {
      const range = document.createRange();
      range.selectNodeContents(h);
      return range.getBoundingClientRect().x;
    });
    const avatar = (await section(key).locator('.sf-dm__avatar').first().boundingBox())!.x;
    expect(Math.abs(heading - avatar), `the ${key} heading starts where its rows do`).toBeLessThan(1.5);
  }
  await shoot(page, `${shot}-dms`);
}

test('every list is A to Z below the mentions and the unread DMs', async ({ page }) => {
  await addTeams(page, orderWorld());
  await checkOrder(page, await openStandalone(page), 'order');
});

test('Scope\'s sidebar has the same order', async ({ page }) => {
  await addTeams(page, orderWorld());
  await openScopeHost(page, { channel: 'cobalt-1-dev' });
  await checkOrder(page, shown(page, '#sidebar .sf-sidebar'), 'order-scope');
});

test('Alt+Up and Alt+Down follow the order of the sidebar', async ({ page }) => {
  await addTeams(page, { ...orderWorld(), counts: { 'onyx-1-dev-triage': [3, 2], 'order-dm-zoe': [1, 0] } });
  // The last of the starred channels.
  const sidebar = await openStandalone(page, 'delta-1-ops');
  const isCurrent = (name: string) => expect(row(sidebar, name)).toHaveAttribute('aria-current', 'page');
  await page.keyboard.press('Alt+ArrowUp');
  await isCurrent('beacon-1-design');
  await page.keyboard.press('Alt+ArrowUp');
  await isCurrent('atlas-1-dev');

  // Mentions only repeats channels, so up from the first starred channel is the last DM.
  await page.keyboard.press('Alt+ArrowUp');
  const dm = (peer: string) => sidebar.locator('.sf-dm-item').filter({ hasText: peer });
  await expect(dm('theo')).toHaveAttribute('aria-current', 'page');
  // zoe is unread, so listed before the others.
  for (const peer of ['milo', 'kim', 'Bea', 'ana', 'zoe']) {
    await page.keyboard.press('Alt+ArrowUp');
    await expect(dm(peer)).toHaveAttribute('aria-current', 'page');
  }
  await expect(sidebar.locator('[data-section="unread-dms"]')).toHaveCount(0);
  expect(await names(mentions(sidebar)), 'the mention was passed over').toEqual(['onyx-1-dev-triage']);
});

/** The rows below Mentions: name and whether nested under a parent. */
const permanentRows = (sidebar: Locator) =>
  sidebar
    .locator(':is([data-section="starred"], [data-section="channels"], [data-section="teams"]) [data-channel]')
    .evaluateAll((rows) =>
      rows.map((r) => `${r.classList.contains('sf-channel-item--child') ? '- ' : ''}${(r as HTMLElement).dataset.channel}`),
    );
const repeatedIds = (page: Page) =>
  page.evaluate(() => {
    const ids = [...document.querySelectorAll('.sf-sidebar [id]')].filter((el) => el.checkVisibility()).map((el) => el.id);
    return ids.filter((id, i) => ids.indexOf(id) !== i);
  });

for (const layout of ['teams', 'plain'] as const) {
  for (const screen of ['desktop', 'phone'] as const) {
    test(`${layout}, ${screen}: a mention repeats a channel on top, and no other row moves`, async ({ page }) => {
      const starred = ['atlas-1-design', 'atlas-1-ops', 'atlas-1-releases'];
      const channels = data.channels
        .filter((c) => layout === 'teams' || c.team?.slug === 'atlas-1')
        .map((c) => (starred.includes(c.name) ? { ...c, starred: true } : c));
      const world = await addTeams(page, { channels, noLounge: true });
      if (screen === 'phone') await page.setViewportSize({ width: 390, height: 844 });
      await openStandalone(page, 'atlas-1-general');
      /** On a phone, picking a channel closes the drawer. */
      const openDrawer = async () => {
        if (screen === 'desktop') return;
        await expect(sidebar).toHaveCount(0);
        await page.locator('.sf-standalone__menu-btn').click();
      };
      const sidebar = screen === 'phone' ? shown(page, 'void-drawer .sf-sidebar') : sidebarOf(page);
      await openDrawer();
      await expect(row(sidebar, 'atlas-1-ops')).toBeVisible();
      const quiet = await permanentRows(sidebar);
      expect(quiet.slice(0, 3)).toEqual(starred);
      expect(quiet).toEqual(expect.arrayContaining(['atlas-1-dev', '- atlas-1-dev-nightly', '- atlas-1-dev-triage']));

      world.counts = { 'atlas-1-ops': [2, 1], 'atlas-1-dev': [1, 1] };
      await refresh(page);
      await expect(mentions(sidebar).locator('[data-channel]')).toHaveCount(2);
      expect(await names(mentions(sidebar))).toEqual(['atlas-1-dev', 'atlas-1-ops']);
      expect(await permanentRows(sidebar)).toEqual(quiet);
      for (const name of ['atlas-1-dev', 'atlas-1-ops']) await expect(row(sidebar, name)).toHaveCount(2);
      expect(await repeatedIds(page)).toEqual([]);
      await shoot(page, `mentions-${layout}-${screen}-before`);

      // One read from its row in Mentions, the other from its permanent row.
      await row(mentions(sidebar), 'atlas-1-ops').click();
      await expect(page.locator('.sf-main__channel-name')).toContainText('atlas-1-ops');
      await openDrawer();
      await expect(mentions(sidebar).locator('[data-channel]')).toHaveCount(1);
      await expect(row(sidebar, 'atlas-1-ops')).toHaveCount(1);
      expect(await permanentRows(sidebar)).toEqual(quiet);
      await sidebar.locator('[data-channel="atlas-1-dev"]:not([data-section="mentions"] *)').click();
      await expect(page.locator('.sf-main__channel-name')).toContainText('atlas-1-dev');
      await openDrawer();
      await expect(mentions(sidebar)).toHaveCount(0);
      expect(await permanentRows(sidebar)).toEqual(quiet);
      await shoot(page, `mentions-${layout}-${screen}-after`);
    });
  }
}

test('a link shows the permanent row of a channel with mentions, not the one in Mentions', async ({ page }) => {
  await addTeams(page, { counts: { 'cobalt-1-dev': [1, 1] } });
  const sidebar = await openStandalone(page, 'atlas-1-dev');
  await sidebar.getByRole('button', { name: 'Show 42 more channels' }).click();
  await expect(row(mentions(sidebar), 'cobalt-1-dev')).toBeInViewport();
  const permanent = row(team(sidebar, 'cobalt-1'), 'cobalt-1-dev');
  await expect(permanent).toHaveCount(0);
  await page.keyboard.press('Control+k');
  await page.locator('void-dialog[open] input').first().fill('cobalt-1-dev');
  await page.keyboard.press('Enter');
  await expect(permanent).toHaveAttribute('aria-current', 'page');
  await expect(permanent).toBeInViewport({ ratio: 0.95 });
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
    await expect(sidebar.locator('[data-channel]')).toHaveCount(
      // One is listed in Mentions as well.
      world.channels.length + 1 + ('noLounge' in world ? 0 : 1),
    );
    if (name === 'only one team') await shoot(page, 'single-team');
  });
}

test('at 180 px long names give way to the counts', async ({ page }) => {
  const channels = data.channels.map((c) =>
    c.team?.slug === 'onyx-1' ? { ...c, team: { ...c.team, name: 'Onyx customer support and field operations' } } : c,
  );
  await installPreferences(page, { sidebarWidth: 180 });
  await addTeams(page, { channels, counts: { ...BUSY, 'onyx-1-general': [12, 0] } });
  const sidebar = await openStandalone(page);
  await expect(team(sidebar, 'onyx-1').locator('void-badge')).toHaveText('15');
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
  await expect(row(mentions(sidebar), 'onyx-1-dev-triage')).toBeVisible();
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
