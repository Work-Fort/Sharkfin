// Settings → Notifications → Channels: every joined channel's notification settings in one list.
import { test, expect, type Page } from '@playwright/test';
import { getConfig, openScopeHost } from './scope-host';
import { archiveChannel, request } from './image-viewer';

const SHOTS = process.env.NOTIFY_SHOTS_DIR;
const token = () => getConfig().notifTokens[test.info().project.name]!;

async function openNotifications(page: Page) {
  await page.getByRole('button', { name: 'Settings', exact: true }).click();
  const dialog = page.getByRole('dialog', { name: 'Settings', exact: true });
  await expect(dialog).toBeVisible();
  await page.locator('void-dialog[aria-label="Settings"]').getByRole('tab', { name: 'Notifications' }).click();
  await expect(page.getByRole('list', { name: 'Channel notification levels' })).toBeVisible();
  return dialog;
}

const rows = (page: Page) => page.locator('.sf-channel-notify__row');
const level = (page: Page, channel: string) =>
  page.getByRole('radiogroup', { name: `Notification level for #${channel}`, exact: true });
const filter = (page: Page) => page.locator('void-input[name="channel_notify_filter"] input');

/** Runs fn with public channels the user joined and gets every message of, named `<prefix>-<suffix>`. */
async function withChannels(suffixes: string[], fn: (names: string[], prefix: string) => Promise<void>) {
  const config = getConfig();
  const prefix = `nset${Date.now().toString(36)}`;
  const names = suffixes.map((s) => `${prefix}-${s}`);
  const made: string[] = [];
  try {
    for (const name of names) {
      await request(config, config.adminToken, 'channel_create', { name, public: true });
      made.push(name);
      await request(config, token(), 'channel_join', { channel: name });
      await request(config, token(), 'channel_notify', { channel: name, level: 'all' });
    }
    await fn(names, prefix);
  } finally {
    for (const name of made) await archiveChannel(config, name);
  }
}

test('changes one channel and a filtered set, also in the channel headers and after a reload', async ({ page }) => {
  const errors: string[] = [];
  page.on('pageerror', (err) => errors.push(err.message));
  await withChannels(['alpha', 'beta', 'gamma', 'other'], async ([alpha, beta, gamma, other], prefix) => {
    await request(getConfig(), token(), 'channel_notify', { channel: gamma, level: 'none' });
    await page.setExtraHTTPHeaders({ Authorization: `Bearer ${token()}` });
    await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${other}`);
    const trigger = page.getByRole('button', { name: 'Channel notifications' });
    await expect(trigger).toHaveText('All messages');
    const dialog = await openNotifications(page);

    await filter(page).fill(prefix);
    await expect(rows(page)).toHaveCount(4);
    await page.getByRole('combobox', { name: 'Current level' }).selectOption({ label: 'Muted' });
    await expect(rows(page)).toHaveCount(1);
    await expect(rows(page)).toHaveAttribute('data-channel', gamma!);
    await expect(page.getByRole('switch', { name: `Critical alerts for #${gamma}` })).toBeDisabled();
    await page.getByRole('combobox', { name: 'Current level' }).selectOption({ label: 'Any' });

    // One channel, with the open channel's header following at once.
    await level(page, other!).getByRole('radio', { name: 'Mentions' }).click();
    await expect(level(page, other!).getByRole('radio', { name: 'Mentions' })).toBeChecked();
    await expect(page.locator('.sf-main__notify')).toHaveText('Mentions only');
    // The row keeps the focus, so the arrow keys go on from there.
    await page.keyboard.press('ArrowLeft');
    await expect(level(page, other!).getByRole('radio', { name: 'All' })).toBeChecked();
    await page.keyboard.press('ArrowRight');
    await expect(level(page, other!).getByRole('radio', { name: 'Mentions' })).toBeChecked();
    await page.getByRole('switch', { name: `Critical alerts for #${other}` }).click();
    await expect(page.locator('.sf-main__notify')).toHaveText('Critical');

    // Mute the filtered channels: gamma already is.
    await filter(page).fill(`${prefix}-`);
    await page.getByRole('combobox', { name: 'Current level' }).selectOption({ label: 'All messages' });
    await expect(rows(page)).toHaveCount(2);
    await page.getByRole('combobox', { name: 'Level for all listed channels' }).selectOption({ label: 'Muted' });
    await page.getByRole('button', { name: 'Change 2', exact: true }).click();
    await expect(page.getByText('Set 2 channels to Muted.')).toBeVisible();
    await expect(page.getByText('No channels match the filters.')).toBeVisible();

    await page.keyboard.press('Escape');
    await expect(dialog).toBeHidden();

    const headerSays = async (channel: string, text: string) => {
      await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
      await expect(trigger).toHaveText(text);
    };
    // Without a reload first, then with one.
    await page.locator('.sf-standalone__sidebar').getByText(alpha!, { exact: true }).click();
    await expect(trigger).toHaveText('Muted');
    await page.reload();
    await expect(trigger).toHaveText('Muted');
    await headerSays(beta!, 'Muted');
    await headerSays(other!, 'Critical');
  });
  expect(errors).toEqual([]);
});

