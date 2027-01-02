// Slash commands through Scope's command bridge: the / list, /wi completions, the /quotas pacing card
// only you see, sharing it to the channel (#workfort#1416), and the /armory card (#workfort#1484).
import { test, expect, type Page } from '@playwright/test';
import { mkdirSync, readFileSync } from 'fs';
import { tmpdir } from 'os';
import { join } from 'path';
import WebSocket from 'ws';
import { routeUntilClosed } from './route';

interface Config {
  daemonAddr: string;
  adminToken: string;
}

function getConfig(): Config {
  const path = process.env.SHARKFIN_E2E_CONFIG || join(tmpdir(), 'sharkfin-e2e-config.json');
  return JSON.parse(readFileSync(path, 'utf-8'));
}

const SHOTS = process.env.SHARKFIN_SHOTS_DIR || join(tmpdir(), 'sharkfin-slash-shots');
let channel = '';

test.beforeAll(async () => {
  const { daemonAddr, adminToken } = getConfig();
  channel = `slash-${Date.now().toString(36)}-${test.info().project.name}`;
  const ws = new WebSocket(`ws://${daemonAddr}/ws`, { headers: { Authorization: `Bearer ${adminToken}` } });
  await new Promise<void>((resolve, reject) => {
    ws.once('open', () => resolve());
    ws.once('error', reject);
  });
  await new Promise<void>((resolve, reject) => {
    ws.on('message', (raw) => {
      const msg = JSON.parse(String(raw));
      if (msg.ref !== '1') return;
      if (msg.ok) resolve();
      else reject(new Error(JSON.stringify(msg.d)));
    });
    ws.send(JSON.stringify({ type: 'channel_create', d: { name: channel, public: true }, ref: '1' }));
  });
  await new Promise<void>((resolve) => {
    ws.on('message', (raw) => JSON.parse(String(raw)).ref === '2' && resolve());
    ws.send(JSON.stringify({ type: 'send_message', d: { channel, body: 'Kicking off the slash command checks.' }, ref: '2' }));
  });
  ws.close();
});

