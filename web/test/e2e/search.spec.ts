// Message search: opened from the sidebar, filters, older pages, and the jump to a message, also in an archived
// channel. With SEARCH_SHOTS_DIR set, also screenshots, dark and light, desktop and phone.
import { test, expect, type Page } from '@playwright/test';
import { mkdirSync } from 'fs';
import { request } from './files';
import { getConfig, openScopeHost } from './scope-host';

const SHOTS = process.env.SEARCH_SHOTS_DIR;
const VIEWPORTS = { desktop: { width: 1280, height: 860 }, phone: { width: 390, height: 780 } };
const me = () => getConfig().superAdminToken;
const other = () => getConfig().aliceToken;

async function shots(page: Page, name: string): Promise<void> {
  if (!SHOTS) return;
  mkdirSync(SHOTS, { recursive: true });
  const before = page.viewportSize()!;
  for (const [vp, size] of Object.entries(VIEWPORTS)) {
    await page.setViewportSize(size);
    for (const theme of ['dark', 'light']) {
      await page.evaluate((t) => {
        document.documentElement.dataset.theme = t;
      }, theme);
      await page.waitForTimeout(300);
      await page.screenshot({ path: `${SHOTS}/${test.info().project.name}-${name}-${vp}-${theme}.png` });
    }
  }
  await page.setViewportSize(before);
}

for (const host of ['standalone', 'scope'] as const) {
  test(`finds messages and jumps to one (${host})`, async ({ page }) => {
    const id = `${host}${Date.now().toString(36)}`;
    const channel = `find-${id}`;
    const old = `old-${id}`;
    for (const name of [channel, old]) {
      await request('channel_create', { name, public: true }, me());
      await request('channel_join', { channel: name }, other());
    }
    await request('send_message', { channel: old, body: `Archived needle${id}` }, other());
    await request('channel_archive', { channel: old }, me());
    for (let i = 1; i <= 27; i++) await request('send_message', { channel, body: `Release ${i} **needle${id}** <b>text</b>` }, i === 1 ? me() : other());

    if (host === 'scope') {
      await openScopeHost(page, { token: me(), channel });
    } else {
      await page.setExtraHTTPHeaders({ Authorization: `Bearer ${me()}` });
      await page.goto(`http://${getConfig().daemonAddr}/?channel=${channel}`);
    }
    const entry = page.locator('.sf-sidebar__search-item:visible');
    const dialog = page.locator('void-dialog.sf-search');
    const hits = dialog.locator('.sf-search__hit');
    const words = dialog.getByRole('searchbox', { name: 'Search messages' });
    await entry.click();
    await expect(words).toBeFocused();
    await shots(page, `${host}-1-empty`);

    await words.fill(`NEEDLE${id} release`);
    await words.press('Enter');
    await expect(hits).toHaveCount(25);
    await expect(hits.first()).toContainText(`#${channel}`);
    await expect(hits.first().locator('.sf-search__snippet')).toHaveText(`Release 27 **needle${id}** <b>text</b>`);
    await shots(page, `${host}-2-results`);
    await dialog.getByRole('button', { name: 'Load older' }).click();
    await expect(hits).toHaveCount(27);
    await expect(dialog.getByRole('button', { name: 'Load older' })).toHaveCount(0);

    // The filters.
    await dialog.getByRole('textbox', { name: 'From' }).fill('overseer');
    await dialog.getByRole('button', { name: 'Search', exact: true }).click();
    await expect(hits).toHaveCount(1);
    const combobox = dialog.getByRole('combobox', { name: 'Channel' });
    await combobox.fill('general');
    await combobox.press('ArrowDown');
    await combobox.press('Enter');
    await dialog.getByRole('button', { name: 'Search', exact: true }).click();
    await expect(dialog).toContainText('No matching messages.');
    await shots(page, `${host}-3-none`);
    await combobox.fill('All channels');
    await combobox.press('ArrowDown');
    await combobox.press('Enter');
    await dialog.getByRole('button', { name: 'Search', exact: true }).click();
    await expect(hits).toHaveCount(1);

    await hits.first().getByRole('button', { name: 'View in channel' }).click();
    await expect(dialog).not.toHaveAttribute('open', '');
    await expect(page.locator('.sf-msg', { hasText: 'Release 1 ' }).first()).toBeInViewport();

    // A message in an archived channel, which the sidebar doesn't list.
    await entry.click();
    await words.fill(`archived needle${id}`);
    await dialog.getByRole('textbox', { name: 'From' }).fill('');
    await words.press('Enter');
    await expect(hits).toHaveCount(1);
    await expect(hits.first()).toContainText(`#${old}`);
    await hits.first().getByRole('button', { name: 'View in channel' }).click();
    await expect(page.locator('.sf-msg', { hasText: `Archived needle${id}` }).first()).toBeInViewport();
  });
}

