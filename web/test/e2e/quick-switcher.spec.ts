// The quick switcher keeps the arrow-key selection in view (#sharkfin#886).
import { test, expect } from '@playwright/test';
import { readFileSync } from 'fs';
import { tmpdir } from 'os';
import { join } from 'path';
import { archiveChannel, channelWith, request } from './image-viewer';
import { checkSwitcherKeepsSelectionInView, seedManyChannels } from './switcher-scroll';

function getConfig(): { daemonAddr: string; adminToken: string } {
  const path = process.env.SHARKFIN_E2E_CONFIG || join(tmpdir(), 'sharkfin-e2e-config.json');
  return JSON.parse(readFileSync(path, 'utf-8'));
}

let cleanup: (() => Promise<void>) | undefined;
test.beforeAll(async () => {
  const { daemonAddr, adminToken } = getConfig();
  cleanup = await seedManyChannels(daemonAddr, adminToken);
});
test.afterAll(() => cleanup?.());

test('arrow keys keep the selected quick switcher row in view', async ({ page }) => {
  const { daemonAddr, adminToken } = getConfig();
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${adminToken}` });
  await page.goto(`http://${daemonAddr}/ui/?channel=lounge`);
  await expect(page.getByText('reading', { exact: false }).first()).toBeVisible();
  await checkSwitcherKeepsSelectionInView(page);
});

// WebKitGTK can crash on a non-Latin-1 glyph with role="img" while a screen reader runs
// (https://bugs.webkit.org/show_bug.cgi?id=279313), so the star is hidden and its label is text.
test('a starred row says "Starred" without exposing the star glyph', async ({ page }) => {
  const config = getConfig();
  const channel = await channelWith(config, 'switcher-star', []);
  try {
    await request(config, config.adminToken, 'channel_star', { channel, starred: true });
    await page.setExtraHTTPHeaders({ Authorization: `Bearer ${config.adminToken}` });
    await page.goto(`http://${config.daemonAddr}/ui/?channel=lounge`);
    await expect(page.getByText('reading', { exact: false }).first()).toBeVisible();
    await page.keyboard.press('Control+k');
    await page.keyboard.type(channel);

    const row = page.locator('.sf-quick-switcher__list void-list-item');
    await expect(row).toHaveCount(1);
    await expect(row.locator('.sf-star--on')).toBeVisible();
    await expect(row).toMatchAriaSnapshot(`- listitem: "# ${channel} Starred"`);
    expect(await row.ariaSnapshot()).not.toContain('★');
    // The hidden text stays inside its row, so it can't add scrolling to the dialog.
    expect(
      await row.locator('.sf-visually-hidden').evaluate((el) => el.offsetParent === el.closest('void-list-item')),
    ).toBe(true);
  } finally {
    await request(config, config.adminToken, 'channel_star', { channel, starred: false });
    await archiveChannel(config, channel);
  }
});
