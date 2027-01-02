// "+ New channel" and "+ New DM" start where the list below them does, with even room above and below (#scope#3951).
// So does the "Chat" title, with the rows right below it (#sharkfin#5063).
//
// `ALIGN_SHOTS=<dir>` saves review screenshots, dark and light.
import { test, expect, type Locator, type Page } from '@playwright/test';
import { mkdirSync } from 'fs';
import { join } from 'path';
import { getConfig, openScopeHost } from './scope-host';
import { rest, setStarred, textX } from './sidebar-metrics';

const SHOTS = process.env.ALIGN_SHOTS;

test.use({ viewport: { width: 1280, height: 720 }, deviceScaleFactor: 2 });

const star = (starred: boolean) => setStarred(getConfig().daemonAddr, getConfig().adminToken, 'random', starred);
test.beforeEach(() => star(true));
test.afterEach(() => star(false));

const mounts: Record<string, (page: Page) => Promise<unknown>> = {
  standalone: async (page) => {
    await page.setExtraHTTPHeaders({ Authorization: `Bearer ${getConfig().adminToken}` });
    await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=lounge`);
  },
  // As on a daemon with many channels: the list scrolls to the open channel, and the button leaves the view.
  'standalone, scrolled list': async (page) => {
    await page.setViewportSize({ width: 1280, height: 420 });
    await mounts.standalone(page);
    const list = shown(page, '.sf-sidebar void-tabs-content');
    await expect(shown(list, '[data-channel="lounge"]')).toBeVisible();
    await list.evaluate((n) => (n.scrollTop = n.scrollHeight));
    expect(await list.evaluate((n) => n.scrollTop), 'the list is scrolled').toBeGreaterThan(0);
  },
  Scope: (page) => openScopeHost(page, { token: getConfig().adminToken }),
  // The list and button styles come from the host's Voidable there.
  'Scope v0.81.1': (page) => openScopeHost(page, { token: getConfig().adminToken, quietGhostVoidable: true }),
};

const shown = (scope: Page | Locator, selector: string) => scope.locator(selector).filter({ visible: true });
const box = async (el: Locator) => (await el.boundingBox())!;

async function shoot(page: Page, sidebar: Locator, file: string) {
  if (!SHOTS) return;
  mkdirSync(SHOTS, { recursive: true });
  for (const theme of ['dark', 'light'] as const) {
    await page.emulateMedia({ colorScheme: theme });
    await page.evaluate((t) => (document.documentElement.dataset.theme = t), theme);
    // Past the color transitions.
    await page.waitForTimeout(400);
    await sidebar.screenshot({ path: join(SHOTS, `${test.info().project.name}-${file}-${theme}.png`.replaceAll(' ', '-')) });
  }
}

/** The button fills the panel's width, so its highlight and click target do too. */
async function expectFullWidth(button: Locator) {
  const panel = await box(button.locator('xpath=ancestor::*[contains(@class, "sf-sidebar__panel")]'));
  const own = await box(button);
  expect(Math.abs(own.x - panel.x), 'button starts at the panel edge').toBeLessThanOrEqual(0.5);
  expect(Math.abs(own.width - panel.width), 'button is as wide as the panel').toBeLessThanOrEqual(0.5);
}

for (const [where, open] of Object.entries(mounts)) {
  test(`the sidebar's "+ New" buttons line up with their lists, ${where}`, async ({ page }) => {
    await open(page);
    const sidebar = shown(page, '.sf-sidebar');

    const newChannel = shown(sidebar, '.sf-sidebar__new-btn[aria-label="New channel"]');
    const starred = shown(sidebar, '[data-section="starred"]');
    await expect(newChannel).toBeVisible();
    await expect(starred).toBeVisible();
    const labelX = await textX(newChannel);
    const columns = {
      'Starred channels heading': await textX(starred.locator('h3')),
      'starred row #': (await box(starred.locator('.sf-channel__hash').first())).x,
      'Channels heading': await textX(shown(sidebar, '[data-section="channels"] h3')),
      'channel row #': (await box(shown(sidebar, '[data-channel="lounge"] .sf-channel__hash'))).x,
    };
    for (const [name, x] of Object.entries(columns)) {
      expect.soft(Math.abs(labelX - x), `+ New channel at ${labelX}, ${name} at ${x}`).toBeLessThanOrEqual(1);
    }
    await expectFullWidth(newChannel);

    // Read at once, with the list's own scrolling taken out: it scrolls under the tabs to show the open channel.
    const { above, below } = await newChannel.evaluate((n) => {
      const list = n.closest('void-tabs-content')!;
      const tabs = list.parentElement!.querySelector('void-tabs-list')!.getBoundingClientRect();
      const button = n.getBoundingClientRect();
      // The first section's: Mentions comes before Starred channels while a channel has mentions.
      const heading = list.querySelector('[data-section] h3')!.getBoundingClientRect();
      return { above: button.top + list.scrollTop - tabs.bottom, below: heading.top - button.bottom };
    });
    expect.soft(Math.abs(above - below), `room above (${above}px) and below (${below}px)`).toBeLessThanOrEqual(1);
    expect.soft(below, 'room above the heading').toBeGreaterThanOrEqual(6);

    await rest(page);
    await shoot(page, sidebar, `${where}-channels`);
    await newChannel.hover();
    await shoot(page, sidebar, `${where}-channels-hover`);

    await sidebar.getByRole('tab', { name: 'DMs' }).click();
    const newDm = shown(sidebar, '.sf-sidebar__new-btn[aria-label="New DM"]');
    await expect(newDm).toBeVisible();
    const dmX = await textX(newDm);
    const avatarX = (await box(shown(sidebar, '.sf-dm__avatar').first())).x;
    expect.soft(Math.abs(dmX - avatarX), `+ New DM at ${dmX}, avatars at ${avatarX}`).toBeLessThanOrEqual(1);
    await expectFullWidth(newDm);
    await rest(page);
    await shoot(page, sidebar, `${where}-dms`);
  });
}