/** Imitates Scope's command bridge; records calls on window. */
async function installBridge(page: Page) {
  await page.addInitScript(() => {
    const w = window as any;
    w.__cmd = { list: 0, complete: [] as { name: string; query: string; aborted: () => boolean }[], execute: [] as [string, string][] };
    const now = Date.now();
    const quotas = (title: string, shareable?: boolean) => ({
      ok: true,
      kind: 'quotas',
      title,
      fetchedAt: new Date().toISOString(),
      ...(shareable === false ? { shareable: false } : {}),
      data: {
        pools: [
          {
            id: 'anthropic-max', provider: 'anthropic', account: 'team-max',
            windows: [
              { window: 'five_hour', shortLabel: '5h', primary: true, percent: 62, active: true, pacePercent: 48, paceDelta: 14, paceStatus: 'over', resetsAt: now + 2 * 3600_000 },
              { window: 'seven_day', shortLabel: '7d', percent: 31, active: true, pacePercent: 40, paceDelta: -9, paceStatus: 'under', resetsAt: new Date(now + 3 * 86400_000).toISOString() },
              { window: 'seven_day_opus', shortLabel: 'Opus 7d', percent: 0, active: false, pacePercent: null, paceDelta: null, paceStatus: 'idle' },
            ],
          },
          {
            id: 'openai-team', provider: 'openai', account: 'shared', stale: true,
            windows: [
              { window: 'daily', shortLabel: '1d', percent: 93, active: true, pacePercent: 70, paceDelta: 23, paceStatus: 'critical', resetsAt: now + 5 * 3600_000 },
              { window: 'monthly', shortLabel: '30d', percent: 50, active: true, pacePercent: 50, paceDelta: 0, paceStatus: 'on', resetsAt: now + 12 * 86400_000 },
            ],
          },
        ],
      },
    });
    w.__nav = [] as string[];
    w.__WORKFORT_ENTITIES__ = {
      async resolve() {
        return null;
      },
      navigate(route: string) {
        w.__nav.push(route);
      },
    };
    w.__WORKFORT_COMMANDS__ = {
      async list() {
        w.__cmd.list++;
        return [
          { name: 'quotas', description: 'LLM pool headroom and pacing', service: 'allot', serviceLabel: 'Allot' },
          { name: 'workitem', description: 'Open a Flow work item', aliases: ['wi'], service: 'flow', serviceLabel: 'Flow', hasCompletions: true, argPlaceholder: '<id or title>' },
          { name: 'hive:docs', description: 'Search Hive memory docs', service: 'hive', serviceLabel: 'Hive', argPlaceholder: '<query>' },
          { name: 'agy', description: 'Antigravity quotas' },
          { name: 'private', description: 'A result that cannot be shared' },
          { name: 'broken', description: 'Always fails' },
          { name: 'armory', description: 'Equip your Fort', service: 'scope', serviceLabel: 'Scope', argPlaceholder: '<query>' },
        ];
      },
      subscribe() {
        return () => {};
      },
      async complete(name: string, query: string, ctx?: { signal?: AbortSignal }) {
        const signal = ctx?.signal;
        w.__cmd.complete.push({ name, query, aborted: () => !!signal?.aborted });
        await new Promise((r) => setTimeout(r, 30));
        if (signal?.aborted) throw new DOMException('aborted', 'AbortError');
        const items = [
          { id: 'wi_468cd270', label: 'feat(web): slash-command framework', subtitle: 'sharkfin-sdlc · In progress', badge: 'In progress', tone: 'info' },
          { id: 'wi_04063536', label: 'feat(web): clickable entity pills', subtitle: 'sharkfin-sdlc · Done', badge: 'Done', tone: 'success' },
          { id: 'wi_0badc0de', label: 'fix: slash popover flicker', subtitle: 'sharkfin-sdlc · Review', badge: 'Review', tone: 'warning' },
        ];
        return items.filter((i) => !query || i.label.toLowerCase().includes(query.toLowerCase()) || i.id.includes(query));
      },
      async execute(name: string, args: string) {
        w.__cmd.execute.push([name, args]);
        if (name === 'workitem') return { ok: true, kind: 'navigate', route: `/forts/home/flow/work-items/${args}` };
        if (name === 'quotas') return quotas('LLM quotas');
        if (name === 'agy') {
          const min = 60_000;
          const at = Date.now() + 30_000; // half a minute spare, so a slow run still reads the same
          w.__agyResetMs = at + 4 * min;
          return {
            ...quotas('LLM quotas'),
            data: {
              pools: [
                {
                  id: 'agy', provider: 'antigravity', account: 'kaz',
                  windows: [
                    { window: 'agy.gemini.5h', label: 'gemini 5-hour', shortLabel: 'g-5h', percent: 62, active: true, pacePercent: 36, paceDelta: 26, paceStatus: 'critical', resetsAt: at + 192 * min },
                    { window: 'agy.gemini.weekly', label: 'gemini weekly', shortLabel: 'g-wk', percent: 1, active: true, pacePercent: 1, paceDelta: 0, paceStatus: 'on', resetsAt: at + 167 * 60 * min },
                    { window: 'agy.other.5h', label: 'claude/gpt 5-hour', shortLabel: '3p-5h', percent: 0, active: false, pacePercent: null, paceDelta: null, paceStatus: 'idle', resetsAt: 0 },
                    { window: 'agy.other.weekly', label: 'claude/gpt weekly', shortLabel: '3p-wk', percent: 97, active: true, pacePercent: 99, paceDelta: -2, paceStatus: 'on', resetsAt: at + 4 * min },
                  ],
                },
              ],
            },
          };
        }
        if (name === 'private') return quotas('Private quotas', false);
        if (name === 'armory') {
          w.__cmd.equipped ??= false;
          const icon = 'data:image/svg+xml;utf8,' + encodeURIComponent('<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><rect width="32" height="32" rx="6" fill="#6d5dfc"/><path d="M9 16h14M16 9v14" stroke="#fff" stroke-width="3"/></svg>');
          return {
            ok: true,
            kind: 'armory',
            query: args,
            categories: ['Workflow', 'Ops', 'Media'],
            storeRoute: '/forts/home/armory',
            ...(args === 'share-me' ? { shareable: true } : {}),
            apps: [
              {
                id: 'flow', name: 'flow', label: 'Flow', version: '1.4.0', tagline: 'Work items, SDLC pipelines and gates', category: 'Workflow',
                author: 'WorkFort', license: 'Apache-2.0', iconUrl: '/ui/armory-icons/flow.svg', status: 'installed', compatible: true,
                openRoute: '/forts/home/flow', installRoute: '/forts/home/armory/flow',
                commands: [{ name: 'workitem', description: 'Open a Flow work item', usage: '/workitem <id>' }],
              },
              {
                id: 'allot', name: 'allot', label: 'Allot', version: 'v0.3.0', tagline: 'LLM quota tracking and pacing (headless)', category: 'Ops',
                author: 'Kazatronics', license: 'MIT', status: 'installed', compatible: true, installRoute: '/forts/home/armory/allot',
                commands: [{ name: 'quotas', description: 'LLM pool headroom and pacing' }],
              },
              {
                id: 'showrunner', name: 'showrunner', label: 'Show Runner', version: '2.0.0', tagline: 'Render and review episode cuts', category: 'Media',
                author: 'Kazatronics', license: 'Proprietary', iconUrl: 'https://icons.invalid/showrunner.png',
                status: w.__cmd.equipped ? 'installed' : 'available', compatible: true,
                ...(w.__cmd.equipped ? { openRoute: '/forts/home/showrunner' } : {}),
                installRoute: '/forts/home/armory/showrunner',
                commands: [{ name: 'render', description: 'Render a cut', usage: '/render <episode>' }, { name: 'cut', description: 'Review a cut' }],
              },
              {
                id: 'legacy-pager', name: 'legacy-pager', label: 'Legacy Pager', version: '0.1.0', tagline: 'Old paging bridge', category: 'Ops',
                author: 'Someone', license: 'MIT', iconUrl: 'javascript:alert(1)', status: 'available', compatible: false,
                incompatibleReason: 'Needs Scope v0.30 or later', installRoute: '/forts/home/armory/legacy-pager',
              },
              {
                id: 'hive', name: 'hive', label: 'Hive', version: '3.2.1', tagline: 'Orgs, teams, roles and shared memory', category: 'Workflow',
                author: 'WorkFort', license: 'Apache-2.0', iconUrl: icon, status: 'available', compatible: true,
                installRoute: '/forts/home/armory/hive',
              },
            ],
          };
        }
        if (name === 'broken') return { ok: false, code: 'unavailable', message: 'Allot is not connected in this fort.' };
        return { ok: true, kind: 'markdown', title: 'Docs', body: `Results for **${args}**` };
      },
    };
  });
}

