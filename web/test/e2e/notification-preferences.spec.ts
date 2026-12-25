// Settings → Notifications → Devices: each user's desktop and mobile modes, saved at once on the server.
import { test, expect, type Page } from '@playwright/test';
import { getConfig, openScopeHost } from './scope-host';
import { chimes, installChimeCounter } from './chime-counter';
import { archiveChannel, channelWith, request } from './image-viewer';

const token = () => getConfig().notifTokens[test.info().project.name]!;

async function openNotifications(page: Page) {
  await page.getByRole('button', { name: 'Settings', exact: true }).click();
  const dialog = page.getByRole('dialog', { name: 'Settings', exact: true });
  await expect(dialog).toBeVisible();
  // The parts are slotted into the dialog, so they are found from its host.
  const host = page.locator('void-dialog[aria-label="Settings"]');
  const tab = host.getByRole('tab', { name: 'Notifications' });
  await tab.click();
  await expect(tab).toHaveAttribute('aria-selected', 'true');
  return dialog;
}

test('sets desktop and mobile notification modes and keeps them', async ({ page }) => {
  const errors: string[] = [];
  page.on('pageerror', (err) => errors.push(err.message));
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${token()}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/`);

  let dialog = await openNotifications(page);
  const desktop = () => page.getByRole('combobox', { name: 'Desktop notifications' });
  const mobile = () => page.getByRole('combobox', { name: 'Mobile notifications' });
  await expect(page.locator('void-dialog[aria-label="Settings"]').getByRole('heading', { name: 'Devices' })).toBeVisible();
  // Defaults for a user who never chose.
  await expect(desktop()).toHaveValue('all');
  await expect(mobile()).toHaveValue('starred_mentions');

  const saved = (body: string) =>
    page.waitForResponse(
      (r) => r.url().endsWith('/api/v1/me/notification-preferences') && r.request().method() === 'PUT' && r.request().postData() === body,
    );
  let put = saved('{"desktop_mode":"mentions"}');
  await desktop().selectOption({ label: 'DMs & @mentions only' });
  expect((await put).status()).toBe(200);
  await expect(desktop()).toBeEnabled();
  put = saved('{"mobile_mode":"none"}');
  await mobile().selectOption({ label: 'Nothing (paused)' });
  expect((await put).status()).toBe(200);
  await expect(mobile()).toHaveValue('none');

  // Reopening the dialog reloads them from the server.
  await page.keyboard.press('Escape');
  await expect(dialog).toBeHidden();
  dialog = await openNotifications(page);
  await expect(desktop()).toHaveValue('mentions');
  await expect(mobile()).toHaveValue('none');

  // So does reloading the page.
  await page.reload();
  dialog = await openNotifications(page);
  await expect(desktop()).toHaveValue('mentions');
  await expect(mobile()).toHaveValue('none');
  const prefs = await page.request.get(`http://${getConfig().daemonAddr}/api/v1/me/notification-preferences`, {
    headers: { Authorization: `Bearer ${token()}` },
  });
  expect(await prefs.json()).toEqual({ desktop_mode: 'mentions', mobile_mode: 'none' });

  // Back to the defaults.
  await desktop().selectOption('all');
  await expect(desktop()).toHaveValue('all');
  await expect(desktop()).toBeEnabled();
  await mobile().selectOption('starred_mentions');
  await expect(mobile()).toHaveValue('starred_mentions');

  expect(errors).toEqual([]);
});

