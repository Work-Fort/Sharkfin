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
const owner = () => getConfig().superAdminToken;

async function openStandalone(page: Page, path: string, token = owner()) {
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${token}` });
  await page.goto(`http://${getConfig().daemonAddr}${path}`);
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
    const row = page.locator('.sf-storage__row', { hasText: channel });
    await expect(row).toContainText('3 attachments');
    await expect(row).toContainText('Archives and apps: 1');
    await shots(page, `${host}-1-breakdown`);

    await page.getByRole('button', { name: `Clean up #${channel}` }).click();
    const prune = card(page, 'prune');
    await prune.locator('select').first().selectOption('');
    await prune.getByRole('button', { name: 'Preview', exact: true }).click();
    await expect(prune).toContainText('3 attachments would be removed');
    await shots(page, `${host}-2-preview`, '[data-part="prune"] [aria-label="Preview"]');

    await prune.getByRole('button', { name: 'Remove 3 attachments…' }).click();
    const dialog = prune.locator('void-dialog');
    await expect(dialog.getByText('Remove 3 attachments?')).toBeVisible();
    await expect(dialog).toContainText("can't be undone");
    await shots(page, `${host}-3-confirmation`);
    await dialog.getByRole('button', { name: 'Remove 3 attachments' }).click();
    await expect(prune).toContainText('Removed 3 attachments.');
    await expect(row).toHaveCount(0);

    await page.goBack();
    await expect(page.getByText('Trailer, notes and the build')).toBeVisible();
    await expect(page.locator('.sf-removed-file')).toHaveText([
      '[attachment removed] cover.png',
      '[attachment removed] notes.txt',
      '[attachment removed] build.zip',
    ]);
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
    await expect(retention).toContainText('Nothing is removed automatically.');
    await page.getByRole('button', { name: `Retention of #${channel}` }).click();
    await expect(retention).toContainText("Server's policy:");
    if (host === 'standalone') {
      await retention.locator('select').first().selectOption('ttl');
      await retention.getByRole('button', { name: 'Save policy' }).click();
      await retention.locator('void-dialog').getByRole('button', { name: 'Turn on' }).click();
      await expect(retention).toContainText('Saved.');
    }
    await expect(retention).toContainText("Attachments are removed after 90 days. The channel's own policy.");
    await shots(page, `${host}-4-retention`, '[data-part="retention"]');
  }
});

test('shows those who may not clean up only what channels use', async ({ page }) => {
  const channel = await seed(page, 'storage-read');
  await openStandalone(page, '/chat/storage', getConfig().statsTokens[test.info().project.name]!.reader);
  await expect(page.locator('.sf-storage__row', { hasText: channel })).toBeVisible();
  await expect(card(page, 'prune')).toHaveCount(0);
  await expect(card(page, 'retention')).toHaveCount(0);
  await page.setViewportSize({ width: 360, height: 740 });
  expect(await region(page).evaluate((el) => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(0);
});