async function open(page: Page, theme: string) {
  const { daemonAddr, adminToken } = getConfig();
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${adminToken}` });
  await page.goto(`http://${daemonAddr}/ui/?channel=${channel}`);
  await page.evaluate((t) => {
    document.documentElement.dataset.theme = t;
    document.documentElement.dataset.voidTheme = 'aurora';
  }, theme);
  await expect(page.locator('.sf-msg__text').filter({ hasText: 'Kicking off' })).toBeVisible();
}

const box = (page: Page) => page.locator('void-compose-input textarea');
const list = (page: Page) => page.locator('void-compose-input-suggestions');
const options = (page: Page) => list(page).locator('void-option');
const cards = (page: Page) => page.locator('.sf-msg--ephemeral .sf-command-card');

async function shot(page: Page, name: string, theme: string) {
  if (test.info().project.name !== 'chromium') return;
  mkdirSync(SHOTS, { recursive: true });
  await page.locator('.sf-chat-col').screenshot({ path: join(SHOTS, `${name}-${theme}.png`) });
}

for (const theme of ['dark', 'light']) {
  test(`/ lists commands with their apps and namespaced names (${theme})`, async ({ page }) => {
    await installBridge(page);
    await open(page, theme);
    await box(page).click();
    await page.keyboard.type('/');
    await expect(list(page)).toBeVisible();
    await expect(options(page)).toHaveCount(7);
    await expect(options(page).nth(0).locator('.sf-autocomplete__name')).toHaveText('/quotas');
    await expect(options(page).nth(0).locator('.sf-slash__app')).toHaveText('Allot');
    await expect(options(page).nth(2).locator('.sf-autocomplete__name')).toHaveText('/hive:docs');
    await shot(page, 'a-command-popover', theme);

    await page.keyboard.type('hive:');
    await expect(options(page)).toHaveCount(1);
    await expect(options(page).first()).toHaveAttribute('value', 'hive:docs');
    await page.keyboard.press('Control+A');
    await page.keyboard.type('/flow');
    await expect(options(page)).toHaveCount(1);
    await expect(options(page).first()).toHaveAttribute('value', 'workitem');
    await page.keyboard.press('Control+A');
    await page.keyboard.type('/wi');
    await expect(options(page).first().locator('.sf-autocomplete__alias')).toHaveText('/wi');
  });

  test(`/wi completes work items and picking one navigates (${theme})`, async ({ page }) => {
    await installBridge(page);
    await open(page, theme);
    await box(page).click();
    await page.keyboard.type('/wi sla', { delay: 20 });
    await expect(options(page)).toHaveCount(2);
    await expect(options(page).nth(0).locator('.sf-autocomplete__name')).toHaveText('feat(web): slash-command framework');
    await expect(options(page).nth(0).locator('void-badge')).toHaveAttribute('color', 'info');
    await expect(options(page).nth(1).locator('void-badge')).toHaveAttribute('color', 'warning');
    // Only the settled query was fetched (debounced); every earlier request was aborted.
    const calls = await page.evaluate(() => (window as any).__cmd.complete.map((c: any) => ({ q: c.query, aborted: c.aborted() })));
    expect(calls.at(-1)).toEqual({ q: 'sla', aborted: false });
    expect(calls.slice(0, -1).every((c: { aborted: boolean }) => c.aborted)).toBe(true);
    await shot(page, 'b-wi-popover', theme);

    await page.keyboard.press('Enter');
    await expect.poll(() => page.evaluate(() => (window as any).__cmd.execute)).toEqual([['workitem', 'wi_468cd270']]);
    await expect(box(page)).toHaveValue('');
    await expect(list(page)).toBeHidden();
    await expect(cards(page)).toHaveCount(0);
  });

  test(`/quotas shows a pacing card only you see; refresh, share, close (${theme})`, async ({ page }) => {
    await installBridge(page);
    await open(page, theme);
    const messages = page.locator('.sf-msg:not(.sf-msg--ephemeral)');
    const before = await messages.count();
    await box(page).click();
    await page.keyboard.type('/quotas ');
    await page.keyboard.press('Enter');
    await expect(cards(page)).toHaveCount(1);
    const card = cards(page).first();
    await expect(card.locator('.sf-command-card__note')).toHaveText('Only you can see this');
    await expect(card.locator('.sf-meters__group')).toHaveCount(2);
    const bars = card.locator('void-progress');
    await expect(bars).toHaveCount(5);
    expect(await bars.evaluateAll((els) => els.map((e) => [e.getAttribute('color'), (e as any).target ?? null]))).toEqual([
      ['warning', 48],
      ['success', 40],
      ['default', null],
      ['error', 70],
      ['success', 50],
    ]);
    await expect(card.locator('.sf-meters__state')).toHaveText(['Over pace', 'Under pace', 'Over pace', 'On pace']);
    await expect(card.locator('.sf-meters__bar').first()).toHaveAttribute('title', '+14% vs pace');
    await expect(card.locator('.sf-meters__group').nth(1).locator('void-badge')).toHaveText('stale');
    await expect(card.locator('.sf-command-card__route')).toHaveCount(0);
    await expect(box(page)).toHaveValue('');
    expect(await messages.count()).toBe(before);
    await shot(page, 'c-quotas-ephemeral', theme);

    await card.locator('.sf-command-card__refresh').click();
    await expect.poll(() => page.evaluate(() => (window as any).__cmd.execute.length)).toBe(2);
    await expect(cards(page)).toHaveCount(1);

    await card.locator('.sf-command-card__share').click();
    await expect(cards(page)).toHaveCount(0);
    const shared = page.locator('.sf-command-card--snapshot').last();
    await expect(shared).toBeVisible();
    await expect(shared.locator('.sf-command-card__time')).toHaveText(/\d/);
    await expect(shared.locator('void-button')).toHaveCount(0);
    await expect(shared.locator('.sf-meters__meter')).toHaveCount(5);
    await shot(page, 'd-quotas-shared', theme);

    // The shared card survives a reload (it is a real message); ephemeral ones don't.
    await page.reload();
    await expect(page.locator('.sf-command-card--snapshot').last().locator('.sf-meters__group')).toHaveCount(2);

    await box(page).click();
    await page.keyboard.type('/quotas');
    await page.keyboard.press('Escape');
    await page.keyboard.press('Enter');
    await expect(cards(page)).toHaveCount(1);
    await cards(page).first().locator('.sf-command-card__close').click();
    await expect(cards(page)).toHaveCount(0);
  });

  test(`--share posts; shareable: false and errors stay ephemeral (${theme})`, async ({ page }) => {
    await installBridge(page);
    await open(page, theme);
    const snapshots = page.locator('.sf-command-card--snapshot');
    const before = await snapshots.count();
    await box(page).click();
    await page.keyboard.type('/quotas --share');
    await page.keyboard.press('Enter');
    await expect(snapshots).toHaveCount(before + 1);
    await expect(cards(page)).toHaveCount(0);

    await page.keyboard.type('/private --share');
    await page.keyboard.press('Enter');
    await expect(cards(page)).toHaveCount(1);
    await expect(cards(page).first().locator('.sf-command-card__share')).toHaveCount(0);
    await expect(snapshots).toHaveCount(before + 1);

    await page.keyboard.type('/broken --share');
    await page.keyboard.press('Enter');
    await expect(cards(page)).toHaveCount(2);
    await expect(cards(page).nth(1).locator('.sf-command-card__error')).toContainText('Allot is not connected');
    await expect(snapshots).toHaveCount(before + 1);
    await shot(page, 'e-error-and-private', theme);
  });

  test(`/armory shows an Equip your Fort card only you see (${theme})`, async ({ page }) => {
    await installBridge(page);
    // A same-origin icon that loads, so the first row shows a real image.
    await routeUntilClosed(page, '**/ui/armory-icons/flow.svg', (route) =>
      route.fulfill({
        contentType: 'image/svg+xml',
        body: '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><rect width="32" height="32" rx="6" fill="#0ea5e9"/><circle cx="16" cy="16" r="7" fill="#fff"/></svg>',
      }),
    );
    await open(page, theme);
    const messages = page.locator('.sf-msg:not(.sf-msg--ephemeral)');
    const before = await messages.count();
    await box(page).click();
    await page.keyboard.type('/armory --share');
    await page.keyboard.press('Escape');
    await page.keyboard.press('Enter');
    await expect(cards(page)).toHaveCount(1);
    const card = cards(page).first();
    // --share is ignored: the card stays ephemeral and nothing reaches the channel.
    await expect(card).toHaveClass(/sf-command-card--ephemeral/);
    await expect(card.locator('.sf-command-card__title')).toHaveText('Equip your Fort');
    await expect(card.locator('.sf-command-card__note')).toHaveText('Only you can see this');
    await expect(card.locator('.sf-command-card__share')).toHaveCount(0);
    expect(await messages.count()).toBe(before);

    const rows = card.locator('.sf-armory__app');
    await expect(rows).toHaveCount(5);
    await expect(rows.nth(0).locator('.sf-command-card-tile img')).toHaveJSProperty('complete', true);
    expect(await rows.nth(0).locator('.sf-command-card-tile img').evaluate((i: HTMLImageElement) => i.naturalWidth)).toBeGreaterThan(0);
    // A broken icon falls back to a monogram; unsafe and data: icons never load.
    await expect(rows.nth(2).locator('.sf-command-card-tile')).toHaveText('SR');
    await expect(rows.nth(2).locator('img')).toHaveCount(0);
    await expect(rows.nth(3).locator('img')).toHaveCount(0);
    await expect(rows.nth(3).locator('.sf-command-card-tile')).toHaveText('LP');
    await expect(rows.nth(4).locator('img')).toHaveCount(0);
    await expect(rows.nth(1).locator('.sf-command-card-tile')).toHaveText('A');

    // Row states: Open, headless Installed, Equip, disabled Equip.
    await expect(rows.nth(0).locator('.sf-armory__action')).toHaveText('Open');
    await expect(rows.nth(1).locator('.sf-armory__status')).toHaveText('Installed');
    await expect(rows.nth(1).locator('.sf-armory__action')).toHaveCount(0);
    await expect(rows.nth(2).locator('.sf-armory__action')).toHaveText('Equip');
    await expect(rows.nth(3).locator('.sf-armory__action')).toHaveAttribute('disabled', '');
    await expect(rows.nth(3).locator('.sf-armory__reason')).toHaveText('Needs Scope v0.30 or later');
    await expect(rows.nth(1).locator('.sf-armory__meta')).toHaveText('v0.3.0 by Kazatronics');

    // 24px between the search and the list, and on a phone fields as tall as the buttons.
    const spacing = () => card.evaluate((el) => {
      const rect = (s: string) => el.querySelector(s)!.getBoundingClientRect();
      const first = el.querySelector('.sf-armory__app')!;
      const px = (n: number) => Math.round(n * 10) / 10;
      return {
        gap: px(rect('.sf-armory__app').top - rect('.sf-armory__controls').bottom),
        inset: parseFloat(getComputedStyle(first).paddingTop),
        search: [px(rect('.sf-armory__search').height), px(rect('.sf-armory__search input').height)],
        category: [px(rect('.sf-armory__category').height), px(rect('.sf-armory__category select').height)],
      };
    });
    const desktop = await spacing();
    expect(desktop.gap).toBeCloseTo(24, 1);
    expect(desktop.inset).toBe(0);
    const size = page.viewportSize()!;
    await page.setViewportSize({ width: 390, height: 844 });
    await expect.poll(spacing).toEqual({ gap: 24, inset: 0, search: [44, 44], category: [44, 44] });
    expect(await card.evaluate((el) => el.scrollWidth <= el.clientWidth + 1)).toBe(true);
    if (test.info().project.name === 'chromium') {
      await card.locator('.sf-command-card__head').evaluate((el) => el.scrollIntoView({ block: 'start' }));
      mkdirSync(SHOTS, { recursive: true });
      await page.screenshot({ path: join(SHOTS, `armory-390x844-${theme}.png`) });
    }
    await page.setViewportSize(size);

    // No horizontal overflow at the chat's width.
    expect(await card.evaluate((el) => el.scrollWidth <= el.clientWidth + 1)).toBe(true);
    await shot(page, 'f-armory', theme);
    if (test.info().project.name === 'chromium') await card.screenshot({ path: join(SHOTS, `g-armory-card-${theme}.png`) });

    await rows.nth(0).locator('.sf-armory__action').click();
    await rows.nth(2).locator('.sf-armory__action').click();
    await rows.nth(3).locator('.sf-armory__action').click({ force: true });
    await card.locator('.sf-armory__store a').click();
    expect(await page.evaluate(() => (window as any).__nav)).toEqual([
      '/forts/home/flow',
      '/forts/home/armory/showrunner',
      '/forts/home/armory',
    ]);

    // Live search (by command name too) and categories.
    const search = card.locator('.sf-armory__search input');
    await search.fill('render');
    await expect(rows).toHaveCount(1);
    await expect(rows.first().locator('.sf-armory__name')).toHaveText('Show Runner');
    await search.fill('');
    await card.locator('.sf-armory__category select').selectOption('Ops');
    await expect(rows).toHaveCount(2);
    await search.fill('zzz');
    await expect(card.locator('.sf-armory__empty')).toHaveText('No matching apps.');
    await search.fill('');
    await card.locator('.sf-armory__category select').selectOption('All categories');
    await expect(rows).toHaveCount(5);

    // Refresh re-runs with the search typed in the card and shows Show Runner equipped.
    await page.evaluate(() => ((window as any).__cmd.equipped = true));
    await search.fill('show');
    await card.locator('.sf-command-card__refresh').click();
    await expect.poll(() => page.evaluate(() => (window as any).__cmd.execute.at(-1))).toEqual(['armory', 'show']);
    await expect(card.locator('.sf-command-card__title')).toHaveAttribute('title', '/armory show');
    await expect(rows).toHaveCount(1);
    await expect(rows.first().locator('.sf-armory__status')).toHaveText('Installed');
    await expect(rows.first().locator('.sf-armory__action')).toHaveText('Open');
    await expect(search).toHaveValue('show');
    await expect(card.locator('.sf-command-card__share')).toHaveCount(0);
    expect(await messages.count()).toBe(before);

    await card.locator('.sf-command-card__close').click();
    await expect(cards(page)).toHaveCount(0);
  });
}

