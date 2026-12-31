// The axis labels of the Stats page's charts are readable (#sharkfin#3440): drawn undistorted at the caption size,
// never touching each other and never cut off by their card, on wide and narrow screens and for every range.
//
// `STATS_SHOTS=<dir>` saves review screenshots, dark and light.
import { test, expect, type Page } from '@playwright/test';
import { mkdirSync } from 'fs';
import { join } from 'path';
import { routeUntilClosed } from './route';
import { getConfig, openScopeHost } from './scope-host';

const SHOTS = process.env.STATS_SHOTS;
const SIZES = { wide: { width: 1920, height: 1080 }, desktop: { width: 1280, height: 900 }, narrow: { width: 390, height: 844 } };
const RANGES = [7, 30, 90];

/** Counts of a busy server, so that the value axes have labels like `2.5k` and `100k` too. */
function busyStats(days: number) {
  let total = 84_000;
  const daily = Array.from({ length: days }, (_, i) => {
    const count = 900 + ((i * 7919) % 1300);
    total += count;
    return { date: new Date(Date.UTC(2026, 11, 24 - (days - 1 - i))).toISOString().slice(0, 10), count, total };
  });
  return {
    days,
    time_zone: 'America/Edmonton',
    totals: {
      today: { count: 1204, previous: 1100 },
      week: { count: 6120, previous: 7015 },
      all_time: { count: total, previous: 84_000 },
    },
    daily,
    hourly: Array.from({ length: 24 }, (_, h) => 300 + ((h * 487) % 1900)),
    channels: ['lounge', 'releases', 'random'].map((name, i) => ({ uuid: `stats-${i}`, name, count: 900 - i * 210 })),
    senders: { people: 4100, agents: 38_200, services: 950 },
  };
}

async function serveStats(page: Page) {
  await routeUntilClosed(page, '**/api/v1/stats/messages**', (route) =>
    route.fulfill({ json: busyStats(Number(new URL(route.request().url()).searchParams.get('days') ?? 30)) }),
  );
}

interface Axes {
  name: string;
  /** Screen pixels per SVG unit. */
  scaleX: number;
  scaleY: number;
  /** The smallest font size of a label on the screen, in pixels. */
  fontSize: number;
  xLabels: string[];
  yLabels: string[];
  /** Pairs of neighbouring X labels that overlap. */
  overlaps: string[];
  /** Labels that reach out of the chart's drawing or its card. */
  clipped: string[];
}

/** The drawn charts, once their size and labels have settled. */
async function readAxes(page: Page, days: number): Promise<Axes[]> {
  const stats = page.getByRole('region', { name: 'Message statistics' });
  await expect(stats.getByRole('table', { name: `Messages per day, last ${days} days` })).toBeAttached();
  await expect(stats.locator(':is(void-bar-chart, void-line-chart) > svg[data-phase="idle"]')).toHaveCount(4);
  const read = () =>
    stats.locator(':is(void-bar-chart, void-line-chart)').evaluateAll((charts) =>
      charts.map((chart) => {
        const svg = chart.querySelector('svg')!;
        const box = svg.getBoundingClientRect();
        const card = chart.closest('void-card')!.getBoundingClientRect();
        const { a: scaleX, d: scaleY } = svg.getScreenCTM()!;
        const drawn = (axis: string) =>
          [...svg.querySelectorAll(`[class$="-${axis}-axis"] text`)]
            .filter((t) => getComputedStyle(t).display !== 'none')
            .map((t) => ({ text: t.textContent!, box: t.getBoundingClientRect(), size: parseFloat(getComputedStyle(t).fontSize) }));
        const x = drawn('x');
        const y = drawn('y');
        const left = Math.max(box.left, card.left) - 0.5;
        const right = Math.min(box.right, card.right) + 0.5;
        return {
          name: chart.getAttribute('aria-label')!,
          scaleX,
          scaleY,
          fontSize: Math.min(...[...x, ...y].map((l) => l.size * Math.min(scaleX, scaleY))),
          xLabels: x.map((l) => l.text),
          yLabels: y.map((l) => l.text),
          overlaps: x.slice(1).flatMap((l, i) => (l.box.left < x[i]!.box.right ? [`${x[i]!.text} / ${l.text}`] : [])),
          clipped: [...x, ...y].filter((l) => l.box.left < left || l.box.right > right).map((l) => l.text),
        };
      }),
    );
  let last = '';
  await expect
    .poll(async () => {
      const now = JSON.stringify(await read());
      const settled = now === last;
      last = now;
      return settled;
    })
    .toBe(true);
  return JSON.parse(last) as Axes[];
}

