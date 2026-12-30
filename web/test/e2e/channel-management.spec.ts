// Creating a channel in a team, setting its team, moving it under a parent and back, and its aliases, all in the UI.
import { test, expect, type Locator, type Page } from '@playwright/test';
import { mkdirSync } from 'fs';
import { join } from 'path';
import WebSocket from 'ws';
import { teamData } from '../team-data';
import { getConfig, openScopeHost } from './scope-host';

// Wide enough for the channel's actions to be buttons in its header, not one menu.
test.use({ viewport: { width: 1440, height: 720 } });

/** Set to a directory to save pictures of the dialogs in both color schemes. */
const SHOTS = process.env.CHANNEL_SHOTS;
/** NARROW_WIDTH of channel-header.tsx: up to this window width the header's actions are in one menu. */
const NARROW = 1360;

async function savePictures(page: Page, name: string) {
  if (!SHOTS) return;
  mkdirSync(SHOTS, { recursive: true });
  for (const theme of ['dark', 'light'] as const) {
    await page.emulateMedia({ colorScheme: theme });
    await page.evaluate((t) => (document.documentElement.dataset.theme = t), theme);
    // Past the color transitions.
    await page.waitForTimeout(400);
    await page.screenshot({ path: join(SHOTS, `${name}-${theme}.png`) });
  }
}

async function session(token: string) {
  const ws = new WebSocket(`ws://${getConfig().daemonAddr}/ws`, { headers: { Authorization: `Bearer ${token}` } });
  await new Promise<void>((resolve, reject) => {
    ws.once('open', () => resolve());
    ws.once('error', reject);
  });
  let ref = 0;
  const request = (type: string, d: object = {}) =>
    new Promise<any>((resolve, reject) => {
      const id = `cm-${++ref}`;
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

let run = '';
/** In the team "workfort" of the fake Hive. */
let home = '';
/** Without a team. */
let loose = '';

test.beforeEach(async ({}, testInfo) => {
  run = `${testInfo.project.name.slice(0, 2)}${Date.now().toString(36)}`;
  home = `cm-home-${run}`;
  loose = `cm-loose-${run}`;
  const admin = await session(getConfig().adminToken);
  await admin.request('channel_create', { name: home, public: true, team: 'workfort' });
  await admin.request('channel_create', { name: loose, public: true });
  admin.close();
});

// Other specs count the rows of the admin's sidebar.
test.afterEach(async () => {
  const admin = await session(getConfig().adminToken);
  const { channels } = await admin.request('channel_list');
  const mine = channels.filter((c: { name: string }) => c.name.includes(run));
  mine.sort((a: { parent_name?: string }, b: { parent_name?: string }) => Number(Boolean(b.parent_name)) - Number(Boolean(a.parent_name)));
  for (const { name } of mine) await admin.request('channel_archive', { channel: name });
  admin.close();
});

async function channelOf(name: string) {
  const admin = await session(getConfig().adminToken);
  const { channels } = await admin.request('channel_list');
  admin.close();
  return channels.find((c: { name: string }) => c.name === name);
}

async function open(page: Page, channel: string) {
  const { daemonAddr, adminToken } = getConfig();
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${adminToken}` });
  await page.goto(`http://${daemonAddr}/ui/?channel=${channel}`);
  await expect(page.locator('.sf-main__channel-name')).toHaveText(channel);
}

const row = (page: Page, channel: string) => page.locator(`[data-channel="${channel}"]`).filter({ visible: true });
const teamOf = (page: Page, channel: string) =>
  page.locator('.sf-team').filter({ visible: true }).filter({ has: page.locator(`[data-channel="${channel}"]`) });
const dialog = (page: Page, title: string) => page.locator('void-dialog[open]').filter({ hasText: title });
const field = (scope: Locator, label: string) => scope.locator('void-field').filter({ hasText: label }).locator('input');
const confirm = (scope: Locator) => scope.locator('void-dialog-actions void-button').last();
const action = (page: Page, name: string) => page.locator('.sf-main__header').getByRole('button', { name, exact: true });

test('the + of a team creates a channel there, with a display name', async ({ page }) => {
  await open(page, home);
  const section = teamOf(page, home);
  const add = section.locator('.sf-team__add');
  await expect(add).toHaveCSS('opacity', '0');
  await section.locator('.sf-team__head').hover();
  await add.click();
  // The section stays open.
  await expect(row(page, home)).toBeVisible();

  const create = dialog(page, 'Create Channel');
  await expect(create.locator('select')).toHaveValue('workfort');
  // A name in use: the dialog stays and says so.
  await field(create, 'Channel name').fill(home);
  await field(create, 'Display name').fill('Fresh ✨');
  await confirm(create).click();
  await expect(create.locator('void-alert')).toHaveText(`channel name already exists: ${home}`);
  await field(create, 'Channel name').fill(`cm-fresh-${run}`);
  await confirm(create).click();
  await expect(create).toHaveCount(0);

  await expect(page.locator('.sf-main__channel-name')).toHaveText('Fresh ✨');
  await expect(teamOf(page, `cm-fresh-${run}`)).toHaveAttribute('data-team', (await section.getAttribute('data-team'))!);
  expect(await channelOf(`cm-fresh-${run}`)).toMatchObject({ display_name: 'Fresh ✨', team: { slug: 'workfort' } });
});

test('+ New channel has no team until one is chosen', async ({ page }) => {
  await open(page, home);
  await page.locator('void-button[aria-label="New channel"]').filter({ visible: true }).click();
  const create = dialog(page, 'Create Channel');
  await expect(create.locator('select')).toHaveValue('');
  await create.locator('select').selectOption('workfort');
  await field(create, 'Channel name').fill(`cm-picked-${run}`);
  await confirm(create).click();
  await expect(create).toHaveCount(0);
  expect((await channelOf(`cm-picked-${run}`)).team.slug).toBe('workfort');
});

test('in the phone drawer, the + of a team is reached with the keyboard', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 800 });
  await open(page, home);
  await page.locator('void-hamburger').click();
  const section = teamOf(page, home);
  const add = section.locator('.sf-team__add');
  // From the search field, which the drawer focuses.
  await expect(page.locator('void-drawer input').first()).toBeFocused();
  for (let i = 0; i < 40 && !(await add.evaluate((el) => el === document.activeElement)); i++) await page.keyboard.press('Tab');
  await expect(add).toBeFocused();
  await expect(add).toHaveCSS('opacity', '1');
  await page.keyboard.press('Enter');
  await expect(dialog(page, 'Create Channel').locator('select')).toHaveValue('workfort');
});