test.describe('/quotas window names and resets', () => {
  test.use({ timezoneId: 'America/Edmonton', locale: 'en-US' });
  for (const theme of ['dark', 'light']) {
    for (const [device, viewport] of Object.entries({ desktop: { width: 1280, height: 800 }, phone: { width: 390, height: 780 } })) {
      test(`full names and reset times fit the card (${device}, ${theme})`, async ({ page }) => {
        await page.setViewportSize(viewport);
        await installBridge(page);
        await open(page, theme);
        await box(page).click();
        await page.keyboard.type('/agy ');
        await page.keyboard.press('Enter');
        const card = cards(page).first();
        await expect(card.locator('.sf-meters__meter')).toHaveCount(4);
        await shot(page, `g-quotas-antigravity-${device}`, theme);
        await expect(card.locator('.sf-meters__label')).toHaveText([
          'gemini 5-hour', 'gemini weekly', 'claude/gpt 5-hour', 'claude/gpt weekly',
        ]);
        await expect(card.locator('.sf-meters__resets')).toHaveText(['Resets in 3 hours', 'Resets in 6 days', 'Resets in 4 minutes']);
        // The exact time, over the text, is Edmonton's, not UTC or the machine's.
        const title = await card.locator('.sf-meters__resets').last().evaluate((el) => (el as HTMLElement).title);
        // Formatted in the page, so both sides use the browser's zone data.
        const edmonton = await page.evaluate(() =>
          new Intl.DateTimeFormat('en-US', { timeZone: 'America/Edmonton', hour: 'numeric', minute: '2-digit' }).format((window as any).__agyResetMs));
        const plain = (s: string) => s.replace(/\s/g, ' ');
        expect(plain(title)).toContain(plain(edmonton).split(' ')[0]);
        // Nothing sticks out of the card, and no name or time left wraps inside itself.
        const frame = (await card.boundingBox())!;
        for (const el of await card.locator('.sf-meters__label, .sf-meters__usage, .sf-meters__state, .sf-meters__resets').all()) {
          const b = (await el.boundingBox())!;
          expect(b.x + b.width).toBeLessThanOrEqual(frame.x + frame.width);
        }
        for (const el of await card.locator('.sf-meters__label, .sf-meters__resets').all()) {
          const lines = await el.evaluate((node) => node.getBoundingClientRect().height / parseFloat(getComputedStyle(node).lineHeight));
          expect(lines).toBeLessThan(1.5);
        }
      });
    }
  }
});