async function showRange(page: Page, days: number) {
  await page.getByRole('radio', { name: `${days} days` }).click();
}

/** The caption size of the theme (`--void-text-xs`), in pixels. */
const captionSize = (page: Page) =>
  page.evaluate(() => {
    const probe = document.createElement('span');
    probe.style.fontSize = 'var(--void-text-xs)';
    document.body.append(probe);
    const size = parseFloat(getComputedStyle(probe).fontSize);
    probe.remove();
    return size;
  });

for (const [size, viewport] of Object.entries(SIZES)) {
  test(`axis labels are readable (${size})`, async ({ page }) => {
    await page.setViewportSize(viewport);
    await serveStats(page);
    await page.setExtraHTTPHeaders({ Authorization: `Bearer ${getConfig().aliceToken}` });
    await page.goto(`http://${getConfig().daemonAddr}/stats`);
    const caption = await captionSize(page);
    for (const days of RANGES) {
      await showRange(page, days);
      for (const chart of await readAxes(page, days)) {
        const at = `${chart.name} (${JSON.stringify(chart)})`;
        expect.soft(chart.scaleX, `drawn at its real width: ${at}`).toBeCloseTo(1, 1);
        expect.soft(chart.scaleY, `drawn at its real height: ${at}`).toBeCloseTo(1, 1);
        expect.soft(chart.fontSize, `caption size: ${at}`).toBeGreaterThanOrEqual(caption - 0.1);
        expect.soft(chart.overlaps, `X labels apart: ${at}`).toEqual([]);
        expect.soft(chart.clipped, `labels inside the card: ${at}`).toEqual([]);
        // Thinned out, not gone: three labels are the least that show a scale.
        expect.soft(chart.xLabels.length, `enough X labels: ${at}`).toBeGreaterThanOrEqual(3);
        expect.soft(chart.yLabels.length, `enough Y labels: ${at}`).toBeGreaterThanOrEqual(3);
      }
    }
  });
}

// Scope's older Voidable draws every label, which the style sheet thins out; its sizes are Scope's to fix.
test('X labels stay apart in a Scope with an older Voidable', async ({ page }) => {
  await page.setViewportSize(SIZES.desktop);
  await serveStats(page);
  await openScopeHost(page, { scopeVoidable: true });
  await page.locator('.sf-sidebar__stats-item:visible').click();
  for (const days of RANGES) {
    await showRange(page, days);
    for (const chart of await readAxes(page, days)) {
      expect.soft(chart.overlaps, chart.name).toEqual([]);
      expect.soft(chart.xLabels.length, chart.name).toBeGreaterThanOrEqual(3);
    }
  }
});

if (SHOTS) {
  for (const [size, viewport] of Object.entries(SIZES)) {
    for (const theme of ['dark', 'light'] as const) {
      test(`screenshots (${size}, ${theme})`, async ({ page }) => {
        mkdirSync(SHOTS, { recursive: true });
        // Tall enough to hold the whole page, which scrolls inside itself.
        await page.setViewportSize({ width: viewport.width, height: size === 'narrow' ? 2000 : 1300 });
        await serveStats(page);
        await page.emulateMedia({ colorScheme: theme });
        await page.setExtraHTTPHeaders({ Authorization: `Bearer ${getConfig().aliceToken}` });
        await page.goto(`http://${getConfig().daemonAddr}/stats`);
        await page.evaluate((t) => document.documentElement.setAttribute('data-theme', t), theme);
        for (const days of RANGES) {
          await showRange(page, days);
          await readAxes(page, days);
          await page.screenshot({ path: join(SHOTS, `stats-${days}d-${size}-${theme}-${test.info().project.name}.png`) });
        }
      });
    }
  }
}
