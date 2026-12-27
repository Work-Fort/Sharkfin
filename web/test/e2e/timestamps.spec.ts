// ISO 8601 timestamps in messages render in the viewer's timezone (#scope#4149).
import { test, expect } from '@playwright/test';
import axe from 'axe-core';
import { readFileSync } from 'fs';
import { tmpdir } from 'os';
import { join } from 'path';
import WebSocket from 'ws';
import { installColorHelpers } from './color';

interface Config {
  daemonAddr: string;
  adminToken: string;
}

function getConfig(): Config {
  const path = process.env.SHARKFIN_E2E_CONFIG || join(tmpdir(), 'sharkfin-e2e-config.json');
  return JSON.parse(readFileSync(path, 'utf-8'));
}

const CHANNEL = `ts-${Date.now().toString(36)}`;
const ISO = '2025-03-15T21:46Z';

test.use({ timezoneId: 'America/Chicago', locale: 'en-US' });

test.beforeAll(async () => {
  const { daemonAddr, adminToken } = getConfig();
  const ws = new WebSocket(`ws://${daemonAddr}/ws`, { headers: { Authorization: `Bearer ${adminToken}` } });
  await new Promise<void>((resolve, reject) => {
    ws.once('open', () => resolve());
    ws.once('error', reject);
  });
  let ref = 0;
  const request = (type: string, d: object) =>
    new Promise<void>((resolve, reject) => {
      const id = `ts-${++ref}`;
      const onMessage = (raw: unknown) => {
        const msg = JSON.parse(String(raw));
        if (msg.ref !== id) return;
        ws.off('message', onMessage);
        if (msg.ok) resolve();
        else reject(new Error(`${type}: ${JSON.stringify(msg.d)}`));
      };
      ws.on('message', onMessage);
      ws.send(JSON.stringify({ type, d, ref: id }));
    });
  await request('channel_create', { name: CHANNEL, public: true });
  await request('send_message', { channel: CHANNEL, body: `deploy at ${ISO}, not \`${ISO}\`` });
  ws.close();
});

for (const theme of ['dark', 'light']) {
  test(`shows a local time with a tooltip (${theme})`, async ({ page }) => {
    const { daemonAddr, adminToken } = getConfig();
    await page.setExtraHTTPHeaders({ Authorization: `Bearer ${adminToken}` });
    await page.goto(`http://${daemonAddr}/ui/?channel=${CHANNEL}`);
    await page.evaluate((t) => {
      document.documentElement.dataset.theme = t;
      document.documentElement.dataset.voidTheme = 'aurora';
    }, theme);

    const time = page.locator('.sf-msg__text time.sf-timestamp');
    await expect(time).toHaveText('Mar 15, 2025, 4:46 PM');
    await expect(time).toHaveAttribute('datetime', ISO);
    await expect(page.locator('.sf-msg__text code')).toHaveText(ISO);
    // The pill sits inline with the prose rather than on its own line.
    const paragraph = await page.locator('.sf-msg__text p').boundingBox();
    expect(paragraph!.height).toBeLessThan(40);

    const tooltip = page.locator('.sf-timestamp-tooltip void-tooltip-content');
    await expect(tooltip).toBeHidden();
    await time.hover();
    await expect(tooltip).toBeVisible();
    await expect(tooltip).toHaveText(`Mar 15, 2025, 4:46:00 PM CDT (${ISO})`);

    await installColorHelpers(page);
    const ratio = await time.evaluate((el) => {
      const { rgba, over, bgOf, ratio } = window.__color;
      return ratio(over(rgba(getComputedStyle(el).color), bgOf(el)), bgOf(el));
    });
    expect(ratio).toBeGreaterThanOrEqual(4.5);

    await page.evaluate(axe.source); // Not a script tag: the page allows no inline scripts.
    const violations = await page.evaluate(async () => {
      const result = await (window as any).axe.run('.sf-msg__text');
      return result.violations.map((v: any) => v.id);
    });
    expect(violations).toEqual([]);
    await page.screenshot({ path: `/tmp/sf-timestamps-${theme}.png` });
  });
}
