// Messages written without a connection wait in the conversation and are sent once, in order. In the WorkFort apps they
// survive a reload; a browser keeps them only as long as the page, and says so.
import { test, expect, type Page } from '@playwright/test';
import { routeUntilClosed } from './route';
import { getConfig, openScopeHost } from './scope-host';
import { request } from './files';
import { chatStorage, installOutbox } from './host-bridges';

interface Network {
  /** Cuts the connection and refuses new ones. */
  cut: () => Promise<void>;
  restore: () => void;
  /** Lets the next send reach the server, but cuts the connection instead of passing on its answer. */
  loseNextAnswer: () => void;
  /** Answers sends of this text with a refusal. */
  refuse: (body: string, reason: string) => void;
}

/** Call before opening the page: a route only applies to connections made after it. */
async function network(page: Page): Promise<Network> {
  let up = true;
  let lose = false;
  const refusals = new Map<string, string>();
  const open = new Set<() => Promise<void>>();
  const cut = async () => {
    up = false;
    await Promise.all([...open].map((close) => close()));
    open.clear();
  };
  await page.routeWebSocket(/\/ws(\?|$)/, (ws) => {
    if (!up) return void ws.close();
    const server = ws.connectToServer();
    const lost = new Set<string>();
    open.add(async () => {
      await ws.close();
      await server.close();
    });
    ws.onMessage((m) => {
      const j = JSON.parse(String(m));
      const reason = j.type === 'send_message' ? refusals.get(j.d.body) : undefined;
      if (reason) return ws.send(JSON.stringify({ type: 'error', ref: j.ref, ok: false, d: { message: reason } }));
      if (j.type === 'send_message' && lose) {
        lose = false;
        lost.add(j.ref);
      }
      server.send(m);
    });
    server.onMessage((m) => {
      if (lost.has(JSON.parse(String(m)).ref)) return void cut();
      if (up) ws.send(m);
    });
  });
  return {
    cut,
    restore: () => (up = true),
    loseNextAnswer: () => (lose = true),
    refuse: (body, reason) => refusals.set(body, reason),
  };
}

const token = () => getConfig().everydayTokens[test.info().project.name]!.reader;
let channel: string;

test.beforeEach(async () => {
  channel = `outbox-${test.info().project.name}-${Date.now().toString(36)}`;
  await request('channel_create', { name: channel, public: true }, getConfig().adminToken);
  await request('channel_join', { channel }, token());
});
test.afterEach(async () => {
  await request('channel_archive', { channel }, getConfig().adminToken);
});

const bodies = async () =>
  (await request('history', { channel, limit: 50 }, token())).messages.map((m: { body: string }) => m.body);
const pending = (page: Page, text?: string) => page.locator('.sf-pending').filter(text ? { hasText: text } : {});
const real = (page: Page, text: string) => page.locator('.sf-msg[data-message-id]').filter({ hasText: text });
async function type(page: Page, text: string) {
  const box = page.locator('void-compose-input textarea');
  await box.fill(text);
  await box.press('Enter');
  await expect(box).toHaveValue('');
}

const mounts: Record<string, (page: Page) => Promise<unknown>> = {
  'on its own page': async (page) => {
    await page.setExtraHTTPHeaders({ Authorization: `Bearer ${token()}` });
    await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  },
  'in Scope': (page) => openScopeHost(page, { token: token(), channel }),
};

for (const [where, open] of Object.entries(mounts)) {
  test(`messages written offline survive a reload in the apps and are sent once, ${where}`, async ({ page }) => {
    await installOutbox(page);
    const net = await network(page);
    await open(page);
    await type(page, 'before the cut');
    await expect(real(page, 'before the cut')).toBeVisible();

    await net.cut();
    await expect(page.getByText('Connection lost')).toBeVisible();
    for (const text of ['first offline', 'second offline', 'third offline']) await type(page, text);
    await expect(pending(page)).toHaveCount(3);
    await expect(pending(page, 'first offline')).toContainText("Not sent yet. Goes out when you're back online.");
    await expect(page.getByText('3 messages will be sent then.')).toBeVisible();

    // No request reaches the server now, so the page can't ask who is signed in either.
    await routeUntilClosed(page, '**/api/v1/auth/session', (route) => route.abort());
    await page.reload();
    await expect(pending(page)).toHaveCount(3);
    await pending(page, 'second offline').getByRole('button', { name: 'Cancel' }).click();
    await expect(pending(page)).toHaveCount(2);
    expect(await bodies()).toEqual(['before the cut']);

    await page.unroute('**/api/v1/auth/session');
    net.restore();
    await expect(real(page, 'first offline')).toHaveCount(1, { timeout: 15_000 });
    await expect(real(page, 'third offline')).toHaveCount(1);
    await expect(pending(page)).toHaveCount(0);
    expect(await bodies()).toEqual(['before the cut', 'first offline', 'third offline']);
  });
}

const NOTICE = 'Not sent yet. Keep this page open.';
const OVERFLOW = "Too many messages are waiting. Send this one when you're back online.";

