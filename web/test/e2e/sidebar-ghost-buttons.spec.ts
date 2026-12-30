// Default ghost and outline buttons never draw the accent green: not at rest, not hovered or pressed, nor once the
// pointer has left after a click (#sharkfin#3322, #sharkfin#3384). Checked on the sidebar's chevron, "+ New channel"
// and "+ New DM", the message action bar and the channel header. Keyboard focus still shows a focus ring.
//
// `GHOST_SHOTS=<dir>` saves review screenshots, dark and light.
import { test, expect, type Locator, type Page } from '@playwright/test';
import { mkdirSync } from 'fs';
import { join } from 'path';
import { installColorHelpers } from './color';
import { getConfig, openScopeHost } from './scope-host';

const SHOTS = process.env.GHOST_SHOTS;

// Wide enough for the channel header to show its actions as buttons, not in one menu (NARROW_WIDTH in
// channel-header.tsx).
test.use({ viewport: { width: 1440, height: 720 }, deviceScaleFactor: 2 });

interface Mount {
  open: (page: Page) => Promise<unknown>;
  /** Whether hovered and pressed buttons are neutral there too: from Voidable 0.59.4 on. */
  neutralHover: boolean;
}
const mounts: Record<string, Mount> = {
  'on its own page': {
    open: async (page) => {
      await page.setExtraHTTPHeaders({ Authorization: `Bearer ${getConfig().adminToken}` });
      await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=lounge`);
    },
    neutralHover: true,
  },
  'in Scope': { open: (page) => openScopeHost(page, { token: getConfig().adminToken }), neutralHover: true },
  // The button styles come from the host's Voidable there, not from the one Sharkfin is built with: 0.58.1, which
  // still tints hovered and pressed buttons green.
  'in Scope v0.81.1': {
    open: (page) => openScopeHost(page, { token: getConfig().adminToken, quietGhostVoidable: true }),
    neutralHover: false,
  },
};

const sidebarOf = (page: Page) => page.locator('.sf-sidebar').filter({ visible: true });
const buttons: Record<string, { tab?: string; find: (sidebar: Locator) => Locator }> = {
  chevron: { find: (s) => s.locator('.sf-channel__chevron').first() },
  'New channel': { find: (s) => s.locator('.sf-sidebar__new-btn[aria-label="New channel"]') },
  'New DM': { tab: 'dms', find: (s) => s.locator('.sf-sidebar__new-btn[aria-label="New DM"]') },
};

interface Drawn {
  hovered: boolean;
  focusVisible: boolean;
  /** What is drawn in green, with its computed color. */
  green: string[];
  /** The computed color of the focus ring, or null without one. */
  ring: string | null;
}

/** The background, border, outline and shadow the button and its parts draw. */
const drawn = (button: Locator): Promise<Drawn> =>
  button.evaluate((host) => {
    const { rgba } = window.__color;
    const isGreen = (css: string) => {
      const [r, g, b, a] = rgba(css);
      return a > 0.01 && g - r > 12 && g - b > 4;
    };
    const green: string[] = [];
    let ring: string | null = null;
    const parts = [host, ...host.querySelectorAll('*'), ...(host.shadowRoot?.querySelectorAll('*') ?? [])];
    for (const el of parts) {
      for (const pseudo of [null, '::before', '::after']) {
        const s = getComputedStyle(el, pseudo);
        if (pseudo && (s.content === 'none' || s.content === 'normal')) continue;
        const name = `${el.localName}${pseudo ?? ''}`;
        if (isGreen(s.backgroundColor)) green.push(`${name} background ${s.backgroundColor}`);
        if (s.borderTopStyle !== 'none' && parseFloat(s.borderTopWidth) > 0 && isGreen(s.borderTopColor)) green.push(`${name} border ${s.borderTopColor}`);
        if (s.outlineStyle !== 'none' && parseFloat(s.outlineWidth) > 0) {
          ring = s.outlineColor;
          if (isGreen(s.outlineColor)) green.push(`${name} outline ${s.outlineColor}`);
        }
        const shadow = s.boxShadow.match(/^(\w+\([^)]*\))/)?.[1];
        if (shadow && isGreen(shadow)) green.push(`${name} shadow ${s.boxShadow}`);
      }
    }
    return { hovered: host.matches(':hover'), focusVisible: host.matches(':focus-visible'), green, ring };
  });

/** What the button draws once the color transitions are over, with a review screenshot of `area` if asked for. */
async function lookAt(button: Locator, area: Locator | Page, labels: string[]): Promise<Drawn> {
  await button.page().waitForTimeout(400);
  const result = await drawn(button);
  if (SHOTS) {
    mkdirSync(SHOTS, { recursive: true });
    const file = [test.info().project.name, ...labels].join('-').replaceAll(' ', '-');
    await area.screenshot({ path: join(SHOTS, `${file}.png`) });
    console.log(file, JSON.stringify(result));
  }
  return result;
}

/** Hovers the button, again if a redraw under the pointer lost it: WebKit updates :hover only when the pointer moves. */
async function hoverOver(button: Locator): Promise<void> {
  let tries = 0;
  await expect(async () => {
    // A few pixels to the side each time, so that the pointer moves without leaving the button.
    await button.hover(tries++ % 2 ? { position: { x: 6, y: 6 } } : {});
    expect(await button.evaluate((el) => el.matches(':hover'))).toBe(true);
  }).toPass({ timeout: 5000 });
}

/** Presses the button without clicking it: the pointer is released elsewhere. */
async function pressed<T>(page: Page, button: Locator, look: () => Promise<T>): Promise<T> {
  await hoverOver(button);
  await page.mouse.down();
  try {
    return await look();
  } finally {
    await page.mouse.move(900, 600);
    await page.mouse.up();
  }
}

for (const [where, { open, neutralHover }] of Object.entries(mounts)) {
  for (const theme of ['dark', 'light'] as const) {
    test(`the sidebar's ghost buttons draw no green, ${where} (${theme})`, async ({ page }) => {
      await page.emulateMedia({ colorScheme: theme });
      await open(page);
      await page.evaluate((t) => document.documentElement.setAttribute('data-theme', t), theme);
      await installColorHelpers(page);
      const sidebar = sidebarOf(page);

      for (const [name, { tab, find }] of Object.entries(buttons)) {
        if (tab) await sidebar.locator(`void-tabs-trigger[value="${tab}"]`).click();
        const button = find(sidebar);
        await expect(button).toBeVisible();

        const look = (state: string) => lookAt(button, sidebar, [where, name, state, theme]);

        await page.mouse.move(900, 600);
        expect.soft((await look('rest')).green, `${name} at rest`).toEqual([]);

        if (neutralHover) {
          await hoverOver(button);
          const hover = await look('hover');
          expect.soft(hover.hovered, `${name} is hovered`).toBe(true);
          expect.soft(hover.green, `${name} hovered`).toEqual([]);
          expect.soft((await pressed(page, button, () => look('pressed'))).green, `${name} pressed`).toEqual([]);
        }

        await button.click();
        if (name !== 'chevron') {
          // Closed with the mouse: after a key press the focus that returns to the button shows its ring.
          const cancel = page.locator('void-dialog[open]').getByRole('button', { name: 'Cancel' });
          await cancel.click();
          await expect(cancel).toBeHidden();
        }
        await page.mouse.move(900, 600);
        expect.soft((await look('clicked')).green, `${name} after a click, with the pointer moved away`).toEqual([]);

        await page.evaluate(() => (document.activeElement as HTMLElement | null)?.blur());
        await page.keyboard.press('Tab');
        await button.focus();
        expect.soft((await look('keyboard')).ring, `${name} shows a ring on keyboard focus`).not.toBeNull();
      }
    });
  }
}

