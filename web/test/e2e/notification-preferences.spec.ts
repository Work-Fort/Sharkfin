// Settings → Preferences → Notifications: each user's desktop and mobile modes, saved at once on the server.
import { test, expect, type Page } from '@playwright/test';
import { getConfig } from './scope-host';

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