/** Nine commands with app icons, more than the six rows the list shows. */
async function installMenuCommands(page: Page) {
  await page.addInitScript(() => {
    const cmd = (name: string, description: string, service: string, serviceLabel: string, more = {}) =>
      ({ name, description, service, serviceLabel, serviceIcon: `/ui/test-icons/${service}.svg`, ...more });
    (window as any).__WORKFORT_COMMANDS__ = {
      list: async () => [
        cmd('quotas', 'Show account quota headroom, pacing, and reset times', 'quotas', 'Quotas'),
        cmd('roster', 'Show Hive agent roster summary', 'hive', 'Hive', { argPlaceholder: '[team or agent]' }),
        cmd('agent', 'Open a Hive agent', 'hive', 'Hive', { argPlaceholder: '<name or id>' }),
        cmd('cluster', 'Show Nexus cluster, queue, and node status summary', 'nexus', 'Nexus'),
        cmd('workitem', 'Jump to a Flow work item', 'flow', 'Flow', { usage: '/workitem <id or query>' }),
        cmd('pr', 'Jump to a Combine pull request', 'combine', 'Combine', { argPlaceholder: '<repo>#<number>' }),
        cmd('armory', 'Find apps for this fort', 'scope', 'Scope', { serviceIcon: undefined }),
        cmd('docs', 'Search Hive docs', 'hive', 'Hive', { argPlaceholder: '<query>' }),
        cmd('repos', 'List Combine repositories', 'combine', 'Combine'),
      ],
      subscribe: () => () => {},
      execute: async () => ({ ok: true, kind: 'markdown', body: '' }),
    };
  });
  const icons: Record<string, [string, string]> = {
    quotas: ['#0f766e', 'M9 20a7 7 0 1 1 14 0M16 19l3-5'],
    hive: ['#b45309', 'M16 8l7 4v8l-7 4-7-4v-8z'],
    nexus: ['#1d4ed8', 'M9 9h14v6H9zM9 17h14v6H9z'],
    flow: ['#6d28d9', 'M9 9h5v5H9zM18 18h5v5h-5zM11 14v7h7'],
    combine: ['#be123c', 'M11 11v10M21 11c0 6-10 4-10 10'],
  };
  await page.route('**/ui/test-icons/*.svg', (route) => {
    const [color, path] = icons[/([a-z]+)\.svg$/.exec(route.request().url())![1]];
    return route.fulfill({
      contentType: 'image/svg+xml',
      body: `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><rect width="32" height="32" fill="${color}"/><path d="${path}" fill="none" stroke="#fff" stroke-width="2"/></svg>`,
    });
  });
}

