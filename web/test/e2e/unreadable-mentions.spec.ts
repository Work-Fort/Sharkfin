// The note under a message you sent that mentions someone who can't read the channel, against a real daemon.
import { test, expect } from '@playwright/test';
import { getConfig } from './scope-host';
import { request } from './files';

test("sending notes who can't read the channel, until reload", async ({ page }) => {
  const project = test.info().project.name;
  const { adminToken, askTokens } = getConfig();
  const channel = `unread-${Date.now().toString(36)}`;
  await request('capabilities', {}, askTokens[project]!.answerer); // signs the answerer up
  await request('channel_create', { name: channel, public: false }, adminToken);
  try {
    await page.setExtraHTTPHeaders({ Authorization: `Bearer ${adminToken}` });
    await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
    const box = page.locator('void-compose-input textarea');
    await box.fill(`@answerer-${project} please look`);
    await box.press('Escape');
    await box.press('Enter');

    const sent = page.locator('.sf-msg').filter({ hasText: 'please look' });
    const note = sent.locator('.sf-msg__unreadable');
    await expect(note).toHaveText(`@answerer-${project} can't read #${channel} and wasn't notified.`);
    if (process.env.UNREADABLE_SHOT) await page.screenshot({ path: process.env.UNREADABLE_SHOT });

    await page.reload();
    await expect(sent).toBeVisible();
    await expect(note).toHaveCount(0);
  } finally {
    await request('channel_archive', { channel }, adminToken);
  }
});
