// Mention groups and role handles in the settings, against the real server.
import { test, expect, type Locator, type Page } from '@playwright/test';
import { mkdirSync } from 'fs';
import { request } from './image-viewer';
import { getConfig, openScopeHost } from './scope-host';

const SHOTS = process.env.SETTINGS_SHOTS_DIR;
const config = getConfig;
const userToken = () => config().notifTokens[test.info().project.name]!;
const userName = () => `notif-${test.info().project.name}`;
const unique = (prefix: string) => `${prefix}${Date.now().toString(36)}`;

const host = (page: Page) => page.locator('void-dialog[aria-label="Settings"]');
const panel = (page: Page) => host(page).locator('void-tabs-content[active]');
const group = (page: Page, slug: string) => page.locator(`[data-group="${slug}"]`);
const handle = (page: Page, slug: string) => page.locator(`[data-handle="${slug}"]`);
/** The question before a change; its slotted buttons are not inside the element with the dialog role. */
const question = (page: Page) => page.locator('.sf-settings-confirm');
const asks = (page: Page, title: string) => expect(page.getByRole('dialog', { name: title, exact: true })).toBeVisible();
const field = (page: Page, name: string) => page.locator(`void-input[name="${name}"] input`);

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

const listGroups = async (token: string) => (await request(config(), token, 'mention_group_list', {})).groups as any[];
const listHandles = async () => (await request(config(), config().adminToken, 'handle_list', { all: true })).handles as any[];