test('SlashMenuShows52pxRowsAppIconsAndSharedHighlight', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await installMenuCommands(page);
  await open(page, 'dark');
  await box(page).click();
  await page.keyboard.type('/');
  await expect(options(page)).toHaveCount(9);
  await expect(list(page)).toBeVisible();

  // Every row: 52px, icon, command, hint without brackets, description, app name.
  const rows = await options(page).evaluateAll((els) => els.map((el) => {
    const q = (s: string) => el.querySelector(s);
    const rect = (s: string) => q(s)!.getBoundingClientRect();
    return {
      height: el.getBoundingClientRect().height,
      tile: [rect('.sf-command-card-tile').width, rect('.sf-command-card-tile').height],
      name: q('.sf-autocomplete__name')!.textContent,
      hint: q('.sf-autocomplete__arg')?.textContent ?? '',
      desc: q('.sf-slash__desc')!.textContent,
      app: q('.sf-slash__app')!.textContent,
      descLeft: rect('.sf-slash__desc').left,
      appRight: rect('.sf-slash__app').right,
    };
  }));
  for (const row of rows) {
    expect(row.height).toBeCloseTo(52, 1);
    expect(row.tile).toEqual([32, 32]);
    expect(row.descLeft).toBeCloseTo(rows[0].descLeft, 1);
    expect(row.appRight).toBeCloseTo(rows[0].appRight, 1);
  }
  expect(rows.slice(0, 6).map((r) => [r.name, r.hint, r.app])).toEqual([
    ['/quotas', '', 'Quotas'],
    ['/roster', 'team or agent', 'Hive'],
    ['/agent', 'name or id', 'Hive'],
    ['/cluster', '', 'Nexus'],
    ['/workitem', 'id or query', 'Flow'],
    ['/pr', 'repo#number', 'Combine'],
  ]);
  expect(rows[1].desc).toBe('Show Hive agent roster summary');
  await expect(options(page).nth(0).locator('.sf-command-card-tile img')).toBeVisible();
  await expect(options(page).nth(6).locator('.sf-command-card-tile')).toHaveText('S');

  // Six rows, then it scrolls; as wide as the composer and above it.
  const frame = await list(page).evaluate((el) => {
    const s = getComputedStyle(el);
    const compose = el.closest('void-compose-input')!.getBoundingClientRect();
    const r = el.getBoundingClientRect();
    return {
      rows: (el.clientHeight - parseFloat(s.paddingTop) - parseFloat(s.paddingBottom)) / 52,
      scrolls: el.scrollHeight > el.clientHeight,
      left: r.left - compose.left, width: r.width - compose.width, gap: compose.top - r.bottom,
    };
  });
  expect(frame.rows).toBeCloseTo(6, 1);
  expect(frame.scrolls).toBe(true);
  expect(frame.left).toBeCloseTo(0, 0);
  expect(frame.width).toBeCloseTo(0, 0);
  expect(frame.gap).toBeGreaterThan(0);

  // One highlight: the only marked row is the only one with a background, whatever moved it.
  const expectMarked = async (value: string) => {
    await expect(list(page).locator('void-option[active]')).toHaveCount(1);
    await expect(list(page).locator('void-option[active]')).toHaveAttribute('value', value);
    const painted = await options(page).evaluateAll((els) =>
      els.filter((el) => getComputedStyle(el).backgroundColor !== 'rgba(0, 0, 0, 0)').map((el) => el.getAttribute('value')));
    expect(painted).toEqual([value]);
  };
  await expectMarked('quotas');
  await page.keyboard.press('ArrowDown');
  await expectMarked('roster');
  await options(page).nth(4).hover();
  await expectMarked('workitem');
  await page.keyboard.press('ArrowUp'); // the mouse still rests on /workitem
  await expectMarked('cluster');
  await page.keyboard.press('ArrowDown');
  await page.keyboard.press('ArrowDown');
  await expectMarked('pr');
  await options(page).nth(0).hover();
  await expectMarked('quotas');

  // Pointing at a row in a scrolled list marks it and leaves the scroll position alone.
  await page.mouse.wheel(0, 1000);
  await expect.poll(() => list(page).evaluate((el) => Math.round(el.scrollHeight - el.clientHeight - el.scrollTop))).toBe(0);
  const scrolled = await list(page).evaluate((el) => el.scrollTop);
  const last = (await options(page).nth(7).boundingBox())!;
  await page.mouse.move(last.x + 200, last.y + 26);
  await expectMarked('docs');
  expect(await list(page).evaluate((el) => el.scrollTop)).toBe(scrolled);

  // The arrow keys scroll the marked row into view, and Enter takes it.
  for (let i = 0; i < 7; i++) await page.keyboard.press('ArrowUp');
  await expectMarked('quotas');
  expect(await list(page).evaluate((el) => el.scrollTop)).toBe(0);

  // A list that opens under a resting mouse marks its first row, not the one under the mouse.
  const third = (await options(page).nth(3).boundingBox())!;
  await page.keyboard.press('Backspace');
  await expect(list(page)).toBeHidden();
  await page.mouse.move(third.x + 300, third.y + 26);
  await page.keyboard.type('/');
  await expect(list(page)).toBeVisible();
  await page.waitForTimeout(300);
  await expectMarked('quotas');
  await page.mouse.move(third.x + 304, third.y + 26);
  await expectMarked('cluster');
  await options(page).nth(0).hover();
  await expectMarked('quotas');

  if (test.info().project.name === 'chromium') {
    mkdirSync(SHOTS, { recursive: true });
    for (const theme of ['dark', 'light']) {
      await page.evaluate((t) => { document.documentElement.dataset.theme = t; }, theme);
      await page.waitForTimeout(500); // colours fade
      await page.screenshot({ path: join(SHOTS, `slash-menu-1440x900-${theme}.png`) });
    }
  }
  await page.keyboard.press('ArrowDown');
  await page.keyboard.press('Enter');
  await expect(box(page)).toHaveValue('/roster ');
});