for (const theme of ['dark', 'light'] as const) {
  test(`Notifications tab in the ${theme} theme`, async ({ page, browserName }) => {
    test.skip(browserName !== 'chromium', 'screenshots once');
    await page.setExtraHTTPHeaders({ Authorization: `Bearer ${token()}` });
    await page.goto(`http://${getConfig().daemonAddr}/ui/`);
    await page.evaluate((t) => {
      document.documentElement.dataset.theme = t;
      document.documentElement.dataset.voidTheme = 'aurora';
    }, theme);
    const dialog = await openNotifications(page);
    const mobile = page.getByRole('combobox', { name: 'Mobile notifications' });
    await expect(mobile).toHaveValue('starred_mentions');
    // The longest label has to show in full: the select is at least as wide as its text.
    const fits = await mobile.evaluate((el: HTMLSelectElement) => el.scrollWidth <= el.clientWidth);
    expect(fits).toBe(true);
    await page.mouse.move(0, 0);
    await page.waitForTimeout(300);
    await dialog.screenshot({ path: `/tmp/settings-notifications-${theme}.png` });
    // On a phone-sized window the two selects stack instead of clipping the long label.
    await page.setViewportSize({ width: 390, height: 844 });
    await page.waitForTimeout(300);
    const desktopBox = await page.getByRole('combobox', { name: 'Desktop notifications' }).boundingBox();
    const mobileBox = await mobile.boundingBox();
    expect(mobileBox!.y).toBeGreaterThan(desktopBox!.y + desktopBox!.height);
    await dialog.screenshot({ path: `/tmp/settings-notifications-${theme}-narrow.png` });
  });
}

// #sharkfin#2275: the desktop mode also decides which messages chime and pop up in this page. The server sends
// each recipient's result as `notify` on message.new.
const username = () => `notif-${test.info().project.name}`;
const TEAM = 'workfort-team';
/** Chimes closer together than this are dropped. */
const COOLDOWN = 1300;

async function setMode(desktop_mode: string) {
  const res = await fetch(`http://${getConfig().daemonAddr}/api/v1/me/notification-preferences`, {
    method: 'PUT',
    headers: { Authorization: `Bearer ${token()}`, 'Content-Type': 'application/json' },
    body: JSON.stringify({ desktop_mode }),
  });
  expect(res.status).toBe(200);
}

const post = (channel: string, body: string) =>
  request(getConfig(), getConfig().adminToken, 'send_message', { channel, body });

/** Runs fn with a channel the user is in and the given desktop mode, then puts both back. */
async function withMode(mode: string, fn: (channel: string) => Promise<void>) {
  const config = getConfig();
  const channel = await channelWith(config, 'chime-mode', [token()]);
  try {
    await setMode(mode);
    await fn(channel);
  } finally {
    await setMode('all');
    await archiveChannel(config, channel);
  }
}

async function openChannel(page: Page, channel: string) {
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${token()}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  await expect(page.locator('void-compose-input')).toBeVisible();
}

/** Waits until Hive's team is known, so that mentioning it notifies the user. */
const teamReady = () =>
  expect
    .poll(async () => (await request(getConfig(), token(), 'mention_group_get', { slug: TEAM }).catch(() => null))?.members ?? [], { timeout: 15_000 })
    .toContain(username());

for (const mode of ['starred_mentions', 'mentions', 'none'] as const) {
  test(`desktop mode ${mode}: a regular message in an unstarred channel does not chime`, async ({ page }) => {
    await withMode(mode, async (channel) => {
      await installChimeCounter(page);
      await openChannel(page, channel);
      const body = `regular message, ${mode}`;
      await post(channel, body);
      // The event that draws the message also decides the chime.
      await expect(page.getByText(body)).toBeVisible();
      expect(await chimes(page)).toBe(0);

      // A mention still chimes, unless paused; and it is the only chime.
      await post(channel, `@${username()} mention, ${mode}`);
      await expect(page.getByText(`mention, ${mode}`)).toBeVisible();
      await expect.poll(() => chimes(page)).toBe(mode === 'none' ? 0 : 1);
    });
  });
}

