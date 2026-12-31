// Large Channels and DMs tabs that share the sidebar's width, and one look for what is selected in it: Voidable's gray
// fill and green leading bar, without a box around it (#workfort-design#676).
//
// `TABS_SHOTS=<dir>` saves review screenshots, dark and light.
import { test, expect, type Locator, type Page } from '@playwright/test';
import { mkdirSync } from 'fs';
import { join } from 'path';
import { getConfig, openScopeHost } from './scope-host';
import { rest } from './sidebar-metrics';

const SHOTS = process.env.TABS_SHOTS;
const shown = (scope: Page | Locator, selector: string) => scope.locator(selector).filter({ visible: true });

const openStandalone = async (page: Page) => {
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${getConfig().adminToken}` });
  await page.goto(`http://${getConfig().daemonAddr}/?channel=lounge`);
};

const places = [
  { where: 'desktop', viewport: { width: 1440, height: 900 }, phone: false, open: openStandalone },
  { where: 'phone', viewport: { width: 390, height: 844 }, phone: true, open: openStandalone },
  { where: 'Scope', viewport: { width: 1440, height: 900 }, phone: false, open: (page: Page) => openScopeHost(page, { token: getConfig().adminToken }) },
];

async function setTheme(page: Page, theme: 'dark' | 'light') {
  await page.emulateMedia({ colorScheme: theme });
  await page.evaluate((t) => (document.documentElement.dataset.theme = t), theme);
  // Past the color transitions.
  await page.waitForTimeout(400);
}

/** A gray fill, a 2px bar in the accent color at the start, and no border on any side. */
async function expectNavSelected(row: Locator, about: string) {
  await expect(row, about).toHaveAttribute('aria-current', 'page');
  const look = await row.evaluate((el) => {
    // What the theme's tokens come to here.
    const probe = document.createElement('i');
    probe.style.cssText =
      'position:absolute;background:var(--void-item-surface-selected);box-shadow:inset var(--void-item-border-width-selected) 0 0 var(--void-color-accent)';
    el.parentElement!.append(probe);
    const want = getComputedStyle(probe);
    const wanted = { fill: want.backgroundColor, bar: want.boxShadow };
    probe.remove();
    const own = getComputedStyle(el);
    const borders = [own.borderTopWidth, own.borderRightWidth, own.borderBottomWidth, own.borderLeftWidth];
    return { fill: own.backgroundColor, bar: own.boxShadow, borders, outline: own.outlineStyle, wanted };
  });
  expect.soft(look.fill, `${about}: fill`).toBe(look.wanted.fill);
  expect.soft(look.fill, `${about}: filled`).not.toBe('rgba(0, 0, 0, 0)');
  expect.soft(look.bar, `${about}: leading bar`).toBe(look.wanted.bar);
  expect.soft(look.bar, `${about}: leading bar`).toMatch(/ 2px 0px 0px 0px inset$/);
  expect.soft(look.borders, `${about}: no box`).toEqual(['0px', '0px', '0px', '0px']);
  expect.soft(look.outline, `${about}: no outline`).toBe('none');
}

for (const { where, viewport, phone, open } of places) {
  test(`SidebarLargeHalfWidthTabsAndNavSelectedStyle, ${where}`, async ({ page }) => {
    await page.setViewportSize(viewport);
    await open(page);
    const sidebar = shown(page, '.sf-sidebar');
    /** On a phone the sidebar is in a drawer, which closes when something is picked. */
    const reveal = async () => {
      if (phone) {
        await expect(sidebar).toHaveCount(0);
        await page.locator('.sf-standalone__menu-btn').click();
      }
      // Slid in all the way. A long list can make it taller than the screen.
      await expect.poll(async () => (await sidebar.boundingBox())?.x ?? -1).toBeGreaterThanOrEqual(0);
    };
    const inThemes = async (row: Locator, name: string) => {
      for (const theme of ['dark', 'light'] as const) {
        await setTheme(page, theme);
        await rest(page);
        await expectNavSelected(row, `${name}, ${theme}`);
        if (!SHOTS) continue;
        mkdirSync(SHOTS, { recursive: true });
        await page.screenshot({ path: join(SHOTS, `${where}-${name}-${theme}.png`) });
      }
    };
    await reveal();

    const tabs = shown(sidebar, '.sf-sidebar__tabs');
    await expect(tabs).toHaveAttribute('size', 'lg');
    const channelsTab = sidebar.getByRole('tab', { name: 'Channels' });
    const dmsTab = sidebar.getByRole('tab', { name: 'DMs' });
    // Voidable's large control: 44px, and less in Scope, whose theme is denser.
    const large = await tabs.evaluate((el) => {
      const probe = document.createElement('i');
      probe.style.cssText = 'position:absolute;height:var(--void-control-height-lg)';
      el.append(probe);
      const { height } = probe.getBoundingClientRect();
      probe.remove();
      return height;
    });
    if (where !== 'Scope') expect(large).toBe(44);
    const evenHalves = async () => {
      const boxes = await Promise.all([shown(tabs, 'void-tabs-list'), channelsTab, dmsTab].map((l) => l.boundingBox()));
      const [list, channels, dms] = boxes.map((b) => b!);
      for (const tab of [channels, dms]) {
        expect.soft(tab.height, 'tab height').toBeCloseTo(large, 0);
        expect.soft(Math.abs(tab.width - list.width / 2), `${tab.width}px of ${list.width}px`).toBeLessThanOrEqual(0.5);
      }
      expect.soft(Math.abs(channels.x - list.x), 'starts at the edge').toBeLessThanOrEqual(0.5);
      expect.soft(Math.abs(dms.x + dms.width - list.x - list.width), 'ends at the edge').toBeLessThanOrEqual(0.5);
    };
    await evenHalves();
    await inThemes(shown(sidebar, '.sf-channel-item[data-channel="lounge"]'), 'channel');

    // One tab stop; the arrow keys move and select.
    await expect(channelsTab).toHaveAttribute('tabindex', '0');
    await expect(dmsTab).toHaveAttribute('tabindex', '-1');
    await channelsTab.focus();
    await page.keyboard.press('ArrowRight');
    await expect(dmsTab).toBeFocused();
    await expect(dmsTab).toHaveAttribute('aria-selected', 'true');
    await evenHalves();

    const dm = shown(sidebar, '.sf-dm-item').first();
    await dm.click();
    await reveal();
    await inThemes(shown(sidebar, '.sf-dm-item[selected]'), 'dm');

    for (const [name, item] of [['stats', '.sf-sidebar__stats-item'], ['decisions', '.sf-sidebar__decisions-item']]) {
      await shown(sidebar, item).click();
      await reveal();
      await expect(sidebar.locator('[aria-current="page"]')).toHaveCount(1);
      await inThemes(shown(sidebar, item), name);
    }

    // The keyboard opens a page as a click does, without loading the app again.
    await page.evaluate(() => ((window as unknown as { kept: boolean }).kept = true));
    for (const [key, item] of [['Enter', '.sf-sidebar__stats-item'], ['Space', '.sf-sidebar__decisions-item']]) {
      await shown(sidebar, item).focus();
      await page.keyboard.press(key);
      await reveal();
      await expect(shown(sidebar, item)).toHaveAttribute('aria-current', 'page');
    }
    expect(await page.evaluate(() => (window as unknown as { kept?: boolean }).kept)).toBe(true);
  });
}
