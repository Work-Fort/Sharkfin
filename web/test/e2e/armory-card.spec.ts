// The /armory card in the frame of a message, with Equip and Installed rows, and what the other slash command
// cards share with it: thumb-sized menu items, facts kept together on a phone, who shared an answer.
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
    w.__runs = [] as string[][];
    w.__nav = [] as string[];
    w.__WORKFORT_ENTITIES__ = { resolve: async () => null, navigate: (route: string) => w.__nav.push(route) };
    const icon = (color: string) => `/ui/test-icons/app.svg?color=${encodeURIComponent(color)}`;
    const app = (id: string, name: string, tagline: string, version: string, author: string, category: string, color: string, more = {}) => ({
      id, name: id, label: name, tagline, version, author, category, license: 'MIT', iconUrl: icon(color), status: 'available', compatible: true,
      installRoute: `/forts/home/armory/${id}`, ...more,
    });
    const answers: Record<string, (args: string) => unknown> = {
      armory: (query) => ({
        ok: true, kind: 'armory', query, categories: ['Planning', 'Monitoring', 'Design'], storeRoute: '/forts/home/armory',
        apps: [
          app('task-board', 'Task Board', 'Plan work on boards that your agents can update', '1.4.0', 'Example Org', 'Planning', '#7c3aed', {
            status: 'installed', openRoute: '/forts/home/task-board',
          }),
          app('log-lens', 'Log Lens', 'Search and graph the logs of every service', '0.9.2', 'Northwind', 'Monitoring', '#ea580c', {
            commands: [{ name: 'tail', description: 'Follow a log' }],
          }),
          app('sketch-pad', 'Sketch Pad', 'Draw diagrams together and export them as SVG', '2.1.0', 'Studio Nine', 'Design', '#db2777'),
          app('query-desk', 'Query Desk', 'Run saved SQL queries and share the results', '1.0.3', 'Example Org', 'Monitoring', '#0284c7'),
        ],
      }),
      cluster: () => ({
        ok: true, kind: 'markdown', title: 'Cluster', route: '/forts/home/nexus',
        body: '- **Machines:** 3 of 3 online\n- **Running jobs:** 7\n- **Leader:** node-1\n- **Waiting jobs:** 2',
      }),
    };
    w.__WORKFORT_COMMANDS__ = {
      list: async () => [
        { name: 'armory', description: 'Equip your Fort', serviceLabel: 'Armory', serviceIcon: icon('#334155') },
        { name: 'cluster', description: 'Cluster', serviceLabel: 'Nexus', serviceIcon: icon('#0f766e') },
      ],
      subscribe: () => () => {},
      execute: async (name: string, args: string) => {
        w.__runs.push([name, args]);
        return answers[name](args);
      },
    };
  });
  await page.route('**/ui/test-icons/*', (route) => {
    const color = new URL(route.request().url()).searchParams.get('color');
    return route.fulfill({
      contentType: 'image/svg+xml',
      body: `<svg xmlns="http://www.w3.org/2000/svg" width="44" height="44" viewBox="0 0 44 44"><rect width="44" height="44" fill="${color}"/><circle cx="22" cy="22" r="8" fill="none" stroke="#fff" stroke-width="2"/></svg>`,
    });
  });
}

/** Gives alice a display name in the user list: the daemon doesn't send one yet. */
async function nameAlice(page: Page) {
  await page.routeWebSocket(/\/ws(\?|$)/, (ws) => {
    const server = ws.connectToServer();
    server.onMessage((raw) => {
      const msg = JSON.parse(String(raw));
      const alice = msg.d?.users?.find?.((u: { username: string }) => u.username === 'alice');
      if (!alice) return ws.send(raw);
      alice.display_name = 'Alice';
      ws.send(JSON.stringify(msg));
    });
  });
}

const cards = (page: Page) => page.locator('.sf-msg--ephemeral');

async function run(page: Page, command: string): Promise<Locator> {
  await page.locator('void-compose-input textarea').click();
  await page.keyboard.type(`/${command} `);
  await page.keyboard.press('Enter');
  await expect(cards(page)).toHaveCount(1);
  return cards(page).first();
}

