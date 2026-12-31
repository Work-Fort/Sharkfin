// Slash command answers framed like messages from their app: Quotas in columns, lists, facts, nothing
// found, a failure, and a shared card, on a desktop in both themes and on a phone.
import { test, expect, type Locator, type Page } from '@playwright/test';
import { mkdirSync } from 'fs';
import { tmpdir } from 'os';
import { join } from 'path';
import { channelWith } from './image-viewer';
import { getConfig } from './scope-host';

const SHOTS = process.env.SHARKFIN_SHOTS_DIR || join(tmpdir(), 'sharkfin-slash-shots');

async function installBridge(page: Page) {
  await page.addInitScript(() => {
    const w = window as any;
    w.__runs = [] as string[];
    w.__WORKFORT_ENTITIES__ = { resolve: async () => null, navigate: () => {} };
    const icon = (path: string, color: string) =>
      `/ui/test-icons/${path}.svg?color=${encodeURIComponent(color)}`;
    const at = Date.now() + 60_000;
    const hours = (n: number) => at + n * 3600_000;
    const pool = (account: string, provider: string, windows: object[]) => ({ id: account, account, provider, windows });
    const markdown = (title: string, body: string, route: string) => ({ ok: true, kind: 'markdown', title, body, route });
    const answers: Record<string, () => unknown> = {
      quotas: () => ({
        ok: true, kind: 'quotas', title: 'Quotas', route: '/forts/home/quotas', fetchedAt: new Date().toISOString(),
        data: {
          pools: [
            pool('claude-work', 'anthropic', [
              { window: '5h', label: '5 hours', percent: 22, pacePercent: 36, paceDelta: -14, paceStatus: 'under', resetsAt: hours(3) },
              { window: 'wk', label: 'Weekly', percent: 62, pacePercent: 48, paceDelta: 14, paceStatus: 'over', resetsAt: hours(96) },
            ]),
            pool('claude-personal', 'anthropic', [
              { window: '5h', label: '5 hours', percent: 9, pacePercent: 40, paceDelta: -31, paceStatus: 'under', resetsAt: hours(3) },
              { window: 'wk', label: 'Weekly', percent: 100, paceStatus: 'critical', resetsAt: hours(8) },
            ]),
            pool('gemini-main', 'google', [
              { window: 'd', label: 'Daily', percent: 18, pacePercent: 20, paceDelta: -2, paceStatus: 'on', resetsAt: hours(19) },
            ]),
          ],
        },
      }),
      roster: () => markdown('Agents', [
        '| Agent | Team | State | Model |', '|---|---|---|---|', '| cad-agent | Hardware | Online | model-b |',
        '| hive-lead | Platform | Offline | model-a |', '| release-bot | Platform | Failed | model-a |',
      ].join('\n'), '/forts/home/hive'),
      cluster: () => markdown('Cluster', '- **Machines:** 3 of 3 online\n- **Running jobs:** 7\n- **Leader:** node-1\n- **Waiting jobs:** 2', '/forts/home/nexus'),
      workitem: () => ({ ok: false, code: 'not_found', message: 'No work item matches your search.' }),
      broken: () => ({ ok: false, code: 'failed', message: 'Flow did not answer.' }),
    };
    w.__WORKFORT_COMMANDS__ = {
      list: async () => [
        { name: 'quotas', description: 'Quotas', serviceLabel: 'Quotas', serviceIcon: icon('quotas', '#0f766e') },
        { name: 'roster', description: 'Agents', serviceLabel: 'Hive', serviceIcon: icon('hive', '#b45309') },
        { name: 'cluster', description: 'Cluster', serviceLabel: 'Nexus' },
        { name: 'workitem', description: 'Work item', serviceLabel: 'Flow' },
        { name: 'broken', description: 'Fails', serviceLabel: 'Flow' },
      ],
      subscribe: () => () => {},
      execute: async (name: string) => {
        w.__runs.push(name);
        return answers[name]();
      },
    };
  });
  await page.route('**/ui/test-icons/*', (route) => {
    const color = new URL(route.request().url()).searchParams.get('color');
    return route.fulfill({
      contentType: 'image/svg+xml',
      body: `<svg xmlns="http://www.w3.org/2000/svg" width="36" height="36" viewBox="0 0 36 36"><rect width="36" height="36" fill="${color}"/><circle cx="18" cy="18" r="7" fill="none" stroke="#fff" stroke-width="2"/></svg>`,
    });
  });
}

async function open(page: Page, channel: string, theme: string) {
  const { daemonAddr, aliceToken } = getConfig();
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${aliceToken}` });
  await page.goto(`http://${daemonAddr}/ui/?channel=${channel}`);
  await page.evaluate((t) => {
    document.documentElement.dataset.theme = t;
    document.documentElement.dataset.voidTheme = 'aurora';
  }, theme);
  await expect(page.locator('void-compose-input textarea')).toBeVisible();
}