test('PhoneSlashMenuUsesTwoLineRowsAboveComposer', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await installMenuCommands(page);
  await open(page, 'dark');
  await box(page).click();
  await page.keyboard.type('/');
  await expect(options(page)).toHaveCount(9);
  await expect(list(page)).toBeVisible();

  const rows = await options(page).evaluateAll((els) => els.map((el) => {
    const rect = (s: string) => {
      const r = el.querySelector(s)!.getBoundingClientRect();
      return { left: r.left, right: r.right, top: r.top, bottom: r.bottom, middle: (r.top + r.bottom) / 2 };
    };
    const row = el.getBoundingClientRect();
    const desc = el.querySelector('.sf-slash__desc')!;
    return {
      height: row.height,
      middle: (row.top + row.bottom) / 2,
      contentRight: row.right - parseFloat(getComputedStyle(el).paddingRight) - parseFloat(getComputedStyle(el).borderRightWidth),
      tile: rect('.sf-command-card-tile'),
      command: rect('.sf-slash__command'),
      app: rect('.sf-slash__app'),
      desc: rect('.sf-slash__desc'),
      cut: desc.scrollWidth > desc.clientWidth,
      hint: el.querySelector('.sf-autocomplete__arg')?.textContent ?? '',
    };
  }));
  for (const row of rows) {
    expect(row.height).toBeCloseTo(60, 1);
    // Line 1: the command on the left, its app at the right edge.
    expect(row.command.left).toBeGreaterThan(row.tile.right);
    expect(row.app.left).toBeGreaterThanOrEqual(row.command.right);
    expect(row.app.right).toBeCloseTo(row.contentRight, 0);
    expect(row.app.top).toBeLessThan(row.command.bottom);
    // Line 2: the description under both, from the command to the right edge.
    expect(row.desc.top).toBeGreaterThanOrEqual(Math.max(row.command.bottom, row.app.bottom) - 0.5);
    expect(row.desc.left).toBeCloseTo(row.command.left, 0);
    expect(row.desc.right).toBeCloseTo(row.contentRight, 0);
    // The icon is centred across both lines, and both lines in the row.
    expect(Math.abs(row.tile.middle - row.middle)).toBeLessThanOrEqual(1);
    expect(Math.abs((row.command.top + row.desc.bottom) / 2 - row.middle)).toBeLessThanOrEqual(1);
  }
  expect(rows[1].hint).toBe('team or agent');
  expect(rows[1].cut).toBe(false); // "Show Hive agent roster summary" was cut to "Show Hiv..."

  const frame = () => list(page).evaluate((el) => {
    const s = getComputedStyle(el);
    const compose = el.closest('void-compose-input')!.getBoundingClientRect();
    const r = el.getBoundingClientRect();
    return {
      left: Math.round(r.left - compose.left),
      right: Math.round(r.right - compose.right),
      gap: Math.round((compose.top - r.bottom) * 10) / 10,
      inside: r.top >= 0 && r.left >= 0 && r.right <= innerWidth && r.bottom <= innerHeight,
      rows: Math.round(((el.clientHeight - parseFloat(s.paddingTop) - parseFloat(s.paddingBottom)) / 60) * 10) / 10,
      scrolls: el.scrollHeight > el.clientHeight,
      sideways: el.scrollWidth - el.clientWidth,
    };
  });
  const placed = { left: 0, right: 0, gap: 8, inside: true, scrolls: true, sideways: 0 };
  await expect.poll(frame).toEqual({ ...placed, rows: 6 });
  if (test.info().project.name === 'chromium') {
    mkdirSync(SHOTS, { recursive: true });
    for (const theme of ['dark', 'light']) {
      await page.evaluate((t) => { document.documentElement.dataset.theme = t; }, theme);
      await page.waitForTimeout(500); // colours fade
      await page.screenshot({ path: join(SHOTS, `slash-menu-390x844-${theme}.png`) });
    }
  }

  // An open keyboard leaves less room: fewer rows, still inside the screen and off the composer.
  await page.setViewportSize({ width: 390, height: 420 });
  await expect.poll(frame).toMatchObject(placed);
  const short = await frame();
  expect(short.rows).toBeLessThan(6);
  expect(short.rows).toBeGreaterThan(1);
  if (test.info().project.name === 'chromium') await page.screenshot({ path: join(SHOTS, 'slash-menu-390x420-light.png') });
  // The arrow keys bring the last row into view.
  await page.keyboard.press('ArrowUp');
  await expect(options(page).nth(8)).toHaveAttribute('active', '');
  await expect.poll(async () => {
    const l = (await list(page).boundingBox())!;
    const o = (await options(page).nth(8).boundingBox())!;
    return o.y >= l.y && o.y + o.height <= l.y + l.height;
  }).toBe(true);
});
