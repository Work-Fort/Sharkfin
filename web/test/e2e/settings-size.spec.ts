// The settings dialog keeps its size and place whatever its tab holds: a long tab scrolls between the tab row and
// the buttons, and a channel stays in its row when its level is changed under a filter.
import { test, expect, type Locator, type Page } from '@playwright/test';
import { archiveChannel, request } from './image-viewer';
import { getConfig } from './scope-host';
import { openSettings as openSettingsDialog } from './profile-menu';

const SHOTS = process.env.SETTINGS_SHOTS_DIR;
const token = () => getConfig().notifTokens[test.info().project.name]!;

// Playwright hides Chromium's scrollbars; the screenshots are to show the panel's.
if (SHOTS) test.use({ launchOptions: async ({ launchOptions }, use) => use({ ...launchOptions, ignoreDefaultArgs: ['--hide-scrollbars'] }) });

const host = (page: Page) => page.locator('void-dialog[aria-label="Settings"]');
const panel = (page: Page) => host(page).locator('void-tabs-content[active]');
const rows = (page: Page) => page.locator('.sf-channel-notify__row');
const row = (page: Page, channel: string) => page.locator(`.sf-channel-notify__row[data-channel="${channel}"]`);
const levelFilter = (page: Page) => page.getByRole('combobox', { name: 'Current level' });

async function box(target: Locator) {
  const b = (await target.boundingBox())!;
  return { x: b.x, y: b.y, width: b.width, height: b.height };
}

