// The Storage page (/chat/storage): what channels use, cleaning up in two steps, retention, and what is left of removed
// files in the conversation. With STORAGE_SHOTS_DIR set, also screenshots, dark and light, desktop and phone.
import { test, expect, type Page } from '@playwright/test';
import { mkdirSync } from 'fs';
import { png, post, request } from './files';
import { getConfig, openScopeHost } from './scope-host';

const SHOTS = process.env.STORAGE_SHOTS_DIR;
const VIEWPORTS = { desktop: { width: 1280, height: 860 }, phone: { width: 390, height: 780 } };

const region = (page: Page) => page.getByRole('region', { name: 'Attachment storage' });
const storageItem = (page: Page) => page.locator('.sf-sidebar__storage-item:visible');
const card = (page: Page, part: string) => page.locator(`[data-part="${part}"]`);
const rows = (page: Page) => page.locator('.sf-storage__row');
const owner = () => getConfig().superAdminToken;

async function openStandalone(page: Page, path: string, token = owner()) {
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${token}` });
  await page.goto(`http://${getConfig().daemonAddr}${path}`);
}

/** Shows only `channel` in the list. Its first page has the largest channels, and other specs leave many of those. */
async function showOnly(page: Page, channel: string): Promise<void> {
  const breakdown = card(page, 'breakdown');
  await breakdown.getByRole('searchbox', { name: 'Channel' }).fill(channel);
  await breakdown.locator('void-list-item', { hasText: channel }).click();
  await expect(breakdown.getByRole('button', { name: `Channel: clear #${channel}` })).toBeVisible();
  await expect(rows(page)).toHaveCount(1);
  await expect(rows(page)).toContainText(channel);
}

/** Pictures of what is on show; `at` is scrolled to first. */
async function shots(page: Page, name: string, at?: string): Promise<void> {
  if (!SHOTS) return;
  mkdirSync(SHOTS, { recursive: true });
  const before = page.viewportSize()!;
  for (const [vp, size] of Object.entries(VIEWPORTS)) {
    await page.setViewportSize(size);
    for (const theme of ['dark', 'light']) {
      await page.evaluate((t) => {
        document.documentElement.dataset.theme = t;
      }, theme);
      if (at) await page.locator(at).first().evaluate((el) => el.scrollIntoView({ block: 'start' }));
      await page.mouse.move(0, 0);
      await page.waitForTimeout(400);
      await page.screenshot({ path: `${SHOTS}/${test.info().project.name}-${name}-${vp}-${theme}.png` });
    }
  }
  await page.setViewportSize(before);
}

/** A channel of its own with a picture, a document and an archive in one message. */
async function seed(page: Page, name: string): Promise<string> {
  const channel = `${name}-${Date.now().toString(36)}`;
  await request('channel_create', { name: channel, public: true }, owner());
  await post(
    channel,
    'Trailer, notes and the build',
    [
      await png(page, 'cover.png', 320, 180),
      { name: 'notes.txt', mimeType: 'text/plain', buffer: Buffer.from('notes '.repeat(400)) },
      { name: 'build.zip', mimeType: 'application/zip', buffer: Buffer.concat([Buffer.from('504b0304', 'hex'), Buffer.alloc(60_000, 7)]) },
    ],
    owner(),
  );
  return channel;
}

for (const host of ['standalone', 'scope'] as const) {
  test(`cleans up a channel in two steps, and keeps its messages (${host})`, async ({ page }) => {
    const channel = await seed(page, `storage-${host}`);
    if (host === 'scope') await openScopeHost(page, { token: owner(), channel });
    else await openStandalone(page, `/?channel=${channel}`);
    await expect(page.locator('.sf-msg__files > *')).toHaveCount(3);

    await storageItem(page).click();
    await expect(page).toHaveURL(host === 'scope' ? /\/forts\/home\/chat\/storage$/ : /\/chat\/storage$/);
    await showOnly(page, channel);
    const row = rows(page);
    await expect(row).toContainText('Files 3');
    await expect(row).toContainText('Archives: 1');
    await shots(page, `${host}-1-breakdown`);

    await page.getByRole('button', { name: `Clean up #${channel}` }).click();
    const prune = card(page, 'prune');
    await prune.getByRole('textbox', { name: 'Older than (days)' }).fill('');
    await prune.getByRole('button', { name: 'Preview cleanup' }).click();
    await expect(prune).toContainText(/Attachments to remove\s*3/);
    await shots(page, `${host}-2-preview`, '[data-part="prune"] [aria-label="Cleanup preview"]');

    const remove = prune.getByRole('button', { name: 'Remove attachments' });
    await expect(remove).toBeDisabled();
    await prune.getByText('I understand these attachments cannot be restored.').click();
    await expect(remove).toBeEnabled();
    await shots(page, `${host}-3-confirmation`, '[data-part="prune"] [aria-label="Cleanup preview"]');
    await remove.click();
    await expect(prune).toContainText('Removed 3 attachments.');
    await expect(row).toHaveCount(0);

    await page.goBack();
    await expect(page.getByText('Trailer, notes and the build')).toBeVisible();
    await expect(page.locator('.sf-removed-file')).toHaveText(Array(3).fill('[attachment removed]'));
    await expect(page.locator('.sf-msg__files').locator('img, a, void-button, void-file-chip')).toHaveCount(0);
    await shots(page, `${host}-5-removed`);
    await page.reload();
    await expect(page.locator('.sf-removed-file')).toHaveCount(3);
  });
}

test('sets how long a channel keeps its files', async ({ page }) => {
  const channel = await seed(page, 'storage-keep');
  for (const host of ['standalone', 'scope'] as const) {
    if (host === 'scope') {
      await openScopeHost(page, { token: owner(), channel });
      await storageItem(page).click();
    } else {
      await openStandalone(page, '/chat/storage');
      await expect(page).toHaveURL(/\/chat\/storage$/);
    }
    const retention = card(page, 'retention');
    await expect(retention).toContainText('Applies to every channel and DM that inherits the Fort default.');
    await showOnly(page, channel);
    await page.getByRole('button', { name: `Retention of #${channel}` }).click();
    await expect(retention).toContainText('Fort default: Off');
    if (host === 'standalone') {
      await retention.locator('select').nth(1).selectOption('ttl');
      await retention.getByRole('button', { name: 'Save policy' }).click();
      await expect(retention).toContainText('Retention policy saved.');
    }
    await expect(retention.getByRole('textbox', { name: 'Keep attachments for (days)' })).toHaveValue('90');
    await shots(page, `${host}-4-retention`, '[data-part="retention"]');
  }
});

test('shows those who may not clean up only what channels use', async ({ page }) => {
  const channel = await seed(page, 'storage-read');
  await openStandalone(page, '/chat/storage', getConfig().statsTokens[test.info().project.name]!.reader);
  await showOnly(page, channel);
  await expect(card(page, 'prune')).toHaveCount(0);
  await expect(card(page, 'retention')).toHaveCount(0);
  await page.setViewportSize({ width: 360, height: 740 });
  expect(await region(page).evaluate((el) => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(0);
});
