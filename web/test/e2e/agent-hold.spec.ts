// Interrupt & hold and Release on an agent's hover card, against a fake Flow (fake-flow.ts).
import { test, expect, type Page } from '@playwright/test';
import axe from 'axe-core';
import { readFileSync } from 'fs';
import { tmpdir } from 'os';
import { join } from 'path';

const RUN = Date.now().toString(36);
const CHANNEL = `holds-${RUN}`;
const AGENT = 'ApiKey-v1 agent-key';
const PHONE = { width: 390, height: 780 };
const DESKTOP = { width: 1280, height: 800 };

interface Config {
  daemonAddr: string;
  adminToken: string;
  aliceToken: string;
  flowUrl: string;
}

function getConfig(): Config {
  const path = process.env.SHARKFIN_E2E_CONFIG || join(tmpdir(), 'sharkfin-e2e-config.json');
  return JSON.parse(readFileSync(path, 'utf-8'));
}

async function post(url: string, body: object, authorization = '') {
  const res = await fetch(url, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', ...(authorization ? { Authorization: authorization } : {}) },
    body: JSON.stringify(body),
  });
  if (!res.ok) throw new Error(`POST ${url}: ${res.status} ${await res.text()}`);
  const text = await res.text();
  return text ? JSON.parse(text) : undefined;
}

const api = (path: string, authorization: string, body: object) =>
  post(`http://${getConfig().daemonAddr}${path}`, body, authorization);
const flow = (action: string, body: object = {}) => post(`${getConfig().flowUrl}/test/${action}`, body);

/** Posts a message by the agent, stamped with a hold target of its own. */
async function say(name: string) {
  const id = `wkr_${name}_${RUN}`;
  const body = `message from ${name}`;
  const sent = await api(`/api/v1/channels/${CHANNEL}/messages`, AGENT, {
    body,
    metadata: { sender_metadata: { model: 'model-a', hold_target: `worker:${id}` } },
  });
  return { target: `worker:${id}`, body, messageId: sent.id as number };
}