for (const host of ['standalone', 'scope'] as const) {
  test(`SidebarFilterChannelsLabelAndSearchRow (${host})`, async ({ page }) => {
    const id = `${host}${Date.now().toString(36)}`;
    const channel = `kept-${id}`;
    const hidden = `other-${id}`;
    for (const name of [channel, hidden]) await request('channel_create', { name, public: true }, me());

    if (host === 'scope') {
      await openScopeHost(page, { token: me(), channel });
    } else {
      await page.setExtraHTTPHeaders({ Authorization: `Bearer ${me()}` });
      await page.goto(`http://${getConfig().daemonAddr}/?channel=${channel}`);
    }
    const sidebar = page.locator('.sf-sidebar:visible');
    const filter = sidebar.getByRole('searchbox', { name: 'Filter channels' });
    const rows = sidebar.locator('.sf-sidebar__feed .sf-sidebar__feed-label');
    const entry = sidebar.locator('.sf-sidebar__feed .sf-sidebar__search-item');
    const inList = (name: string) => sidebar.locator('.sf-sidebar__tabs void-list-item', { hasText: name });
    await expect(filter).toHaveAttribute('placeholder', 'Filter channels');
    await expect(rows).toHaveText(['Decisions', 'Search messages', 'Latest feed']);
    await expect(inList(hidden)).toBeVisible();

    for (const width of [260, 180]) {
      if (host === 'scope') {
        await page.addStyleTag({ content: `#app { grid-template-columns: ${width}px minmax(0, 1fr) !important; }` });
      } else {
        await page.getByRole('separator', { name: 'Resize sidebar' }).focus();
        await page.keyboard.press('Home'); // 180px, and 10px more with each arrow
        for (let w = 180; w < width; w += 10) await page.keyboard.press('ArrowRight');
      }
      const box = async (selector: string) => (await sidebar.locator(selector).first().boundingBox())!;
      await expect.poll(async () => Math.abs((await sidebar.boundingBox())!.width - width)).toBeLessThanOrEqual(2);
      const [head, input, feed, tabs] = await Promise.all(
        ['.sf-sidebar__head', 'void-input', '.sf-sidebar__feed', '.sf-sidebar__tabs > void-tabs-list'].map(box),
      );
      // The box is on a line of its own, close to the buttons above it and the list below it, and as wide as the tabs.
      expect(feed!.y - (input!.y + input!.height), `room below the filter box at ${width}px`).toBeLessThanOrEqual(12);
      const above = input!.y - (head!.y + head!.height);
      expect(above, `filter box below the buttons at ${width}px`).toBeGreaterThanOrEqual(0);
      expect(above, `room above the filter box at ${width}px`).toBeLessThanOrEqual(8);
      expect(Math.abs(input!.x - tabs!.x), `left edge at ${width}px`).toBeLessThanOrEqual(1);
      expect(Math.abs(input!.x + input!.width - tabs!.x - tabs!.width), `right edge at ${width}px`).toBeLessThanOrEqual(1);
      const cut = await sidebar.locator('void-input input').first().evaluate((el: HTMLInputElement) => {
        const style = getComputedStyle(el);
        const ctx = document.createElement('canvas').getContext('2d')!;
        ctx.font = style.font;
        const room = el.clientWidth - parseFloat(style.paddingLeft) - parseFloat(style.paddingRight);
        return ctx.measureText(el.placeholder).width - room;
      });
      expect(cut, `placeholder cut off at ${width}px`).toBeLessThanOrEqual(0);
      if (SHOTS) {
        mkdirSync(SHOTS, { recursive: true });
        await page.mouse.move(900, 500);
        await page.evaluate(() => (document.activeElement as HTMLElement | null)?.blur()); // the resize handle
        for (const theme of ['dark', 'light']) {
          await page.evaluate((t) => (document.documentElement.dataset.theme = t), theme);
          await page.waitForTimeout(300);
          await sidebar.screenshot({ path: `${SHOTS}/${test.info().project.name}-sidebar-${host}-${width}-${theme}.png` });
        }
      }
    }

    // It filters the channels, and leaves the rows above them alone.
    await filter.fill(channel);
    await expect(inList(hidden)).toBeHidden();
    await expect(inList(channel)).toBeVisible();
    await expect(rows).toHaveText(['Decisions', 'Search messages', 'Latest feed']);

    await entry.click();
    const dialog = page.locator('void-dialog.sf-search');
    await expect(dialog.getByRole('searchbox', { name: 'Search messages' })).toBeFocused();
    await page.keyboard.press('Escape');
    await expect(dialog).not.toHaveAttribute('open', '');
    await expect(filter).toHaveValue(channel);
  });
}
