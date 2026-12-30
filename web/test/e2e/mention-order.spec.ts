// The order of the @ list (#sharkfin#4766): the channel's handles, its team, who wrote last, and never
// who is online. An open list keeps its order while presence and messages arrive.
import { test, expect, type Page } from '@playwright/test';
import { join } from 'path';
import WebSocket from 'ws';
import { getConfig } from './scope-host';

/** Set to a directory to save pictures of the list in both color schemes. */
const SHOTS = process.env.MENTION_SHOTS;
const viewerToken = () => getConfig().typistTokens[test.info().project.name]!;

/** A connection that stays open, so its user is online until close(). */
async function connect(token: string) {
  const ws = new WebSocket(`ws://${getConfig().daemonAddr}/ws`, { headers: { Authorization: `Bearer ${token}` } });
  await new Promise<void>((resolve, reject) => {
    ws.once('open', () => resolve());
    ws.once('error', reject);
  });
  let ref = 0;
  const request = (type: string, d: object) =>
    new Promise<any>((resolve, reject) => {
      const id = String(++ref);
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
type Session = Awaited<ReturnType<typeof connect>>;

/** Held by an agent the policy keeps out of the list (see setup.ts). */
const HANDLE = 'zebra-desk';
let admin: Session;
let alice: Session;
let lead: Session;
let helper: Session;
let parent = '';
let channel = '';

test.beforeAll(async () => {
  const { adminToken, aliceToken, deskLeadToken, agentToken } = getConfig();
  [admin, alice, lead, helper] = await Promise.all([adminToken, aliceToken, deskLeadToken, agentToken].map(connect)) as
    [Session, Session, Session, Session];
  const viewer = await connect(viewerToken());
  parent = `order-${Date.now().toString(36)}`;
  await admin.request('channel_create', { name: parent, public: true });
  // The teams arrive with the first poll of Hive.
  await expect(async () => {
    await admin.request('channel_set_team', { channel: parent, team: 'workfort' });
  }).toPass({ timeout: 15_000 });
  channel = (await admin.request('channel_create', { name: `${parent}-ui`, public: true, parent })).name;
  await lead.request('handle_claim', { handle: HANDLE });
  for (const who of [viewer, alice, lead, helper]) await who.request('channel_join', { channel });
  await alice.request('send_message', { channel, body: 'The new list is ready to try.' });
  await lead.request('send_message', { channel, body: 'Looking at it now.' });
  await helper.request('send_message', { channel, body: 'The build is green.' });
  await viewer.request('send_message', { channel, body: 'Thanks, all.' });
  viewer.close();
});

test.afterAll(async () => {
  await lead.request('handle_release', { handle: HANDLE });
  // Other specs measure the sidebar.
  for (const name of [channel, parent]) await admin.request('channel_archive', { channel: name });
  for (const s of [admin, alice, lead, helper]) s.close();
});

/** Adds handles of the channels and the team to the daemon's: real ones would stay for the other specs. */
async function addHandles(page: Page) {
  await page.routeWebSocket(/\/ws(\?|$)/, (ws) => {
    const server = ws.connectToServer();
    const lists = new Set<string>();
    ws.onMessage((raw) => {
      const msg = JSON.parse(String(raw));
      if (msg.type === 'handle_list') lists.add(msg.ref);
      server.send(raw);
    });
    server.onMessage((raw) => {
      const msg = JSON.parse(String(raw));
      if (!msg.ok || !lists.has(msg.ref)) return ws.send(raw);
      const extra = [channel, parent, 'workfort', 'workfort-lead'].map((slug) => ({ slug, mode: 'exclusive', holder: 'helper' }));
      msg.d.handles = [...(msg.d.handles ?? []), ...extra];
      ws.send(JSON.stringify(msg));
    });
  });
}

const box = (page: Page) => page.locator('void-compose-input textarea');
const options = (page: Page) => page.locator('void-compose-input-suggestions void-option');
const marked = (page: Page) => page.locator('void-compose-input-suggestions void-option[active]');
const dot = (page: Page, name: string) =>
  page.locator(`void-compose-input-suggestions void-option[value="${name}"] void-status-dot`);
const order = (page: Page) => options(page).evaluateAll((els) => els.map((el) => el.getAttribute('value')));

async function open(page: Page) {
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${viewerToken()}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${encodeURIComponent(channel)}`);
  await expect(page.locator('.sf-msg', { hasText: 'Thanks, all.' })).toBeVisible();
  await box(page).click();
}

const TOP = () => [channel, parent, 'workfort', 'workfort-lead', 'helper', HANDLE, 'alice'];

test('the open @ list follows the chat and stays put while presence and messages arrive', async ({ page }) => {
  await helper.request('set_state', { state: 'working' });
  await addHandles(page);
  await open(page);

  for (const [i, typed] of ['@', '@e'].entries()) {
    await page.keyboard.type(typed);
    await expect(options(page).first()).toBeVisible();
    const before = await order(page);
    if (i === 0) {
      expect(before.slice(0, 7)).toEqual(TOP());
      expect(before.at(-1)).toBe('all');
    }
    expect(before).toContain('helper');
    // An entry below the first, to see that the mark stays too.
    await page.keyboard.press('ArrowDown');
    const mark = await marked(page).getAttribute('value');
    expect(mark).toBe(before[1]);

    const steady = async (status: string) => {
      await expect(dot(page, 'helper')).toHaveAttribute('status', status);
      expect(await order(page)).toEqual(before);
      await expect(marked(page)).toHaveAttribute('value', mark!);
    };
    await steady('online');
    await helper.request('set_state', { state: 'idle' });
    await steady('away');
    await helper.request('set_state', { state: 'working' });
    await steady('online');
    helper.close();
    await steady('offline');
    helper = await connect(getConfig().agentToken);
    await helper.request('set_state', { state: 'working' });
    await steady('online');

    await alice.request('send_message', { channel, body: `One more thing (${i}).` });
    await expect(page.locator('.sf-msg').last()).toContainText(`One more thing (${i}).`);
    await steady('online');

    for (let n = 0; n < typed.length; n++) await page.keyboard.press('Backspace');
    await expect(options(page).first()).toBeHidden();
    // The next @ has alice, who wrote last, first among the senders.
    await page.keyboard.type('@');
    await expect(options(page).first()).toBeVisible();
    expect((await order(page)).slice(4, 7)).toEqual(['alice', 'helper', HANDLE]);
    await page.keyboard.press('Backspace');
  }
});

test('pictures of the list', async ({ page }) => {
  test.skip(!SHOTS, 'only with MENTION_SHOTS');
  await addHandles(page);
  for (const [size, width, height] of [['desktop', 1280, 800], ['phone', 390, 844]] as const) {
    await page.setViewportSize({ width, height });
    await open(page);
    await box(page).fill('');
    await page.keyboard.type('@');
    await expect(options(page).first()).toBeVisible();
    for (const theme of ['dark', 'light']) {
      await page.evaluate((t) => (document.documentElement.dataset.theme = t), theme);
      await page.waitForTimeout(400);
      await page.screenshot({ path: join(SHOTS!, `mention-list-${size}-${theme}.png`) });
    }
  }
});
