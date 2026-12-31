// A slash command's Markdown answer drawn as meters (SlashCommandAnswer.summary), only visible to you
// and shared, in standalone and mounted in Scope; and /quotas snapshots shared before it existed.
import { test, expect, type Locator, type Page } from '@playwright/test';
import { mkdirSync } from 'fs';
import { tmpdir } from 'os';
import { join } from 'path';
import { channelWith } from './image-viewer';
import { getConfig, openScopeHost } from './scope-host';

const SHOTS = process.env.SHARKFIN_SHOTS_DIR || join(tmpdir(), 'sharkfin-slash-shots');
const MIN = 60_000;

/** Imitates Scope's command bridge: /usage answers with valid meters, /bad-* with invalid ones. */
async function installBridge(page: Page) {
  await page.addInitScript((min) => {
    const w = window as any;
    w.__runs = 0;
    w.__nav = [] as string[];
    w.__WORKFORT_ENTITIES__ = { resolve: async () => null, navigate: (route: string) => w.__nav.push(route) };
    const names = ['usage', 'bad-percent', 'bad-shape', 'bad-route'];
    const at = Date.now() + min / 2; // half a minute spare, so a slow run still reads the same
    const iso = (minutes: number) => new Date(at + minutes * min).toISOString();
    const summary = {
      groups: [
        {
          title: 'team-max', subtitle: 'Shared plan', stale: true,
          meters: [
            { label: '5-hour', percent: 62, targetPercent: 48, detail: '62% used, 14 points over pace', tone: 'warning', resetsAt: iso(192) },
            { label: 'Weekly', percent: 31, targetPercent: 40, detail: '31% used, 9 points under pace', tone: 'success', resetsAt: iso(3 * 1440) },
            { label: 'Daily', percent: 0, tone: 'neutral' },
          ],
        },
        {
          title: 'solo', stale: false,
          meters: [
            { label: 'Monthly', percent: 100, detail: 'limit reached', tone: 'danger', resetsAt: iso(4) },
            { label: 'Tokens', detail: '12k tokens used', tone: 'info' },
          ],
        },
      ],
      observedAt: new Date().toISOString(),
      route: '/forts/home/usage',
    };
    const summaries: Record<string, unknown> = {
      usage: summary,
      'bad-percent': { groups: [{ title: 'G', meters: [{ label: 'M', percent: 101 }] }] },
      'bad-shape': { groups: [{ title: 'G', meters: 'none' }] },
      'bad-route': { ...summary, route: 'https://evil.example/' },
    };
    w.__WORKFORT_COMMANDS__ = {
      list: async () => names.map((name) => ({ name, description: `Runs ${name}` })),
      subscribe: () => () => {},
      execute: async (name: string) => {
        w.__runs++;
        return { ok: true, kind: 'markdown', title: 'Usage', body: '**5-hour:** 62% used', summary: summaries[name] };
      },
    };
  }, MIN);
}

type Mount = 'standalone' | 'scope';

async function open(page: Page, mount: Mount, channel: string, theme: string) {
  const { daemonAddr, aliceToken } = getConfig();
  if (mount === 'scope') {
    await openScopeHost(page, { channel });
  } else {
    await page.setExtraHTTPHeaders({ Authorization: `Bearer ${aliceToken}` });
    await page.goto(`http://${daemonAddr}/ui/?channel=${channel}`);
  }
  await page.evaluate((t) => {
    document.documentElement.dataset.theme = t;
    document.documentElement.dataset.voidTheme = 'aurora';
  }, theme);
  await expect(page.locator('void-compose-input textarea')).toBeVisible();
}

async function run(page: Page, command: string) {
  await page.locator('void-compose-input textarea').click();
  await page.keyboard.type(`/${command} `);
  await page.keyboard.press('Enter');
}

const ephemeral = (page: Page) => page.locator('.sf-msg--ephemeral .sf-command-card');
const snapshots = (page: Page) => page.locator('.sf-command-card--snapshot');

async function shot(card: Locator, name: string) {
  if (test.info().project.name !== 'chromium') return;
  mkdirSync(SHOTS, { recursive: true });
  await card.screenshot({ path: join(SHOTS, `${name}.png`) });
}

async function expectMeters(card: Locator) {
  await expect(card.locator('.sf-meters__title')).toHaveText(['team-max', 'solo']);
  await expect(card.locator('.sf-meters__group').first().locator('void-badge')).toHaveText('stale');
  await expect(card.locator('.sf-meters__group').nth(1).locator('void-badge')).toHaveCount(0);
  await expect(card.locator('.sf-meters__usage')).toHaveText(['62% used', '31% used', '0% used', '100% used']);
  await expect(card.locator('.sf-meters__state')).toHaveText(['Over pace', 'Under pace', 'Limit reached', '12k tokens used']);
  await expect(card.locator('.sf-meters__bar').first()).toHaveAttribute('title', '62% used, 14 points over pace');
  const bars = card.locator('void-progress');
  await expect(bars).toHaveCount(4);
  expect(await bars.evaluateAll((els) => els.map((e) => [e.getAttribute('color'), (e as any).target ?? null]))).toEqual([
    ['warning', 48], ['success', 40], ['default', null], ['error', null],
  ]);
  await expect(card.locator('.sf-meters__resets')).toHaveText([
    'Resets in 3 hours', /^Resets in [23] days$/, /^Resets in [34] minutes$/,
  ]);
  await expect(card.locator('.sf-meters__resets').first()).toHaveAttribute('title', /\d/);
  await expect(card.locator('.sf-command-card__md')).toHaveCount(0);
  await expect(card.locator('a.sf-command-card__route')).toHaveAttribute('href', '/forts/home/usage');
  // Nothing sticks out of the card.
  const frame = (await card.boundingBox())!;
  for (const el of await card.locator('.sf-meters__label, .sf-meters__usage, .sf-meters__state, .sf-meters__resets, void-progress').all()) {
    const b = (await el.boundingBox())!;
    expect(b.x).toBeGreaterThanOrEqual(frame.x);
    expect(b.x + b.width).toBeLessThanOrEqual(frame.x + frame.width);
  }
}

