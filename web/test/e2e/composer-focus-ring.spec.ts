// The focused message box shows one border, around the whole box, and none around the text field inside it.
// In Scope every app's stylesheet stays in the page after it was opened once, so another app's global
// `:focus-visible` rule reaches the text field. Voidable's own `outline: none` is in a cascade layer, and any rule
// outside a layer wins over it.
//
// `COMPOSER_RING_SHOTS=<dir>` saves review screenshots, dark and light.
import { test, expect, type Page } from '@playwright/test';
import { getConfig, openScopeHost } from './scope-host';

const SHOTS = process.env.COMPOSER_RING_SHOTS;

/** What Nexus's app.css, which Scope loads when Nexus is opened, had when this was reported. */
const OTHER_APP_CSS = `:focus-visible {
  outline: 2px solid var(--void-color-border-focus);
  outline-offset: 2px;
  border-radius: var(--void-radius-sm);
}`;

const compose = (page: Page) => page.locator('void-compose-input');
const field = (page: Page) => compose(page).locator('textarea');

/** The lines drawn around the text field itself, and around the box it sits in. */
const lines = (page: Page) =>
  field(page).evaluate((ta) => {
    const drawn = (el: Element) => {
      const s = getComputedStyle(el);
      return {
        outline: s.outlineStyle !== 'none' && parseFloat(s.outlineWidth) > 0,
        border: s.borderTopStyle !== 'none' && parseFloat(s.borderTopWidth) > 0,
        shadow: s.boxShadow !== 'none',
      };
    };
    return { field: drawn(ta), box: drawn(ta.closest('void-compose-input')!) };
  });

const ONE_BORDER = {
  field: { outline: false, border: false, shadow: false },
  box: { outline: false, border: true, shadow: true },
};

const mounts: Record<string, (page: Page) => Promise<unknown>> = {
  'on its own page': async (page) => {
    await page.setExtraHTTPHeaders({ Authorization: `Bearer ${getConfig().aliceToken}` });
    await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=lounge`);
    await expect(compose(page)).toBeVisible();
  },
  'in Scope': (page) => openScopeHost(page),
  'in Scope after another app was open': async (page) => {
    await openScopeHost(page);
    await page.addStyleTag({ content: OTHER_APP_CSS });
  },
};

for (const [where, open] of Object.entries(mounts)) {
  test(`the focused message box has one border, ${where}`, async ({ page }) => {
    await open(page);
    // Every way the field gets focus: a click, the keyboard, and focus put back by code.
    await field(page).click();
    await expect(field(page)).toBeFocused();
    if (SHOTS) {
      // Taken before the checks, so a failing run has pictures too.
      for (const theme of ['dark', 'light']) {
        await page.evaluate((t) => document.documentElement.setAttribute('data-theme', t), theme);
        // Lets the colour transition end.
        await page.waitForTimeout(400);
        const name = `${test.info().project.name}-${where.replaceAll(' ', '-')}-${theme}`;
        await page.screenshot({ path: `${SHOTS}/${name}.png` });
        await page.locator('.sf-input').screenshot({ path: `${SHOTS}/${name}-box.png` });
      }
    }
    await expect.poll(() => lines(page), 'after a click').toEqual(ONE_BORDER);

    await page.keyboard.type('hi');
    await expect.poll(() => lines(page), 'while typing').toEqual(ONE_BORDER);

    await field(page).evaluate((ta) => ta.blur());
    await expect.poll(async () => (await lines(page)).box.shadow, 'no focus, no ring').toBe(false);
    await field(page).evaluate((ta) => ta.focus());
    await expect.poll(() => lines(page), 'after focus from code').toEqual(ONE_BORDER);
  });
}

test('the text field keeps its outline in forced colours, where the box border is not enough', async ({ page, browserName }) => {
  test.skip(browserName !== 'chromium', 'only Chromium can emulate forced colours');
  await page.emulateMedia({ forcedColors: 'active' });
  await openScopeHost(page);
  await field(page).click();
  await expect.poll(async () => (await lines(page)).field.outline).toBe(true);
});
