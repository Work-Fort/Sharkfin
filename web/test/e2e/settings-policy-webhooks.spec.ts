// The policy's revision history and the webhooks in the settings, against the real server.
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
const revisions = (page: Page) => page.locator('[data-policy-revision]');
const hookRow = (page: Page, url: string) => page.locator(`[data-webhook="${url}"]`);
const urlField = (page: Page) => page.locator('void-input[name="webhook_url"] input');

const api = (token: string, path: string, method = 'GET', body?: object) =>
  fetch(`http://${config().daemonAddr}/api/v1${path}`, {
    method,
    headers: { Authorization: `Bearer ${token}`, 'Content-Type': 'application/json' },
    body: body && JSON.stringify(body),
  });

const listHooks = async (token: string): Promise<{ id: string; url: string; format: string }[]> => (await api(token, '/webhooks')).json();
async function deleteHooks(token: string) {
  for (const { id } of await listHooks(token)) await api(token, `/webhooks/${id}`, 'DELETE');
}

/** Saves a revision. The server runs on a policy file, so its live policy stays as it is. */
async function saveRevision(note: string, policy: string): Promise<number> {
  const res = await api(config().superAdminToken, '/admin/policy/import', 'POST', { policy, note });
  expect(res.status, await res.clone().text()).toBe(201);
  return (await res.json()).version;
}
const POLICY = `{
  // Who runs the server.
  "groups": {
    "super_admin": ["overseer"],
    "admin": ["admin"],
  },
  "channels": [
    { "channel": "*", "read": ["*"], "write": ["*"], "manage": ["*"], "share": ["*"] },
  ],
}`;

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

test('an administrator looks at the saved revisions of the policy', async ({ page }) => {
  const errors: string[] = [];
  page.on('pageerror', (err) => errors.push(err.message));
  const note = unique('note-');
  for (let i = 0; i < 21; i++) await saveRevision(`${note} ${i}`, POLICY);
  const last = await saveRevision(`${note} last`, '{"groups":{"super_admin":["overseer"],"admin":["admin"]}}');

  await openStandalone(page, config().adminToken);
  await openTab(page, 'Policy');
  await expect(page.getByRole('heading', { name: 'Revision history' })).toBeVisible();
  await expect(revisions(page)).toHaveCount(20);
  const newest = revisions(page).first();
  await expect(newest).toContainText(`Revision ${last} · overseer · `);
  await expect(newest).toContainText(`${note} last`);
  await panel(page).getByRole('button', { name: 'Show more', exact: true }).click();
  await expect(page.locator(`[data-policy-revision="${last - 21}"]`)).toBeVisible();

  // Closed at first; with the keyboard too.
  await expect(panel(page).locator('.sf-policy-revision void-code')).toHaveCount(0);
  const toggle = newest.getByRole('button', { name: `Show policy: Revision ${last}` });
  await expect(toggle).toHaveAttribute('aria-expanded', 'false');
  await toggle.focus();
  await page.keyboard.press('Enter');
  const code = newest.locator('void-code code');
  await expect(code).toBeVisible();
  await expect(code).toContainText('"super_admin": [');
  await expect(newest.getByText('Hide policy', { exact: true })).toBeVisible();
  await newest.getByText('Hide policy', { exact: true }).click();
  await expect(code).toBeHidden();
  await expect(newest.getByText('Show policy', { exact: true })).toBeVisible();

  // Comments are kept.
  const older = page.locator(`[data-policy-revision="${last - 1}"]`);
  await older.getByText('Show policy', { exact: true }).click();
  await expect(older.locator('void-code code')).toContainText('// Who runs the server.');
  expect(errors).toEqual([]);
});

