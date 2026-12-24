// A public link to a file: made, copied, used without signing in, found again and revoked.
import { test, expect, type Page } from '@playwright/test';
import { archiveChannel, channelWith, drawnPng, postFiles } from './image-viewer';
import { getConfig } from './scope-host';

const SHOTS = process.env.SHARE_LINK_SHOTS_DIR;
const channels: string[] = [];

test.afterEach(async () => {
  for (const channel of channels.splice(0)) await archiveChannel(getConfig(), channel);
});

async function open(page: Page, token: string, channel: string, theme: 'dark' | 'light') {
  await page.emulateMedia({ colorScheme: theme });
  await page.addInitScript((t) => {
    const apply = () => document.documentElement?.setAttribute('data-theme', t);
    apply();
    document.addEventListener('DOMContentLoaded', apply);
    // What was copied: reading the real clipboard needs a permission WebKit doesn't have.
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText: async (text: string) => void ((window as any).__copied = text) },
    });
  }, theme);
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${token}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  await expect(page.locator('void-compose-input')).toBeVisible();
}

const copied = (page: Page) => page.evaluate(() => (window as any).__copied as string);

for (const theme of ['dark', 'light'] as const) {
  test(`a public link to a file: make, copy, download, find again, revoke (${theme})`, async ({ page, browser }) => {
    const { adminToken, aliceToken } = getConfig();
    const channel = await channelWith(getConfig(), 'share', [aliceToken]);
    channels.push(channel);
    const apk = Buffer.from('PK\x03\x04 not really an app');
    await postFiles(getConfig(), aliceToken, channel, 'The new build', [
      { name: 'sharkfin.apk', mimeType: 'application/vnd.android.package-archive', buffer: apk },
    ]);
    const shot = async (name: string) => {
      if (SHOTS) await page.screenshot({ path: `${SHOTS}/${test.info().project.name}-${name}-${theme}.png`, animations: 'disabled' });
    };

    await open(page, adminToken, channel, theme);
    const dialog = page.locator('.sf-share-dialog');
    const press = (name: string) => dialog.getByRole('button', { name, exact: true }).click();
    const action = page.getByRole('button', { name: 'Public link for sharkfin.apk' });
    await action.click();
    await expect(dialog.getByText('Anyone with the link can open this file')).toBeVisible();
    await expect(dialog.locator('select')).toHaveValue('86400');
    await shot('create');
    await press('Create link');
    await expect(dialog.getByText('Public link created')).toBeVisible();
    await press('Copy link');
    await expect(dialog.getByRole('button', { name: 'Copied' })).toBeVisible();
    const url = await copied(page);
    expect(url).toMatch(/\/s\/[\w-]{43}$/);
    await shot('created');

    // Without signing in.
    const anonymous = await browser.newContext();
    try {
      const res = await anonymous.request.get(url);
      expect(res.status()).toBe(200);
      expect(await res.body()).toEqual(apk);
      expect(res.headers()['content-disposition']).toContain('attachment');
      expect(res.headers()['cache-control']).toBe('private, no-store');

      await dialog.locator('void-button', { hasText: 'Close' }).click();
      await action.click();
      await expect(dialog.getByText('An active public link already exists')).toBeVisible();
      await expect(dialog.locator('void-input input')).toHaveValue(url);
      await shot('existing');

      // A reader who may not share finds the link and can copy it, no more.
      const reader = await browser.newContext();
      try {
        const alice = await reader.newPage();
        // This daemon's policy lets everyone manage every channel, and so share. The daemon's own tests cover who may.
        await alice.route('**/api/v1/attachments/*/share', async (route) => {
          const res = await route.fetch();
          await route.fulfill({ response: res, json: { ...(await res.json()), can_share: false } });
        });
        await open(alice, aliceToken, channel, theme);
        await alice.getByText('sharkfin.apk').first().hover();
        await alice.getByRole('button', { name: 'Public link for sharkfin.apk' }).click();
        const hers = alice.locator('.sf-share-dialog');
        await hers.getByRole('button', { name: 'Copy link' }).click();
        await expect.poll(() => copied(alice)).toBe(url);
        await expect(hers.getByRole('button', { name: 'Revoke' })).toHaveCount(0);
        await expect(hers.getByRole('button', { name: 'Replace link' })).toHaveCount(0);
      } finally {
        await reader.close();
      }

      await press('Revoke');
      await expect(dialog.getByRole('button', { name: 'Create link' })).toBeVisible();
      expect((await anonymous.request.get(url)).status()).toBe(404);
    } finally {
      await anonymous.close();
    }
  });
}

test('a public link to a picture, from the large view', async ({ page, browser }) => {
  const { adminToken, aliceToken } = getConfig();
  const channel = await channelWith(getConfig(), 'share', [aliceToken]);
  channels.push(channel);
  await open(page, adminToken, channel, 'dark');
  const picture = await drawnPng(page, 'harbour.png', 640, 400, 200);
  await postFiles(getConfig(), aliceToken, channel, 'The harbour', [picture]);

  await page.getByRole('button', { name: 'View image: harbour.png' }).click();
  const viewer = page.locator('dialog[open]');
  await expect(viewer).toBeVisible();
  if (SHOTS) await page.screenshot({ path: `${SHOTS}/${test.info().project.name}-viewer.png`, animations: 'disabled' });
  await viewer.getByRole('button', { name: 'Public link for harbour.png' }).click();
  const dialog = page.locator('.sf-share-dialog');
  await dialog.getByRole('button', { name: 'Create link' }).click();
  await dialog.getByRole('button', { name: 'Copy link' }).click();
  if (SHOTS) await page.screenshot({ path: `${SHOTS}/${test.info().project.name}-viewer-dialog.png`, animations: 'disabled' });
  await expect.poll(() => copied(page)).toMatch(/\/s\//);

  const anonymous = await browser.newContext();
  try {
    const res = await anonymous.request.get(await copied(page));
    expect(await res.body()).toEqual(picture.buffer);
    expect(res.headers()['content-disposition']).toContain('inline');
  } finally {
    await anonymous.close();
  }
});
