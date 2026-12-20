// Settings → Preferences → Notifications: each user's desktop and mobile modes, saved at once on the server.
import { test, expect, type Page } from '@playwright/test';
import { getConfig } from './scope-host';
import { chimes, installChimeCounter } from './chime-counter';
import { archiveChannel, channelWith } from './image-viewer';

const token = () => getConfig().notifTokens[test.info().project.name]!;

async function openPreferences(page: Page) {
  await page.getByRole('button', { name: 'Settings', exact: true }).click();
  const dialog = page.getByRole('dialog', { name: 'Settings', exact: true });
  await expect(dialog).toBeVisible();
  // The parts are slotted into the dialog, so they are found from its host.
  const host = page.locator('void-dialog[aria-label="Settings"]');
  await expect(host.getByRole('tab', { name: 'Preferences' })).toHaveAttribute('aria-selected', 'true');
  return dialog;
}

test('sets desktop and mobile notification modes and keeps them', async ({ page }) => {
  const errors: string[] = [];
  page.on('pageerror', (err) => errors.push(err.message));
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${token()}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/`);

  let dialog = await openPreferences(page);
  const desktop = () => page.getByRole('combobox', { name: 'Desktop notifications' });
  const mobile = () => page.getByRole('combobox', { name: 'Mobile notifications' });
  await expect(page.locator('void-dialog[aria-label="Settings"]').getByRole('heading', { name: 'Notifications' })).toBeVisible();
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
  dialog = await openPreferences(page);
  await expect(desktop()).toHaveValue('mentions');
  await expect(mobile()).toHaveValue('none');

  // So does reloading the page.
  await page.reload();
  dialog = await openPreferences(page);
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
  test(`Notifications next to Image size in the ${theme} theme`, async ({ page, browserName }) => {
    test.skip(browserName !== 'chromium', 'screenshots once');
    await page.setExtraHTTPHeaders({ Authorization: `Bearer ${token()}` });
    await page.goto(`http://${getConfig().daemonAddr}/ui/`);
    await page.evaluate((t) => {
      document.documentElement.dataset.theme = t;
      document.documentElement.dataset.voidTheme = 'aurora';
    }, theme);
    const dialog = await openPreferences(page);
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

// Reproduces #sharkfin#2275: the desktop mode filters /notifications/subscribe, but not the chime this page plays.
// Turn `test.fail` into `test` with the fix.
for (const mode of ['starred_mentions', 'mentions', 'none'] as const) {
  test.fail(`desktop mode ${mode}: a regular message in an unstarred channel does not chime`, async ({ page }) => {
    const config = getConfig();
    const origin = `http://${config.daemonAddr}`;
    const setMode = async (desktop_mode: string) => {
      const res = await fetch(`${origin}/api/v1/me/notification-preferences`, {
        method: 'PUT',
        headers: { Authorization: `Bearer ${token()}`, 'Content-Type': 'application/json' },
        body: JSON.stringify({ desktop_mode }),
      });
      expect(res.status).toBe(200);
    };
    const channel = await channelWith(config, 'chime-mode', [token()]);
    try {
      await setMode(mode);
      await installChimeCounter(page);
      await page.setExtraHTTPHeaders({ Authorization: `Bearer ${token()}` });
      await page.goto(`${origin}/ui/?channel=${channel}`);
      await expect(page.locator('void-compose-input')).toBeVisible();

      const body = `regular message, ${mode}`;
      const res = await fetch(`${origin}/api/v1/channels/${channel}/messages`, {
        method: 'POST',
        headers: { Authorization: `Bearer ${config.adminToken}`, 'Content-Type': 'application/json' },
        body: JSON.stringify({ body }),
      });
      expect(res.ok).toBe(true);
      // The event that draws the message also decides the chime.
      await expect(page.getByText(body)).toBeVisible();
      expect(await chimes(page)).toBe(0);
    } finally {
      await setMode('all');
      await archiveChannel(config, channel);
    }
  });
}