async function open(page: Page, token: string, viewport = DESKTOP, theme: 'dark' | 'light' = 'dark') {
  await page.setViewportSize(viewport);
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${token}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${CHANNEL}`);
  await page.evaluate((t) => {
    document.documentElement.dataset.theme = t;
    document.documentElement.dataset.voidTheme = 'aurora';
  }, theme);
}

const card = (page: Page) => page.locator('.sf-user-card');
const state = (page: Page) => card(page).locator('.sf-hold__state');
const dialog = (page: Page) => page.locator('.sf-hold-dialog');

async function openCard(page: Page, body: string, tap = false) {
  const avatar = page.locator('.sf-msg', { hasText: body }).locator('.sf-msg__avatar');
  if (tap) await avatar.click();
  else await avatar.hover();
  await expect(card(page)).toBeVisible();
}

test.beforeAll(async () => {
  const admin = `Bearer ${getConfig().adminToken}`;
  await api('/api/v1/channels', admin, { name: CHANNEL, public: true });
  await api(`/api/v1/channels/${CHANNEL}/join`, `Bearer ${getConfig().aliceToken}`, {});
});

// Other specs measure the sidebar, which this channel would make longer.
test.afterAll(() => api(`/api/v1/channels/${CHANNEL}/archive`, `Bearer ${getConfig().adminToken}`, {}));
test.beforeEach(() => flow('fail', { times: 0 }));

test('hold, follow it live, and release it', async ({ page }, testInfo) => {
  const { target, body } = await say(`flow-${testInfo.project.name}`);
  await open(page, getConfig().adminToken);
  await openCard(page, body);
  await card(page).getByRole('button', { name: 'Interrupt & hold' }).click();

  await expect(dialog(page)).toContainText(target);
  await dialog(page).getByRole('textbox', { name: 'Reason' }).fill('looping on one command');
  await dialog(page).getByRole('button', { name: 'Interrupt & hold' }).click();
  await expect(dialog(page).getByRole('textbox')).toBeHidden();

  await page.mouse.move(0, 0);
  await openCard(page, body);
  await expect(state(page)).toHaveText('Hold requested');
  await expect(card(page)).toContainText('admin via sharkfin');
  await expect(card(page)).toContainText('looping on one command');

  // Events change the open card and its presence.
  for (const [wire, label] of [
    ['holding', 'Holding'],
    ['paused_unconfirmed', 'Paused, not confirmed'],
    ['quiesced', 'Stopped'],
  ] as const) {
    await flow('change', { target, state: wire });
    await expect(state(page)).toHaveText(label);
    await expect(card(page).locator('.sf-user-card__status')).toContainText(label);
  }

  await card(page).getByRole('button', { name: 'Release' }).click();
  await expect(state(page)).toHaveText('Released');
  await expect(card(page).getByRole('button', { name: 'Interrupt & hold' })).toBeVisible();

  const sent = (await flow('requests')).filter((r: any) => r.body.target_id === target.split(':')[1]);
  expect(sent).toHaveLength(1);
  expect(sent[0].body.actor).toMatchObject({ username: 'admin', kind: 'user' });
});

test('a hold that changed is reloaded, not released', async ({ page }, testInfo) => {
  const { target, body, messageId } = await say(`conflict-${testInfo.project.name}`);
  await api('/api/v1/agent-holds', `Bearer ${getConfig().adminToken}`, { message_id: messageId, reason: 'first' });
  await open(page, getConfig().adminToken);
  await openCard(page, body);
  await expect(card(page)).toContainText('first');
  await flow('change', { target, generation: 2, state: 'holding', reason: 'second', silent: true });
  await card(page).getByRole('button', { name: 'Release' }).click();
  await expect(card(page).getByRole('alert')).toContainText('This hold changed');
  await expect(state(page)).toHaveText('Holding');
  await expect(card(page)).toContainText('second');
  await card(page).getByRole('button', { name: 'Release' }).click();
  await expect(state(page)).toHaveText('Released');
});

test('a failure is shown and not tried again', async ({ page }, testInfo) => {
  const { target, body } = await say(`fail-${testInfo.project.name}`);
  await open(page, getConfig().adminToken);
  await openCard(page, body);
  await card(page).getByRole('button', { name: 'Interrupt & hold' }).click();
  await expect(dialog(page)).toContainText(target);
  await flow('fail', { times: 1 });
  await dialog(page).getByRole('button', { name: 'Interrupt & hold' }).click();
  await expect(dialog(page)).toContainText('hold request failed');
  await page.waitForTimeout(1500);
  const sent = (await flow('requests')).filter((r: any) => r.body.target_id === target.split(':')[1]);
  expect(sent).toHaveLength(1);
});

test('a target Flow cannot answer for is not confirmed', async ({ page }, testInfo) => {
  const { target, body } = await say(`unresolved-${testInfo.project.name}`);
  await flow('fail', { times: 100 });
  await open(page, getConfig().adminToken);
  await openCard(page, body);
  await expect(card(page).getByRole('alert')).toContainText('hold request failed');
  await expect(card(page)).not.toContainText(target);
  await card(page).getByRole('button', { name: 'Interrupt & hold' }).click();
  await expect(dialog(page)).toContainText('hold request failed');
  await expect(dialog(page)).not.toContainText(target);
  await expect(dialog(page).getByRole('button', { name: 'Interrupt & hold' })).toBeDisabled();
  const sent = (await flow('requests')).filter((r: any) => r.body.target_id === target.split(':')[1]);
  expect(sent).toHaveLength(0);
});

test('without the permission there is nothing to press', async ({ page }, testInfo) => {
  const { body } = await say(`alice-${testInfo.project.name}`);
  await open(page, getConfig().aliceToken);
  await openCard(page, body);
  await expect(card(page)).toContainText('model-a');
  await expect(card(page).locator('.sf-hold')).toHaveCount(0);
});

for (const [size, viewport] of [['desktop', DESKTOP], ['phone', PHONE]] as const) {
  for (const theme of ['dark', 'light'] as const) {
    test(`fits and reads well (${size}, ${theme})`, async ({ page }, testInfo) => {
      const { target, body, messageId } = await say(`look-${size}-${theme}-${testInfo.project.name}`);
      await open(page, getConfig().adminToken, viewport, theme);
      await openCard(page, body, size === 'phone');
      await page.evaluate(() => document.fonts.ready);
      await page.evaluate(axe.source);

      const look = async (name: string, shown = page.locator('void-hover-card-content:popover-open'), root = '.sf-user-card') => {
        await page.waitForTimeout(400); // the card fades in
        const box = (await shown.boundingBox())!;
        expect(box.x).toBeGreaterThanOrEqual(0);
        expect(box.y).toBeGreaterThanOrEqual(0);
        expect(box.x + box.width).toBeLessThanOrEqual(viewport.width);
        expect(box.y + box.height).toBeLessThanOrEqual(viewport.height);
        const violations = await page.evaluate(
          async (selector) =>
            (await (window as unknown as { axe: typeof axe }).axe.run(selector)).violations.map(
              (v) => `${v.id}: ${v.nodes.map((n) => n.failureSummary).join('; ')}`,
            ),
          root,
        );
        expect(violations).toEqual([]);
        await page.screenshot({ path: testInfo.outputPath(`${name}-${size}-${theme}.png`) });
      };

      await expect(card(page).getByRole('button', { name: 'Interrupt & hold' })).toBeEnabled();
      await look('idle');
      await api('/api/v1/agent-holds', `Bearer ${getConfig().adminToken}`, { message_id: messageId, reason: 'deleting files outside its repository' });
      await flow('change', { target, state: 'holding', runner: { status: 'holding' } });
      await expect(state(page)).toHaveText('Holding');
      await look('holding');
      await flow('change', {
        target,
        state: 'paused_unconfirmed',
        runner: { status: 'unreachable', detail: 'no answer within 5s' },
        vm: { status: 'paused' },
      });
      await expect(state(page)).toHaveText('Paused, not confirmed');
      await look('paused');
      await flow('change', { target, generation: 2, state: 'holding', silent: true });
      await card(page).getByRole('button', { name: 'Release' }).click();
      await expect(card(page).getByRole('alert')).toContainText('This hold changed');
      await look('conflict');
      // The card shrinks: keep the pointer at its top, or it is left outside and the card closes.
      await card(page).locator('.sf-user-card__name').hover();
      await card(page).getByRole('button', { name: 'Release' }).dispatchEvent('click');
      await expect(state(page)).toHaveText('Released');
      await look('released');

      const lookAtDialog = (name: string) => look(name, dialog(page).getByRole('dialog'), '.sf-hold-dialog');
      await card(page).getByRole('button', { name: 'Interrupt & hold' }).click();
      await expect(dialog(page)).toContainText(target);
      await dialog(page).getByRole('textbox', { name: 'Reason' }).fill('deleting files outside its repository');
      await lookAtDialog('hold');
      await dialog(page).getByRole('button', { name: 'Cancel' }).click();
      await expect(dialog(page).getByRole('textbox')).toBeHidden();

      await flow('fail', { times: 100 });
      await page.mouse.move(0, 0);
      await openCard(page, body, size === 'phone');
      await expect(card(page).getByRole('alert')).toContainText('hold request failed');
      await look('failure-card');
      await card(page).getByRole('button', { name: 'Interrupt & hold' }).click();
      await expect(dialog(page)).toContainText('hold request failed');
      await lookAtDialog('failure');
    });

    test(`shows no controls without the permission (${size}, ${theme})`, async ({ page }, testInfo) => {
      const { body } = await say(`none-${size}-${theme}-${testInfo.project.name}`);
      await open(page, getConfig().aliceToken, viewport, theme);
      await openCard(page, body, size === 'phone');
      await expect(card(page)).toContainText('model-a');
      await expect(card(page).locator('.sf-hold')).toHaveCount(0);
      await page.waitForTimeout(400);
      await page.screenshot({ path: testInfo.outputPath(`no-permission-${size}-${theme}.png`) });
    });
  }
}
