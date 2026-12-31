// The setup grants in the settings. Who sees them is up to the real server; the rules and grants are those of
// setup-grants-server.ts, because issuing real ones takes a Hive with a team history and an OIDC sign-in.
import { test, expect, type Locator, type Page } from '@playwright/test';
import { mkdirSync } from 'fs';
import { CREATE, PREVIEW, SetupGrantsServer } from '../setup-grants-server';
import { routeUntilClosed } from './route';
import { getConfig } from './scope-host';

const SHOTS = process.env.SETTINGS_SHOTS_DIR;
const FLOW = 'service-flow';
const API = '/api/v1/policy/setup-grants';

const host = (page: Page) => page.locator('void-dialog[aria-label="Settings"]');
const panel = (page: Page) => host(page).locator('void-tabs-content[active]');
const question = (page: Page) => page.locator('.sf-settings-confirm');
const tab = (page: Page) => host(page).getByRole('tab', { name: 'Setup grants', exact: true });
const rule = (page: Page, op: string) => page.locator(`[data-setup-rule="${op}"]`);
const grant = (page: Page, op: string, team: string) => page.locator(`[data-setup-grant="${op} ${team}"]`);
const badge = (row: Locator) => row.locator('void-badge');

const api = (token: string, path: string) => fetch(`http://${getConfig().daemonAddr}${path}`, { headers: { Authorization: `Bearer ${token}` } });