test('Set team groups a channel under a team, and under none again', async ({ page }) => {
  await open(page, loose);
  const otherChannels = teamOf(page, loose);
  await expect(otherChannels).toHaveAttribute('data-team', 'none');
  await action(page, 'Set team').click();
  const set = dialog(page, 'Set team');
  await set.locator('select').selectOption('workfort');
  await confirm(set).click();
  await expect(set).toHaveCount(0);
  await expect(teamOf(page, loose)).not.toHaveAttribute('data-team', 'none');
  expect((await channelOf(loose)).team.slug).toBe('workfort');

  await action(page, 'Set team').click();
  await expect(set.locator('select')).toHaveValue('workfort');
  await set.locator('select').selectOption('');
  await confirm(set).click();
  await expect(set).toHaveCount(0);
  await expect(teamOf(page, loose)).toHaveAttribute('data-team', 'none');
  expect((await channelOf(loose)).team).toBeUndefined();
});

test('Move puts a channel under a parent, and back at the top level', async ({ page }) => {
  await open(page, loose);
  await action(page, 'Move').click();
  const move = dialog(page, `Move #${loose}`);
  await move.locator('input').fill(home);
  await move.locator(`[data-parent="${home}"]`).click();
  await expect(move.locator('[role="status"]')).toContainText('It joins the team');
  await confirm(move).click();
  await expect(move).toHaveCount(0);
  await expect(row(page, loose)).toHaveClass(/sf-channel-item--child/);
  expect((await channelOf(loose)).parent_name).toBe(home);
  // A sub-channel has its parent's team.
  await expect(action(page, 'Move')).toBeVisible();
  await expect(action(page, 'Set team')).toHaveCount(0);

  // A channel with sub-channels can't move.
  await row(page, home).click();
  await expect(action(page, 'Set team')).toBeVisible();
  await expect(action(page, 'Move')).toHaveCount(0);

  await row(page, loose).click();
  await action(page, 'Move').click();
  await move.locator('[data-parent=""]').click();
  await confirm(move).click();
  await expect(move).toHaveCount(0);
  await expect(row(page, loose)).not.toHaveClass(/sf-channel-item--child/);
  expect((await channelOf(loose)).parent_name).toBeUndefined();
});

test('aliases are added and removed in the rename dialog', async ({ page }) => {
  await open(page, loose);
  await action(page, 'Rename').click();
  const rename = dialog(page, 'Rename Channel');
  const alias = `cm-alias-${run}`;
  await field(rename, 'Add an alias').fill(home);
  await rename.getByRole('button', { name: 'Add', exact: true }).click();
  await expect(rename.locator('void-alert')).toHaveText(`name already in use: ${home}`);
  await field(rename, 'Add an alias').fill(alias);
  await page.keyboard.press('Enter');
  await expect(rename.locator(`[data-alias="${alias}"]`)).toBeVisible();
  await expect(field(rename, 'Add an alias')).toHaveValue('');
  expect((await channelOf(loose)).aliases).toEqual([alias]);
  await rename.getByRole('button', { name: `Remove alias #${alias}` }).click();
  await expect(rename.locator('[data-alias]')).toHaveCount(0);
  expect((await channelOf(loose)).aliases ?? []).toEqual([]);
});

