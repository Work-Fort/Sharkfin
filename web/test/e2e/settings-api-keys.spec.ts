// API keys and revoking sessions in the settings, against the real server.
import { test, expect, type Locator, type Page } from '@playwright/test';
import { mkdirSync } from 'fs';
import { routeUntilClosed } from './route';
import { getConfig, openScopeHost } from './scope-host';

const SHOTS = process.env.SETTINGS_SHOTS_DIR;
const config = getConfig;
const unique = (prefix: string) => `${prefix}${Date.now().toString(36)}`;

const host = (page: Page) => page.locator('void-dialog[aria-label="Settings"]');
const panel = (page: Page) => host(page).locator('void-tabs-content[active]');
const question = (page: Page) => page.locator('.sf-settings-confirm');
const secret = (page: Page) => page.locator('void-input[name="api_key_secret"] input');

const api = (token: string, path: string, method = 'GET', body?: object) =>
  fetch(`http://${config().daemonAddr}/api/v1${path}`, {
    method,
    headers: { Authorization: `Bearer ${token}`, 'Content-Type': 'application/json' },
    body: body && JSON.stringify(body),
  });

async function makeKey(principal: string, name: string): Promise<{ id: string; key: string }> {
  const res = await api(config().superAdminToken, '/api-keys', 'POST', { name, principal, scopes: ['agent-build'] });
  expect(res.status).toBe(201);
  return res.json();
}

async function box(target: Locator) {
  const b = (await target.boundingBox())!;
  return { x: b.x, y: b.y, width: b.width, height: b.height };
}

async function openTab(page: Page, name: string): Promise<Locator> {
  await page.getByRole('button', { name: 'Settings', exact: true }).click();
  const dialog = page.getByRole('dialog', { name: 'Settings', exact: true });
  await expect(dialog).toBeVisible();
  await dialog.evaluate((el) => Promise.all(el.getAnimations().map((a) => a.finished.catch(() => {}))).then(() => {}));
  await host(page).getByRole('tab', { name, exact: true }).click();
  await expect(panel(page).locator('void-skeleton')).toHaveCount(0);
  return dialog;
}

async function openStandalone(page: Page, token: string) {
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${token}` });
  await page.goto(`http://${config().daemonAddr}/ui/?channel=lounge`);
}

