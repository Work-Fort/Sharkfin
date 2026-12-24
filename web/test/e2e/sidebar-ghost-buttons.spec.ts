// The sidebar's ghost buttons (the expand/collapse chevrons, "+ New channel" and "+ New DM") are as quiet as the
// rest of the sidebar: no accent green at rest, nor once the pointer has left after a click (#sharkfin#3322).
// Keyboard focus still shows a focus ring.
//
// `GHOST_SHOTS=<dir>` saves review screenshots, dark and light.
import { test, expect, type Locator, type Page } from '@playwright/test';
import { mkdirSync } from 'fs';
import { join } from 'path';
import { installColorHelpers } from './color';
import { getConfig, openScopeHost } from './scope-host';

const SHOTS = process.env.GHOST_SHOTS;

test.use({ viewport: { width: 1280, height: 720 }, deviceScaleFactor: 2 });

const mounts: Record<string, (page: Page) => Promise<unknown>> = {
  'on its own page': async (page) => {
    await page.setExtraHTTPHeaders({ Authorization: `Bearer ${getConfig().adminToken}` });
    await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=lounge`);
  },
  'in Scope': (page) => openScopeHost(page, { token: getConfig().adminToken }),
  // The button styles come from the host's Voidable there, not from the one Sharkfin is built with.
  'in Scope v0.81.1': (page) => openScopeHost(page, { token: getConfig().adminToken, quietGhostVoidable: true }),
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

for (const [where, open] of Object.entries(mounts)) {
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

        const look = async (state: string): Promise<Drawn> => {
          // Past the color transitions.
          await page.waitForTimeout(400);
          const result = await drawn(button);
          if (SHOTS) {
            mkdirSync(SHOTS, { recursive: true });
            const file = [test.info().project.name, where, name, state, theme].join('-').replaceAll(' ', '-');
            await sidebar.screenshot({ path: join(SHOTS, `${file}.png`) });
            console.log(file, JSON.stringify(result));
          }
          return result;
        };

        await page.mouse.move(900, 600);
        expect.soft((await look('rest')).green, `${name} at rest`).toEqual([]);

        if (SHOTS) {
          await button.hover();
          await look('hover');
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
