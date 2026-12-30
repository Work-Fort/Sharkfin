// Making a channel public or private from its header: only people with the permission see the
// control, going public warns about the history first, and other open sessions follow live.
import { test, expect, type Page } from '@playwright/test';
import WebSocket from 'ws';
import { getConfig } from './scope-host';

// Wide enough for the channel's actions to be buttons in its header, not one menu.
test.use({ viewport: { width: 1440, height: 720 } });

const SHOTS = process.env.CHANNEL_VISIBILITY_SHOTS_DIR;
const WARNING = 'Everyone who can read public channels will see its whole history.';

async function createPrivateChannel(name: string) {
  const { daemonAddr, adminToken } = getConfig();
  const ws = new WebSocket(`ws://${daemonAddr}/ws`, { headers: { Authorization: `Bearer ${adminToken}` } });
  await new Promise<void>((resolve, reject) => {
    ws.once('open', () => resolve());
    ws.once('error', reject);
  });
  const request = (type: string, d: object) =>
    new Promise<void>((resolve, reject) => {
      const onMessage = (raw: unknown) => {
        const msg = JSON.parse(String(raw));
        if (msg.ref !== type) return;
        ws.off('message', onMessage);
        if (msg.ok) resolve();
        else reject(new Error(`${type}: ${JSON.stringify(msg.d)}`));
      };
      ws.on('message', onMessage);
      ws.send(JSON.stringify({ type, d, ref: type }));
    });
  await request('channel_create', { name, public: false });
  await request('send_message', { channel: name, body: `early history of ${name}` });
  ws.close();
}

async function open(page: Page, token: string, channel: string, theme: 'dark' | 'light') {
  await page.emulateMedia({ colorScheme: theme });
  await page.addInitScript((t) => {
    const apply = () => document.documentElement?.setAttribute('data-theme', t);
    apply();
    document.addEventListener('DOMContentLoaded', apply);
  }, theme);
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${token}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  await expect(page.locator('void-compose-input')).toBeVisible();
}

for (const theme of ['dark', 'light'] as const) {
  test(`an admin makes a channel public and private again, live for others (${theme})`, async ({ page, browser }) => {
    const { adminToken, aliceToken } = getConfig();
    const channel = `vis-${theme}-${Date.now().toString(36)}`;
    await createPrivateChannel(channel);

    const aliceContext = await browser.newContext();
    try {
      const alice = await aliceContext.newPage();
      await open(alice, aliceToken, 'lounge', theme);
      const aliceItem = alice.locator(`.sf-sidebar void-list-item[data-channel="${channel}"]`).first();
      await expect(aliceItem).toHaveCount(0);

      await open(page, adminToken, channel, theme);
      const header = page.locator('.sf-main__header');
      const dialog = page.locator('.sf-visibility-dialog');
      const button = (root: typeof header, name: string) => root.locator('void-button', { hasText: new RegExp(`^\\s*${name}\\s*$`) });

      // Cancelling the warning changes nothing.
      await button(header, 'Make public').click();
      await expect(dialog.getByText(WARNING)).toBeVisible();
      if (SHOTS) await page.screenshot({ path: `${SHOTS}/${test.info().project.name}-make-public-${theme}.png` });
      await button(dialog, 'Cancel').click();
      await expect(dialog.getByText(WARNING)).toBeHidden();
      await expect(button(header, 'Make public')).toBeVisible();
      await expect(aliceItem).toHaveCount(0);

      await button(header, 'Make public').click();
      await button(dialog, 'Make public').click();
      await expect(button(header, 'Make private')).toBeVisible();
      if (SHOTS) await page.screenshot({ path: `${SHOTS}/${test.info().project.name}-now-public-${theme}.png` });

      // Alice's open session gains the channel, its history, and no control.
      await expect(aliceItem).toBeVisible();
      await aliceItem.click();
      await expect(alice.getByText(`early history of ${channel}`)).toBeVisible();
      await expect(button(alice.locator('.sf-main__header'), 'Make private')).toHaveCount(0);

      await button(header, 'Make private').click();
      await button(dialog, 'Make private').click();
      await expect(button(header, 'Make public')).toBeVisible();
      await expect(aliceItem).toHaveCount(0);
      await expect(alice.getByText(`early history of ${channel}`)).toHaveCount(0);
    } finally {
      await aliceContext.close();
    }
  });
}

