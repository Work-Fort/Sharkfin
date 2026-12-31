// Live designs that show a running page: the preview in its frame and its updates, when it ends, and what the pane says
// when there is none. Chat runs in the Scope host page; preview-fort.ts stands in for Scope's and Pylon's previews.
import { test, expect, type Locator, type Page } from '@playwright/test';
import { mkdirSync } from 'fs';
import { join } from 'path';
import { archiveChannel, channelWith, drawnPng } from './image-viewer';
import { previewFort, type PreviewFort } from './preview-fort';
import { getConfig, openScopeHost } from './scope-host';

/** Set to a directory to get the pictures for the design review. */
const SHOTS = process.env.LIVE_DESIGN_SHOTS;
const tokens = () => getConfig().designTokens[test.info().project.name]!;

let channel = '';
let fort: PreviewFort;
let count = 0;

test.beforeEach(async ({ page }) => {
  const { viewer, cad, pcb } = tokens();
  channel = await channelWith(getConfig(), 'order-page', [viewer, cad, pcb]);
  await page.setViewportSize({ width: 1440, height: 900 });
  fort = await previewFort(page, `http://${getConfig().daemonAddr}`);
});
test.afterEach(async () => {
  await fort.close();
  await archiveChannel(getConfig(), channel);
});

async function api(method: string, path: string, body: object): Promise<{ id: string }> {
  const res = await fetch(`http://${getConfig().daemonAddr}/api/v1${path}`, {
    method,
    headers: { Authorization: `Bearer ${tokens().pcb}`, 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  });
  if (!res.ok) throw new Error(`${method} ${path}: ${res.status} ${await res.text()}`);
  return (await res.json()) as { id: string };
}
async function start(title: string, kind: 'web_preview' | 'cad_live' = 'web_preview'): Promise<{ id: string; ref: string }> {
  const ref = `prv-${test.info().project.name}-${Date.now()}-${count++}`;
  return { ref, id: (await api('POST', '/live-designs', { channel, title, kind, preview_ref: ref })).id };
}
async function snapshot(page: Page): Promise<string> {
  const file = await drawnPng(page, 'last.png', 900, 700, 30);
  const res = await fetch(`http://${getConfig().daemonAddr}/api/v1/channels/${channel}/attachments?filename=${file.name}`, {
    method: 'POST',
    headers: { Authorization: `Bearer ${tokens().pcb}`, 'Content-Type': file.mimeType },
    body: new Uint8Array(file.buffer),
  });
  return ((await res.json()) as { attachment: { id: string } }).attachment.id;
}

const visit = (page: Page) => openScopeHost(page, { token: tokens().viewer, channel });
const pane = (page: Page) => page.locator('.sf-design-pane');
const status = (page: Page) => pane(page).locator('.sf-design-pane__status');
const frame = (page: Page) => pane(page).locator('iframe');
const heading = (page: Page) => pane(page).frameLocator('iframe').getByRole('heading');
const show = (page: Page, title: string) =>
  page.locator('.sf-design-card').filter({ hasText: title }).getByRole('button', { name: 'Open' }).click();

async function shot(page: Page, name: string, phone = false): Promise<void> {
  if (!SHOTS) return;
  mkdirSync(SHOTS, { recursive: true });
  for (const scheme of ['dark', 'light']) {
    await page.evaluate((s) => document.documentElement.setAttribute('data-theme', s), scheme);
    await page.waitForTimeout(400);
    await page.screenshot({ path: join(SHOTS, `${name}-${scheme}.png`) });
    if (!phone) continue;
    await page.setViewportSize({ width: 390, height: 844 });
    await page.waitForTimeout(400);
    await page.screenshot({ path: join(SHOTS, `${name}-phone-${scheme}.png`) });
    await page.setViewportSize({ width: 1440, height: 900 });
  }
  await page.evaluate(() => document.documentElement.setAttribute('data-theme', 'dark'));
}

test('TestEmbeddedAndFlowWorkerLiveDesignHMR', async ({ page }) => {
  const order = await start('Order page');
  const board = await start('Charger board', 'cad_live');
  await visit(page);

  await test.step('nothing runs until the reader opens it', async () => {
    await expect(page.locator('.sf-design-card')).toHaveCount(2);
    expect(fort.calls).toEqual([]);
  });

  await test.step('Open launches the page in a frame of another origin', async () => {
    await show(page, 'Order page');
    await expect(heading(page)).toHaveText('Your order');
    await expect(status(page)).toHaveText('Live');
    expect(fort.calls).toEqual([`POST ${order.ref}`]);
    await expect(frame(page)).toHaveAttribute('referrerpolicy', 'no-referrer');
    await expect(frame(page)).not.toHaveAttribute('sandbox', /allow-top-navigation|allow-popups/);
    expect(fort.leaks).toEqual([]);
    // Its own stylesheet came too.
    expect(await pane(page).frameLocator('iframe').locator('body').evaluate((el) => getComputedStyle(el).backgroundColor)).toBe('rgb(250, 246, 241)');
    await shot(page, 'web-preview-live', true);
  });

  await test.step('a change comes over the WebSocket, without another launch', async () => {
    await expect.poll(async () => {
      fort.update('Your order is ready');
      return heading(page).textContent();
    }).toBe('Your order is ready');
    await api('PATCH', `/live-designs/${order.id}`, { title: 'Order page 2' });
    await expect(pane(page).locator('.sf-design-pane__title')).toHaveText('Order page 2');
    await expect(heading(page)).toHaveText('Your order is ready');
    expect(fort.calls).toHaveLength(1);
  });

  await test.step('the launch address is stored nowhere', async () => {
    const stored = await page.evaluate(() => JSON.stringify([{ ...localStorage }, { ...sessionStorage }, location.href]));
    for (const url of fort.launches) expect(stored).not.toContain(new URL(url).hash.slice(1));
    expect(stored).not.toContain(fort.origin);
  });

  await test.step('another design ends it, and so does Close', async () => {
    const [first] = fort.running();
    await show(page, 'Charger board');
    await expect.poll(() => fort.calls).toEqual([`POST ${order.ref}`, `DELETE ${first}`, `POST ${board.ref}`]);
    await expect(heading(page)).toHaveText('Your order');
    await pane(page).getByRole('button', { name: 'Close', exact: true }).click();
    await expect.poll(() => fort.running()).toEqual([]);
    await expect(pane(page)).toHaveCount(0);
  });

  await test.step('a preview that comes after the pane closed is ended too', async () => {
    let release = () => {};
    fort.hold = new Promise((done) => (release = done));
    await show(page, 'Charger board');
    await expect.poll(() => fort.calls.length).toBe(5);
    await pane(page).getByRole('button', { name: 'Close', exact: true }).click();
    release();
    await expect.poll(() => fort.calls.length).toBe(6);
    expect(fort.running()).toEqual([]);
  });

  await test.step('another channel ends it', async () => {
    await show(page, 'Charger board');
    await expect(heading(page)).toHaveText('Your order');
    await page.locator('#sidebar').getByText('general', { exact: true }).first().click();
    await expect(pane(page)).toHaveCount(0);
    await expect.poll(() => fort.running()).toEqual([]);
  });
});

test('the end takes the page away at once, for its last picture or a calm message', async ({ page }) => {
  const plain = await start('Order page');
  const pictured = await start('Start page');
  await visit(page);

  await show(page, 'Order page');
  await expect(heading(page)).toBeVisible();
  await api('POST', `/live-designs/${plain.id}/end`, {});
  await expect(pane(page).getByText('This page is no longer running.')).toBeVisible();
  await expect(status(page)).toHaveText('Ended');
  await expect(frame(page)).toHaveCount(0);
  await expect.poll(() => fort.running()).toEqual([]);
  await shot(page, 'web-preview-ended');

  await show(page, 'Start page');
  await expect(heading(page)).toBeVisible();
  await api('POST', `/live-designs/${pictured.id}/end`, { ended_snapshot_attachment_id: await snapshot(page) });
  await expect(pane(page).locator('.sf-design-view__image')).toBeVisible();
  await expect(status(page)).toHaveText('Ended');
  await expect(frame(page)).toHaveCount(0);
  await expect.poll(() => fort.running()).toEqual([]);
  await shot(page, 'web-preview-ended-picture');
});

test('a browser that drops the cookie gets a tab with a ticket of its own', async ({ page, context }) => {
  fort.dropCookies = true;
  const { ref } = await start('Order page');
  await visit(page);
  const height = async (l: Locator) => (await l.boundingBox())!.height;
  // The card has no button while its design is on show.
  const cardButton = page.locator('.sf-design-card__open');
  await expect(cardButton).toBeVisible();
  const normal = await height(cardButton);
  await show(page, 'Order page');
  await expect(pane(page).getByText('Your browser blocked the preview here. Open it in a new tab instead.')).toBeVisible();
  await expect(frame(page)).toHaveCount(0);
  await expect.poll(() => fort.running()).toEqual([]);
  await shot(page, 'web-preview-cookie', true);
  // As easy to press and to read as what is beside it.
  const textSize = (l: Locator) => l.evaluate((el) => getComputedStyle(el).fontSize);
  const tabButton = pane(page).locator('void-button').filter({ hasText: 'Open in new tab' });
  expect(await height(tabButton)).toBe(normal);
  expect(await textSize(pane(page).locator('.sf-design-view__note'))).toBe(await textSize(pane(page).locator('.sf-design-pane__title')));

  // Only what Chat does is shown here: Pylon itself must also let a tab open the address.
  fort.dropCookies = false;
  const button = pane(page).getByRole('button', { name: 'Open in new tab' });
  for (const launches of [2, 3]) {
    const [tab] = await Promise.all([context.waitForEvent('page'), button.click()]);
    await expect(tab.getByRole('heading')).toHaveText('Your order');
    expect(new URL(tab.url()).origin).toBe(fort.origin);
    expect(await tab.evaluate(() => window.opener)).toBeNull();
    expect(fort.launches).toHaveLength(launches);
    await tab.close();
  }
  expect(fort.leaks).toEqual([]);
  expect(new Set(fort.launches).size).toBe(3);
  expect(fort.calls.filter((c) => c === `POST ${ref}`)).toHaveLength(3);
});

test('without previews on this Fort the pane says so', async ({ page }) => {
  fort.refuse = 409;
  await start('Order page');
  await visit(page);
  await show(page, 'Order page');
  await expect(pane(page).getByText('Live web previews are not enabled on this Fort. Ask an admin to turn them on.')).toBeVisible();
  await expect(status(page)).toHaveText('Live');
  await expect(frame(page)).toHaveCount(0);
  await shot(page, 'web-preview-unavailable');
});

test('a page the reader has no access to any more looks ended', async ({ page }) => {
  fort.refuse = 403;
  await start('Order page');
  await visit(page);
  await show(page, 'Order page');
  await expect(pane(page).getByText('This page is no longer running.')).toBeVisible();
  await expect(status(page)).toHaveText('Ended');
  await expect(frame(page)).toHaveCount(0);
});
