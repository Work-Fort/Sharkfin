// The quick switcher keeps the arrow-key selection in view (#sharkfin#886).
import { test, expect, type Locator } from '@playwright/test';
import { readFileSync } from 'fs';
import { tmpdir } from 'os';
import { join } from 'path';
import { archiveChannel, channelWith, request } from './image-viewer';
import { checkSwitcherKeepsSelectionInView, seedManyChannels } from './switcher-scroll';

function getConfig(): { daemonAddr: string; adminToken: string } {
  const path = process.env.SHARKFIN_E2E_CONFIG || join(tmpdir(), 'sharkfin-e2e-config.json');
  return JSON.parse(readFileSync(path, 'utf-8'));
}

let seeded: Awaited<ReturnType<typeof seedManyChannels>> | undefined;
test.beforeAll(async () => {
  const { daemonAddr, adminToken } = getConfig();
  seeded = await seedManyChannels(daemonAddr, adminToken);
});
test.afterAll(() => seeded?.cleanup());

test('arrow keys keep the selected quick switcher row in view', async ({ page }) => {
  const { daemonAddr, adminToken } = getConfig();
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${adminToken}` });
  await page.goto(`http://${daemonAddr}/ui/?channel=lounge`);
  await expect(page.getByText('reading', { exact: false }).first()).toBeVisible();
  await checkSwitcherKeepsSelectionInView(page, seeded!.prefix);
});

test('a focused row is pressed once with Enter and gives the arrow keys back to the input', async ({ page }) => {
  const { daemonAddr, adminToken } = getConfig();
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${adminToken}` });
  await page.goto(`http://${daemonAddr}/ui/?channel=lounge`);
  await expect(page.getByText('reading', { exact: false }).first()).toBeVisible();
  await page.keyboard.press('Control+k');
  const input = page.getByRole('searchbox', { name: 'Jump to channel or DM' });
  await expect(input).toBeFocused();
  await page.keyboard.type(seeded!.prefix);
  const list = page.getByRole('group', { name: 'Jump to Conversation' });
  const rows = list.getByRole('button');
  await expect(rows.nth(2)).toBeVisible();
  const names = await rows.locator('.sf-picker__name').allTextContents();

  await rows.nth(1).focus();
  await expect(rows.nth(1)).toHaveAttribute('aria-current', 'true');
  await page.keyboard.press('ArrowDown');
  await expect(rows.nth(2)).toHaveAttribute('aria-current', 'true');
  await expect(input).toBeFocused();

  await rows.nth(1).focus();
  await page.keyboard.press('Enter');
  await expect(list).toBeHidden();
  await expect(page).toHaveURL(new RegExp(`channel=${names[1]}(&|$)|/c/${names[1]}(/|$)`));
});

/** A star's shape and layout size, which the dialog's opening animation does not change. */
const look = (star: Locator) =>
  star.evaluate((el) => {
    const { width, height, strokeWidth } = getComputedStyle(el);
    return { shape: el.innerHTML, width, height, strokeWidth };
  });

test('a starred row shows the sidebar star and says "Starred"', async ({ page }) => {
  const config = getConfig();
  // Long enough to be cut off, which must not squeeze the star.
  const channel = await channelWith(config, 'switcher-star-with-a-name-too-long-for-its-row', []);
  try {
    await request(config, config.adminToken, 'channel_star', { channel, starred: true });
    await page.setExtraHTTPHeaders({ Authorization: `Bearer ${config.adminToken}` });
    await page.goto(`http://${config.daemonAddr}/ui/?channel=lounge`);
    await expect(page.getByText('reading', { exact: false }).first()).toBeVisible();
    const sidebarStar = page
      .locator(`[data-section="starred"] [data-channel="${channel}"] .sf-star--on svg`)
      .filter({ visible: true });
    await expect(sidebarStar).toHaveCount(1);
    const sidebarLook = await look(sidebarStar);
    await page.keyboard.press('Control+k');
    await page.keyboard.type(channel);

    const row = page.locator('.sf-quick-switcher__list void-list-item');
    await expect(row).toHaveCount(1);
    await expect(row.locator('.sf-star--on')).toBeVisible();
    expect(await look(row.locator('.sf-star--on'))).toEqual(sidebarLook);
    await expect(row).toMatchAriaSnapshot(`- button: "# ${channel} Starred"`);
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