const cards = (page: Page) => page.locator('.sf-msg--ephemeral');

/** Runs a command and returns the card of its answer. */
async function run(page: Page, command: string): Promise<Locator> {
  const n = await cards(page).count();
  await page.locator('void-compose-input textarea').click();
  await page.keyboard.type(`/${command} `);
  await page.keyboard.press('Enter');
  await expect(cards(page)).toHaveCount(n + 1);
  const card = cards(page).nth(n);
  await expect(card.locator('void-spinner')).toHaveCount(0);
  return card;
}

async function shot(page: Page, name: string) {
  if (test.info().project.name !== 'chromium') return;
  mkdirSync(SHOTS, { recursive: true });
  await page.mouse.move(0, 0);
  await page.screenshot({ path: join(SHOTS, `${name}.png`) });
}

const xOf = (rows: Locator, sel: string, edge: 'left' | 'right') =>
  rows.locator(sel).evaluateAll((els, e) => els.map((el) => Math.round(el.getBoundingClientRect()[e as 'left'])), edge);

/** What sticks out of the card's right edge. */
const outside = (card: Locator) =>
  card.evaluate((el) => {
    const right = el.getBoundingClientRect().right + 1;
    return [...el.querySelectorAll('*')]
      .filter((c) => c.getBoundingClientRect().right > right)
      .map((c) => `${c.tagName}.${c.className} ${c.getBoundingClientRect().right} > ${right}`);
  });

const footButtons = (card: Locator) => card.locator('.sf-command-card__foot void-button:visible');

/** No button in the header, the note under the title on a phone, and the buttons in one row from the left, 8px apart. */
async function expectHeadAndFoot(card: Locator, phone: boolean) {
  await expect(card.locator('.sf-command-card__head void-button')).toHaveCount(0);
  const box = async (sel: string) => (await card.locator(sel).boundingBox())!;
  const [title, note, body] = [await box('.sf-command-card__title'), await box('.sf-command-card__note'), await box('.sf-command-card__body')];
  if (phone) {
    expect(note.y).toBeGreaterThanOrEqual(title.y + title.height - 1);
    expect(Math.abs(note.x - title.x)).toBeLessThan(1);
    expect(Math.abs(body.x - (await box('.sf-command-card-tile')).x)).toBeLessThan(1);
  } else {
    expect(note.y).toBeLessThan(title.y + title.height);
  }
  const buttons = await footButtons(card).evaluateAll((els) =>
    els.map((el) => el.getBoundingClientRect()).map(({ x, y, width, height }) => ({ x, y, width, height })),
  );
  expect(Math.abs(buttons[0].x - body.x)).toBeLessThan(1);
  for (const [i, b] of buttons.entries()) {
    if (phone) expect(b.height).toBeCloseTo(44, 0);
    if (!i) continue;
    expect(b.y).toBeCloseTo(buttons[0].y, 0);
    expect(b.x - buttons[i - 1].x - buttons[i - 1].width).toBeCloseTo(8, 0);
  }
}