async function openSettings(page: Page, token: string) {
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${token}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=lounge`);
  await page.getByRole('button', { name: 'Settings', exact: true }).click();
  await expect(page.getByRole('dialog', { name: 'Settings', exact: true })).toBeVisible();
}

async function serve(page: Page, server: SetupGrantsServer) {
  await routeUntilClosed(page, `**${API}/**`, (route, request) => {
    const { status, body } = server.answer(request.url(), request.postDataJSON() ?? undefined);
    return route.fulfill({ status, json: body });
  });
}

async function shot(page: Page, name: string) {
  if (!SHOTS) return;
  mkdirSync(SHOTS, { recursive: true });
  await page.mouse.move(0, 0);
  for (const theme of ['dark', 'light']) {
    await page.evaluate((t) => {
      document.documentElement.dataset.theme = t;
      document.documentElement.dataset.voidTheme = 'aurora';
    }, theme);
    await page.waitForTimeout(300);
    await page.screenshot({ path: `${SHOTS}/${test.info().project.name}-${name}-${theme}.png` });
  }
}

test('SettingsSetupGrantsOptionAFlow', async ({ page }) => {
  const errors: string[] = [];
  page.on('pageerror', (err) => errors.push(err.message));
  const policyWrites: string[] = [];
  page.on('request', (r) => {
    if (r.method() !== 'GET' && r.url().includes('/admin/policy')) policyWrites.push(r.url());
  });
  const token = getConfig().superAdminToken;
  const policy = async () => (await (await api(token, '/api/v1/admin/policy')).json()).policy_raw;
  const byHand = await policy();
  const server = new SetupGrantsServer();
  await serve(page, server);
  await openSettings(page, token);
  await tab(page).click();
  await expect(panel(page)).toContainText('No automatic setup grants have been issued.');

  // The service isn't known here yet: its name is typed.
  const service = panel(page).getByRole('combobox', { name: 'Service' });
  await service.fill(FLOW);
  await service.press('Enter');
  await expect(badge(rule(page, CREATE))).toHaveText('Off');
  await page.getByRole('button', { name: 'Turn on: Channel create' }).click();
  await expect(badge(rule(page, CREATE))).toHaveText('Active');
  await expect(rule(page, CREATE)).toContainText('Cutoff 1200');
  await expect(badge(rule(page, PREVIEW))).toHaveText('Off');
  const color = (row: Locator) => badge(row).evaluate((el) => getComputedStyle(el).color);
  expect(await color(rule(page, PREVIEW))).not.toBe(await color(rule(page, CREATE)));
  await page.getByRole('button', { name: 'Turn on: Channel preview' }).click();
  await expect(badge(rule(page, PREVIEW))).toHaveText('Active');

  // A thousand teams later.
  for (let i = 0; i < 1200; i++) for (const op of [CREATE, PREVIEW]) server.issue(FLOW, op, `tm_${String(i).padStart(4, '0')}`);
  await page.reload();
  await page.getByRole('button', { name: 'Settings', exact: true }).click();
  await tab(page).click();
  await expect(page.locator('[data-setup-grant]')).toHaveCount(50);
  await shot(page, 'active');
  await grant(page, CREATE, 'tm_0000').evaluate((el) => el.scrollIntoView({ block: 'center' }));
  await shot(page, 'grants');

  // Off stops new grants only.
  await page.getByRole('button', { name: 'Turn off: Channel create' }).click();
  await expect(badge(rule(page, CREATE))).toHaveText('Off');
  await expect(badge(grant(page, CREATE, 'tm_0000'))).toHaveText('Active');
  expect(server.active()).toHaveLength(2400);

  await grant(page, CREATE, 'tm_0000').getByRole('button', { name: /^Revoke/ }).click();
  await expect(question(page)).toContainText('Manual grants are not affected.');
  await shot(page, 'confirm');
  await question(page).getByRole('button', { name: 'Cancel' }).click();
  expect(server.active()).toHaveLength(2400);
  await grant(page, CREATE, 'tm_0000').getByRole('button', { name: /^Revoke/ }).click();
  await question(page).getByRole('button', { name: 'Revoke', exact: true }).click();
  await expect(badge(grant(page, CREATE, 'tm_0000'))).toHaveText('Revoked');
  expect(server.active()).toHaveLength(2399);

  for (const team of ['tm_0001', 'tm_0002']) await grant(page, CREATE, team).getByRole('checkbox').click();
  await page.getByRole('button', { name: 'Revoke selected' }).click();
  await question(page).getByRole('button', { name: 'Revoke selected' }).click();
  await expect(badge(grant(page, CREATE, 'tm_0002'))).toHaveText('Revoked');
  expect(server.active()).toHaveLength(2397);

  await grant(page, CREATE, 'tm_0000').evaluate((el) => el.scrollIntoView({ block: 'center' }));
  await shot(page, 'revoked');

  // One team, far down the list.
  const team = panel(page).getByRole('combobox', { name: 'Team' });
  await team.fill('tm_1100');
  await team.press('Enter');
  await expect(page.locator('[data-setup-grant]')).toHaveCount(2);
  await team.fill('');
  await team.press('Enter');
  await expect(page.locator('[data-setup-grant]')).toHaveCount(50);

  await page.getByRole('button', { name: 'Revoke all' }).click();
  await expect(question(page)).toContainText('All teams');
  await question(page).getByRole('button', { name: 'Revoke all' }).click();
  await expect(question(page).locator('void-dialog-title')).toBeHidden();
  await expect(page.locator('[data-setup-grant]').getByText('Active', { exact: true })).toHaveCount(0);
  expect(server.active()).toEqual([]);
  // The rule that is on stays on, and nothing touched the permissions given by hand.
  await expect(badge(rule(page, PREVIEW))).toHaveText('Active');
  expect(policyWrites).toEqual([]);
  expect(await policy()).toBe(byHand);

  server.rule(FLOW, CREATE, 'suspended');
  await page.reload();
  await page.getByRole('button', { name: 'Settings', exact: true }).click();
  await tab(page).click();
  await expect(badge(rule(page, CREATE))).toHaveText('Suspended');
  await expect(panel(page)).toContainText('Automatic grants paused because team history changed.');
  await shot(page, 'suspended');
  await page.setViewportSize({ width: 390, height: 844 });
  expect(await panel(page).evaluate((el) => el.scrollWidth > el.clientWidth)).toBe(false);
  await shot(page, 'suspended-phone');
  await page.getByRole('button', { name: 'Turn on: Channel create' }).click();
  await expect(badge(rule(page, CREATE))).toHaveText('Active');
  expect(errors).toEqual([]);
});

test('only a policy administrator sees the setup grants', async ({ page }) => {
  const { adminToken, aliceToken, superAdminToken } = getConfig();
  expect((await api(adminToken, `${API}/rules`)).status).toBe(403);
  // A delegated administrator has the other tabs of administrators.
  const refused = page.waitForResponse((r) => r.url().endsWith(`${API}/rules`));
  await openSettings(page, adminToken);
  expect((await refused).status()).toBe(403);
  await expect(host(page).getByRole('tab', { name: 'Policy', exact: true })).toBeVisible();
  await expect(tab(page)).toHaveCount(0);

  await openSettings(page, aliceToken);
  await expect(host(page).getByRole('tab', { name: 'Webhooks', exact: true })).toBeVisible();
  await expect(tab(page)).toHaveCount(0);

  await openSettings(page, superAdminToken);
  await tab(page).click();
  await expect(panel(page)).toContainText('No automatic setup grants have been issued.');
});