test('in Scope, the chat header follows a change made from the sidebar', async ({ page }) => {
  await withChannels(['scope'], async ([name]) => {
    await openScopeHost(page, { token: token(), channel: name! });
    const header = page.locator('.sf-main__notify');
    await expect(header).toHaveText('All messages');
    await openNotifications(page);
    await filter(page).fill(name!);
    await expect(rows(page)).toHaveCount(1);
    await level(page, name!).getByRole('radio', { name: 'Muted' }).click();
    await expect(header).toHaveText('Muted');
  });
});

test('on a phone, an administrator reaches every tab', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${getConfig().adminToken}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/`);
  await page.getByRole('button', { name: 'Toggle conversations' }).click();
  await openNotifications(page);
  const host = page.locator('void-dialog[aria-label="Settings"]');
  for (const name of ['Roles', 'Server', 'Notifications']) {
    const tab = host.getByRole('tab', { name, exact: true });
    await tab.click();
    await expect(tab).toHaveAttribute('aria-selected', 'true');
    await expect(tab).toBeInViewport({ ratio: 0.9 });
  }
  if (SHOTS) await page.screenshot({ path: `${SHOTS}/${test.info().project.name}-admin-phone.png` });
});

for (const theme of ['dark', 'light'] as const) {
  test(`fits the dialog and a phone in the ${theme} theme`, async ({ page }) => {
    const suffixes = ['alerts', 'builds', 'design', 'dev', 'general', 'ops', 'qa', 'releases', 'research', 'support'];
    await withChannels(suffixes, async (names) => {
      const [alerts, builds, design] = names;
      await request(getConfig(), token(), 'channel_notify', { channel: alerts, notify_critical: true });
      await request(getConfig(), token(), 'channel_notify', { channel: builds, level: 'none' });
      await request(getConfig(), token(), 'channel_notify', { channel: design, level: 'mentions' });
      await page.setExtraHTTPHeaders({ Authorization: `Bearer ${token()}` });
      await page.goto(`http://${getConfig().daemonAddr}/ui/`);
      await page.evaluate((t) => {
        document.documentElement.dataset.theme = t;
        document.documentElement.dataset.voidTheme = 'aurora';
      }, theme);
      const dialog = await openNotifications(page);
      const list = page.locator('.sf-channel-notify__list');
      const shot = async (size: string) => {
        await page.mouse.move(0, 0);
        await page.waitForTimeout(300);
        if (SHOTS) await dialog.screenshot({ path: `${SHOTS}/${test.info().project.name}-${size}-${theme}.png` });
      };
      const noSidewaysScroll = async () => {
        expect(await list.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
        const box = (await list.boundingBox())!;
        for (const part of await rows(page).first().locator('void-segmented-control, void-switch').all()) {
          const b = (await part.boundingBox())!;
          expect(b.x).toBeGreaterThanOrEqual(box.x);
          expect(b.x + b.width).toBeLessThanOrEqual(box.x + box.width + 1);
        }
      };
      // The tab scrolls inside the dialog, and the list has no scrollbar of its own.
      const tab = page.locator('void-dialog[aria-label="Settings"] void-tabs-content[active]');
      expect(await tab.evaluate((el) => el.scrollHeight > el.clientHeight)).toBe(true);
      expect(await list.evaluate((el) => el.scrollHeight <= el.clientHeight)).toBe(true);
      await noSidewaysScroll();
      await shot('desktop');
      await page.setViewportSize({ width: 390, height: 844 });
      await list.scrollIntoViewIfNeeded();
      await noSidewaysScroll();
      await shot('phone');
    });
  });
}