const rect = (l: Locator) => l.evaluate((el) => {
  const { left, right, top, bottom, height } = el.getBoundingClientRect();
  return { left, right, top, bottom, height };
});

for (const [name, viewport, theme] of [
  ['desktop-dark', { width: 1440, height: 900 }, 'dark'],
  ['desktop-light', { width: 1440, height: 900 }, 'light'],
  ['phone-dark', { width: 390, height: 844 }, 'dark'],
] as const) {
  test(`ArmorySlashCardUsesMessageFrameAndEquipRows (${name})`, async ({ page }) => {
    const phone = viewport.width < 640;
    await page.setViewportSize(viewport);
    const config = getConfig();
    const channel = await channelWith(config, 'armory-card', [config.aliceToken]);
    await installBridge(page);
    await nameAlice(page);
    await page.setExtraHTTPHeaders({ Authorization: `Bearer ${config.aliceToken}` });
    await page.goto(`http://${config.daemonAddr}/ui/?channel=${channel}`);
    await page.evaluate((t) => {
      document.documentElement.dataset.theme = t;
      document.documentElement.dataset.voidTheme = 'aurora';
    }, theme);

    // The frame of a message, with every button under the card.
    const card = await run(page, 'armory');
    await expect(card.locator('.sf-msg__gutter .sf-command-card-tile img')).toHaveCount(1);
    await expect(card.locator('.sf-command-card__title')).toHaveText('Equip your Fort');
    await expect(card.locator('.sf-command-card__time')).toHaveText(/\d/);
    await expect(card.locator('.sf-command-card__note')).toHaveText('Only you can see this');
    await expect(card.locator('.sf-command-card__note svg')).toBeVisible();
    await expect(card.locator('.sf-command-card__head void-button')).toHaveCount(0);
    const buttons = card.locator('.sf-command-card__foot void-button:visible');
    await expect(buttons).toHaveText(phone ? ['Open full Armory', '', 'Close'] : ['Open full Armory', 'Refresh', 'Close']);
    const boxes = await Promise.all((await buttons.all()).map(rect));
    expect(boxes[0].left).toBeCloseTo((await rect(card.locator('.sf-command-card__body'))).left, 0);
    for (const [i, b] of boxes.entries()) {
      expect(b.top).toBeCloseTo(boxes[0].top, 0);
      if (i) expect(b.left - boxes[i - 1].right).toBeCloseTo(8, 0);
      if (phone) expect(b.height).toBeCloseTo(44, 0);
    }

    // Rows: installed ones say so and open, the others can be equipped.
    const rows = card.locator('.sf-armory__app');
    await expect(rows.locator('.sf-armory__name')).toHaveText(['Task Board', 'Log Lens', 'Sketch Pad', 'Query Desk']);
    await expect(rows.locator('.sf-armory__meta')).toHaveText([
      'v1.4.0 by Example Org', 'v0.9.2 by Northwind', 'v2.1.0 by Studio Nine', 'v1.0.3 by Example Org',
    ]);
    await expect(rows.locator('.sf-armory__action')).toHaveText(['Open', 'Equip', 'Equip', 'Equip']);
    await expect(rows.locator('.sf-armory__status')).toHaveText(['Installed']);
    await expect(rows.nth(0).locator('.sf-armory__status .sf-cmd-state__dot')).toBeVisible();
    await expect(rows.nth(0).locator('.sf-armory__action')).toHaveAttribute('variant', 'outline');
    await expect(rows.nth(1).locator('.sf-armory__action')).toHaveAttribute('variant', 'filled');
    expect(await rows.nth(1).evaluate((el) => getComputedStyle(el).borderTopWidth)).toBe('1px');
    const edges = await Promise.all((await rows.locator('.sf-armory__action').all()).map(rect));
    for (const e of edges) {
      expect(e.right).toBeCloseTo(edges[0].right, 0);
      if (phone) expect(e.height).toBeCloseTo(44, 0);
    }
    expect(await card.evaluate((el) => el.scrollWidth <= el.clientWidth + 1)).toBe(true);

    // The search on the left of the categories; under each other on a phone.
    const search = card.locator('.sf-armory__search input');
    const category = card.locator('.sf-armory__category select');
    await expect(search).toHaveAttribute('placeholder', 'Search apps and commands');
    await expect(category.locator('option')).toHaveText(['All categories', 'Planning', 'Monitoring', 'Design']);
    const [searchBox, categoryBox] = [await rect(search), await rect(category)];
    if (phone) expect(categoryBox.top).toBeGreaterThanOrEqual(searchBox.bottom);
    else expect(categoryBox.left).toBeGreaterThan(searchBox.right);
    if (test.info().project.name === 'chromium') {
      mkdirSync(SHOTS, { recursive: true });
      await page.mouse.move(0, 0);
      await page.screenshot({ path: join(SHOTS, `armory-${name}.png`) });
    }

    await rows.nth(0).locator('.sf-armory__action').click();
    await rows.nth(1).locator('.sf-armory__action').click();
    await card.locator('.sf-armory__store a').click();
    expect(await page.evaluate(() => (window as any).__nav)).toEqual([
      '/forts/home/task-board', '/forts/home/armory/log-lens', '/forts/home/armory',
    ]);

    await category.selectOption('Monitoring');
    await expect(rows.locator('.sf-armory__name')).toHaveText(['Log Lens', 'Query Desk']);
    await search.fill('tail');
    await expect(rows.locator('.sf-armory__name')).toHaveText(['Log Lens']);
    await category.selectOption('Design');
    await expect(rows).toHaveCount(0);
    await category.selectOption('All categories');
    await search.fill('sketch');
    await expect(rows.locator('.sf-armory__name')).toHaveText(['Sketch Pad']);

    // Refresh keeps the search. On a phone it is in the menu, in a thumb-sized row.
    if (phone) {
      await card.locator('.sf-command-card__more void-button').click();
      const items = card.locator('void-dropdown-menu-item:visible');
      await expect(items).toHaveText(['Refresh']);
      expect((await rect(items.first())).height).toBeCloseTo(44, 0);
      await items.first().click();
    } else {
      await card.locator('.sf-command-card__refresh').click();
    }
    await expect.poll(() => page.evaluate(() => (window as any).__runs.at(-1))).toEqual(['armory', 'sketch']);
    await expect(search).toHaveValue('sketch');
    await card.locator('.sf-command-card__close').click();
    await expect(cards(page)).toHaveCount(0);

    // Facts: the same groups in one column on a phone as in the two columns of a desktop.
    const cluster = await run(page, 'cluster');
    const facts = cluster.locator('.sf-command-card__facts > div');
    await expect(facts.locator('dt')).toHaveText(['Machines', 'Leader', 'Running jobs', 'Waiting jobs']);
    const at = await Promise.all((await facts.all()).map(rect));
    if (phone) {
      for (const i of [1, 2, 3]) expect(at[i].top).toBeGreaterThanOrEqual(at[i - 1].bottom);
    } else {
      expect([at[1].left, at[3].left]).toEqual([at[0].left, at[2].left]);
      expect(at[2].left).toBeGreaterThan(at[0].right);
      expect([at[2].top, at[3].top]).toEqual([at[0].top, at[1].top]);
    }

    // Shared: by the name people know, and as far from the bottom of its highlight as from the top.
    if (phone) {
      await cluster.locator('.sf-command-card__more void-button').click();
      const items = cluster.locator('void-dropdown-menu-item:visible');
      await expect(items).toHaveText(['Refresh', 'Share to channel']);
      for (const item of await items.all()) expect((await rect(item)).height).toBeCloseTo(44, 0);
      await items.nth(1).click();
    } else {
      await cluster.locator('.sf-command-card__share').click();
    }
    const shared = page.locator('.sf-msg').filter({ has: page.locator('.sf-command-card--snapshot') });
    await expect(shared.locator('.sf-command-card__note')).toHaveText(/^Shared by\s+Alice$/);
    await shared.hover();
    const row = await rect(shared);
    expect(row.bottom - (await rect(shared.locator('.sf-command-card__open'))).bottom).toBeCloseTo(8, 0);
    expect((await rect(shared.locator('.sf-command-card-tile'))).top - row.top).toBeCloseTo(8, 0);
  });
}
