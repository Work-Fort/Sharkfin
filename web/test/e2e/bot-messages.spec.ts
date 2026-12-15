// Bot (service) messages look different from agent and user messages, in both
// themes and in forced-colors mode (#scope#519).
import { test, expect, type Page } from '@playwright/test';
import axe from 'axe-core';
import { readFileSync } from 'fs';
import { tmpdir } from 'os';
import { join } from 'path';
import { installColorHelpers } from './color';

const CHANNEL = `bots-${Date.now().toString(36)}`;

function getConfig(): { daemonAddr: string; adminToken: string } {
  const path = process.env.SHARKFIN_E2E_CONFIG || join(tmpdir(), 'sharkfin-e2e-config.json');
  return JSON.parse(readFileSync(path, 'utf-8'));
}

async function post(path: string, authorization: string, body: object) {
  const res = await fetch(`http://${getConfig().daemonAddr}${path}`, {
    method: 'POST',
    headers: { Authorization: authorization, 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  });
  if (!res.ok) throw new Error(`${path}: ${res.status} ${await res.text()}`);
}

test.beforeAll(async () => {
  const admin = `Bearer ${getConfig().adminToken}`;
  const bot = 'ApiKey-v1 bridge-key';
  const messages = `/api/v1/channels/${CHANNEL}/messages`;
  await post('/api/v1/channels', admin, { name: CHANNEL, public: true });
  await post(messages, admin, { body: 'plain user message' });
  await post(messages, bot, { body: 'Deploy finished, see #lounge, `v1.2` and https://example.com' });
  await post(messages, bot, { body: '@admin approval needed' });
});

async function open(page: Page, theme: 'dark' | 'light', query = '') {
  const { daemonAddr, adminToken } = getConfig();
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${adminToken}` });
  await page.goto(`http://${daemonAddr}/ui/?channel=${CHANNEL}${query}`);
  await page.evaluate((t) => {
    document.documentElement.dataset.theme = t;
    document.documentElement.dataset.voidTheme = 'aurora';
  }, theme);
  await expect(page.getByText('approval needed')).toBeVisible();
  await page.mouse.move(0, 0);
  // .sf-msg transitions its background for 0.3s after the theme switch.
  await page.waitForTimeout(500);
}

for (const theme of ['dark', 'light'] as const) {
  test(`bot messages in the ${theme} theme`, async ({ page }, testInfo) => {
    await open(page, theme);
    await installColorHelpers(page);

    const user = page.locator('.sf-msg', { hasText: 'plain user message' });
    const bot = page.locator('.sf-msg', { hasText: 'Deploy finished' });
    const mention = page.locator('.sf-msg', { hasText: 'approval needed' });
    await expect(user).not.toHaveClass(/sf-msg--bot/);
    await expect(bot).toHaveClass(/sf-msg--bot/);
    await expect(bot.locator('.sf-msg__header void-badge')).toHaveText('bot');
    await expect(mention).toHaveClass(/sf-msg--mentioned/);
    await expect(mention).not.toHaveClass(/sf-msg--bot/);
    await expect(mention.locator('.sf-msg__header void-badge')).toHaveText('bot');

    // Pill text needs 4.5:1; the border needs 3:1 against the surface around it.
    const got = await bot.evaluate((el) => {
      const { rgba, over, parentOf, bgOf, ratio } = window.__color;
      const pill = el.querySelector('.sf-msg__header void-badge')!;
      const border = getComputedStyle(el).boxShadow.match(/^(.*?\))\s/)![1];
      const surface = bgOf(parentOf(el));
      return {
        pill: ratio(over(rgba(getComputedStyle(pill).color), bgOf(pill)), bgOf(pill)),
        border: ratio(over(rgba(border), surface), surface),
        tinted: ratio(bgOf(el), surface),
      };
    });
    expect(got.pill).toBeGreaterThanOrEqual(4.5);
    expect(got.border).toBeGreaterThanOrEqual(3);
    expect(got.tinted).toBeGreaterThan(1);

    await page.evaluate(axe.source);
    const violations = await page.evaluate(async () =>
      (await (window as unknown as { axe: typeof axe }).axe.run('.sf-messages')).violations.map(
        (v) => `${v.id}: ${v.nodes.map((n) => `${n.target.join(' ')} ${n.failureSummary}`).join('; ')}`,
      ),
    );
    expect(violations).toEqual([]);
    await page.screenshot({ path: testInfo.outputPath(`bots-${theme}.png`) });
  });
}

test('deep-link highlight wins over the bot style', async ({ page }) => {
  await open(page, 'dark', '&seq=2');
  const bot = page.locator('.sf-msg', { hasText: 'Deploy finished' });
  await expect(bot).toHaveClass(/sf-msg--highlighted/);
  await expect(bot).toHaveCSS('outline-style', 'solid');
  expect(await bot.evaluate((el) => getComputedStyle(el).boxShadow)).not.toContain('inset');
});

test('bot border survives forced colors', async ({ page }) => {
  await page.emulateMedia({ forcedColors: 'active' });
  await open(page, 'dark');
  await expect(page.locator('.sf-msg', { hasText: 'Deploy finished' })).toHaveCSS('border-left-width', '3px');
});