for (const width of [180, 240, 480]) {
  test(`SidebarProfileAlignsWithSidebarContent, Scope at ${width}px`, async ({ page }) => {
    await mounts.Scope!(page);
    await page.addStyleTag({ content: `#app { grid-template-columns: ${width}px minmax(0, 1fr) !important; }` });
    const sidebar = shown(page, '#sidebar .sf-sidebar');
    const title = shown(sidebar, '.sf-profile__name');
    await expect(title).toHaveText('Alice');
    const icons = shown(sidebar, '.sf-sidebar__feed .sf-sidebar__feed-icon');
    await expect(icons).toHaveCount(3);

    const avatarX = (await box(shown(sidebar, '.sf-profile__avatar'))).x;
    for (const icon of await icons.all()) {
      const { x } = await box(icon);
      expect.soft(Math.abs(avatarX - x), `picture at ${avatarX}, row icon at ${x}`).toBeLessThanOrEqual(1);
    }

    // One line, whole, and clear of the buttons beside it, which stay inside the sidebar.
    const measure = () => title.evaluate((n) => {
      const text = document.createRange();
      text.selectNodeContents(n);
      const head = n.parentElement!;
      const buttons = [...head.querySelectorAll('void-button')].map((b) => b.getBoundingClientRect());
      return {
        lines: text.getClientRects().length,
        textRight: text.getBoundingClientRect().right,
        firstButton: Math.min(...buttons.map((b) => b.left)),
        lastButton: Math.max(...buttons.map((b) => b.right)),
        headRight: head.getBoundingClientRect().right,
        overflow: head.scrollWidth - head.clientWidth,
      };
    });
    const expectFit = async (font: string) => {
      const fit = await measure();
      expect.soft(fit.lines, `title is on one line, ${font}`).toBe(1);
      expect.soft(fit.textRight, `title ends before the buttons, ${font}`).toBeLessThanOrEqual(fit.firstButton);
      expect.soft(fit.lastButton, `buttons stay in the header, ${font}`).toBeLessThanOrEqual(fit.headRight);
      expect.soft(fit.overflow, `header overflow, ${font}`).toBeLessThanOrEqual(0);
    };
    await expectFit('own font');

    await rest(page);
    await shoot(page, sidebar, `title-Scope-${width}`);

    // A name too long for the sidebar is cut short; the picture and the button stay.
    await title.evaluate((n) => (n.textContent = 'Alexandra Konstantinopoulou-Montgomery of the Northern Islands and Beyond'));
    await expect(title).toHaveCSS('text-overflow', 'ellipsis');
    const head = await box(shown(sidebar, '.sf-profile'));
    for (const part of ['.sf-profile__avatar', '.sf-profile__menu void-button']) {
      const b = await box(shown(sidebar, part));
      expect.soft(b.width, part).toBeGreaterThanOrEqual(24);
      expect.soft(b.x + b.width, part).toBeLessThanOrEqual(head.x + head.width);
    }
    const name = await box(title);
    expect.soft(name.x + name.width).toBeLessThanOrEqual((await box(shown(sidebar, '.sf-profile__menu'))).x);
  });
}
