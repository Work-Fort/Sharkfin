// Slash commands through Scope's command bridge: the / list, /wi completions, the /quotas pacing card
// only you see, and sharing it to the channel (#workfort#1416).
import { test, expect, type Page } from '@playwright/test';
import { mkdirSync, readFileSync } from 'fs';
import { tmpdir } from 'os';
import { join } from 'path';
import WebSocket from 'ws';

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
    w.__WORKFORT_COMMANDS__ = {
      async list() {
        w.__cmd.list++;
        return [
          { name: 'quotas', description: 'LLM pool headroom and pacing', service: 'allot', serviceLabel: 'Allot' },
          { name: 'workitem', description: 'Open a Flow work item', aliases: ['wi'], service: 'flow', serviceLabel: 'Flow', hasCompletions: true, argPlaceholder: '<id or title>' },
          { name: 'hive:docs', description: 'Search Hive memory docs', service: 'hive', serviceLabel: 'Hive', argPlaceholder: '<query>' },
          { name: 'private', description: 'A result that cannot be shared' },
          { name: 'broken', description: 'Always fails' },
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
        if (name === 'private') return quotas('Private quotas', false);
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
  test(`/ lists commands with service badges and namespaced names (${theme})`, async ({ page }) => {
    await installBridge(page);
    await open(page, theme);
    await box(page).click();
    await page.keyboard.type('/');
    await expect(list(page)).toBeVisible();
    await expect(options(page)).toHaveCount(5);
    await expect(options(page).nth(0).locator('.sf-autocomplete__name')).toHaveText('/quotas');
    await expect(options(page).nth(0).locator('void-badge')).toHaveText('Allot');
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

  test(`/quotas shows a pacing card only you see; refresh, share, dismiss (${theme})`, async ({ page }) => {
    await installBridge(page);
    await open(page, theme);
    const messages = page.locator('.sf-msg:not(.sf-msg--ephemeral)');
    const before = await messages.count();
    await box(page).click();
    await page.keyboard.type('/quotas ');
    await page.keyboard.press('Enter');
    await expect(cards(page)).toHaveCount(1);
    const card = cards(page).first();
    await expect(card.locator('.sf-command-card__note')).toHaveText('Only visible to you');
    await expect(card.locator('.sf-quotas__pool')).toHaveCount(2);
    const bars = card.locator('void-progress');
    await expect(bars).toHaveCount(5);
    expect(await bars.evaluateAll((els) => els.map((e) => [e.getAttribute('color'), (e as any).target ?? null]))).toEqual([
      ['warning', 48],
      ['success', 40],
      ['default', null],
      ['error', 70],
      ['info', 50],
    ]);
    await expect(card.locator('.sf-quotas__delta').first()).toHaveText('+14% vs pace');
    await expect(card.locator('.sf-quotas__pool').nth(1).locator('void-badge')).toHaveText('stale');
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
    await expect(shared.locator('.sf-command-card__time')).toContainText('Snapshot');
    await expect(shared.locator('void-button')).toHaveCount(0);
    await expect(shared.locator('.sf-quotas__window')).toHaveCount(5);
    await shot(page, 'd-quotas-shared', theme);

    // The shared card survives a reload (it is a real message); ephemeral ones don't.
    await page.reload();
    await expect(page.locator('.sf-command-card--snapshot').last().locator('.sf-quotas__pool')).toHaveCount(2);

    await box(page).click();
    await page.keyboard.type('/quotas');
    await page.keyboard.press('Escape');
    await page.keyboard.press('Enter');
    await expect(cards(page)).toHaveCount(1);
    await cards(page).first().locator('.sf-command-card__dismiss').click();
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
}
