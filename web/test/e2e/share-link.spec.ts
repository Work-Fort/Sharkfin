// A public link to a file: made, copied, used without signing in, found again and revoked.
import { test, expect, type Locator, type Page } from '@playwright/test';
import { fixture } from './files';
import { archiveChannel, channelWith, drawnPng, postFiles } from './image-viewer';
import { routeUntilClosed } from './route';
import { getConfig, openScopeHost, type HostOptions } from './scope-host';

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

const options = (page: Page, file: string) => page.getByRole('button', { name: `More options for ${file}`, exact: true });
/** Opens the options menu in the file's card, and picks Public link. */
async function share(page: Page, file: string) {
  await options(page, file).click();
  await page.getByRole('menuitem', { name: 'Public link', exact: true }).click();
}

/**
 * The button is wholly inside the card, and the card inside the message list. A player draws no frame, so its button
 * may end where the player does; in a card with a border it keeps clear of it.
 */
async function expectInside(page: Page, card: Locator, button: Locator) {
  const edge = await card.evaluate((el) => parseFloat(getComputedStyle(el).borderInlineEndWidth));
  const [outer, inner, list] = [await card.boundingBox(), await button.boundingBox(), await page.locator('.sf-messages').boundingBox()];
  expect(inner!.width).toBeGreaterThan(0);
  expect(inner!.x).toBeGreaterThan(outer!.x);
  expect(inner!.y).toBeGreaterThan(outer!.y);
  expect(inner!.x + inner!.width).toBeLessThanOrEqual(outer!.x + outer!.width - edge);
  expect(inner!.y + inner!.height).toBeLessThanOrEqual(outer!.y + outer!.height - edge);
  expect(outer!.x + outer!.width).toBeLessThanOrEqual(list!.x + list!.width);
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
    await share(page, 'sharkfin.apk');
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
      await share(page, 'sharkfin.apk');
      await expect(dialog.getByText('An active public link already exists')).toBeVisible();
      await expect(dialog.locator('void-input input')).toHaveValue(url);
      await shot('existing');

      // A reader who may not share finds the link and can copy it, no more.
      const reader = await browser.newContext();
      try {
        const alice = await reader.newPage();
        // This daemon's policy lets everyone share from every channel. The daemon's own tests cover who may.
        await routeUntilClosed(alice, '**/api/v1/attachments/*/share', async (route) => {
          const res = await route.fetch();
          await route.fulfill({ response: res, json: { ...(await res.json()), can_share: false } });
        });
        await open(alice, aliceToken, channel, theme);
        await alice.getByText('sharkfin.apk').first().hover();
        await share(alice, 'sharkfin.apk');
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

for (const theme of ['dark', 'light'] as const) {
  test(`the options are inside the card of a file, a document and a player (${theme})`, async ({ page }) => {
    const { adminToken, aliceToken } = getConfig();
    const channel = await channelWith(getConfig(), 'share', [aliceToken]);
    channels.push(channel);
    const long = `${'a-very-long-build-name-'.repeat(6)}arm64.apk`;
    const apk = { mimeType: 'application/vnd.android.package-archive', buffer: Buffer.from('PK\x03\x04 not really an app') };
    await postFiles(getConfig(), aliceToken, channel, 'The new build', [{ ...apk, name: 'sharkfin.apk' }]);
    await postFiles(getConfig(), aliceToken, channel, 'With a long name', [{ ...apk, name: long }]);
    await postFiles(getConfig(), aliceToken, channel, 'The handbook', [
      { name: 'handbook.pdf', mimeType: 'application/pdf', buffer: fixture('handbook.pdf') },
    ]);
    await postFiles(getConfig(), aliceToken, channel, 'The jingle', [
      { name: 'tone.mp3', mimeType: 'audio/mpeg', buffer: fixture('tone.mp3') },
    ]);
    await open(page, adminToken, channel, theme);

    const cards = [
      { kind: 'file', name: 'sharkfin.apk', card: 'void-file-chip' },
      { kind: 'long', name: long, card: 'void-file-chip' },
      { kind: 'document', name: 'handbook.pdf', card: '.sf-doc-file' },
      { kind: 'media', name: 'tone.mp3', card: '.sf-media-player' },
    ].map((c) => ({ ...c, card: page.locator(c.card).filter({ has: options(page, c.name) }) }));
    const shot = async (target: Locator | Page, name: string) => {
      if (SHOTS) await target.screenshot({ path: `${SHOTS}/${test.info().project.name}-${name}-${theme}.png`, animations: 'disabled' });
    };
    const dialog = page.locator('.sf-share-dialog');

    for (const width of [1280, 360]) {
      await page.setViewportSize({ width, height: 800 });
      for (const { kind, name, card } of cards) {
        await card.scrollIntoViewIfNeeded();
        // A file's and a document's card have a border.
        if (kind !== 'media') await expect(card).not.toHaveCSS('border-inline-end-width', '0px');
        await expectInside(page, card, options(page, name));
        // A long name is shortened at Voidable's width for a chip (17rem), not at the width of the message.
        if (kind === 'long') expect((await card.boundingBox())!.width).toBeLessThanOrEqual(272.5);
        await shot(card, `${kind}-closed-${width}`);
      }
    }
    // Nothing but cards among the files, and no public link button in one.
    await expect(page.locator('.sf-msg__files > :not(void-file-chip, .sf-doc-file, .sf-media-player)')).toHaveCount(0);
    await expect(page.locator('.sf-msg__files').getByRole('button', { name: /^Public link/ })).toHaveCount(0);

    await page.setViewportSize({ width: 1280, height: 800 });
    const downloads: string[] = [];
    page.on('download', (d) => downloads.push(d.suggestedFilename()));
    for (const { kind, name, card } of cards) {
      await options(page, name).click();
      const item = page.getByRole('menuitem', { name: 'Public link', exact: true });
      await expect(item).toBeFocused();
      await shot(page, `${kind}-open`);
      // Escape closes the menu, back to its button.
      await page.keyboard.press('Escape');
      await expect(item).toHaveCount(0);
      await expect(options(page, name)).toBeFocused();

      await share(page, name);
      await expect(dialog.locator('.sf-share-dialog__file')).toHaveText(name);
      const press = (label: string) => dialog.getByRole('button', { name: label, exact: true }).click();
      await press('Create link');
      await press('Copy link');
      const url = await copied(page);
      expect(url).toMatch(/\/s\/[\w-]{43}$/);
      expect((await page.request.get(url)).status()).toBe(200);
      await press('Replace link');
      await expect(dialog.locator('void-input input')).not.toHaveValue(url);
      expect((await page.request.get(url)).status()).toBe(404);
      await press('Revoke');
      await expect(dialog.getByRole('button', { name: 'Create link' })).toBeVisible();
      await dialog.locator('void-button', { hasText: 'Close' }).click();
      await expect(dialog.getByRole('button', { name: 'Create link' })).toBeHidden();
      await expectInside(page, card, options(page, name));
    }

    // None of those presses, on the button or in its menu, downloaded a file.
    expect(downloads).toEqual([]);

    // A file that can't be had: the whole card is marked, with Retry and the options in it.
    const [plain] = cards;
    const failing = plain!.card;
    const colours = () =>
      plain!.card.evaluate((el) => {
        const probe = el.appendChild(document.createElement('i'));
        probe.style.color = 'var(--void-color-error)';
        const error = getComputedStyle(probe).color;
        probe.remove();
        return { border: getComputedStyle(el).borderInlineEndColor, error };
      });
    const before = await colours();
    expect(before.border).not.toBe(before.error);
    await failing.evaluate((el: HTMLElement & { error: string }) => {
      el.error = "Couldn't get this file. Try again.";
    });
    await expect(failing.locator('.void-file-chip-retry')).toBeVisible();
    const after = await colours();
    expect(after.border).toBe(after.error);
    await expectInside(page, plain!.card, options(page, plain!.name));
    await shot(plain!.card, 'file-error');
    await failing.evaluate((el: HTMLElement & { error: string }) => {
      el.error = '';
    });

    // Pressing the rest of a file's card still downloads it.
    const downloading = page.waitForEvent('download');
    await page.locator('void-file-chip[name="sharkfin.apk"] a').click();
    expect((await downloading).suggestedFilename()).toBe('sharkfin.apk');
  });

  test(`without a public address no link is offered, and a super admin learns where to set one (${theme})`, async ({ page }) => {
    const { adminToken, aliceToken } = getConfig();
    const channel = await channelWith(getConfig(), 'share', [aliceToken]);
    channels.push(channel);
    await postFiles(getConfig(), aliceToken, channel, 'The notes', [
      { name: 'notes.bin', mimeType: 'application/octet-stream', buffer: Buffer.from([0, 1, 2]) },
    ]);
    // This daemon has an address. Its own tests cover what it answers without one, and to whom.
    let canConfigure = false;
    await routeUntilClosed(page, '**/api/v1/media/share-config', async (route) => {
      const res = await route.fetch();
      const json = { ...(await res.json()), configured: false, can_configure: canConfigure };
      await route.fulfill({ response: res, json });
    });
    const action = options(page, 'notes.bin');

    await open(page, adminToken, channel, theme);
    const looked = page.waitForResponse('**/api/v1/attachments/*/share');
    await page.getByText('notes.bin').first().hover();
    await looked;
    await expect(action).toHaveCount(0);

    canConfigure = true;
    await page.reload();
    await share(page, 'notes.bin');
    const dialog = page.locator('.sf-share-dialog');
    await expect(dialog.getByText('Settings → Server → Public Link Address')).toBeVisible();
    await expect(dialog.getByRole('button', { name: 'Create link' })).toHaveCount(0);
    if (SHOTS) await page.screenshot({ path: `${SHOTS}/${test.info().project.name}-unconfigured-${theme}.png`, animations: 'disabled' });
  });
}

// Scope's Voidable may be older than void-file-chip-actions: its chip doesn't place the part, and its theme has no rules
// for it. One test for all of them, as uploads are limited per minute.
test("the options are inside a file's card in Scope, on each Voidable it may have", async ({ browser }) => {
  test.slow();
  const { adminToken, aliceToken } = getConfig();
  const channel = await channelWith(getConfig(), 'share', [aliceToken]);
  channels.push(channel);
  const long = `${'a-very-long-build-name-'.repeat(6)}arm64.apk`;
  const names = ['sharkfin.apk', long];
  for (const name of names) {
    await postFiles(getConfig(), aliceToken, channel, 'The new build', [
      { name, mimeType: 'application/vnd.android.package-archive', buffer: Buffer.from('PK\x03\x04 not really an app') },
    ]);
  }
  const hosts: [string, HostOptions][] = [
    ['this-build', {}],
    ['0.28', { oldVoidable: true }],
    ['0.48', { scopeVoidable: true }],
    ['0.55', { filledGhostVoidable: true }],
    ['0.58', { quietGhostVoidable: true }],
  ];
  for (const [host, hostOptions] of hosts) {
    await test.step(`Voidable: ${host}`, async () => {
      const page = await browser.newPage();
      try {
        const downloads: string[] = [];
        page.on('download', (d) => downloads.push(d.suggestedFilename()));
        await openScopeHost(page, { token: adminToken, channel, ...hostOptions });
        for (const width of [1280, 360]) {
          await page.setViewportSize({ width, height: 800 });
          for (const name of names) {
            const chip = page.locator('void-file-chip').filter({ has: options(page, name) });
            await chip.scrollIntoViewIfNeeded();
            if (SHOTS) {
              const shot = `${test.info().project.name}-scope-${host}-${name === long ? 'long' : 'file'}-${width}`;
              await chip.screenshot({ path: `${SHOTS}/${shot}.png`, animations: 'disabled' });
            }
            await expectInside(page, chip, options(page, name));
            // After the name, and not over it.
            const text = (await chip.locator('.void-file-chip-text').boundingBox())!;
            expect(text.x + text.width).toBeLessThanOrEqual((await options(page, name).boundingBox())!.x);
          }
        }
        await share(page, long);
        await expect(page.locator('.sf-share-dialog__file')).toHaveText(long);
        await page.locator('.sf-share-dialog void-button', { hasText: 'Close' }).click();
        expect(downloads).toEqual([]);

        const downloading = page.waitForEvent('download');
        await page.locator('void-file-chip[name="sharkfin.apk"] a').click();
        expect((await downloading).suggestedFilename()).toBe('sharkfin.apk');
      } finally {
        // The host's proxy may still be answering a request of the page.
        await page.unrouteAll({ behavior: 'ignoreErrors' });
        await page.close();
      }
    });
  }
});