test('the header actions fit in every window width', async ({ page }) => {
  const long = `cm-a-long-channel-name-that-never-fits-beside-them-${run}`;
  const admin = await session(getConfig().adminToken);
  await admin.request('channel_create', { name: long, public: true });
  admin.close();
  const header = page.locator('.sf-main__header');
  const name = header.locator('.sf-main__channel-name');
  for (const channel of [long, loose]) {
    await open(page, channel);
    await expect(name).toHaveAttribute('title', `#${channel}`);
    /** The width of each button by its text, where nothing is squeezed. */
    const natural = new Map<string, number>();
    for (const width of [1440, NARROW + 1, NARROW, 1100, 800, 641, 390]) {
      const at = `#${channel} at ${width}px`;
      await page.setViewportSize({ width, height: 800 });
      await expect(header.getByRole('button', { name: 'Channel actions' })).toBeVisible({ visible: width <= NARROW });
      // The last of the actions to appear.
      if (width > NARROW) await expect(action(page, 'Set team')).toBeVisible();
      expect(await header.evaluate((el) => el.scrollWidth - el.clientWidth), at).toBeLessThanOrEqual(0);
      const buttons = await header.locator('void-button').filter({ visible: true }).evaluateAll((els) =>
        els.map((el) => [el.getAttribute('aria-label') ?? el.textContent!.trim(), el.getBoundingClientRect().width] as const),
      );
      for (const [label, size] of buttons) {
        if (!natural.has(label)) natural.set(label, size);
        expect(Math.abs(size - natural.get(label)!), `${label}, ${at}`).toBeLessThan(1);
      }
      const cut = await name.evaluate((el) => el.scrollWidth > el.clientWidth);
      // A usual name is whole, except in the little room beside the sidebar just above a phone's width and on phones.
      if (channel === loose && width >= 800) expect(cut, `cut off: ${at}`).toBe(false);
      if (channel === long && (width === NARROW + 1 || width === 390)) expect(cut, `cut off: ${at}`).toBe(true);
      if (width === NARROW + 1 || width === NARROW || width === 390) {
        await savePictures(page, `header-${channel === long ? 'long' : 'short'}-${width}`);
      }
    }
  }
  await header.getByRole('button', { name: 'Channel actions' }).click();
  await page.locator('void-menu-item', { hasText: 'Move' }).click();
  await expect(dialog(page, `Move #${loose}`)).toBeVisible();
});

/** Adds 100 teams and 700+ channels to what the daemon lists. */
async function addMany(page: Page) {
  const data = teamData();
  await page.routeWebSocket(/\/ws(\?|$)/, (ws) => {
    const server = ws.connectToServer();
    const asked = new Map<string, string>();
    ws.onMessage((raw) => {
      const msg = JSON.parse(String(raw));
      if (msg.ref && msg.type) asked.set(msg.ref, msg.type);
      server.send(raw);
    });
    server.onMessage((raw) => {
      const msg = JSON.parse(String(raw));
      const type = msg.ok && msg.ref ? asked.get(msg.ref) : undefined;
      if (type === 'capabilities') msg.d.teams = data.myTeams;
      if (type === 'channel_list') {
        msg.d.channels = [...msg.d.channels, ...data.channels.map(({ parentName, ...c }) => ({ ...c, parent_name: parentName }))];
      }
      ws.send(JSON.stringify(msg));
    });
  });
}

for (const host of ['standalone', 'scope'] as const) {
  test(`the dialogs fit and work with 100 teams and 700 channels (${host})`, async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 800 });
    const admin = await session(getConfig().adminToken);
    await admin.request('channel_rename', { channel: loose, name: `cm-new-${run}` });
    await admin.request('channel_rename', { channel: `cm-new-${run}`, name: loose });
    admin.close();
    await addMany(page);
    if (host === 'scope') await openScopeHost(page, { token: getConfig().adminToken, channel: loose });
    else await open(page, loose);

    const shoot = async (name: string) => {
      const box = page.locator('void-dialog[open]');
      if (await box.count()) {
        const fits = await confirm(box).evaluate((el) => el.getBoundingClientRect().bottom <= innerHeight);
        expect(fits, `${name}: the buttons are on the screen`).toBe(true);
      }
      await savePictures(page, `${host}-${name}`);
    };
    const cancel = () => page.locator('void-dialog[open]').getByRole('button', { name: 'Cancel' }).click();

    const head = page.locator('.sf-team__head', { hasText: 'Cobalt 1' }).filter({ visible: true });
    await head.hover();
    await expect(head.locator('.sf-team__add')).toHaveCSS('opacity', '1');
    await shoot('team-add');
    await head.locator('.sf-team__add').click();
    await expect(page.locator('void-dialog[open] select')).toHaveValue('cobalt-1');
    await shoot('create');
    await cancel();
    await action(page, 'Set team').click();
    await expect(page.locator('void-dialog[open] option').nth(100)).toBeAttached();
    await shoot('set-team');
    await cancel();
    await action(page, 'Move').click();
    await page.locator('void-dialog[open] input').fill('cobalt');
    await page.locator('void-dialog[open] [data-parent]').nth(2).click();
    await shoot('move');
    await cancel();
    await action(page, 'Rename').click();
    await expect(page.locator('void-dialog[open] [data-alias]')).toHaveCount(1);
    await shoot('aliases');
  });
}