// On a phone the channel's actions are in one menu, so none of them ends up off-screen.
test.describe('on a phone', () => {
  test.use({ viewport: { width: 390, height: 844 } });

  const LONG = 'a-long-channel-name-that-cannot-fit-a-phone';
  const unique = (base: string) => `${base}-${test.info().project.name}-${Date.now().toString(36)}`;
  const header = (page: Page) => page.locator('.sf-main__header');
  const more = (page: Page) => header(page).getByRole('button', { name: 'Channel actions' });
  const items = (page: Page) => header(page).locator('void-menu-item');
  const pick = async (page: Page, name: string) => {
    await more(page).click();
    await items(page).filter({ hasText: name }).click();
    await expect(items(page)).toHaveCount(0);
  };

  for (const [length, base] of [['short', 'ops'], ['long', LONG]] as const) {
    test(`the header of a private channel with a ${length} name fits for an admin`, async ({ page }) => {
      const channel = unique(base);
      await createPrivateChannel(channel);
      await open(page, getConfig().adminToken, channel, 'dark');
      await expect(header(page).locator('.sf-main__channel-name')).toHaveText(channel);
      await expect(header(page).locator('.sf-main__notify')).toBeVisible();

      const size = await header(page).evaluate((el) => ({ scroll: el.scrollWidth, client: el.clientWidth }));
      expect(size.scroll, 'the header does not overflow').toBeLessThanOrEqual(size.client);
      expect(size.client).toBeLessThanOrEqual(390);
      // Every control is on screen, whole.
      for (const control of await header(page).locator('void-button, void-select').all()) {
        const box = (await control.boundingBox())!;
        expect(box.x).toBeGreaterThanOrEqual(0);
        expect(box.x + box.width).toBeLessThanOrEqual(390);
      }
      const name = await header(page)
        .locator('.sf-main__channel-name')
        .evaluate((el) => ({ cut: el.scrollWidth > el.clientWidth, width: el.clientWidth, lines: el.getClientRects().length }));
      expect(name.width).toBeGreaterThan(20);
      if (length === 'long') expect(name.cut, 'the name is truncated').toBe(true);
    });
  }

  test('every channel action works from the menu', async ({ page }) => {
    const channel = unique('act');
    await createPrivateChannel(channel);
    await open(page, getConfig().adminToken, channel, 'dark');
    const button = (root: ReturnType<Page['locator']>, name: string) =>
      root.locator('void-button', { hasText: new RegExp(`^\\s*${name}\\s*$`) });

    await more(page).click();
    await expect(items(page)).toHaveText(['Rename', 'Move', 'Make public', 'Wake agents', 'Archive', 'Invite']);
    await page.keyboard.press('Escape');

    await pick(page, 'Invite');
    const invite = page.locator('void-dialog[open]');
    await expect(invite).toContainText('Invite');
    await page.keyboard.press('Escape');
    await expect(invite).toHaveCount(0);

    await pick(page, 'Make public');
    const visibility = page.locator('.sf-visibility-dialog');
    await button(visibility, 'Make public').click();
    await more(page).click();
    await expect(items(page)).toHaveText(['Rename', 'Move', 'Make private', 'Make default', 'Wake agents', 'Archive']);
    await page.keyboard.press('Escape');

    await pick(page, 'Rename');
    const rename = page.locator('void-dialog[open]');
    const renamed = `${channel}-new`;
    await rename.locator('input').first().fill(renamed);
    await button(rename, 'Rename').click();
    await expect(header(page).locator('.sf-main__channel-name')).toHaveText(renamed);

    await pick(page, 'Archive');
    await button(page.locator('void-dialog[open]'), 'Archive').click();
    // Archiving leaves the channel; Settings opens it again, read-only. Settings is in the wide layout's sidebar.
    await expect(header(page).locator('.sf-main__channel-name')).not.toHaveText(renamed);
    await page.setViewportSize({ width: 1280, height: 844 });
    await expect(more(page)).toHaveCount(0);
    await page.getByRole('button', { name: 'Settings', exact: true }).click();
    await page.getByRole('tab', { name: 'Archived' }).click();
    await button(page.locator('.sf-archived__row', { hasText: `#${renamed}` }), 'View').click();
    await expect(button(header(page), 'Unarchive')).toBeVisible();
    await page.setViewportSize({ width: 390, height: 844 });
    await expect(header(page).getByText('Archived')).toBeVisible();

    await more(page).click();
    await expect(items(page)).toHaveText(['Unarchive']);
    await items(page).click();
    await expect(header(page).getByText('Archived')).toHaveCount(0);
  });

  test('the menu works with the keyboard and closes with Escape', async ({ page }) => {
    const channel = unique('keys');
    await createPrivateChannel(channel);
    await open(page, getConfig().adminToken, channel, 'dark');

    await more(page).focus();
    await page.keyboard.press('Enter');
    await expect(items(page).first()).toBeFocused();
    await page.keyboard.press('Escape');
    await expect(items(page)).toHaveCount(0);
    await expect(more(page)).toBeFocused();

    await page.keyboard.press('Enter');
    await expect(items(page).first()).toBeFocused();
    await page.keyboard.press('ArrowDown');
    await page.keyboard.press('ArrowDown');
    await expect(items(page).nth(2)).toBeFocused();
    await page.keyboard.press('Enter');
    await expect(page.locator('.sf-visibility-dialog').getByText(WARNING)).toBeVisible();
  });

  test('someone without channel permissions gets no menu', async ({ page }) => {
    await open(page, getConfig().aliceToken, 'lounge', 'dark');
    await expect(header(page).locator('.sf-main__notify')).toBeVisible();
    await expect(more(page)).toHaveCount(0);
  });

  for (const theme of ['dark', 'light'] as const) {
    test(`the open menu is whole on screen (${theme})`, async ({ page }) => {
      const channel = unique(`menu-${theme}`);
      await createPrivateChannel(channel);
      await open(page, getConfig().adminToken, channel, theme);
      await expect(more(page)).toBeVisible();
      const shot = (state: string) =>
        SHOTS ? page.screenshot({ path: `${SHOTS}/${test.info().project.name}-phone-${state}-${theme}.png` }) : undefined;
      await shot('closed');
      await more(page).click();
      for (const item of await items(page).all()) {
        await expect(item).toBeInViewport({ ratio: 1 });
      }
      await shot('open');
    });
  }
});
