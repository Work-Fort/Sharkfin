// Cross-channel #channel#seq navigation in a real browser (#sharkfin#4072).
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

let tailSeq: number;
let oldSeq: number;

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
  // Resolves to the message's per-channel seq.
  const send = async (channel: string, body: string): Promise<number> =>
    (await request('send_message', { channel, body })).seq;
  const fill = async (channel: string, prefix: string, count: number) => {
    for (let i = 1; i <= count; i++) await send(channel, `${prefix} ${i}`);
  };

  for (const name of [SOURCE, TAIL, OLD, EMPTY]) {
    await request('channel_create', { name, public: true });
  }
  await fill(TAIL, 'earlier', 40);
  tailSeq = await send(TAIL, 'the newest message');
  await fill(OLD, 'before', 40);
  oldSeq = await send(OLD, 'the older message');
  await fill(OLD, 'after', 40);
  await send(SOURCE, `tail #${TAIL}#${tailSeq} old #${OLD}#${oldSeq} empty #${EMPTY}`);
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

async function expectTarget(page: Page, channel: string, seq: number, body: string) {
  await link(page, `#${channel}#${seq}`).click();
  const target = page.locator(`.sf-msg[data-message-seq="${seq}"]`);
  await expect(target).toHaveClass(/sf-msg--highlighted/);
  await expect(target).toContainText(body);
  await expect(target).toBeInViewport();
  await expect(page).toHaveURL(new RegExp(`[?&]channel=${channel}&seq=${seq}`));
  // Still there once late history responses and layout have settled.
  await page.waitForTimeout(1000);
  await expect(target).toBeInViewport();
}

test('lists channels and loads messages', async ({ page }) => {
  await expect(page.locator('.sf-sidebar void-list-item', { hasText: TAIL }).first()).toBeVisible();
  await expect(link(page, `#${EMPTY}`)).toBeVisible();
});

test('link to the newest message in another channel shows and highlights it', async ({ page }) => {
  await expectTarget(page, TAIL, tailSeq, 'the newest message');
});

test('link to an older message in another channel loads around it', async ({ page }) => {
  await expectTarget(page, OLD, oldSeq, 'the older message');
});

test('link to an empty channel renders cleanly', async ({ page }) => {
  await link(page, `#${EMPTY}`).click();
  await expect(page).toHaveURL(new RegExp(`[?&]channel=${EMPTY}`));
  await expect(page.locator('.sf-msg')).toHaveCount(0);
  await expect(page.locator('.sf-sidebar void-list-item[selected]', { hasText: EMPTY }).first()).toBeVisible();
});