async function openSettings(page: Page, as: string): Promise<Locator> {
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${as}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/`);
  if (page.viewportSize()!.width < 600) await page.getByRole('button', { name: 'Toggle conversations' }).click();
  await openSettingsDialog(page);
  const dialog = page.getByRole('dialog', { name: 'Settings', exact: true });
  await expect(dialog).toBeVisible();
  await settled(dialog);
  return dialog;
}

/** Waits for the opening animation, which scales the dialog. */
const settled = (dialog: Locator) =>
  dialog.evaluate((el) => Promise.all(el.getAnimations().map((a) => a.finished.catch(() => {}))).then(() => {}));

async function openTab(page: Page, name: string) {
  const tab = host(page).getByRole('tab', { name, exact: true });
  await tab.click();
  await expect(tab).toHaveAttribute('aria-selected', 'true');
}

/** Runs fn with `count` public channels the user joined, all at "Mentions", where new memberships start. */
async function withChannels(count: number, fn: (names: string[], prefix: string) => Promise<void>) {
  const config = getConfig();
  const prefix = `ssize${Date.now().toString(36)}`;
  const names = Array.from({ length: count }, (_, i) => `${prefix}-${String(i).padStart(2, '0')}`);
  const made: string[] = [];
  try {
    for (const name of names) {
      await request(config, config.adminToken, 'channel_create', { name, public: true });
      made.push(name);
      await request(config, token(), 'channel_join', { channel: name });
    }
    await fn(names, prefix);
  } finally {
    for (const name of made) await archiveChannel(config, name);
  }
}

/** The tab panel is what scrolls, and the tabs and buttons stay in view, at the top and bottom, when it does. */
async function expectPinnedAndScrolling(page: Page, dialog: Locator) {
  const tabs = host(page).locator('void-tabs-list');
  const actions = host(page).locator('void-dialog-actions');
  const before = [await box(tabs), await box(actions)];
  const outer = await box(dialog);
  const metrics = await panel(page).evaluate((el) => ({
    overflow: getComputedStyle(el).overflowY,
    overflows: el.scrollHeight > el.clientHeight,
    sideways: el.scrollWidth > el.clientWidth,
  }));
  expect(metrics).toEqual({ overflow: 'auto', overflows: true, sideways: false });
  await panel(page).evaluate((el) => el.scrollTo(0, el.scrollHeight));
  expect(await panel(page).evaluate((el) => el.scrollTop)).toBeGreaterThan(0);
  expect([await box(tabs), await box(actions)]).toEqual(before);
  await expect(tabs).toBeInViewport({ ratio: 0.99 });
  await expect(actions).toBeInViewport({ ratio: 0.99 });
  expect(before[0]!.y).toBeGreaterThanOrEqual(outer.y);
  expect(before[1]!.y + before[1]!.height).toBeLessThanOrEqual(outer.y + outer.height);
  // Only the panel scrolls: the dialog and its body have nothing more to show.
  for (const el of [dialog, host(page).locator('void-dialog-body')]) {
    expect(await el.evaluate((e) => e.scrollHeight - e.clientHeight)).toBeLessThanOrEqual(1);
  }
  await panel(page).evaluate((el) => el.scrollTo(0, 0));
}

for (const [device, viewport] of [
  ['desktop', { width: 1280, height: 800 }],
  ['phone', { width: 390, height: 844 }],
] as const) {
  test(`keeps its size and place on every tab and filter (${device})`, async ({ page }) => {
    await page.setViewportSize(viewport);
    await withChannels(14, async ([first], prefix) => {
      const dialog = await openSettings(page, token());
      const size = await box(dialog);
      expect(size.y).toBeGreaterThan(0);
      expect(size.y + size.height).toBeLessThan(viewport.height);

      await openTab(page, 'Notifications');
      expect(await box(dialog)).toEqual(size);
      await expect(row(page, first!)).toBeVisible();
      expect(await box(dialog)).toEqual(size);
      await expectPinnedAndScrolling(page, dialog);

      const search = page.locator('void-input[name="channel_notify_filter"] input');
      for (const [term, count] of [[prefix, 14], [first!, 1], ['nothing-like-it', 0]] as const) {
        await search.fill(term);
        await expect(rows(page)).toHaveCount(count);
        expect(await box(dialog), term).toEqual(size);
      }
      await openTab(page, 'Preferences');
      expect(await box(dialog)).toEqual(size);
    });
  });
}

test('keeps its size and place on the tabs for administrators', async ({ page }) => {
  const dialog = await openSettings(page, getConfig().adminToken);
  const size = await box(dialog);
  await expect(host(page).getByRole('tab', { name: 'Roles', exact: true })).toBeVisible();
  const names = (await host(page).getByRole('tab').allTextContents()).map((name) => name.trim());
  expect(names).toEqual(expect.arrayContaining(['Preferences', 'Notifications', 'Server', 'Archived', 'Users', 'Policy']));
  for (const name of [...names.slice(1), names[0]!]) {
    await openTab(page, name);
    expect(await box(dialog), name).toEqual(size);
    // Also once the tab has loaded.
    await expect(panel(page).locator('void-skeleton')).toHaveCount(0);
    expect(await box(dialog), `${name}, loaded`).toEqual(size);
  }
});

test('a channel changed under a level filter stays in its row, and the others do not move', async ({ page }) => {
  await withChannels(6, async (names, prefix) => {
    const dialog = await openSettings(page, token());
    await openTab(page, 'Notifications');
    await page.locator('void-input[name="channel_notify_filter"] input').fill(prefix);
    await levelFilter(page).selectOption({ label: 'Mentions' });
    await expect(rows(page)).toHaveCount(6);
    // Scroll first, so that the clicks below don't.
    await row(page, names[3]!).scrollIntoViewIfNeeded();
    const size = await box(dialog);
    const places = async () => {
      const ys: number[] = [];
      for (const name of names) ys.push((await box(row(page, name))).y);
      return ys;
    };
    const before = await places();
    for (const name of names.slice(0, 3)) {
      const choice = row(page, name).getByRole('radio', { name: 'All' });
      await choice.click();
      await expect(choice).toBeChecked();
      await expect(rows(page)).toHaveCount(6);
      expect(await places()).toEqual(before);
      expect(await box(dialog)).toEqual(size);
    }
    // Another filter lists what matches it now.
    await levelFilter(page).selectOption({ label: 'All messages' });
    await expect(rows(page)).toHaveCount(3);
    await levelFilter(page).selectOption({ label: 'Mentions' });
    await expect(rows(page)).toHaveCount(3);
    await expect(row(page, names[0]!)).toHaveCount(0);
  });
});

test('a message about a change does not move the rows', async ({ page }) => {
  await withChannels(6, async (names, prefix) => {
    await openSettings(page, token());
    await openTab(page, 'Notifications');
    await page.locator('void-input[name="channel_notify_filter"] input').fill(prefix);
    await expect(rows(page)).toHaveCount(6);
    // Scroll first, so that the message does not cover the row and the clicks below don't scroll.
    await row(page, names[0]!).evaluate((el) => el.scrollIntoView({ block: 'center' }));
    const y = async () => (await box(row(page, names[0]!))).y;
    const before = await y();
    await page.getByRole('combobox', { name: 'Level for all listed channels' }).selectOption({ label: 'Muted' });
    await page.getByRole('button', { name: 'Change 6', exact: true }).click();
    const message = page.getByText('Set 6 channels to Muted.');
    await expect(message).toBeInViewport({ ratio: 0.99 });
    expect(await y()).toBe(before);
    await row(page, names[0]!).getByRole('radio', { name: 'All' }).click();
    await expect(message).toHaveCount(0);
    expect(await y()).toBe(before);
  });
});

for (const theme of ['dark', 'light'] as const) {
  test(`screenshots in the ${theme} theme`, async ({ page }) => {
    test.skip(!SHOTS, 'only with SETTINGS_SHOTS_DIR');
    await withChannels(14, async () => {
      for (const [device, viewport] of [
        ['desktop', { width: 1280, height: 800 }],
        ['phone', { width: 390, height: 844 }],
      ] as const) {
        await page.setViewportSize(viewport);
        await openSettings(page, token());
        await page.evaluate((t) => {
          document.documentElement.dataset.theme = t;
          document.documentElement.dataset.voidTheme = 'aurora';
        }, theme);
        for (const tab of ['Preferences', 'Notifications']) {
          await openTab(page, tab);
          await page.mouse.move(0, 0);
          await page.waitForTimeout(300);
          await page.screenshot({ path: `${SHOTS}/${device}-${tab.toLowerCase()}-${theme}.png` });
        }
      }
    });
  });
}
