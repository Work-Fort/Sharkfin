// Rendered WCAG contrast and axe-core checks in both themes.
import { test, expect, type Page } from '@playwright/test';
import axe from 'axe-core';
import { readFileSync } from 'fs';
import { tmpdir } from 'os';
import { join } from 'path';
import { installColorHelpers } from './color';

interface Config {
  daemonAddr: string;
  adminToken: string;
}

function getConfig(): Config {
  const path = process.env.SHARKFIN_E2E_CONFIG || join(tmpdir(), 'sharkfin-e2e-config.json');
  return JSON.parse(readFileSync(path, 'utf-8'));
}

async function openChat(page: Page, theme: 'dark' | 'light') {
  const { daemonAddr, adminToken } = getConfig();
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${adminToken}` });
  await page.goto(`http://${daemonAddr}/ui/?channel=lounge`);
  await page.evaluate((t) => {
    document.documentElement.dataset.theme = t;
    document.documentElement.dataset.voidTheme = 'aurora';
  }, theme);
  await expect(page.locator('.sf-sidebar void-list-item[selected]').first()).toBeVisible();
  await expect(page.getByText('reading', { exact: false }).first()).toBeVisible();
  await settle(page);
  await installColorHelpers(page);
}

/** Waits out color transitions so computed colors are final. */
async function settle(page: Page) {
  await page.mouse.move(0, 0);
  // Some animations never finish (spinners, paused ones), so cap the wait.
  await page.evaluate(() => Promise.race([
    Promise.allSettled(document.getAnimations().map((a) => a.finished)),
    new Promise((resolve) => setTimeout(resolve, 500)),
  ]));
}

/** WCAG 1.4.3: every visible text node under rootSelector. */
async function textContrastFailures(page: Page, rootSelector = 'body') {
  return page.evaluate((selector) => {
    const { rgba, over, parentOf, bgOf, ratio, hex } = window.__color;
    const failures: string[] = [];
    let checked = 0;

    const check = (el: Element, text: string) => {
      const style = getComputedStyle(el);
      if (!el.checkVisibility({ visibilityProperty: true, opacityProperty: true })) return;
      const range = document.createRange();
      range.selectNodeContents(el);
      const rect = range.getBoundingClientRect();
      if (rect.width <= 1 || rect.height <= 1) return;
      let opacity = 1;
      for (let node: Element | null = el; node; node = parentOf(node)) {
        if (node.matches('[disabled], [aria-disabled="true"]')) return;
        opacity *= Number(getComputedStyle(node).opacity);
      }
      const ink = rgba(style.color);
      ink[3] *= opacity;
      const bg = bgOf(el);
      const size = parseFloat(style.fontSize);
      const large = size >= 24 || (size >= 18.66 && Number(style.fontWeight) >= 700);
      const need = large ? 3 : 4.5;
      const got = ratio(over(ink, bg), bg);
      checked++;
      if (got < need) {
        const cls = el.getAttribute('class') ?? '';
        failures.push(`${el.tagName.toLowerCase()}.${cls} "${text.slice(0, 30)}" ${got.toFixed(2)} < ${need} (${hex(over(ink, bg))} on ${hex(bg)})`);
      }
    };

    const walk = (root: Element | ShadowRoot) => {
      for (const child of root.childNodes) {
        if (child.nodeType === Node.TEXT_NODE) {
          const text = child.textContent?.trim();
          const el = child.parentElement ?? (root instanceof ShadowRoot ? root.host : null);
          if (text && el) check(el, text);
        } else if (child instanceof Element && !['STYLE', 'SCRIPT'].includes(child.tagName)) {
          if (child.shadowRoot) walk(child.shadowRoot);
          walk(child);
        }
      }
    };
    walk(document.querySelector(selector)!);
    return { checked, failures: [...new Set(failures)] };
  }, rootSelector);
}

/** WCAG 1.4.11: the active row's border, or else its leading bar, against the surface around it. */
async function indicator(page: Page, rowSelector: string) {
  return page.locator(rowSelector).first().evaluate((el) => {
    const { rgba, over, parentOf, bgOf, ratio, hex } = window.__color;
    const style = getComputedStyle(el);
    const surface = bgOf(parentOf(el));
    // Computed as "<color> <x> <y> <blur> <spread> inset".
    const bar = style.boxShadow.match(/^(.+?\)|\S+) (\d[\d.]*)px 0px 0px 0px inset$/);
    const border = parseFloat(style.borderTopWidth);
    const width = Math.max(border, bar ? parseFloat(bar[2]) : 0);
    const color = border > 0 ? style.borderTopColor : (bar?.[1] ?? 'transparent');
    const line = over(rgba(color), surface);
    return {
      width,
      ratio: width > 0 ? ratio(line, surface) : 1,
      detail: `${width}px ${hex(line)} on ${hex(surface)}`,
    };
  });
}

async function axeViolations(page: Page) {
  await page.evaluate(axe.source);
  const violations = await page.evaluate(async () => {
    const result = await (window as unknown as { axe: typeof axe }).axe.run(document, {
      runOnly: { type: 'tag', values: ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa', 'best-practice'] },
    });
    return result.violations.map((v) => ({
      id: v.id,
      nodes: v.nodes.slice(0, 4).map((n) => `${n.target.join(' ')}: ${n.failureSummary?.split('\n')[1]?.trim()}`),
    }));
  });
  return violations;
}

async function openAutocomplete(page: Page) {
  await page.locator('void-compose-input').click();
  await page.keyboard.type('@');
  await expect(page.locator('void-compose-input-suggestions > void-option[active]')).toBeVisible();
  expect(await page.locator('void-compose-input-suggestions > void-option').count()).toBeGreaterThan(1);
  await settle(page);
}

async function expectIndicator(page: Page, selector: string) {
  const got = await indicator(page, selector);
  expect.soft(got.ratio, `${selector}: ${got.detail}`).toBeGreaterThanOrEqual(3);
}

async function expectTextContrast(page: Page, selector?: string) {
  const { checked, failures } = await textContrastFailures(page, selector);
  expect(checked).toBeGreaterThan(0);
  expect.soft(failures, `text contrast in ${selector ?? 'body'}`).toEqual([]);
}

for (const theme of ['dark', 'light'] as const) {
  test.describe(`${theme} theme`, () => {
    test.beforeEach(async ({ page }) => openChat(page, theme));

    test('chat view', async ({ page }) => {
      await expectIndicator(page, '.sf-sidebar void-list-item[selected]');
      await expectTextContrast(page);
      expect.soft(await axeViolations(page)).toEqual([]);
    });

    test('mention autocomplete', async ({ page }) => {
      await openAutocomplete(page);
      await expectIndicator(page, 'void-compose-input-suggestions > void-option[active]');
      await expectTextContrast(page, 'void-compose-input-suggestions');
      // The next row must be readable both at rest and once it is active.
      await page.keyboard.press('ArrowDown');
      await settle(page);
      await expectTextContrast(page, 'void-compose-input-suggestions');
      expect.soft(await axeViolations(page)).toEqual([]);
    });

    test('quick switcher', async ({ page }) => {
      await page.keyboard.press('Control+k');
      const selected = '.sf-quick-switcher__list void-list-item[selected]';
      await expect(page.locator(selected)).toBeVisible();
      await settle(page);
      await expectIndicator(page, selected);
      await expectTextContrast(page, '.sf-quick-switcher__list');
      expect.soft(await axeViolations(page)).toEqual([]);
    });
  });
}
