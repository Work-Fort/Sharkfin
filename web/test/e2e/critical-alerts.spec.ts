// Critical alerts of a channel or DM: the switch in the header's notification menu, and what the
// server and the page do with messages once it is on.
import { test, expect, type Page } from '@playwright/test';
import WebSocket from 'ws';
import { getConfig } from './scope-host';
import { installScopeSounds } from './scope-sounds';

const SHOTS = process.env.CRITICAL_SHOTS_DIR;

/** A WS session that sends requests as one user. */
async function session(token: string) {
  const ws = new WebSocket(`ws://${getConfig().daemonAddr}/ws`, { headers: { Authorization: `Bearer ${token}` } });
  await new Promise<void>((resolve, reject) => {
    ws.once('open', () => resolve());
    ws.once('error', reject);
  });
  let ref = 0;
  const request = (type: string, d: object) =>
    new Promise<any>((resolve, reject) => {
      const id = `c-${++ref}`;
      const onMessage = (raw: unknown) => {
        const msg = JSON.parse(String(raw));
        if (msg.ref !== id) return;
        ws.off('message', onMessage);
        if (msg.ok) resolve(msg.d);
        else reject(new Error(`${type}: ${JSON.stringify(msg.d)}`));
      };
      ws.on('message', onMessage);
      ws.send(JSON.stringify({ type, d, ref: id }));
    });
  return { request, close: () => ws.close() };
}

/** Notifications as Scope gets them, with its 45-second delay for unread messages. */
async function subscribe(token: string) {
  const ws = new WebSocket(`ws://${getConfig().daemonAddr}/notifications/subscribe?delay=45s`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  const got: { body: string; urgency: string; sound: string }[] = [];
  ws.on('message', (raw) => {
    const n = JSON.parse(String(raw));
    if (n.urgency) got.push({ body: n.body, urgency: n.urgency, sound: n.sound });
  });
  await new Promise<void>((resolve, reject) => {
    ws.once('open', () => resolve());
    ws.once('error', reject);
  });
  return { got, close: () => ws.close() };
}

async function open(page: Page, channel: string, theme: 'dark' | 'light') {
  await page.emulateMedia({ colorScheme: theme });
  await page.addInitScript((t) => {
    const apply = () => document.documentElement?.setAttribute('data-theme', t);
    apply();
    document.addEventListener('DOMContentLoaded', apply);
  }, theme);
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${getConfig().adminToken}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  await expect(page.locator('.sf-main__header .sf-main__channel-name')).toBeVisible();
}

const played = (page: Page) =>
  page.evaluate(() => (window as unknown as { __scopeSounds: { played: string[] } }).__scopeSounds.played);

for (const theme of ['dark', 'light'] as const) {
  const shot = async (page: Page, state: string) => {
    if (!SHOTS) return;
    await page.waitForTimeout(400); // let the menu finish opening
    await page.screenshot({ path: `${SHOTS}/${test.info().project.name}-${state}-${theme}.png` });
  };

  test(`a channel marked critical alerts at once, also after a reload (${theme})`, async ({ page }) => {
    const { adminToken, aliceToken } = getConfig();
    const channel = `crit-${theme}-${Date.now().toString(36)}`;
    const admin = await session(adminToken);
    const alice = await session(aliceToken);
    await admin.request('channel_create', { name: channel, public: true });
    await alice.request('channel_join', { channel });
    await admin.request('channel_notify', { channel, level: 'all' });
    const stream = await subscribe(adminToken);
    try {
      await installScopeSounds(page);
      await open(page, channel, theme);
      const trigger = page.getByRole('button', { name: 'Channel notifications' });
      const toggle = page.getByRole('switch', { name: 'Critical alerts' });
      await expect(trigger).toHaveText('All messages');

      await alice.request('send_message', { channel, body: 'before' });
      await expect.poll(() => played(page)).toEqual(['sharkfin:default']);

      await trigger.click();
      await expect(page.getByRole('radio', { name: 'All messages' })).toBeChecked();
      await expect(toggle).not.toBeChecked();
      await shot(page, 'menu-off');
      await toggle.click();
      await expect(trigger).toHaveText('Critical');
      await expect(toggle).toBeChecked();
      await shot(page, 'menu-on');

      await alice.request('send_message', { channel, body: 'the disk is full' });
      await expect.poll(() => played(page)).toEqual(['sharkfin:default', 'sharkfin:critical']);
      // The ordinary message still waits its 45 seconds.
      await expect.poll(() => stream.got).toEqual([{ body: 'the disk is full', urgency: 'critical', sound: 'critical' }]);

      await page.reload();
      await expect(trigger).toHaveText('Critical');
      await trigger.click();
      await expect(toggle).toBeChecked();

      // Muting silences critical alerts, and keeps the setting.
      await page.getByRole('radio', { name: 'Muted' }).click();
      await expect(trigger).toHaveText('Muted');
      await expect(toggle).toBeDisabled();
      await expect(page.getByText('Muted: critical alerts are silent too.')).toBeVisible();
      await shot(page, 'menu-muted');
      await alice.request('send_message', { channel, body: 'muted now' });
      await expect(page.getByText('muted now')).toBeVisible();
      expect(await played(page)).toEqual([]);
      expect(stream.got).toHaveLength(1);

      await page.getByRole('radio', { name: 'All messages' }).click();
      await expect(trigger).toHaveText('Critical');
      await toggle.click();
      await expect(trigger).toHaveText('All messages');
      await page.keyboard.press('Escape');
      await expect(toggle).toBeHidden();
    } finally {
      stream.close();
      admin.close();
      alice.close();
    }
  });
}

test('a DM can be marked critical', async ({ page }) => {
  const admin = await session(getConfig().adminToken);
  const { channel } = await admin.request('dm_open', { username: 'alice' });
  try {
    await open(page, channel, 'dark');
    const trigger = page.getByRole('button', { name: 'DM notifications' });
    const toggle = page.getByRole('switch', { name: 'Critical alerts' });
    await trigger.click();
    await expect(page.getByRole('radio')).toHaveCount(0);
    await toggle.click();
    await expect(trigger).toHaveText('Critical');
    if (SHOTS) await page.screenshot({ path: `${SHOTS}/${test.info().project.name}-dm-dark.png` });
    await page.reload();
    await expect(trigger).toHaveText('Critical');
  } finally {
    await admin.request('channel_notify', { channel, notify_critical: false });
    admin.close();
  }
});

test.describe('on a phone', () => {
  test.use({ viewport: { width: 390, height: 844 } });
  test('the menu fits', async ({ page }) => {
    await open(page, 'lounge', 'dark');
    await page.getByRole('button', { name: 'Channel notifications' }).click();
    await expect(page.getByRole('switch', { name: 'Critical alerts' })).toBeInViewport({ ratio: 1 });
    if (SHOTS) await page.screenshot({ path: `${SHOTS}/${test.info().project.name}-phone-dark.png` });
  });
});