for (const mount of ['standalone', 'scope'] as const) {
  for (const theme of ['dark', 'light']) {
    test(`draws meters; Open, Refresh, Share to channel and Close work (${mount}, ${theme})`, async ({ page }) => {
      const config = getConfig();
      const channel = await channelWith(config, 'meters', [config.aliceToken]);
      await installBridge(page);
      await open(page, mount, channel, theme);
      await run(page, 'usage');
      const card = ephemeral(page).first();
      await expectMeters(card);
      await expect(card.locator('.sf-command-card__note')).toHaveText('Only you can see this');
      await shot(card, `h-summary-${mount}-${theme}`);

      await card.locator('a.sf-command-card__route').click();
      expect(await page.evaluate(() => (window as any).__nav)).toEqual(['/forts/home/usage']);
      await card.locator('.sf-command-card__refresh').click();
      await expect.poll(() => page.evaluate(() => (window as any).__runs)).toBe(2);
      await expect(ephemeral(page)).toHaveCount(1);

      await card.locator('.sf-command-card__share').click();
      await expect(ephemeral(page)).toHaveCount(0);
      await expect(snapshots(page)).toHaveCount(1);
      await page.reload(); // a real message: it comes back from the server
      await page.evaluate((t) => (document.documentElement.dataset.theme = t), theme);
      const shared = snapshots(page).first();
      await expectMeters(shared);
      await expect(shared.locator('.sf-command-card__time')).toHaveText(/\d/);
      await expect(shared.locator('void-button')).toHaveText(['Open Usage']);
      await shot(shared, `i-summary-shared-${mount}-${theme}`);

      await run(page, 'usage');
      await ephemeral(page).first().locator('.sf-command-card__close').click();
      await expect(ephemeral(page)).toHaveCount(0);
    });

    test(`shows only the Markdown of an invalid summary (${mount}, ${theme})`, async ({ page }) => {
      const config = getConfig();
      const channel = await channelWith(config, 'meters-bad', [config.aliceToken]);
      await installBridge(page);
      await open(page, mount, channel, theme);
      for (const [i, name] of ['bad-percent', 'bad-shape', 'bad-route'].entries()) {
        await run(page, name);
        const card = ephemeral(page).nth(i);
        await expect(card.locator('.sf-command-card__md strong')).toHaveText('5-hour:');
        await expect(card.locator('.sf-meters, void-progress, .sf-command-card__route')).toHaveCount(0);
      }
      await shot(ephemeral(page).first(), `j-summary-invalid-${mount}-${theme}`);
    });

    test(`still draws a /quotas snapshot shared earlier (${mount}, ${theme})`, async ({ page }) => {
      const config = getConfig();
      const channel = await channelWith(config, 'quotas-old', [config.aliceToken]);
      // As Sharkfin stored it before summaries; don't build it with today's code.
      const metadata = {
        command_card: {
          version: 1, command: 'quotas', kind: 'quotas', title: 'LLM quotas', fetched_at: '2026-12-18T10:00:00Z', body: 'LLM quotas',
          data: {
            pools: [
              {
                id: 'p1', provider: 'anthropic', account: 'team-max', stale: true,
                windows: [
                  { window: 'five_hour', shortLabel: '5h', percent: 62, active: true, pacePercent: 48, paceDelta: 14, paceStatus: 'over', resetsAt: 1797598800000 },
                  { window: 'weekly', label: 'Weekly', percent: 10, active: false, pacePercent: null, paceDelta: null, paceStatus: 'idle', resetsAt: 0 },
                ],
              },
            ],
          },
        },
      };
      const res = await fetch(`http://${config.daemonAddr}/api/v1/channels/${channel}/messages`, {
        method: 'POST',
        headers: { Authorization: `Bearer ${config.adminToken}`, 'Content-Type': 'application/json' },
        body: JSON.stringify({ body: 'LLM quotas', metadata }),
      });
      expect(res.ok).toBe(true);
      await open(page, mount, channel, theme);
      const card = snapshots(page).first();
      await expect(card.locator('.sf-command-card__title')).toHaveText('LLM quotas');
      await expect(card.locator('.sf-meters__title')).toHaveText('team-max');
      await expect(card.locator('.sf-meters__subtitle')).toHaveText('Anthropic');
      await expect(card.locator('void-badge')).toHaveText('stale');
      await expect(card.locator('.sf-meters__label')).toHaveText(['5h', 'Weekly']);
      await expect(card.locator('.sf-meters__usage')).toHaveText(['62% used', '10% used']);
      await expect(card.locator('.sf-meters__state')).toHaveText(['Over pace']);
      await expect(card.locator('.sf-meters__resets')).toHaveText([/^Reset(s in)? .*\d/]);
      expect(await card.locator('void-progress').evaluateAll((els) => els.map((e) => [e.getAttribute('color'), (e as any).target ?? null]))).toEqual([
        ['warning', 48], ['default', null],
      ]);
      await shot(card, `k-quotas-legacy-${mount}-${theme}`);
    });
  }
}

test('meters fit a phone', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 780 });
  const config = getConfig();
  const channel = await channelWith(config, 'meters-phone', [config.aliceToken]);
  await installBridge(page);
  await open(page, 'standalone', channel, 'dark');
  await run(page, 'usage');
  await expectMeters(ephemeral(page).first());
  await shot(ephemeral(page).first(), 'l-summary-phone-dark');
});
