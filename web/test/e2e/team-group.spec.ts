// @<team>-team groups from Hive (see the fake Hive in setup.ts): offered in @-autocomplete, and
// mentioning one notifies every member of the team.
import { test, expect, type Page } from '@playwright/test';
import WebSocket from 'ws';
import { getConfig } from './scope-host';

const userToken = () => getConfig().typistTokens[test.info().project.name]!;

async function request(type: string, d: object, token = userToken()): Promise<any> {
  const ws = new WebSocket(`ws://${getConfig().daemonAddr}/ws`, { headers: { Authorization: `Bearer ${token}` } });
  try {
    return await new Promise((resolve, reject) => {
      ws.once('error', reject);
      ws.once('open', () => ws.send(JSON.stringify({ type, d, ref: '1' })));
      ws.on('message', (raw) => {
        const msg = JSON.parse(String(raw));
        if (msg.ref !== '1') return;
        if (msg.ok) resolve(msg.d);
        else reject(new Error(`${type}: ${JSON.stringify(msg.d)}`));
      });
    });
  } finally {
    ws.close();
  }
}

const GROUP = 'workfort-team';
let channel = '';

test.beforeAll(async () => {
  const { adminToken, aliceToken } = getConfig();
  channel = `teamgroup-${test.info().project.name}-${Date.now().toString(36)}`;
  await request('channel_create', { name: channel, public: true }, adminToken);
  await request('channel_join', { channel });
  await request('channel_join', { channel }, aliceToken);
  // The group fills in once Hive has been polled after the typist first connected.
  await expect
    .poll(async () => (await request('mention_group_get', { slug: GROUP }).catch(() => null))?.members ?? [], { timeout: 15_000 })
    .toEqual(expect.arrayContaining(['alice', `typist-${test.info().project.name}`]));
});

test.afterAll(async () => {
  await request('channel_archive', { channel }, getConfig().adminToken);
});

const box = (page: Page) => page.locator('void-compose-input textarea');
const list = (page: Page) => page.locator('void-compose-input-suggestions');

test('@workfort-team autocompletes and notifies the team', async ({ page }) => {
  const mentions = async () =>
    ((await request('unread_counts', {}, getConfig().aliceToken)).counts as { channel: string; mention_count: number }[])
      .find((c) => c.channel === channel)?.mention_count ?? 0;
  expect(await mentions()).toBe(0);

  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${userToken()}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  await expect(page.getByRole('button', { name: 'Attach files' })).toBeVisible();
  await box(page).click();
  await page.keyboard.type('@workfort-t');
  const option = list(page).locator(`void-option[value="${GROUP}"]`);
  await expect(option).toBeVisible();
  await expect(option).toContainText('group');
  await expect(option).toContainText(/Notify \d+ members/);
  await expect(list(page).locator('void-option[active]')).toHaveAttribute('value', GROUP);
  await page.keyboard.press('Tab');
  await page.keyboard.type('the release is out');
  await page.keyboard.press('Enter');
  await expect(page.locator('.sf-msg').last()).toContainText(`@${GROUP} the release is out`);

  await expect.poll(mentions).toBe(1);
});
