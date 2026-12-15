// Sender card on message avatars and author names (#sharkfin#857).
import { test, expect, type Locator, type Page } from '@playwright/test';
import axe from 'axe-core';
import { readFileSync } from 'fs';
import { tmpdir } from 'os';
import { join } from 'path';
import WebSocket from 'ws';

const CHANNEL = `cards-${Date.now().toString(36)}`;
const AGENT = 'ApiKey-v1 agent-key';
const LIVE = {
  model: 'model-a',
  provider: 'provider-a',
  harness: 'harness-a',
  harness_version: '2.1.0',
  runtime: 'adjutant-acp',
  adjutant_version: '0.9.0',
};
let agentWs: WebSocket;

function getConfig(): { daemonAddr: string; adminToken: string } {
  const path = process.env.SHARKFIN_E2E_CONFIG || join(tmpdir(), 'sharkfin-e2e-config.json');
  return JSON.parse(readFileSync(path, 'utf-8'));
}

async function api(method: string, path: string, authorization: string, body: object) {
  const res = await fetch(`http://${getConfig().daemonAddr}${path}`, {
    method,
    headers: { Authorization: authorization, 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  });
  if (!res.ok) throw new Error(`${method} ${path}: ${res.status} ${await res.text()}`);
}

const setLive = (metadata: object) => api('PUT', '/api/v1/me/metadata', AGENT, metadata);

test.beforeAll(async () => {
  const admin = `Bearer ${getConfig().adminToken}`;
  const messages = `/api/v1/channels/${CHANNEL}/messages`;
  await api('POST', '/api/v1/channels', admin, { name: CHANNEL, public: true });

  // Stays connected, so the agent is online and reports a work item.
  agentWs = new WebSocket(`ws://${getConfig().daemonAddr}/ws`, { headers: { Authorization: AGENT } });
  await new Promise<void>((resolve, reject) => {
    agentWs.once('open', () => resolve());
    agentWs.once('error', reject);
  });
  agentWs.send(JSON.stringify({ type: 'set_state', d: { state: 'working', work_item: 'wi_card' }, ref: 's1' }));

  await setLive({});
  await api('POST', messages, AGENT, { body: 'sent before metadata' });
  await api('POST', messages, admin, { body: 'a person speaks' });
  await setLive(LIVE);
  await api('POST', messages, AGENT, { body: 'sent with metadata' });
});

test.afterAll(() => agentWs?.close());
test.beforeEach(() => setLive(LIVE));

async function open(page: Page, theme: 'dark' | 'light' = 'dark') {
  const { daemonAddr, adminToken } = getConfig();
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${adminToken}` });
  await page.goto(`http://${daemonAddr}/ui/?channel=${CHANNEL}`);
  await page.evaluate((t) => {
    document.documentElement.dataset.theme = t;
    document.documentElement.dataset.voidTheme = 'aurora';
  }, theme);
  await expect(page.getByText('sent with metadata')).toBeVisible();
  await page.mouse.move(0, 0);
}

/** Position of every row and header, to prove that opening the card moves nothing. */
const layout = (page: Page) =>
  page.evaluate(() => [
    ...[...document.querySelectorAll('.sf-msg, .sf-msg__header, .sf-msg__avatar, .sf-input')].map((el) => {
      const r = el.getBoundingClientRect();
      return [r.x, r.y, r.width, r.height];
    }),
    [document.documentElement.scrollWidth, document.documentElement.scrollHeight],
  ]);

async function expectInViewport(page: Page, surface: Locator) {
  const box = (await surface.boundingBox())!;
  const { width, height } = page.viewportSize()!;
  expect(box.x).toBeGreaterThanOrEqual(0);
  expect(box.y).toBeGreaterThanOrEqual(0);
  expect(box.x + box.width).toBeLessThanOrEqual(width);
  expect(box.y + box.height).toBeLessThanOrEqual(height);
}

for (const theme of ['dark', 'light'] as const) {
  test(`avatar hover shows recorded and live details (${theme})`, async ({ page }, testInfo) => {
    await open(page, theme);
    const row = page.locator('.sf-msg', { hasText: 'sent with metadata' });
    const card = page.locator('.sf-user-card');
    await page.evaluate(() => document.fonts.ready);
    const before = await layout(page);

    await row.locator('.sf-msg__avatar').hover();
    await expect(card).toBeVisible();
    await expect(card.locator('void-badge')).toHaveText('agent');
    await expect(card.locator('.sf-user-card__status')).toContainText('Working');
    await expect(card.locator('.sf-user-card__work-item')).toHaveText('wi_card');
    await expect(card.locator('dd')).toHaveText([
      'model-a', 'provider-a', 'harness-a 2.1.0', 'adjutant-acp (Adjutant 0.9.0)',
    ]);
    await expect(card).not.toContainText('Currently:');
    expect(await layout(page)).toEqual(before);

    // The pointer can move onto the card without closing it.
    await card.hover();
    await page.waitForTimeout(600);
    await expect(card).toBeVisible();

    // A model change reaches the open card; the recorded model stays.
    await setLive({ ...LIVE, model: 'model-b' });
    await expect(card.locator('.sf-user-card__current')).toHaveText('Currently: model-b');
    await expect(card.locator('dd').first()).toHaveText('model-a');
    expect(await layout(page)).toEqual(before);
    await expectInViewport(page, page.locator('void-hover-card-content:popover-open'));

    await page.evaluate(axe.source);
    const violations = await page.evaluate(async () =>
      (await (window as unknown as { axe: typeof axe }).axe.run('.sf-messages')).violations.map(
        (v) => `${v.id}: ${v.nodes.map((n) => `${n.target.join(' ')} ${n.failureSummary}`).join('; ')}`,
      ),
    );
    expect(violations).toEqual([]);
    await page.screenshot({ path: testInfo.outputPath(`card-${theme}.png`) });

    await page.mouse.move(0, 0);
    await expect(card).toHaveCount(0);
  });
}

test('author name opens the card, and unrecorded metadata is labelled current', async ({ page }) => {
  await open(page);
  const card = page.locator('.sf-user-card');
  await page.locator('.sf-msg', { hasText: 'sent before metadata' }).locator('.sf-msg__author').hover();
  await expect(card).toContainText('Current, not recorded for this message');
  await expect(card.locator('dd').first()).toHaveText('model-a');
});

test('keyboard focus opens the card and Escape closes it', async ({ page }) => {
  await open(page);
  const card = page.locator('.sf-user-card');
  const avatar = page.locator('.sf-msg', { hasText: 'a person speaks' }).getByRole('img', { name: 'admin' });
  await avatar.focus();
  await expect(card).toContainText('admin');
  await expect(card.locator('dl')).toHaveCount(0);
  await page.keyboard.press('Escape');
  await expect(card).toHaveCount(0);
  await expect(avatar).toBeFocused();
});

test('works in the Latest feed on a narrow screen', async ({ page }) => {
  await open(page);
  await page.locator('.sf-sidebar__feed-item').first().click();
  // The feed also holds messages from other runs of this file against the same daemon.
  const row = page.locator('.sf-msg', { hasText: 'sent with metadata' }).last();
  await expect(row.locator('.sf-msg__channel-tag')).toBeVisible();
  await page.setViewportSize({ width: 360, height: 420 });
  // Tapping focuses the avatar, which keeps the card open while the compact action row appears.
  await row.locator('.sf-msg__avatar').click();
  await expect(page.locator('.sf-user-card dd').first()).toHaveText('model-a');
  await expectInViewport(page, page.locator('void-hover-card-content:popover-open'));
});
