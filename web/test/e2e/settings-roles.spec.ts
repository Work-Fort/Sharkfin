// Changing a user's role from the settings in a real browser.
import { test, expect, type Page } from '@playwright/test';
import { readFileSync } from 'fs';
import { tmpdir } from 'os';
import { join } from 'path';

interface Config {
  daemonAddr: string;
  adminToken: string;
}

function getConfig(): Config {
  const path = process.env.SHARKFIN_E2E_CONFIG || join(tmpdir(), 'sharkfin-e2e-config.json');
  return JSON.parse(readFileSync(path, 'utf-8'));
}

async function openUsersTab(page: Page) {
  await page.getByRole('button', { name: 'Settings', exact: true }).click();
  await page.locator('void-tabs-trigger[value="users"]').click();
  await expect(page.locator('.sf-users__row').first()).toBeVisible();
}

test('changes a role, keeps the tab open, and reverts a rejected change', async ({ page }) => {
  const errors: string[] = [];
  page.on('pageerror', (err) => errors.push(err.message));
  const { daemonAddr, adminToken } = getConfig();
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${adminToken}` });
  await page.goto(`http://${daemonAddr}/ui/?channel=lounge`);
  await openUsersTab(page);

  await page.locator('void-input[name="user_filter"] input').fill('alice');
  await expect(page.locator('.sf-users__row')).toHaveCount(1);
  const select = page.getByRole('combobox', { name: 'Role for alice' });
  await expect(select).toHaveValue('user');

  await select.selectOption('agent');
  await expect(page.getByText('Changed the role of alice to agent.')).toBeVisible();
  await expect(select).toBeVisible();
  await expect(select).toHaveValue('agent');

  // This admin is a delegated one, and only a super_admin may grant admin or super_admin.
  for (const role of ['admin', 'super_admin']) {
    const answered = page.waitForResponse((res) => res.url().endsWith('/admin/identities/alice/role'));
    await select.selectOption(role);
    expect((await answered).status()).toBe(403);
    await expect(page.getByText('Could not change the role of alice')).toBeVisible();
    await expect(select).toHaveValue('agent');
    await expect(select).toBeEnabled();
  }

  // The change persisted, and alice goes back to their seeded role.
  await page.reload();
  await openUsersTab(page);
  await expect(select).toHaveValue('agent');
  await select.selectOption('user');
  await expect(page.getByText('Changed the role of alice to user.')).toBeVisible();

  expect(errors).toEqual([]);
});
