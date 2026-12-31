// An agent that connects for the first time while a page is open, against a real daemon.
import { test, expect } from '@playwright/test';
import WebSocket from 'ws';
import { getConfig } from './scope-host';
import { request } from './files';

test('MentionHighlightsNewlyConnectedUserWithoutReload', async ({ page }) => {
  const { project, retry } = test.info();
  const { adminToken, daemonAddr, newcomerTokens } = getConfig();
  const name = `newcomer-${project.name}-${retry}`;
  const channel = `newcomer-${Date.now().toString(36)}`;
  let agent: WebSocket | undefined;
  await request('channel_create', { name: channel, public: true }, adminToken);
  try {
    let loads = 0;
    page.on('load', () => loads++);
    await page.setExtraHTTPHeaders({ Authorization: `Bearer ${adminToken}` });
    await page.goto(`http://${daemonAddr}/ui/?channel=${channel}`);

    const row = (text: string) => page.locator('.sf-msg').filter({ hasText: text });
    const pill = (text: string) => row(text).locator('.sf-mention').getByText(`@${name}`, { exact: true });
    const box = page.locator('void-compose-input textarea');
    const suggestion = page.locator(`void-compose-input-suggestions void-option[value="${name}"]`);

    // Nobody has this name yet.
    await request('send_message', { channel, body: `early word for @${name}` }, adminToken);
    await expect(row('early word')).toBeVisible();
    await expect(pill('early word')).toHaveCount(0);

    agent = new WebSocket(`ws://${daemonAddr}/ws`, { headers: { Authorization: `Bearer ${newcomerTokens[project.name]![retry]}` } });
    await new Promise<void>((resolve, reject) => {
      agent!.once('open', () => resolve());
      agent!.once('error', reject);
    });

    await request('send_message', { channel, body: `later word for @${name}` }, adminToken);
    await expect(pill('later word')).toBeVisible();
    await expect(pill('early word')).toBeVisible();

    await pill('early word').hover();
    await expect(row('early word').locator('.sf-user-card__name').filter({ hasText: name })).toBeVisible();
    await page.mouse.move(0, 0);

    await box.click();
    await page.keyboard.type(`@${name.slice(0, -2)}`);
    await expect(suggestion).toBeVisible();
    if (process.env.NEWCOMER_SHOT) await page.screenshot({ path: process.env.NEWCOMER_SHOT });
    expect(loads).toBe(1);
  } finally {
    agent?.close();
    await request('channel_archive', { channel }, adminToken);
  }
});