for (const [name, viewport, theme] of [
  ['desktop-dark', { width: 1440, height: 900 }, 'dark'],
  ['desktop-light', { width: 1440, height: 900 }, 'light'],
  ['phone-dark', { width: 390, height: 844 }, 'dark'],
  ['phone-light', { width: 390, height: 844 }, 'light'],
] as const) {
  test(`SlashCommandCardsUseMessageFrameAndAlignedQuotas (${name})`, async ({ page }) => {
    const phone = viewport.width < 640;
    await page.setViewportSize(viewport);
    const config = getConfig();
    const channel = await channelWith(config, 'card-frame', [config.aliceToken]);
    await installBridge(page);
    await open(page, channel, theme);

    // Quotas: the frame of a message, and one column each for usage, state and reset.
    const quotas = await run(page, 'quotas');
    await expect(quotas.locator('.sf-command-card-tile img')).toHaveJSProperty('naturalWidth', 36);
    await expect(quotas.locator('.sf-command-card__title')).toHaveText('Quotas');
    await expect(quotas.locator('.sf-command-card__time')).toHaveText(/\d/);
    await expect(quotas.locator('.sf-command-card__note')).toHaveText('Only you can see this');
    await expect(footButtons(quotas)).toHaveText(phone ? ['Open Quotas', '', 'Close'] : ['Open Quotas', 'Refresh', 'Share to channel', 'Close']);
    await expectHeadAndFoot(quotas, phone);
    const rows = quotas.locator('.sf-meters__meter');
    await expect(rows.locator('.sf-meters__usage')).toHaveText(['22% used', '62% used', '9% used', '100% used', '18% used']);
    await expect(rows.locator('.sf-meters__state')).toHaveText(['Under pace', 'Over pace', 'Under pace', 'Limit reached', 'On pace']);
    await expect(rows.locator('.sf-meters__resets')).toHaveText([
      'Resets in 3 hours', 'Resets in 4 days', 'Resets in 3 hours', 'Resets in 8 hours', 'Resets in 19 hours',
    ]);
    await expect(quotas.locator('.sf-cmd-state__warning')).toHaveCount(1);
    await expect(rows.nth(3).locator('.sf-cmd-state__warning')).toBeVisible();
    for (const [sel, edge] of [['.sf-meters__usage', 'right'], ['.sf-meters__state', 'left'], ['.sf-meters__resets', 'right'], ['void-progress', 'left']] as const) {
      expect(new Set(await xOf(rows, sel, edge)).size, sel).toBe(1);
    }
    expect(await outside(quotas)).toEqual([]);
    await shot(page, `quotas-${name}`);

    // Refresh runs it again in place; on a phone it is in the three dots menu.
    if (phone) {
      await quotas.locator('.sf-command-card__more void-button').click();
      await expect(quotas.locator('void-dropdown-menu-item:visible')).toHaveText(['Refresh', 'Share to channel']);
      await shot(page, `quotas-menu-${name}`);
      await quotas.locator('void-dropdown-menu-item', { hasText: 'Refresh' }).click();
    } else {
      await quotas.locator('.sf-command-card__refresh').click();
    }
    await expect.poll(() => page.evaluate(() => (window as any).__runs.filter((r: string) => r === 'quotas').length)).toBe(2);
    await expect(cards(page)).toHaveCount(1);

    // Close is the only way to close it.
    await quotas.locator('.sf-command-card__close').click();
    await expect(cards(page)).toHaveCount(0);

    // A list, short facts, nothing found.
    const roster = await run(page, 'roster');
    await expect(roster.locator('.sf-command-card__table tbody tr')).toHaveCount(3);
    await expect(roster.locator('.sf-cmd-state')).toHaveText(['Online', 'Offline', 'Failed']);
    await expect(roster.locator('.sf-cmd-state__warning')).toHaveCount(1);
    expect(await outside(roster)).toEqual([]);
    const cluster = await run(page, 'cluster');
    await expect(cluster.locator('.sf-command-card__facts dd')).toHaveText(['3 of 3 online', '7', 'node-1', '2']);
    await expect(cluster.locator('.sf-command-card-tile')).toHaveText('N');
    expect(await outside(cluster)).toEqual([]);
    const empty = await run(page, 'workitem');
    await expect(empty.locator('.sf-command-card__body')).toHaveText('No work item matches your search.');
    await expect(empty.locator('[role="alert"]')).toHaveCount(0);
    await expect(footButtons(empty)).toHaveText(['Close']);
    for (const card of [roster, cluster, empty]) await expectHeadAndFoot(card, phone);
    await shot(page, `lists-facts-empty-${name}`);
    for (const card of [empty, cluster, roster]) await card.locator('.sf-command-card__close').click();
    await expect(cards(page)).toHaveCount(0);

    // A failure, with another go at it.
    const failed = await run(page, 'broken');
    await expect(failed.locator('[role="alert"]')).toHaveText('Flow did not answer.');
    await expect(failed.locator('.sf-command-card__error .sf-cmd-state__warning')).toBeVisible();
    await failed.locator('.sf-command-card__retry', { hasText: 'Try again' }).click();
    await expect.poll(() => page.evaluate(() => (window as any).__runs.filter((r: string) => r === 'broken').length)).toBe(2);

    // Shared: who shared it, its link, and no other control.
    const toShare = await run(page, 'quotas');
    if (phone) {
      await toShare.locator('.sf-command-card__more void-button').click();
      await toShare.locator('void-dropdown-menu-item', { hasText: 'Share to channel' }).click();
    } else {
      await toShare.locator('.sf-command-card__share').click();
    }
    const shared = page.locator('.sf-msg').filter({ has: page.locator('.sf-command-card--snapshot') });
    await expect(shared).toHaveCount(1);
    await expect(shared.locator('.sf-command-card__note')).toContainText('Shared by Alice');
    await expect(shared.locator('.sf-command-card-tile img')).toHaveCount(1);
    await expect(shared.locator('.sf-command-card void-button')).toHaveText(['Open Quotas']);
    await expect(shared.locator('.sf-msg__author')).toHaveCount(0);
    await expectHeadAndFoot(shared, phone);
    await shot(page, `shared-and-failed-${name}`);
  });
}