test('desktop mode starred_mentions: starred channels, DMs, mentions and team mentions chime', async ({ page }) => {
  const config = getConfig();
  await withMode('starred_mentions', async (channel) => {
    const starred = await channelWith(config, 'chime-starred', [token()]);
    try {
      await request(config, token(), 'channel_star', { channel: starred, starred: true });
      const dm = await request(config, config.adminToken, 'dm_open', { username: username() });
      await teamReady();
      await installChimeCounter(page);
      await openChannel(page, channel);
      await post(channel, 'regular first');
      await expect(page.getByText('regular first')).toBeVisible();

      let n = 0;
      for (const [where, body] of [
        [starred, 'regular in a starred channel'],
        [dm.channel, 'a direct message'],
        [channel, `@${username()} direct mention`],
        [channel, `@${TEAM} team mention`],
      ]) {
        await post(where!, body!);
        await expect.poll(() => chimes(page), { message: body }).toBe(++n);
        await page.waitForTimeout(COOLDOWN);
      }
    } finally {
      await archiveChannel(config, starred);
    }
  });
});

test('a new desktop mode applies to the next message without a reload', async ({ page }) => {
  await withMode('all', async (channel) => {
    await installChimeCounter(page);
    await openChannel(page, channel);
    await post(channel, 'while all');
    await expect.poll(() => chimes(page)).toBe(1);

    await openNotifications(page);
    const desktop = page.getByRole('combobox', { name: 'Desktop notifications' });
    const choose = async (mode: string) => {
      const saved = page.waitForResponse((r) => r.url().endsWith('/me/notification-preferences') && r.request().method() === 'PUT');
      await desktop.selectOption(mode);
      expect((await saved).status()).toBe(200);
      await expect(desktop).toBeEnabled();
      await page.waitForTimeout(COOLDOWN);
    };
    await choose('starred_mentions');
    await post(channel, 'while starred and mentions');
    await expect(page.getByText('while starred and mentions')).toBeVisible();
    expect(await chimes(page)).toBe(1);

    await choose('all');
    await post(channel, 'all once more');
    await expect.poll(() => chimes(page)).toBe(2);
  });
});

test('in Scope, only messages the desktop mode lets through reach its sound bridge', async ({ page }) => {
  const config = getConfig();
  await withMode('starred_mentions', async (channel) => {
    await page.addInitScript(() => {
      const w = window as unknown as { __played: string[]; __WORKFORT_SOUNDS__: unknown };
      w.__played = [];
      w.__WORKFORT_SOUNDS__ = Object.freeze({
        handlesBackground: true,
        play: (service: string, key: string) => void w.__played.push(`${service}:${key}`),
      });
    });
    const played = () => page.evaluate(() => (window as unknown as { __played: string[] }).__played);
    await openScopeHost(page, { token: token(), channel });
    await post(channel, 'regular in Scope');
    await expect(page.locator('#chat').getByText('regular in Scope')).toBeVisible();
    expect(await played()).toEqual([]);

    await request(config, token(), 'channel_star', { channel, starred: true });
    await post(channel, 'starred in Scope');
    await expect.poll(played).toEqual(['sharkfin:default']);
    await post(channel, `@${username()} mention in Scope`);
    await expect.poll(played).toEqual(['sharkfin:default', 'sharkfin:urgent']);
  });
});

test('browser pop-ups follow the desktop mode', async ({ page }) => {
  await withMode('none', async (channel) => {
    await teamReady();
    await page.addInitScript(() => {
      const w = window as unknown as { __popups: string[]; Notification: unknown };
      w.__popups = [];
      w.Notification = class {
        static permission = 'granted';
        static requestPermission = async () => 'granted';
        constructor(title: string) {
          w.__popups.push(title);
        }
        close() {}
      };
      // Pop-ups are for a window in the background.
      document.hasFocus = () => false;
    });
    const popups = () => page.evaluate(() => (window as unknown as { __popups: string[] }).__popups);
    await openChannel(page, channel);
    await post(channel, `@${username()} while paused`);
    await expect(page.getByText('while paused')).toBeVisible();
    expect(await popups()).toEqual([]);

    await setMode('starred_mentions');
    await post(channel, 'regular, no pop-up');
    await expect(page.getByText('regular, no pop-up')).toBeVisible();
    await post(channel, `@${TEAM} pop-up`);
    await expect.poll(popups).toEqual([`admin mentioned you in #${channel}`]);
  });
});
