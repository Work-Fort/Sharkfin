// The settings dialog starts with its tabs: no title row, but still named "Settings".
import { test, expect, type Page } from '@playwright/test';
import { getConfig } from './scope-host';

async function openSettings(page: Page, token: string) {
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${token}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=lounge`);
  await page.getByRole('button', { name: 'Settings', exact: true }).click();
  const dialog = page.getByRole('dialog', { name: 'Settings', exact: true });
  await expect(dialog).toBeVisible();
  return dialog;
}

for (const who of ['admin', 'alice'] as const) {
  test(`has no title, is named Settings, and closes (${who})`, async ({ page }) => {
    const errors: string[] = [];
    page.on('pageerror', (err) => errors.push(err.message));
    const token = who === 'admin' ? getConfig().adminToken : getConfig().aliceToken;

    let dialog = await openSettings(page, token);
    await expect(page.getByRole('heading', { name: 'Settings' })).toHaveCount(0);
    // The parts are slotted into the dialog, so they are found from its host.
    const host = page.locator('void-dialog[aria-label="Settings"]');
    await expect(host.locator('void-dialog-title')).toHaveCount(0);
    // The tabs are the top of the dialog.
    await expect(host.getByRole('tab', { name: 'Preferences' })).toBeVisible();
    await expect(host.locator('void-dialog-body')).toBeVisible();
    // The dialog's own × stays, beside Close, and is not covered by the tabs.
    await expect(page.getByRole('button', { name: /^close$/i })).toHaveCount(2);

    await page.keyboard.press('Escape');
    await expect(dialog).toBeHidden();

    await page.getByRole('button', { name: 'Settings', exact: true }).click();
    dialog = page.getByRole('dialog', { name: 'Settings', exact: true });
    await expect(dialog).toBeVisible();
    await host.locator('void-dialog-actions').getByRole('button', { name: 'Close', exact: true }).click();
    await expect(dialog).toBeHidden();

    await page.getByRole('button', { name: 'Settings', exact: true }).click();
    await expect(dialog).toBeVisible();
    await dialog.locator('button[part="close"]').click();
    await expect(dialog).toBeHidden();

    expect(errors).toEqual([]);
  });
}
