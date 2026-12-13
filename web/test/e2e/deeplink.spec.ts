// Cross-channel #channel#id navigation in a real browser (#sharkfin#4072).
import { test, expect, type Page } from '@playwright/test';
import { readFileSync } from 'fs';
import { tmpdir } from 'os';
import { join } from 'path';
import WebSocket from 'ws';

interface Config {
  daemonAddr: string;
  adminToken: string;
}

function getConfig(): Config {
  const path = process.env.SHARKFIN_E2E_CONFIG || join(tmpdir(), 'sharkfin-e2e-config.json');
  return JSON.parse(readFileSync(path, 'utf-8'));
}

// Unique per worker: a retry restarts the worker and seeds again.
const run = Date.now().toString(36);
const SOURCE = `dl-source-${run}`;
const TAIL = `dl-tail-${run}`;
const OLD = `dl-old-${run}`;
const EMPTY = `dl-empty-${run}`;

let tailId: number;
let oldId: number;

/** Seeds one channel per case, plus a source channel holding the links. */
test.beforeAll(async () => {
  const { daemonAddr, adminToken } = getConfig();
  const ws = new WebSocket(`ws://${daemonAddr}/ws`, { headers: { Authorization: `Bearer ${adminToken}` } });
  await new Promise<void>((resolve, reject) => {
    ws.once('open', () => resolve());
    ws.once('error', reject);
  });
  let ref = 0;
  const request = (type: string, d: object) =>
    new Promise<any>((resolve, reject) => {
      const id = `deeplink-${++ref}`;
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
  const send = async (channel: string, body: string): Promise<number> =>
    (await request('send_message', { channel, body })).id;
  const fill = async (channel: string, prefix: string, count: number) => {
    for (let i = 1; i <= count; i++) await send(channel, `${prefix} ${i}`);
  };

  for (const name of [SOURCE, TAIL, OLD, EMPTY]) {
    await request('channel_create', { name, public: true });
  }
  await fill(TAIL, 'earlier', 40);
  tailId = await send(TAIL, 'the newest message');
  await fill(OLD, 'before', 40);
  oldId = await send(OLD, 'the older message');
  await fill(OLD, 'after', 40);
  await send(SOURCE, `tail #${TAIL}#${tailId} old #${OLD}#${oldId} empty #${EMPTY}`);
  ws.close();
});

let errors: string[];

test.beforeEach(async ({ page }) => {
  errors = [];
  page.on('pageerror', (err) => errors.push(err.message));
  page.on('console', (msg) => {
    if (msg.type() === 'error') errors.push(`${msg.text()} ${msg.location().url}`);
  });
  const { daemonAddr, adminToken } = getConfig();
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${adminToken}` });
  await page.goto(`http://${daemonAddr}/ui/?channel=${SOURCE}`);
  await expect(page.locator('.sf-msg')).toHaveCount(1);
});

test.afterEach(() => {
  expect(errors).toEqual([]);
});

const link = (page: Page, text: string) => page.locator('.sf-channel-ref--link', { hasText: text });

async function expectTarget(page: Page, channel: string, id: number, body: string) {
  await link(page, `#${channel}#${id}`).click();
  const target = page.locator(`.sf-msg[data-message-id="${id}"]`);
  await expect(target).toHaveClass(/sf-msg--highlighted/);
  await expect(target).toContainText(body);
  await expect(target).toBeInViewport();
  await expect(page).toHaveURL(new RegExp(`[?&]channel=${channel}&message_id=${id}`));
  // Still there once late history responses and layout have settled.
  await page.waitForTimeout(1000);
  await expect(target).toBeInViewport();
}

test('lists channels and loads messages', async ({ page }) => {
  await expect(page.locator('.sf-sidebar void-list-item', { hasText: TAIL }).first()).toBeVisible();
  await expect(link(page, `#${EMPTY}`)).toBeVisible();
});

test('link to the newest message in another channel shows and highlights it', async ({ page }) => {
  await expectTarget(page, TAIL, tailId, 'the newest message');
});

test('link to an older message in another channel loads around it', async ({ page }) => {
  await expectTarget(page, OLD, oldId, 'the older message');
});

test('link to an empty channel renders cleanly', async ({ page }) => {
  await link(page, `#${EMPTY}`).click();
  await expect(page).toHaveURL(new RegExp(`[?&]channel=${EMPTY}`));
  await expect(page.locator('.sf-msg')).toHaveCount(0);
  await expect(page.locator('.sf-sidebar void-list-item[selected]', { hasText: EMPTY }).first()).toBeVisible();
});