for (const [where, open] of Object.entries(mounts)) {
  test(`a browser says to keep the page open, sends then, and stores nothing, ${where}`, async ({ page }) => {
    const net = await network(page);
    await open(page);
    await type(page, 'before the cut');
    await expect(real(page, 'before the cut')).toBeVisible();
    await net.cut();
    await expect(page.getByText('Connection lost')).toBeVisible();
    for (const text of ['Running ten minutes late', 'Start without me']) await type(page, text);
    await expect(pending(page, NOTICE)).toHaveCount(2);

    // There is no room for this one: it stays in the message box.
    const long = 'too long to wait '.repeat(4000).trim();
    const box = page.locator('void-compose-input textarea');
    await box.fill(long);
    await box.press('Enter');
    await expect(page.locator('.sf-send-error')).toContainText(OVERFLOW);
    await expect(box).toHaveValue(long);
    await expect(pending(page)).toHaveCount(2);
    await shots(page, where === 'in Scope' ? 'scope' : 'page');
    const error = page.locator('.sf-send-error');
    await error.getByRole('button', { name: 'Dismiss' }).click();
    await expect(error).toHaveCount(0);
    await expect(box).toHaveValue(long);
    await box.press('Enter');
    await expect(error).toContainText(OVERFLOW);
    await box.fill('');

    expect(await chatStorage(page)).toEqual([]);
    net.restore();
    await expect(real(page, 'Start without me')).toHaveCount(1, { timeout: 15_000 });
    await expect(pending(page)).toHaveCount(0);
    await expect(error, 'goes away once a message can be sent').toHaveCount(0);
    expect(await bodies()).toEqual(['before the cut', 'Running ten minutes late', 'Start without me']);
  });
}

/** Pictures for the designer, when OUTBOX_SHOTS names a directory. */
async function shots(page: Page, name: string): Promise<void> {
  const dir = process.env.OUTBOX_SHOTS;
  if (!dir) return;
  const size = page.viewportSize()!;
  await page.evaluate(() => document.documentElement.setAttribute('data-theme', 'dark'));
  for (const [width, height] of [[1440, 900], [390, 844]] as const) {
    await page.setViewportSize({ width, height });
    await page.waitForTimeout(400);
    await page.screenshot({ path: `${dir}/${test.info().project.name}-waiting-${name}-${width}.png` });
  }
  await page.setViewportSize(size);
}

test('a message whose confirmation was lost is not sent twice', async ({ page }) => {
  const net = await network(page);
  await mounts['on its own page']!(page);
  await type(page, 'hello');
  await expect(real(page, 'hello')).toBeVisible();
  net.loseNextAnswer();
  await type(page, 'lost answer');
  await expect(pending(page, 'lost answer')).toBeVisible();
  net.restore();
  await expect(real(page, 'lost answer')).toHaveCount(1, { timeout: 15_000 });
  await expect(pending(page)).toHaveCount(0);
  expect(await bodies()).toEqual(['hello', 'lost answer']);
});

test('a refused message says why and waits for Retry or Cancel', async ({ page }) => {
  const net = await network(page);
  await mounts['on its own page']!(page);
  await type(page, 'Morning! Notes from the train follow.');
  await expect(real(page, 'Morning!')).toBeVisible();
  await net.cut();
  await expect(page.getByText('Connection lost')).toBeVisible();
  net.refuse('This one is refused', 'permission denied by policy: write');
  await type(page, 'This one is refused');
  net.restore();
  const refused = pending(page, 'This one is refused');
  await expect(refused).toContainText('Failed to send: permission denied by policy: write', { timeout: 15_000 });
  await net.cut();
  await expect(page.getByText('Connection lost')).toBeVisible();
  await type(page, 'The release notes are ready for **review**, see `CHANGELOG`');
  await type(page, 'Back online in ten minutes');
  await expect(pending(page)).toHaveCount(3);

  const dir = process.env.OUTBOX_SHOTS;
  if (dir) {
    await page.mouse.move(0, 0);
    for (const [name, theme, width] of [['dark', 'dark', 1280], ['light', 'light', 1280], ['narrow', 'dark', 390]] as const) {
      await page.setViewportSize({ width, height: 720 });
      await page.emulateMedia({ colorScheme: theme });
      await page.evaluate((t) => document.documentElement.setAttribute('data-theme', t), theme);
      await page.waitForTimeout(400);
      await page.screenshot({ path: `${dir}/${test.info().project.name}-${name}.png` });
    }
    await page.setViewportSize({ width: 1280, height: 720 });
  }

  net.refuse('This one is refused', '');
  await refused.getByRole('button', { name: 'Retry' }).click();
  await expect(refused).toContainText(NOTICE);
  await refused.getByRole('button', { name: 'Cancel' }).click();
  await expect(pending(page)).toHaveCount(2);
  net.restore();
  await expect(real(page, 'Back online in ten minutes')).toBeVisible({ timeout: 15_000 });
  expect(await bodies()).toHaveLength(3);
});