test('an administrator makes a key, sees it once, uses it and revokes it', async ({ page }) => {
  const errors: string[] = [];
  page.on('pageerror', (err) => errors.push(err.message));
  const name = unique('laptop-');
  await openStandalone(page, config().adminToken);
  await openTab(page, 'API Keys');

  await page.locator('void-input[name="api_key_name"] input').fill(name);
  await page.getByRole('combobox', { name: 'Expires after' }).selectOption('30');
  await page.getByRole('button', { name: 'Create API key' }).click();
  await expect(secret(page)).toHaveValue(/^sfk_/);
  await expect(page.getByText('This is the only time the key is shown.')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Copy key' })).toBeFocused();
  const key = await secret(page).inputValue();
  expect((await api(key, '/channels')).status).toBe(200);

  const row = page.locator('[data-api-key]').filter({ hasText: name });
  await expect(row).toContainText('Active');
  const listed = (await (await api(config().adminToken, '/api-keys?principal=admin')).json()).find((k: any) => k.name === name);
  expect(Math.round((Date.parse(listed.expires_at) - Date.now()) / 86_400_000)).toBe(30);

  // Leaving the tab forgets it.
  await host(page).getByRole('tab', { name: 'Groups', exact: true }).click();
  await host(page).getByRole('tab', { name: 'API Keys', exact: true }).click();
  await expect(row).toBeVisible();
  await expect(secret(page)).toHaveCount(0);
  expect(await page.content()).not.toContain(key);

  await row.getByRole('button', { name: `Revoke ${name}` }).click();
  await expect(page.getByRole('dialog', { name: `Revoke ${name}?` })).toBeVisible();
  await question(page).getByRole('button', { name: 'Cancel' }).click();
  await expect(row).toContainText('Active');
  await row.getByRole('button', { name: `Revoke ${name}` }).click();
  await question(page).getByRole('button', { name: 'Revoke key' }).click();
  await expect(row).toContainText('Revoked');
  await expect(row.getByRole('button')).toHaveCount(0);
  await expect(page.getByRole('dialog', { name: 'Settings', exact: true })).toBeVisible();
  expect((await api(key, '/channels')).status).toBe(401);
  expect(errors).toEqual([]);
});

test('a super admin makes keys for others, and another administrator learns what they may not do', async ({ page }) => {
  const who = unique('robot-');
  await openStandalone(page, config().adminToken);
  await openTab(page, 'API Keys');
  const user = page.locator('void-input[name="api_key_principal"] input');
  const scopes = page.locator('void-input[name="api_key_scopes"] input');
  await expect(user).toHaveValue('admin');
  await user.fill(who);
  await scopes.fill('agent-build, admin');
  await page.getByRole('button', { name: 'Create API key' }).click();
  await expect(panel(page)).toContainText('only super_admin can grant scopes other than agent-build');
  await expect(user).toHaveValue(who);
  // The policy of this server gives everybody rights that count as protected.
  await scopes.fill('agent-build');
  await page.getByRole('button', { name: 'Create API key' }).click();
  await expect(panel(page)).toContainText('only super_admin can create keys for an administrator or a principal with a protected right');

  // A super admin's key can't be revoked by a delegated one.
  const theirs = await makeKey('overseer', unique('root-'));
  await host(page).getByRole('radio', { name: 'All keys' }).click();
  await page.locator('void-input[name="api_key_filter"] input').fill('root-');
  await page.locator(`[data-api-key="${theirs.id}"]`).getByRole('button').click();
  await question(page).getByRole('button', { name: 'Revoke key' }).click();
  await expect(question(page)).toContainText("only super_admin can revoke an administrator's key");
  await api(config().superAdminToken, `/api-keys/${theirs.id}`, 'DELETE');

  await openStandalone(page, config().superAdminToken);
  await openTab(page, 'API Keys');
  await user.fill(who);
  await scopes.fill('agent-build, deploy');
  await page.getByRole('button', { name: 'Create API key' }).click();
  await expect(secret(page)).toHaveValue(/^sfk_/);
  // It is someone else's, so all keys are shown now.
  await expect(host(page).getByRole('radio', { name: 'All keys' })).toBeChecked();
  await page.locator('void-input[name="api_key_filter"] input').fill(who);
  await expect(page.locator('[data-api-key]')).toHaveCount(1);
  await expect(page.locator('[data-api-key]')).toContainText(`${who} · agent-build, deploy`);
});

test('people without manage_roles have no API Keys tab', async ({ page }) => {
  await openStandalone(page, config().aliceToken);
  await openTab(page, 'Handles');
  await expect(host(page).getByRole('tab', { name: 'API Keys', exact: true })).toHaveCount(0);
  await expect(host(page).getByRole('tab', { name: 'Users', exact: true })).toHaveCount(0);
  // The server refuses them too.
  expect((await api(config().aliceToken, '/api-keys?principal=alice')).status).toBe(403);
});

test("an administrator revokes a user's sessions and keys, but not a super admin's", async ({ page }) => {
  const who = unique('signout-');
  const { key } = await makeKey(who, 'worker');
  expect((await api(key, '/channels')).status).toBe(200);
  await openStandalone(page, config().adminToken);
  await openTab(page, 'Users');
  const filter = page.locator('void-input[name="user_filter"] input');
  await filter.fill(who);
  const row = page.locator('.sf-users__row');
  await expect(row).toHaveCount(1);
  await page.getByRole('button', { name: `Revoke sessions of ${who}` }).click();
  await expect(page.getByRole('dialog', { name: `Revoke the sessions of ${who}?` })).toBeVisible();
  expect((await api(key, '/channels')).status).toBe(200);
  await question(page).getByRole('button', { name: 'Revoke sessions' }).click();
  await expect(row).toContainText(`Revoked all sessions and API keys of ${who}.`);
  expect((await api(key, '/channels')).status).toBe(401);

  await filter.fill('overseer');
  await page.getByRole('button', { name: 'Revoke sessions of overseer' }).click();
  await question(page).getByRole('button', { name: 'Revoke sessions' }).click();
  await expect(question(page)).toContainText('only super_admin can modify an administrator');
});

for (const where of ['standalone', 'scope'] as const) {
  test(`the tabs keep the dialog's size, and fit a phone (${where})`, async ({ page }) => {
    test.setTimeout(90_000);
    const as = config().adminToken;
    const prefix = unique('size-');
    const made = [];
    for (let i = 0; i < 12; i++) made.push(await makeKey('admin', `${prefix}-${String(i).padStart(2, '0')}`));
    await api(as, `/api-keys/${made[0]!.id}`, 'DELETE');
    try {
      if (where === 'scope') await openScopeHost(page, { token: as, quietGhostVoidable: true });
      else await openStandalone(page, as);
      // Enough people to scroll.
      await routeUntilClosed(page, '**/api/v1/admin/identities', async (route) => {
        const { identities } = await (await api(as, '/admin/identities')).json();
        for (let i = 0; i < 30; i++) {
          identities.push({ id: `b${i}`, username: `builder-${i}`, type: 'agent', role: 'agent', deactivated: i % 5 === 0 });
        }
        await route.fulfill({ json: { identities } });
      });
      const dialog = await openTab(page, 'Preferences');
      const size = await box(dialog);
      const shot = async (name: string) => {
        if (!SHOTS) return;
        mkdirSync(SHOTS, { recursive: true });
        await page.mouse.move(0, 0);
        for (const theme of ['dark', 'light']) {
          await page.evaluate((t) => {
            document.documentElement.dataset.theme = t;
            document.documentElement.dataset.voidTheme = 'aurora';
          }, theme);
          await page.waitForTimeout(300);
          await page.screenshot({ path: `${SHOTS}/${test.info().project.name}-${where}-${name}-${theme}.png` });
        }
      };
      const pinned = async () => {
        const parts = [host(page).locator('> void-dialog-body > void-tabs > void-tabs-list'), host(page).locator('> void-dialog-actions')];
        const before = [await box(parts[0]!), await box(parts[1]!)];
        const metrics = await panel(page).evaluate((el) => {
          el.scrollTo(0, el.scrollHeight);
          return { scrolled: el.scrollTop > 0, sideways: el.scrollWidth > el.clientWidth };
        });
        expect(metrics).toEqual({ scrolled: true, sideways: false });
        expect([await box(parts[0]!), await box(parts[1]!)]).toEqual(before);
        await expect(parts[1]!).toBeInViewport({ ratio: 0.99 });
        await panel(page).evaluate((el) => el.scrollTo(0, 0));
      };

      await host(page).getByRole('tab', { name: 'API Keys', exact: true }).click();
      await expect(page.locator(`[data-api-key="${made[0]!.id}"]`)).toContainText('Revoked');
      expect(await box(dialog)).toEqual(size);
      await pinned();
      await expect(host(page).locator('> void-dialog-actions')).toHaveText('Close');
      await shot('keys');
      await page.locator('void-input[name="api_key_name"] input').fill(`${prefix}-new`);
      await page.getByRole('button', { name: 'Create API key' }).click();
      await expect(secret(page)).toHaveValue(/^sfk_/);
      expect(await box(dialog)).toEqual(size);
      // Not a real key in the pictures.
      await secret(page).evaluate((el: HTMLInputElement) => (el.value = 'sfk_example_not_a_real_key_0123456789abcdef'));
      await shot('key-new');
      await page.setViewportSize({ width: 390, height: 844 });
      await pinned();
      await shot('key-new-phone');
      await page.getByRole('button', { name: 'Done', exact: true }).click();
      await page.locator(`[data-api-key="${made[1]!.id}"]`).getByRole('button').click();
      await expect(question(page).locator('void-dialog-title')).toBeVisible();
      await shot('key-revoke-phone');
      await question(page).getByRole('button', { name: 'Cancel' }).click();
      await shot('keys-phone');
      await host(page).getByRole('tab', { name: 'Users', exact: true }).click();
      await pinned();
      await shot('users-phone');

      await page.setViewportSize({ width: 1280, height: 720 });
      expect(await box(dialog)).toEqual(size);
      await pinned();
      await shot('users');
      await page.getByRole('button', { name: 'Revoke sessions of alice' }).click();
      await expect(page.getByRole('dialog', { name: 'Revoke the sessions of alice?' })).toBeVisible();
      await shot('users-revoke');
    } finally {
      const all = await (await api(as, '/api-keys?principal=admin')).json();
      for (const k of all) if (k.name.startsWith(prefix) && !k.revoked_at) await api(as, `/api-keys/${k.id}`, 'DELETE');
    }
  });
}
