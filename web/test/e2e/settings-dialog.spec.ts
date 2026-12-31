// The settings dialog starts with its tabs: no title row, but still named "Settings".
import { execFileSync, spawn, type ChildProcess } from 'child_process';
import { mkdtempSync, rmSync } from 'fs';
import { tmpdir } from 'os';
import { join } from 'path';
import { test, expect, type Locator, type Page } from '@playwright/test';
import WebSocket from 'ws';
import { routeUntilClosed } from './route';
import { getConfig, WEB_ROOT } from './scope-host';
import { findFreePort } from './setup';

const SHOTS = process.env.POLICY_ACTIVATION_SHOTS_DIR;

async function openSettings(page: Page, token: string, daemonAddr = getConfig().daemonAddr) {
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${token}` });
  await page.goto(`http://${daemonAddr}/ui/?channel=lounge`);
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

test.describe('policy activation', () => {
  /** A daemon whose policy is in its database: the shared one has --policy-file, so its policy can't be activated. */
  async function startDaemon() {
    const { passportUrl, superAdminToken, aliceToken } = getConfig();
    const dir = mkdtempSync(join(tmpdir(), 'sharkfin-e2e-policy-'));
    const env = { ...process.env, XDG_CONFIG_HOME: join(dir, 'config'), XDG_STATE_HOME: join(dir, 'state') };
    const addr = `127.0.0.1:${await findFreePort()}`;
    const daemon: ChildProcess = spawn('/tmp/sharkfin-e2e', [
      'daemon', '--daemon', addr, '--passport-url', passportUrl, '--log-level', 'disabled',
      '--bootstrap-super-admin', 'overseer', '--ui-dir', join(WEB_ROOT, 'dist'),
    ], { env, stdio: ['ignore', 'inherit', 'inherit'] });
    const stop = async () => {
      const exited = new Promise((resolve) => daemon.once('exit', resolve));
      if (daemon.exitCode === null && daemon.kill()) await exited;
      rmSync(dir, { recursive: true, force: true });
    };
    try {
      await expect.poll(() => fetch(`http://${addr}/ui/health`).then((r) => r.ok, () => false)).toBe(true);
      // The first connection creates the identity.
      for (const token of [superAdminToken, aliceToken]) {
        await new Promise<void>((resolve, reject) => {
          const ws = new WebSocket(`ws://${addr}/ws`, { headers: { Authorization: `Bearer ${token}` } });
          ws.on('open', () => ws.close());
          ws.on('close', () => resolve());
          ws.on('error', reject);
        });
      }
      // An administrator by database role only.
      execFileSync('/tmp/sharkfin-e2e', ['admin', 'set-role', 'alice', 'admin'], { env, stdio: 'inherit' });
      const saved = await fetch(`http://${addr}/api/v1/admin/policy`, {
        method: 'PUT',
        headers: { Authorization: `Bearer ${superAdminToken}`, 'Content-Type': 'application/json' },
        body: JSON.stringify({
          policy: JSON.stringify({
            groups: { super_admin: ['overseer'] },
            channels: [{ channel: '*', read: ['*'], write: ['*'], manage: ['*'], share: ['*'] }],
          }),
        }),
      });
      if (!saved.ok) throw new Error(`save policy: ${saved.status} ${await saved.text()}`);
    } catch (err) {
      await stop();
      throw err;
    }
    return { addr, stop };
  }

  async function openPolicyTab(page: Page, token: string, theme: 'dark' | 'light', addr?: string) {
    await page.emulateMedia({ colorScheme: theme });
    await page.addInitScript((t) => {
      const apply = () => document.documentElement?.setAttribute('data-theme', t);
      apply();
      document.addEventListener('DOMContentLoaded', apply);
    }, theme);
    await openSettings(page, token, addr);
    await page.getByRole('tab', { name: 'Policy', exact: true }).click();
    const section = page.locator('.sf-policy-activation');
    await expect(section).toBeVisible();
    return section;
  }

  const shot = async (page: Page, name: string) => {
    if (!SHOTS) return;
    await page.waitForTimeout(400); // let the dialog finish opening
    await page.screenshot({ path: `${SHOTS}/${test.info().project.name}-${name}.png` });
  };

  for (const theme of ['dark', 'light'] as const) {
    test(`a super admin reviews, activates and deactivates the policy (${theme})`, async ({ page }) => {
      const { addr, stop } = await startDaemon();
      try {
        await page.setViewportSize({ width: 1280, height: 1100 }); // the whole section fits
        const section = await openPolicyTab(page, getConfig().superAdminToken, theme, addr);
        const button = (name: string) => section.getByRole('button', { name, exact: true });
        await expect(section.getByText('Unified policy inactive')).toBeVisible();
        await expect(section.locator('.sf-policy-activation__sha')).toHaveText(/^[0-9a-f]{64}$/);
        await expect(section.getByRole('region', { name: 'Database-only rights' })).toContainText('alice');
        await expect(section.getByRole('region', { name: 'Rights differences' })).toContainText('alice');

        const accept = section.getByRole('checkbox', { name: 'Accept rights differences and activate' });
        await expect(accept).not.toBeChecked();
        await expect(button('Activate Policy')).toBeDisabled();
        await button('Activate Policy').scrollIntoViewIfNeeded();
        await shot(page, `preview-${theme}`);
        await accept.click();
        await expect(accept).toBeChecked();
        await expect(button('Activate Policy')).toBeEnabled();
        await shot(page, `accepted-${theme}`);

        const sent = page.waitForRequest((r) => r.method() === 'POST' && r.url().endsWith('/policy/activation'));
        const sha = await section.locator('.sf-policy-activation__sha').textContent();
        await button('Activate Policy').click();
        expect((await sent).postDataJSON()).toEqual({ base_revision: 1, report_sha256: sha, accept_differences: true });
        await expect(section.getByText('Unified policy active', { exact: true })).toBeVisible();
        await expect(button('Activate Policy')).toHaveCount(0);
        await shot(page, `active-${theme}`);

        await button('Deactivate Policy').click();
        await expect(button('Cancel')).toBeFocused();
        await shot(page, `confirm-${theme}`);
        await button('Cancel').click();
        await expect(button('Deactivate Policy')).toBeFocused();
        await expect(section.getByText('Unified policy active', { exact: true })).toBeVisible();
        await button('Deactivate Policy').click();
        await button('Confirm Deactivate').click();
        await expect(section.getByText('Unified policy inactive')).toBeVisible();
        await expect(button('Activate Policy')).toBeVisible();
      } finally {
        await stop();
      }
    });
  }

  test('says why a policy from a file cannot be activated', async ({ page }) => {
    const section = await openPolicyTab(page, getConfig().superAdminToken, 'dark');
    await expect(section.locator('void-alert[color="info"]')).toContainText('policy is managed by --policy-file');
    await expect(section.getByRole('button', { name: 'Activate Policy', exact: true })).toBeDisabled();
  });

  test('stays usable on a phone with 1,000 affected identities, and asks again for a new report', async ({ page }) => {
    let sha = 'a'.repeat(64);
    const people = Array.from({ length: 1000 }, (_, i) => ({ username: `agent-${i}`, type: 'agent', role: 'admin' }));
    await routeUntilClosed(page, '**/api/v1/admin/policy/activation', (route) => {
      if (route.request().method() === 'POST') {
        sha = 'b'.repeat(64);
        return route.fulfill({ status: 409, body: 'the report has changed since: review it again\n' });
      }
      return route.fulfill({
        json: {
          active: false, can_activate: true, revision: 7, report_sha256: sha, proposed_rules: [], identities_compared: 1200,
          differences: people.map((p) => ({ ...p, new_role: 'agent', gained: ['channel:create'], lost: ['roles:assign'] })),
          database_only: people.map((p) => ({ ...p, rights: ['admin', 'policy:admin'] })),
        },
      });
    });
    const section = await openPolicyTab(page, getConfig().superAdminToken, 'dark');
    // Resized after opening: on a phone, Settings is in the drawer, which is not what this is about.
    await page.setViewportSize({ width: 390, height: 844 });
    for (const name of ['Database-only rights', 'Rights differences']) {
      const list = section.getByRole('region', { name });
      await expect(list).toContainText('agent-999');
      const box = await list.evaluate((el) => ({ height: el.clientHeight, scrolls: el.scrollHeight > el.clientHeight }));
      expect(box.height).toBeLessThanOrEqual(240);
      expect(box.scrolls).toBe(true);
    }
    // Nothing, the checksum included, is wider than the section.
    expect(await section.evaluate((el) => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(0);

    const accept = section.getByRole('checkbox');
    await accept.click();
    await section.getByRole('button', { name: 'Activate Policy', exact: true }).click();
    await expect(section.locator('void-alert[color="error"]')).toHaveText(/the report has changed since: review it again/);
    await expect(section.locator('.sf-policy-activation__sha')).toHaveText('b'.repeat(64));
    await expect(accept).not.toBeChecked();
    await expect(section.getByRole('button', { name: 'Activate Policy', exact: true })).toBeDisabled();
    await shot(page, 'phone-refused');
  });
});

test.describe('SettingsDialogTabsClearCloseButtonAndServerControlsMatch', () => {
  const SHOTS_DIR = process.env.SETTINGS_SHOTS_DIR;

  for (const [device, viewport, height] of [
    ['desktop', { width: 1440, height: 900 }, 36],
    ['phone', { width: 390, height: 844 }, 44],
  ] as const) {
    for (const theme of ['dark', 'light'] as const) {
      test(`${device}, ${theme}`, async ({ page }) => {
        await page.setViewportSize(viewport);
        await page.addInitScript((t) => {
          const apply = () => document.documentElement?.setAttribute('data-theme', t);
          apply();
          document.addEventListener('DOMContentLoaded', apply);
        }, theme);
        await page.setExtraHTTPHeaders({ Authorization: `Bearer ${getConfig().adminToken}` });
        await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=lounge`);
        if (device === 'phone') await page.getByRole('button', { name: 'Toggle conversations' }).click();
        await page.getByRole('button', { name: 'Settings', exact: true }).click();
        const dialog = page.getByRole('dialog', { name: 'Settings', exact: true });
        await expect(dialog).toBeVisible();
        // The opening animation scales the dialog.
        await dialog.evaluate((el) => Promise.all(el.getAnimations().map((a) => a.finished.catch(() => {}))).then(() => {}));

        const host = page.locator('void-dialog[aria-label="Settings"]');
        const box = async (target: Locator) => (await target.boundingBox())!;
        const shot = async (name: string) => {
          if (!SHOTS_DIR) return;
          await page.mouse.move(0, 0);
          await page.waitForTimeout(400);
          await page.screenshot({ path: `${SHOTS_DIR}/${test.info().project.name}-${device}-${name}-${theme}.png` });
        };

        // The strip clips its tabs, so none can reach the × wherever it is scrolled to.
        const strip = host.locator('void-tabs-list');
        await expect(host.getByRole('tab', { name: 'Roles', exact: true })).toBeAttached();
        const close = await box(dialog.locator('button[part="close"]'));
        for (const at of [0, 0.5, 1]) {
          const metrics = await strip.evaluate((el, part) => {
            el.scrollLeft = part * (el.scrollWidth - el.clientWidth);
            return { overflows: el.scrollWidth > el.clientWidth, overflow: getComputedStyle(el).overflowX };
          }, at);
          expect(metrics).toEqual({ overflows: true, overflow: 'auto' });
          const { x, width } = await box(strip);
          expect(close.x - (x + width)).toBeGreaterThanOrEqual(15.9);
          expect(close.x - (x + width)).toBeLessThanOrEqual(17);
        }
        await strip.evaluate((el) => (el.scrollLeft = 0));
        await shot('preferences');

        await host.getByRole('tab', { name: 'Server', exact: true }).click();
        const panel = host.locator('void-tabs-content[active]');
        // A second channel, which is not saved.
        await panel.getByRole('combobox', { name: 'Channel to add' }).selectOption('releases');
        const add = panel.getByRole('button', { name: 'Add', exact: true });
        await add.click();
        const row = panel.locator('.sf-settings__row--channel').filter({ hasText: '#releases' });
        const remove = row.getByRole('button', { name: 'Remove #releases', exact: true });
        await expect(remove).toBeVisible();

        const away = await box(panel.getByRole('combobox', { name: 'Mark people as away' }));
        expect(away.height).toBeCloseTo(height, 0);
        // Other specs add default channels on the same server, so there can be any number of rows.
        const levels = await panel.locator('.sf-settings__row--channel select').all();
        expect(levels).toHaveLength(await panel.locator('.sf-settings__row--channel').count());
        const adding = await panel.locator('.sf-settings__add select').all();
        expect(adding).toHaveLength(2);
        const overrides = await panel.locator('.sf-settings__grid input').all();
        expect(overrides).toHaveLength(5);
        const controls = [add, remove, ...levels, ...adding, ...overrides];
        for (const control of controls) expect((await box(control)).height).toBeCloseTo(away.height, 0);
        expect((await box(remove)).width).toBeGreaterThanOrEqual(height);

        const expectOneLine = async () => {
          const parts = [row.locator('.sf-settings__channel'), row.getByRole('combobox'), remove];
          const [name, level, button] = [await box(parts[0]!), await box(parts[1]!), await box(parts[2]!)];
          const middle = (b: { y: number; height: number }) => b.y + b.height / 2;
          expect(Math.abs(middle(name) - middle(button))).toBeLessThanOrEqual(1);
          expect(Math.abs(middle(level) - middle(button))).toBeLessThanOrEqual(1);
          expect(name.x + name.width).toBeLessThanOrEqual(level.x);
          expect(level.x + level.width).toBeLessThanOrEqual(button.x);
          expect(await panel.evaluate((el) => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(0);
        };
        await expectOneLine();

        // From what is above each title: the last auto-away row's text or control, and the row to add a channel.
        const title = (name: string) => box(panel.getByRole('heading', { name, exact: true }));
        const bottom = async (target: Locator) => {
          const b = await box(target);
          return b.y + b.height;
        };
        const lastAway = panel.getByTestId('auto-away-policy').locator('void-row').last().locator('void-row-text');
        const aboveChannels = (await title('Default Channels')).y - (await bottom(lastAway));
        const aboveOverrides = (await title('Runtime Overrides')).y - (await bottom(panel.locator('.sf-settings__add')));
        expect(Math.abs(aboveChannels - aboveOverrides)).toBeLessThanOrEqual(2);

        await shot('server');
        await panel.evaluate((el) => el.scrollTo(0, el.scrollHeight));
        await shot('server-end');

        // A long name wraps beside its controls.
        await row.locator('.sf-settings__channel').evaluate((el) => (el.textContent = `#releases-${'x'.repeat(60)}`));
        await expectOneLine();
      });
    }
  }
});
