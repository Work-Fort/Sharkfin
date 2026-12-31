// When people are marked as away: the ui_activity signal, and the settings for people and for admins.
import { test, expect, type Page } from '@playwright/test';
import { getConfig, openScopeHost } from './scope-host';

const SHOTS = process.env.AUTO_AWAY_SHOTS_DIR;
const user = () => getConfig().notifTokens[test.info().project.name]!;

async function put(token: string, path: string, body: object) {
  const res = await fetch(`http://${getConfig().daemonAddr}/api/v1/${path}`, {
    method: 'PUT',
    headers: { Authorization: `Bearer ${token}`, 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  });
  expect(res.status).toBe(200);
}

async function reset() {
  await put(getConfig().adminToken, 'auto-away-policy', { default_timeout_seconds: 300, locked: false });
  for (const token of [user(), getConfig().adminToken]) await put(token, 'me/auto-away', {});
}

/** The ui_activity frames the page sends, from now on. */
function signals(page: Page): string[] {
  const sent: string[] = [];
  page.on('websocket', (ws) =>
    ws.on('framesent', ({ payload }) => {
      if (String(payload).includes('ui_activity')) sent.push(String(payload));
    }),
  );
  return sent;
}

async function open(page: Page, token: string) {
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${token}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=lounge`);
  await expect(page.getByRole('button', { name: 'Settings', exact: true })).toBeVisible();
}

async function openSettings(page: Page, tab = 'Preferences') {
  await page.getByRole('button', { name: 'Settings', exact: true }).click();
  await page.getByRole('tab', { name: tab, exact: true }).click();
}

const mine = (page: Page) => page.getByTestId('mark-me-away');
const own = (page: Page) => page.getByRole('combobox', { name: 'Mark me as away' });
const fort = (page: Page) => page.getByRole('combobox', { name: 'Mark people as away' });
const settle = (page: Page) => page.waitForTimeout(300);

test.describe('AutoAwaySettingsAndForegroundActivitySignal', () => {
  test.beforeEach(reset);
  test.afterEach(reset);

  test('input in a visible Sharkfin is signalled, throttled and without content; nothing else is', async ({ page }) => {
    const sent = signals(page);
    await page.addInitScript(() => {
      const Native = window.WebSocket;
      const w = window as unknown as { __sockets: WebSocket[] };
      w.__sockets = [];
      window.WebSocket = class extends Native {
        constructor(url: string | URL, protocols?: string | string[]) {
          if (protocols === undefined) super(url);
          else super(url, protocols);
          w.__sockets.push(this);
        }
      };
    });
    await page.clock.install();
    await open(page, user());
    const list = page.locator('.sf-messages');
    await expect(list).toBeVisible();
    await settle(page);
    expect(sent).toEqual([]);

    await list.click({ position: { x: 5, y: 5 } });
    await page.keyboard.press('a');
    await page.keyboard.press('b');
    await expect.poll(() => sent).toEqual(['{"type":"ui_activity"}']);
    await page.clock.fastForward(11_000);
    await settle(page);
    expect(sent).toHaveLength(1);
    await page.keyboard.press('c');
    await expect.poll(() => sent.length).toBe(2);

    // Hidden, shown again and focused.
    await page.clock.fastForward(11_000);
    const show = (state: string) =>
      page.evaluate((s) => {
        Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => s });
        Object.defineProperty(document, 'hidden', { configurable: true, get: () => s === 'hidden' });
        document.dispatchEvent(new Event('visibilitychange'));
      }, state);
    await show('hidden');
    await page.keyboard.press('d');
    await show('visible');
    await page.evaluate(() => window.dispatchEvent(new Event('focus')));
    await settle(page);
    expect(sent).toHaveLength(2);

    // A new connection.
    await page.evaluate(() => (window as unknown as { __sockets: WebSocket[] }).__sockets.at(-1)!.close());
    await expect.poll(() => page.evaluate(() => {
      const all = (window as unknown as { __sockets: WebSocket[] }).__sockets;
      return all.length > 1 && all.at(-1)!.readyState === 1;
    })).toBe(true);
    await settle(page);
    expect(sent).toHaveLength(2);
    await page.keyboard.press('e');
    await expect.poll(() => sent.length).toBe(3);
  });

  test('in Scope, only input in Sharkfin counts, and none once Chat is unmounted', async ({ page }) => {
    const sent = signals(page);
    await openScopeHost(page, { token: user() });
    await page.evaluate(() => {
      const chrome = document.createElement('button');
      chrome.id = 'scope-chrome';
      chrome.textContent = 'Scope';
      chrome.style.cssText = 'position:fixed;top:0;right:0;z-index:99';
      document.body.append(chrome);
    });
    await page.locator('#scope-chrome').click();
    await page.keyboard.press('a');
    await settle(page);
    expect(sent).toEqual([]);

    await page.evaluate(() => {
      const w = window as unknown as { __sharkfinRemote: { unmount(el: Element): void } };
      w.__sharkfinRemote.unmount(document.getElementById('chat')!);
    });
    await page.locator('#sidebar').click({ position: { x: 5, y: 5 } });
    await page.keyboard.press('a');
    await settle(page);
    expect(sent).toEqual([]);

    await page.evaluate(() => {
      const w = window as unknown as { __sharkfinRemote: { mount(el: Element, props: object): void } };
      w.__sharkfinRemote.mount(document.getElementById('chat')!, { connected: true, route: '/chat' });
    });
    await expect(page.locator('#chat .sf-messages')).toBeVisible();
    await settle(page);
    expect(sent).toEqual([]);
    await page.locator('#sidebar').click({ position: { x: 5, y: 5 } });
    await expect.poll(() => sent.length).toBe(1);
  });

  test('someone chooses a preset, their own minutes, and never', async ({ page }) => {
    await open(page, user());
    await openSettings(page);
    await expect(own(page)).toHaveValue('300');
    const saved = () => page.waitForResponse((r) => r.url().endsWith('/me/auto-away') && r.request().method() === 'PUT');
    const reopen = async () => {
      await page.reload();
      await openSettings(page);
    };
    let put = saved();
    await own(page).selectOption({ label: 'After 15 minutes' });
    expect((await put).status()).toBe(200);
    await reopen();
    await expect(own(page)).toHaveValue('900');

    await own(page).selectOption({ label: 'Custom…' });
    const minutes = page.getByRole('spinbutton', { name: 'Mark me as away' });
    put = saved();
    await minutes.fill('100000');
    await minutes.press('Enter');
    expect((await put).request().postData()).toBe('{"timeout_seconds":6000000}');
    await reopen();
    await expect(own(page)).toHaveValue('custom');
    await expect(minutes).toHaveValue(/^100,?000$/);

    put = saved();
    await own(page).selectOption({ label: 'Never' });
    expect((await put).status()).toBe(200);
    await reopen();
    await expect(own(page)).toHaveValue('0');
    await expect(minutes).toHaveCount(0);
  });

  test('an admin sets and locks the time for everyone, themselves too', async ({ page, browser }) => {
    await open(page, getConfig().adminToken);
    await openSettings(page, 'Server');
    await fort(page).selectOption({ label: 'After 10 minutes' });
    const toggle = page.getByRole('switch', { name: 'People can choose their own time' });
    await expect(toggle).toBeEnabled();
    await expect(toggle).toBeChecked();
    await toggle.click();
    await page.getByRole('tab', { name: 'Preferences', exact: true }).click();

    const other = await browser.newPage();
    await open(other, user());
    await openSettings(other);
    for (const p of [page, other]) {
      await expect(mine(p)).toContainText('After 10 minutes');
      await expect(mine(p)).toContainText("Set by your Fort's admin.");
      await expect(mine(p).locator('svg')).toBeVisible();
      await expect(own(p)).toHaveCount(0);
    }
    await expect(other.getByRole('tab', { name: 'Server', exact: true })).toHaveCount(0);
    await other.close();

    await page.getByRole('tab', { name: 'Server', exact: true }).click();
    await toggle.click();
    await page.getByRole('tab', { name: 'Preferences', exact: true }).click();
    await expect(own(page)).toHaveValue('600');
  });

  for (const [name, width, height, theme] of [
    ['desktop-dark', 1440, 900, 'dark'],
    ['desktop-light', 1440, 900, 'light'],
    ['phone', 390, 844, 'dark'],
  ] as const) {
    test(`fits: ${name}`, async ({ page }) => {
      await page.setViewportSize({ width, height });
      const shot = async (what: string) => {
        await page.mouse.move(0, 0);
        await page.waitForTimeout(400); // let the dialog finish opening
        const spills = await page.locator('.sf-settings-dialog void-tabs-content[active]').evaluate((el) => el.scrollWidth - el.clientWidth);
        expect(spills, what).toBeLessThanOrEqual(0);
        if (SHOTS) await page.screenshot({ path: `${SHOTS}/${what}-${name}.png` });
      };
      await page.addInitScript((t) => {
        const apply = () => document.documentElement?.setAttribute('data-theme', t);
        apply();
        document.addEventListener('DOMContentLoaded', apply);
      }, theme);
      const show = async (token: string, tab: string) => {
        await page.setExtraHTTPHeaders({ Authorization: `Bearer ${token}` });
        await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=lounge`);
        const settings = page.getByRole('button', { name: 'Settings', exact: true });
        const menu = page.getByRole('button', { name: 'Toggle conversations' });
        await expect(settings.or(menu).first()).toBeVisible();
        if (!(await settings.isVisible())) await menu.click();
        await settings.click();
        await page.getByRole('tab', { name: tab, exact: true }).click();
      };
      await show(user(), 'Preferences');
      await expect(own(page)).toBeVisible();
      await shot('preferences');
      await own(page).selectOption({ label: 'Custom…' });
      await expect(page.getByRole('spinbutton', { name: 'Mark me as away' })).toBeVisible();
      await shot('custom');
      await show(getConfig().adminToken, 'Server');
      await expect(fort(page)).toBeVisible();
      await shot('server');
      await put(getConfig().adminToken, 'auto-away-policy', { default_timeout_seconds: 300, locked: true });
      await show(getConfig().adminToken, 'Preferences');
      await expect(mine(page)).toContainText("Set by your Fort's admin.");
      await shot('locked');
    });
  }
});
