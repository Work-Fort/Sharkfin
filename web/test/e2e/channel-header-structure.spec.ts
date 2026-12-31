// The channel header's menu has what the sidebar's rows offer on hover, so it is in reach by touch too (#voidable#2796).
// Set HEADER_SHOTS_DIR to save pictures.
import { test, expect, type Page } from '@playwright/test';
import { join } from 'path';
import { actionItems, actionsButton, channelHeader, chooseAction } from './channel-actions';
import { archiveChannel, request } from './image-viewer';
import { getConfig } from './scope-host';

const SHOTS = process.env.HEADER_SHOTS_DIR;
let parent = '';
const created: string[] = [];

test.beforeEach(async ({}, info) => {
  parent = `hs${info.project.name.slice(0, 2)}${Date.now().toString(36)}`;
  const { adminToken } = getConfig();
  await request(getConfig(), adminToken, 'channel_create', { name: parent, public: true });
  created.push(parent);
  for (const name of ['budget', 'casting', 'editing']) {
    await request(getConfig(), adminToken, 'channel_create', { name, public: true, parent });
    created.push(`${parent}-${name}`);
  }
});
test.afterEach(async () => {
  // Sub-channels first.
  for (const channel of created.splice(0).reverse()) await archiveChannel(getConfig(), channel);
});

const row = (page: Page, name: string) => page.locator(`.sf-channel-item[data-channel="${name}"]`).filter({ visible: true });
const children = (page: Page) =>
  page.locator(`.sf-channel-item--child[data-channel^="${parent}-"]`).filter({ visible: true }).locator('.sf-channel__name');

async function open(page: Page, channel: string) {
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${getConfig().adminToken}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  await expect(channelHeader(page).locator('.sf-main__channel-name')).toHaveText(channel);
}

/** Expects these items before the line, and Archive as the last one after it. */
async function expectGroup(page: Page, labels: string[], shot?: string) {
  await actionsButton(page).click();
  const group = channelHeader(page).locator('void-menu-group');
  await expect(group.locator('void-menu-item')).toHaveText(labels);
  await expect(group.locator('void-divider')).toBeVisible();
  await expect(actionItems(page).last()).toHaveText('Archive');
  for (const item of await actionItems(page).all()) await expect(item).toBeInViewport({ ratio: 1 });
  const line = (await group.locator('void-divider').boundingBox())!;
  const before = (await actionItems(page).nth(labels.length - 1).boundingBox())!;
  const after = (await actionItems(page).nth(labels.length).boundingBox())!;
  expect(line.width).toBeGreaterThan(40);
  expect(line.y).toBeGreaterThanOrEqual(before.y + before.height);
  expect(line.y + line.height).toBeLessThanOrEqual(after.y);
  if (SHOTS && shot) {
    await page.waitForTimeout(400); // past the opening of the menu
    await page.screenshot({ path: join(SHOTS, `${test.info().project.name}-${shot}.png`) });
  }
  await page.keyboard.press('Escape');
  await expect(actionItems(page)).toHaveCount(0);
}

async function reorder(page: Page, label: string) {
  const saved = page.waitForResponse((r) => r.request().method() === 'PUT' && r.url().includes('/me/sidebar-order/') && r.ok());
  await chooseAction(page, label);
  await saved;
}

test('ChannelHeaderMenuIncludesNewSubChannelAndSubChannelOrder', async ({ page }) => {
  await open(page, parent);
  await expect(children(page)).toHaveText(['budget', 'casting', 'editing']);
  await expectGroup(page, ['New sub-channel'], 'top-level');

  await chooseAction(page, 'New sub-channel');
  const dialog = page.locator('void-dialog[open]');
  await expect(dialog).toContainText(`New Sub-Channel in #${parent}`);
  await page.keyboard.press('Escape');
  await expect(dialog).toHaveCount(0);
  // It opens again, and creates the channel under this parent.
  await chooseAction(page, 'New sub-channel');
  await dialog.locator('void-input input').fill('art');
  created.push(`${parent}-art`);
  await dialog.locator('void-button', { hasText: 'Create' }).click();
  await expect(dialog).toHaveCount(0);
  await expect(channelHeader(page).locator('.sf-main__channel-name')).toHaveText(`${parent}-art`);
  await expect(children(page)).toHaveText(['art', 'budget', 'casting', 'editing']);

  await expectGroup(page, ['Move down']);
  await reorder(page, 'Move down');
  await expect(children(page)).toHaveText(['budget', 'art', 'casting', 'editing']);
  await expectGroup(page, ['Move up', 'Move down', 'Reset order'], 'sub-channel');
  await reorder(page, 'Move up');
  await expect(children(page)).toHaveText(['art', 'budget', 'casting', 'editing']);

  await row(page, `${parent}-editing`).click();
  await expectGroup(page, ['Move up', 'Reset order']);
  await reorder(page, 'Move up');
  await expect(children(page)).toHaveText(['art', 'budget', 'editing', 'casting']);
  await reorder(page, 'Reset order');
  await expect(children(page)).toHaveText(['art', 'budget', 'casting', 'editing']);
  await expectGroup(page, ['Move up']);
});

test('the menu fits a phone and is the same there', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await open(page, parent);
  await expectGroup(page, ['New sub-channel'], 'phone');
});