test('someone adds a webhook, changes its format and deletes it', async ({ page }) => {
  const errors: string[] = [];
  page.on('pageerror', (err) => errors.push(err.message));
  const as = config().adminToken;
  await deleteHooks(as);
  const url = `https://${unique('hook-')}.invalid/in`;
  await openStandalone(page, as);
  await openTab(page, 'Webhooks');
  await expect(panel(page)).toContainText('No webhooks configured.');

  await urlField(page).fill('example.com/webhook');
  await page.getByRole('button', { name: 'Add webhook' }).click();
  await expect(panel(page)).toContainText('Enter a valid http:// or https:// URL.');
  expect(await listHooks(as)).toEqual([]);

  await urlField(page).fill(url);
  await expect(panel(page)).not.toContainText('Enter a valid');
  await page.getByRole('button', { name: 'Add webhook' }).click();
  await expect(panel(page)).toContainText('Webhook added.');
  await expect(urlField(page)).toHaveValue('');
  expect(await listHooks(as)).toMatchObject([{ url, format: 'proto' }]);

  const format = page.getByRole('combobox', { name: `Payload format: ${url}` });
  await expect(format).toHaveValue('proto');
  await format.selectOption({ label: 'Legacy JSON' });
  await expect(panel(page)).toContainText('Webhook format updated.');
  expect(await listHooks(as)).toMatchObject([{ url, format: 'legacy' }]);

  // Refused: the saved format is shown again.
  await routeUntilClosed(page, '**/api/v1/webhooks/*', (route) =>
    route.request().method() === 'PATCH' ? route.fulfill({ status: 403, body: 'forbidden: not you\n' }) : route.fallback(),
  );
  await format.selectOption({ label: 'Standard' });
  await expect(hookRow(page, url)).toContainText('Forbidden: not you.');
  await expect(format).toHaveValue('legacy');

  await page.getByRole('button', { name: `Delete ${url}` }).click();
  await expect(page.getByRole('dialog', { name: 'Delete webhook?' })).toBeVisible();
  await expect(question(page)).toContainText(`Stop sending callbacks to ${url}.`);
  await question(page).getByRole('button', { name: 'Cancel' }).click();
  await expect(hookRow(page, url)).toBeVisible();
  await page.getByRole('button', { name: `Delete ${url}` }).click();
  await question(page).getByRole('button', { name: 'Delete webhook' }).click();
  await expect(panel(page)).toContainText('Webhook deleted.');
  await expect(hookRow(page, url)).toHaveCount(0);
  await expect(page.getByRole('dialog', { name: 'Settings', exact: true })).toBeVisible();
  expect(await listHooks(as)).toEqual([]);
  expect(errors).toEqual([]);
});

test('someone who may not add a webhook learns why', async ({ page }) => {
  // The policy of this server lets everyone in, so nobody is refused for real.
  await routeUntilClosed(page, '**/api/v1/webhooks', (route) =>
    route.request().method() === 'POST'
      ? route.fulfill({ status: 403, body: "forbidden: outside users and accounts without a policy grant of their own can't register or change webhooks\n" })
      : route.fallback(),
  );
  await openStandalone(page, config().aliceToken);
  await openTab(page, 'Webhooks');
  await expect(host(page).getByRole('tab', { name: 'Policy', exact: true })).toHaveCount(0);
  await urlField(page).fill('https://a.invalid');
  await page.getByRole('button', { name: 'Add webhook' }).click();
  await expect(panel(page)).toContainText("Forbidden: outside users and accounts without a policy grant of their own can't register or change webhooks.");
  await expect(urlField(page)).toHaveValue('https://a.invalid');
});

for (const where of ['standalone', 'scope'] as const) {
  test(`the tabs keep the dialog's size, and fit a phone (${where})`, async ({ page }) => {
    test.setTimeout(90_000);
    const as = config().adminToken;
    await deleteHooks(as);
    for (let i = 0; i < 3; i++) await saveRevision(['Add the release group', 'Open #design to everyone', 'Let ops manage channels'][i]!, POLICY);
    for (let i = 0; i < 14; i++) {
      const path = i === 1 ? 'a-long-path/'.repeat(8) : 'sharkfin';
      const res = await api(as, '/webhooks', 'POST', { url: `https://hooks-${i}.example.com/${path}`, format: i % 3 ? 'proto' : 'legacy' });
      expect(res.status).toBe(201);
    }
    try {
      if (where === 'scope') await openScopeHost(page, { token: as, quietGhostVoidable: true });
      else await openStandalone(page, as);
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
      const toHistory = () => page.getByRole('heading', { name: 'Revision history' }).evaluate((el) => el.scrollIntoView({ block: 'start' }));

      await host(page).getByRole('tab', { name: 'Webhooks', exact: true }).click();
      await expect(page.locator('[data-webhook]')).toHaveCount(14);
      expect(await box(dialog)).toEqual(size);
      await expect(host(page).locator('> void-dialog-actions')).toHaveText('Close');
      await pinned();
      await shot('webhooks');
      await urlField(page).fill('example.com');
      await page.getByRole('button', { name: 'Add webhook' }).click();
      await shot('webhooks-bad-url');
      await page.getByRole('button', { name: 'Delete https://hooks-0.example.com/sharkfin' }).click();
      await expect(question(page).locator('void-dialog-title')).toBeVisible();
      await shot('webhook-delete');
      await question(page).getByRole('button', { name: 'Cancel' }).click();

      await host(page).getByRole('tab', { name: 'Policy', exact: true }).click();
      const newest = revisions(page).first();
      await expect(newest).toContainText('Let ops manage channels');
      await toHistory();
      await shot('revisions');
      await newest.getByText('Show policy', { exact: true }).click();
      await expect(newest.locator('void-code code')).toBeVisible();
      expect(await box(dialog)).toEqual(size);
      await pinned();
      await toHistory();
      await shot('revision-open');

      await page.setViewportSize({ width: 390, height: 844 });
      await pinned();
      await toHistory();
      await shot('revision-open-phone');
      await host(page).getByRole('tab', { name: 'Webhooks', exact: true }).click();
      await expect(page.locator('[data-webhook]')).toHaveCount(14);
      await pinned();
      await shot('webhooks-phone');
    } finally {
      await deleteHooks(as);
    }
  });
}
