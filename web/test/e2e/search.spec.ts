// Message search: opened from the sidebar, filters, older pages, and the jump to a message, also in an archived
// channel. With SEARCH_SHOTS_DIR set, also screenshots, dark and light, desktop and phone.
import { test, expect, type Page } from '@playwright/test';
import { mkdirSync } from 'fs';
import { request } from './files';
import { getConfig, openScopeHost } from './scope-host';

const SHOTS = process.env.SEARCH_SHOTS_DIR;
const VIEWPORTS = { desktop: { width: 1280, height: 860 }, phone: { width: 390, height: 780 } };
const me = () => getConfig().superAdminToken;
const other = () => getConfig().aliceToken;

async function shots(page: Page, name: string): Promise<void> {
  if (!SHOTS) return;
  mkdirSync(SHOTS, { recursive: true });
  const before = page.viewportSize()!;
  for (const [vp, size] of Object.entries(VIEWPORTS)) {
    await page.setViewportSize(size);
    for (const theme of ['dark', 'light']) {
      await page.evaluate((t) => {
        document.documentElement.dataset.theme = t;
      }, theme);
      await page.waitForTimeout(300);
      await page.screenshot({ path: `${SHOTS}/${test.info().project.name}-${name}-${vp}-${theme}.png` });
    }
  }
  await page.setViewportSize(before);
}

for (const host of ['standalone', 'scope'] as const) {
  test(`finds messages and jumps to one (${host})`, async ({ page }) => {
    const id = `${host}${Date.now().toString(36)}`;
    const channel = `find-${id}`;
    const old = `old-${id}`;
    for (const name of [channel, old]) {
      await request('channel_create', { name, public: true }, me());
      await request('channel_join', { channel: name }, other());
    }
    await request('send_message', { channel: old, message: `Archived needle${id}` }, other());
    await request('channel_archive', { channel: old }, me());
    for (let i = 1; i <= 27; i++) await request('send_message', { channel, message: `Release ${i} **needle${id}** <b>text</b>` }, i === 1 ? me() : other());

    if (host === 'scope') {
      await openScopeHost(page, { token: me(), channel });
    } else {
      await page.setExtraHTTPHeaders({ Authorization: `Bearer ${me()}` });
      await page.goto(`http://${getConfig().daemonAddr}/?channel=${channel}`);
    }
    const entry = page.locator('.sf-sidebar__search-item:visible');
    const dialog = page.locator('void-dialog.sf-search');
    const hits = dialog.locator('.sf-search__hit');
    const words = dialog.locator('void-input[aria-label="Search messages"] input');
    await entry.click();
    await expect(words).toBeFocused();
    await shots(page, `${host}-1-empty`);

    await words.fill(`NEEDLE${id} release`);
    await words.press('Enter');
    await expect(hits).toHaveCount(25);
    await expect(hits.first()).toContainText(`#${channel}`);
    await expect(hits.first().locator('.sf-search__snippet')).toHaveText(`Release 27 **needle${id}** <b>text</b>`);
    await shots(page, `${host}-2-results`);
    await dialog.getByRole('button', { name: 'Load older' }).click();
    await expect(hits).toHaveCount(27);
    await expect(dialog.getByRole('button', { name: 'Load older' })).toHaveCount(0);

    // The filters.
    await dialog.locator('void-input[aria-label="From"] input').fill('overseer');
    await dialog.getByRole('button', { name: 'Search', exact: true }).click();
    await expect(hits).toHaveCount(1);
    const combobox = dialog.getByRole('combobox', { name: 'Channel' });
    await combobox.fill('general');
    await combobox.press('ArrowDown');
    await combobox.press('Enter');
    await dialog.getByRole('button', { name: 'Search', exact: true }).click();
    await expect(dialog).toContainText('No matching messages.');
    await shots(page, `${host}-3-none`);
    await combobox.fill('All channels');
    await combobox.press('ArrowDown');
    await combobox.press('Enter');
    await dialog.getByRole('button', { name: 'Search', exact: true }).click();
    await expect(hits).toHaveCount(1);

    await hits.first().getByRole('button', { name: 'View in channel' }).click();
    await expect(dialog).not.toHaveAttribute('open', '');
    await expect(page.locator('.sf-msg', { hasText: 'Release 1 ' }).first()).toBeInViewport();

    // A message in an archived channel, which the sidebar doesn't list.
    await entry.click();
    await words.fill(`archived needle${id}`);
    await dialog.locator('void-input[aria-label="From"] input').fill('');
    await words.press('Enter');
    await expect(hits).toHaveCount(1);
    await expect(hits.first()).toContainText(`#${old}`);
    await hits.first().getByRole('button', { name: 'View in channel' }).click();
    await expect(page.locator('.sf-msg', { hasText: `Archived needle${id}` }).first()).toBeInViewport();
  });
}