const lastMessage = (page: Page) => page.locator('.sf-msg').filter({ visible: true }).last();
const inBar = (selector: string) => (page: Page) => lastMessage(page).locator(`.sf-msg__actions ${selector}`).first();
const inHeader = (label: RegExp) => (page: Page) =>
  page.locator('.sf-main__header void-button[variant="outline"]').filter({ visible: true, hasText: label });
const chatButtons: Record<string, (page: Page) => Locator> = {
  'emoji react': inBar('.sf-msg__react-popover void-button'),
  Copy: inBar('void-button[aria-label="Copy message text"]'),
  Reply: inBar('void-button[aria-label="Reply options"]'),
  Rename: inHeader(/^\s*Rename\s*$/),
  'Make private': inHeader(/^\s*Make private\s*$/),
  'Make default': inHeader(/^\s*Make default\s*$/),
  Archive: inHeader(/^\s*Archive\s*$/),
};

for (const [where, { open }] of Object.entries(mounts).filter(([, m]) => m.neutralHover)) {
  for (const theme of ['dark', 'light'] as const) {
    test(`the message and header buttons draw no green, ${where} (${theme})`, async ({ page }) => {
      await page.emulateMedia({ colorScheme: theme });
      await open(page);
      await page.evaluate((t) => document.documentElement.setAttribute('data-theme', t), theme);
      await installColorHelpers(page);

      for (const [name, find] of Object.entries(chatButtons)) {
        // The action bar shows for the hovered message only.
        if (name in { 'emoji react': 1, Copy: 1, Reply: 1 }) await lastMessage(page).hover();
        const button = find(page);
        await expect(button).toBeVisible();

        const look = (state: string) => lookAt(button, page, [where, name, state, theme]);

        await hoverOver(button);
        const hover = await look('hover');
        expect.soft(hover.hovered, `${name} is hovered`).toBe(true);
        expect.soft(hover.green, `${name} hovered`).toEqual([]);
        expect.soft((await pressed(page, button, () => look('pressed'))).green, `${name} pressed`).toEqual([]);

        await page.evaluate(() => (document.activeElement as HTMLElement | null)?.blur());
        await page.keyboard.press('Tab');
        await button.focus();
        expect.soft((await look('keyboard')).ring, `${name} shows a ring on keyboard focus`).not.toBeNull();
        await page.evaluate(() => (document.activeElement as HTMLElement | null)?.blur());
      }
    });
  }
}

// The fill these tests guard against, as the Voidable 0.55.0 in Scope v0.81.0 drew it: proof that `drawn` sees it.
for (const theme of ['dark', 'light'] as const) {
  test(`the green fill of Voidable 0.55.0's ghost buttons is detected (${theme})`, async ({ page }) => {
    await page.emulateMedia({ colorScheme: theme });
    await openScopeHost(page, { token: getConfig().adminToken, filledGhostVoidable: true });
    await page.evaluate((t) => document.documentElement.setAttribute('data-theme', t), theme);
    await installColorHelpers(page);
    const chevron = buttons.chevron!.find(sidebarOf(page));
    await expect(chevron).toBeVisible();
    await expect.poll(async () => (await drawn(chevron)).green).not.toEqual([]);
  });
}
