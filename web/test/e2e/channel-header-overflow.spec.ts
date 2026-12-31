// The channel header has at most a few controls in one row, however wide the window (#workfort#3912): the
// notifications and one menu with every other action.
// Set HEADER_SHOTS_DIR to save pictures.
import { test, expect, type Page } from '@playwright/test';
import { join } from 'path';
import { actionItems, actionsButton, channelHeader, chooseAction } from './channel-actions';
import { archiveChannel, request } from './image-viewer';
import { getConfig, openScopeHost } from './scope-host';

test.use({ viewport: { width: 1600, height: 900 } });

const SHOTS = process.env.HEADER_SHOTS_DIR;
const ACTIONS = ['New sub-channel', 'Rename', 'Set team', 'Move', 'Make private', 'Make default', 'Wake agents', 'Archive'];

const channels: string[] = [];
test.afterAll(async () => {
  for (const channel of channels.splice(0)) await archiveChannel(getConfig(), channel);
});

async function open(page: Page, where: 'standalone' | 'scope', theme: 'dark' | 'light') {
  const { daemonAddr, adminToken } = getConfig();
  const channel = `overflow-${where}-${theme}-${Date.now().toString(36)}`;
  // In a team: "Set team" is offered only where there is a team to choose.
  await request(getConfig(), adminToken, 'channel_create', { name: channel, public: true, team: 'workfort' });
  channels.push(channel);
  await page.emulateMedia({ colorScheme: theme });
  await page.addInitScript((t) => {
    const apply = () => document.documentElement?.setAttribute('data-theme', t);
    apply();
    document.addEventListener('DOMContentLoaded', apply);
  }, theme);
  if (where === 'scope') await openScopeHost(page, { token: adminToken, channel });
  else {
    await page.setExtraHTTPHeaders({ Authorization: `Bearer ${adminToken}` });
    await page.goto(`http://${daemonAddr}/ui/?channel=${channel}`);
  }
  await expect(channelHeader(page).locator('.sf-main__channel-name')).toHaveText(channel);
}

for (const where of ['standalone', 'scope'] as const) {
  for (const theme of ['dark', 'light'] as const) {
    test(`ChannelHeaderOverflowAtWideViewport (${where}, ${theme})`, async ({ page }, info) => {
      await open(page, where, theme);
      const shot = async (state: string) => {
        if (!SHOTS) return;
        await page.waitForTimeout(400); // past the opening of the menu
        await page.screenshot({ path: join(SHOTS, `${info.project.name}-${where}-1600-${state}-${theme}.png`) });
      };
      await expect(actionsButton(page)).toBeVisible();

      // Besides the star, which belongs to the name.
      const inline = await channelHeader(page)
        .locator('void-button:not(.sf-star), void-select')
        .filter({ visible: true })
        .evaluateAll((els) => els.map((el) => el.getAttribute('aria-label') ?? el.textContent!.trim()));
      expect(inline).toEqual([expect.stringMatching(/^Channel notifications: /), 'Channel actions']);
      await shot('closed');

      await actionsButton(page).click();
      await expect(actionItems(page)).toHaveText(ACTIONS);
      for (const item of await actionItems(page).all()) await expect(item).toBeInViewport({ ratio: 1 });
      await shot('open');
      await page.keyboard.press('Escape');
      await expect(actionItems(page)).toHaveCount(0);

      // Each one opens its own dialog.
      const dialog = page.locator('void-dialog[open]');
      for (const label of ACTIONS) {
        await chooseAction(page, label);
        await expect(dialog, label).toHaveCount(1);
        await expect(dialog, label).toContainText(
          { 'New sub-channel': 'New Sub-Channel in #', Rename: 'Rename Channel', 'Wake agents': 'Wake sleeping agents when a person posts here' }[label] ?? label,
        );
        await page.keyboard.press('Escape');
        await expect(dialog, label).toHaveCount(0);
      }
    });
  }
}