test('a user makes a group, changes its members and deletes it', async ({ page }) => {
  const errors: string[] = [];
  page.on('pageerror', (err) => errors.push(err.message));
  const slug = unique('ggrp');
  await openStandalone(page, userToken());
  await openTab(page, 'Groups');

  // A name that is taken is refused before it is sent.
  await field(page, 'new_group').fill('alice');
  await expect(page.getByText('@alice is already a user, group or handle.')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Create group' })).toBeDisabled();

  await field(page, 'new_group').fill(`@${slug}`);
  await page.getByRole('button', { name: 'Create group' }).click();
  await expect(group(page, slug)).toContainText('0 members');
  await expect(field(page, 'new_group')).toHaveValue('');

  await page.getByRole('button', { name: `Edit members of @${slug}` }).click();
  await field(page, 'group_people').fill('alice');
  await page.getByRole('button', { name: 'Add alice', exact: true }).click();
  await expect(group(page, slug)).toContainText('1 member');
  await expect(page.getByRole('button', { name: 'Remove alice', exact: true })).toBeVisible();
  expect((await listGroups(userToken())).find((g) => g.slug === slug).members).toEqual(['alice']);

  await page.getByRole('button', { name: 'Remove alice', exact: true }).click();
  await expect(group(page, slug)).toContainText('0 members');

  await page.getByRole('button', { name: `Delete @${slug}`, exact: true }).click();
  await asks(page, `Delete @${slug}?`);
  await question(page).getByRole('button', { name: 'Cancel' }).click();
  await expect(page.getByRole('dialog', { name: `Delete @${slug}?` })).toBeHidden();
  await expect(host(page).getByRole('tab', { name: 'Groups', exact: true })).toBeVisible();
  await page.getByRole('button', { name: `Delete @${slug}`, exact: true }).click();
  await question(page).getByRole('button', { name: 'Delete group' }).click();
  await expect(group(page, slug)).toHaveCount(0);
  await expect(page.getByRole('dialog', { name: `Delete @${slug}?` })).toBeHidden();
  // Only the question closed.
  await expect(page.getByRole('dialog', { name: 'Settings', exact: true })).toBeVisible();
  expect((await listGroups(userToken())).some((g) => g.slug === slug)).toBe(false);
  expect(errors).toEqual([]);
});

test("someone else's group can only be looked at", async ({ page }) => {
  const slug = unique('gother');
  await request(config(), config().aliceToken, 'mention_group_create', { slug });
  try {
    await request(config(), config().aliceToken, 'mention_group_add_member', { slug, username: 'alice' });
    await openStandalone(page, config().adminToken);
    await openTab(page, 'Groups');
    await field(page, 'group_filter').fill(slug);
    await page.getByRole('button', { name: `Show members of @${slug}` }).click();
    await expect(group(page, slug).locator('[data-person="alice"]')).toBeVisible();
    await expect(group(page, slug)).toContainText('Managed by alice');
    await expect(group(page, slug).getByRole('button')).toHaveCount(1);
  } finally {
    await request(config(), config().aliceToken, 'mention_group_delete', { slug });
  }
});

test('an administrator claims, releases and deletes a handle', async ({ page }) => {
  const slug = unique('hdesk');
  await request(config(), config().adminToken, 'handle_claim', { handle: slug });
  await request(config(), config().adminToken, 'handle_release', { handle: slug });
  await openStandalone(page, config().adminToken);
  await openTab(page, 'Handles');
  await field(page, 'handle_filter').fill(slug);
  const button = (name: string) => handle(page, slug).getByRole('button', { name: `${name} @${slug}`, exact: true });

  await expect(handle(page, slug)).toContainText('Nobody holds it');
  await button('Claim').click();
  await expect(handle(page, slug)).toContainText('Held by you');
  await expect(button('Delete')).toHaveCount(0);
  await button('Release').click();
  await expect(handle(page, slug)).toContainText('Nobody holds it');
  await button('Delete').click();
  await question(page).getByRole('button', { name: 'Delete handle' }).click();
  await expect(handle(page, slug)).toHaveCount(0);
  expect((await listHandles()).some((h) => h.slug === slug)).toBe(false);
});

test('a user learns that a handle is not for them, and sees it change hands', async ({ page }) => {
  const slug = unique('hfree');
  await request(config(), config().adminToken, 'handle_claim', { handle: slug });
  await request(config(), config().adminToken, 'handle_release', { handle: slug });
  try {
    await openStandalone(page, userToken());
    await openTab(page, 'Handles');
    await field(page, 'handle_filter').fill(slug);
    await expect(handle(page, slug).getByRole('button', { name: `Delete @${slug}` })).toHaveCount(0);
    await handle(page, slug).getByRole('button', { name: `Claim @${slug}` }).click();
    await expect(handle(page, slug)).toContainText('Not allowed to claim this handle.');
    await expect(handle(page, slug).getByRole('button')).toHaveCount(0);
    // Without a reload.
    await request(config(), config().adminToken, 'handle_claim', { handle: slug });
    await expect(handle(page, slug)).toContainText('Held by admin');
  } finally {
    await request(config(), config().adminToken, 'handle_release', { handle: slug });
    await fetch(`http://${config().daemonAddr}/api/v1/handles/${slug}`, {
      method: 'DELETE',
      headers: { Authorization: `Bearer ${config().adminToken}` },
    });
  }
});

/** Adds 1,000 made-up people to every list of users the page gets. */
async function crowd(page: Page) {
  await page.routeWebSocket(/\/ws$/, (ws) => {
    const server = ws.connectToServer();
    ws.onMessage((m) => server.send(m));
    server.onMessage((raw) => {
      const msg = JSON.parse(String(raw));
      if (!Array.isArray(msg.d?.users)) return ws.send(raw);
      for (let i = 0; i < 1000; i++) {
        msg.d.users.push({ username: `builder-${String(i).padStart(4, '0')}`, online: i % 3 === 0, type: i % 4 ? 'agent' : 'user' });
      }
      ws.send(JSON.stringify(msg));
    });
  });
}

for (const where of ['standalone', 'scope'] as const) {
  test(`both tabs keep the dialog's size, and fit a phone (${where})`, async ({ page }) => {
    test.setTimeout(90_000);
    const prefix = unique('gsz');
    const as = config().adminToken;
    const groups = Array.from({ length: 14 }, (_, i) => `${prefix}-team-${String(i).padStart(2, '0')}`);
    const handles = Array.from({ length: 14 }, (_, i) => `${prefix}-desk-${String(i).padStart(2, '0')}`);
    await request(config(), userToken(), 'capabilities', {});
    for (const slug of groups) await request(config(), as, 'mention_group_create', { slug });
    for (const username of ['alice', 'admin', userName()]) {
      await request(config(), as, 'mention_group_add_member', { slug: groups[0], username });
    }
    for (const [i, slug] of handles.entries()) {
      await request(config(), as, 'handle_claim', { handle: slug });
      if (i % 3) await request(config(), as, 'handle_release', { handle: slug });
    }
    try {
      await crowd(page);
      if (where === 'scope') await openScopeHost(page, { token: as, quietGhostVoidable: true });
      else await openStandalone(page, as);
      const dialog = await openTab(page, 'Preferences');
      const size = await box(dialog);
      const setTheme = (theme: string) =>
        page.evaluate((t) => {
          document.documentElement.dataset.theme = t;
          document.documentElement.dataset.voidTheme = 'aurora';
        }, theme);
      const shot = async (name: string) => {
        if (!SHOTS) return;
        mkdirSync(SHOTS, { recursive: true });
        await page.mouse.move(0, 0);
        for (const theme of ['dark', 'light']) {
          await setTheme(theme);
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
        await expect(parts[1]!).toHaveText('Close');
        await expect(parts[1]!).toBeInViewport({ ratio: 0.99 });
        await panel(page).evaluate((el) => el.scrollTo(0, 0));
      };

      await host(page).getByRole('tab', { name: 'Groups', exact: true }).click();
      await expect(group(page, groups[0]!)).toBeVisible();
      await page.getByRole('button', { name: `Edit members of @${groups[0]}` }).click();
      await field(page, 'group_people').fill('builder');
      await expect(page.locator('[data-person]')).toHaveCount(10);
      expect(await box(dialog)).toEqual(size);
      await pinned();
      await shot('groups-add');
      await field(page, 'group_people').fill('');
      await expect(page.locator('[data-person]')).toHaveCount(3);
      await shot('groups');

      await host(page).getByRole('tab', { name: 'Handles', exact: true }).click();
      await expect(handle(page, handles[0]!)).toBeVisible();
      expect(await box(dialog)).toEqual(size);
      await pinned();
      await shot('handles');
      await handle(page, handles[1]!).getByRole('button', { name: /^Delete/ }).click();
      await asks(page, `Delete @${handles[1]}?`);
      await shot('handles-delete');
      await question(page).getByRole('button', { name: 'Cancel' }).click();

      await page.setViewportSize({ width: 390, height: 844 });
      await pinned();
      await shot('handles-phone');
      await host(page).getByRole('tab', { name: 'Groups', exact: true }).click();
      await page.getByRole('button', { name: `Edit members of @${groups[0]}` }).click();
      await pinned();
      await shot('groups-phone');
    } finally {
      for (const slug of groups) await request(config(), as, 'mention_group_delete', { slug });
      for (const slug of handles) {
        await request(config(), as, 'handle_release', { handle: slug });
        await fetch(`http://${config().daemonAddr}/api/v1/handles/${slug}`, { method: 'DELETE', headers: { Authorization: `Bearer ${as}` } });
      }
    }
  });
}
