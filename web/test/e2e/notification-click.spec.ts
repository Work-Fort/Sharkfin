// Clicking a browser pop-up opens its message and highlights it (#sharkfin#605).
import { test, expect, type Page } from '@playwright/test';
import { getConfig } from './scope-host';
import { archiveChannel, channelWith, request } from './image-viewer';

const token = () => getConfig().notifTokens[test.info().project.name]!;
const username = () => `notif-${test.info().project.name}`;
const post = (channel: string, body: string): Promise<{ seq: number }> =>
  request(getConfig(), getConfig().adminToken, 'send_message', { channel, body });

let target: string;
let other: string;

test.beforeEach(async ({ page }) => {
  const config = getConfig();
  target = await channelWith(config, 'click-target', [token()]);
  other = await channelWith(config, 'click-other', [token()]);
  for (let i = 1; i <= 60; i++) await post(target, `target filler ${i}`);
  for (let i = 1; i <= 60; i++) await post(other, `other filler ${i}`);

  await page.addInitScript(() => {
    const w = window as unknown as { __popups: { onclick?: () => void }[]; __away: (away: boolean) => void; Notification: unknown };
    w.__popups = [];
    w.Notification = class {
      static permission = 'granted';
      static requestPermission = async () => 'granted';
      onclick?: () => void;
      constructor() {
        w.__popups.push(this);
      }
      close() {}
    };
    let away = false;
    document.hasFocus = () => !away;
    Object.defineProperty(document, 'hidden', { configurable: true, get: () => away });
    // Leaves the tab, or comes back to it as the browser reports that.
    w.__away = (value) => {
      away = value;
      document.dispatchEvent(new Event('visibilitychange'));
      if (!value) window.dispatchEvent(new Event('focus'));
    };
  });
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${token()}` });
});

test.afterEach(async () => {
  for (const channel of [target, other]) await archiveChannel(getConfig(), channel);
});

async function open(page: Page, channel: string) {
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  await expect(page.getByText('filler 60', { exact: false })).toBeInViewport();
}

const setAway = (page: Page, away: boolean) =>
  page.evaluate((value) => (window as unknown as { __away: (away: boolean) => void }).__away(value), away);

/** Waits for the one pop-up and clicks it. */
async function clickPopup(page: Page) {
  const count = () => page.evaluate(() => (window as unknown as { __popups: unknown[] }).__popups.length);
  await expect.poll(count).toBe(1);
  await page.evaluate(() => (window as unknown as { __popups: { onclick: () => void }[] }).__popups[0]!.onclick());
}

async function expectShown(page: Page, seq: number) {
  const row = page.locator(`.sf-msg[data-message-seq="${seq}"]`);
  await expect(row).toHaveClass(/sf-msg--highlighted/);
  await expect(page.locator('.sf-msg--highlighted')).toHaveCount(1);
  await expect(row).toContainText('look here');
  await expect(row).toBeInViewport();
  await expect(page).toHaveURL(new RegExp(`[?&]channel=${target}&seq=${seq}`));
}

for (const from of ['another channel', 'the same channel, scrolled up'] as const) {
  test(`a pop-up clicked from ${from} shows its message once the tab is back`, async ({ page }) => {
    const same = from !== 'another channel';
    await open(page, same ? target : other);
    if (same) {
      await page.locator('.sf-messages').hover();
      await page.mouse.wheel(0, -1500);
      await expect(page.getByText('target filler 60')).not.toBeInViewport();
    }
    await setAway(page, true);
    const { seq } = await post(target, `@${username()} look here`);
    // Newer messages, so that the live tail is not simply the target.
    for (let i = 1; i <= 30; i++) await post(target, `later ${i}`);
    await clickPopup(page);
    await expectShown(page, seq);

    // Longer than the highlight lasts, with the tab still hidden.
    await page.waitForTimeout(4000);
    await expectShown(page, seq);

    await setAway(page, false);
    await expectShown(page, seq);
    await page.waitForTimeout(1000);
    await expectShown(page, seq);
    await expect(page.locator('.sf-msg--highlighted')).toHaveCount(0);
    await expect(page.locator(`.sf-msg[data-message-seq="${seq}"]`)).toBeInViewport();
  });
}
