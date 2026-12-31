// The sidebar's nav icons are drawn equally wide, so every label keeps the same distance from its icon (#sharkfin#5117).
//
// `NAV_ICON_SHOTS=<dir>` saves close-ups of the nav rows, dark and light.
import { test, expect, type Page } from '@playwright/test';
import { mkdirSync } from 'fs';
import { join } from 'path';
import { getConfig, openScopeHost } from './scope-host';
import { rest } from './sidebar-metrics';

const SHOTS = process.env.NAV_ICON_SHOTS;
const NAV = ['Decisions', 'Search messages', 'Latest feed', 'Stats', 'Storage'];

test.use({ viewport: { width: 1280, height: 720 }, deviceScaleFactor: 4 });

const mounts: Record<string, (page: Page) => Promise<unknown>> = {
  standalone: async (page) => {
    await page.setExtraHTTPHeaders({ Authorization: `Bearer ${getConfig().adminToken}` });
    await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=lounge`);
  },
  Scope: (page) => openScopeHost(page, { token: getConfig().adminToken }),
};

for (const [where, open] of Object.entries(mounts)) {
  test(`SidebarNavIconsAreEvenlySpacedFromLabels, ${where}`, async ({ page }) => {
    await open(page);
    const sidebar = page.locator('.sf-sidebar').filter({ visible: true });
    const items = sidebar.locator('.sf-sidebar__feed-item').filter({ visible: true });
    await expect(items.locator('.sf-sidebar__feed-label')).toHaveText(NAV);
    await expect(items.locator('svg.sf-sidebar__feed-icon')).toHaveCount(NAV.length);

    // What is drawn, strokes included, in screen pixels: the svg boxes are equal whatever is inside them.
    const rows = await items.evaluateAll((els) =>
      els.map((el) => {
        const svg = el.querySelector<SVGSVGElement>('svg.sf-sidebar__feed-icon')!;
        const label = el.querySelector('.sf-sidebar__feed-label')!;
        const shape = svg.getBBox();
        const toScreen = svg.getScreenCTM()!;
        const half = parseFloat(getComputedStyle(svg).strokeWidth) / 2;
        const left = toScreen.e + (shape.x - half) * toScreen.a;
        const right = toScreen.e + (shape.x + shape.width + half) * toScreen.a;
        const text = document.createRange();
        text.selectNodeContents(label);
        const labelX = text.getBoundingClientRect().x;
        return { name: label.textContent!, left, labelX, gap: labelX - right, stroke: half * 2 * toScreen.a };
      }),
    );
    const [first] = rows;
    for (const row of rows) {
      const about = `${row.name} ${JSON.stringify(row)}, ${first.name} ${JSON.stringify(first)}`;
      expect.soft(Math.abs(row.left - first.left), `icon start: ${about}`).toBeLessThanOrEqual(0.25);
      expect.soft(Math.abs(row.labelX - first.labelX), `label start: ${about}`).toBeLessThanOrEqual(0.25);
      expect.soft(Math.abs(row.gap - first.gap), `icon to label: ${about}`).toBeLessThanOrEqual(0.25);
      expect.soft(Math.abs(row.stroke - first.stroke), `stroke: ${about}`).toBeLessThanOrEqual(0.05);
      expect.soft(row.gap, `room before the label: ${about}`).toBeGreaterThanOrEqual(5);
    }

    if (!SHOTS) return;
    mkdirSync(SHOTS, { recursive: true });
    await rest(page);
    for (const theme of ['dark', 'light'] as const) {
      await page.emulateMedia({ colorScheme: theme });
      await page.evaluate((t) => (document.documentElement.dataset.theme = t), theme);
      // Past the color transitions.
      await page.waitForTimeout(400);
      for (const [part, list] of [['top', '.sf-sidebar__feed'], ['stats', '.sf-sidebar__stats']]) {
        await sidebar.locator(list).filter({ visible: true }).screenshot({ path: join(SHOTS, `${where}-${part}-${theme}.png`) });
      }
    }
  });
}
