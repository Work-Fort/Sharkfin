// Live designs against a real daemon: the card in the chat, the pane beside the conversation (above it on a phone),
// new revisions, several designs, the end, a lost connection and a revision that can't be shown.
import { test, expect, type Locator, type Page, type WebSocketRoute } from '@playwright/test';
import { mkdirSync } from 'fs';
import { join } from 'path';
import { archiveChannel, channelWith, drawnPng, request, type ViewerFile } from './image-viewer';
import { modelStand } from './model-files';
import { getConfig } from './scope-host';
import { installPreferences } from './host-bridges';

test.beforeEach(({ page }) => installPreferences(page));

const tokens = () => getConfig().designTokens[test.info().project.name]!;
const DESKTOP = { width: 1440, height: 900 };
const PHONE = { width: 390, height: 844 };
/** Set to a directory to get the pictures for the design review. */
const SHOTS = process.env.LIVE_DESIGN_SHOTS;

const stand = (lip: number): ViewerFile => ({ name: `stand-${lip}.stl`, mimeType: '', buffer: modelStand(lip) });
const BROKEN: ViewerFile = { name: 'broken.stl', mimeType: '', buffer: Buffer.from('solid broken\n  facet normal 0 0 1\n') };
const PAGE: ViewerFile = {
  name: 'order.html',
  mimeType: 'application/octet-stream',
  buffer: Buffer.from('<!DOCTYPE html><title>Order</title><body style="font:16px sans-serif;padding:2rem"><h1>Order page</h1><p>Two items.</p></body>'),
};

const channels: string[] = [];
test.afterAll(async () => {
  for (const channel of channels.splice(0)) await archiveChannel(getConfig(), channel);
});
async function newChannel(): Promise<string> {
  const { viewer, cad, pcb } = tokens();
  const channel = await channelWith(getConfig(), 'phone-stand', [viewer, cad, pcb]);
  channels.push(channel);
  return channel;
}

async function api(token: string, method: string, path: string, body: object): Promise<any> {
  const res = await fetch(`http://${getConfig().daemonAddr}/api/v1${path}`, {
    method,
    headers: { Authorization: `Bearer ${token}`, 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  });
  if (!res.ok) throw new Error(`${method} ${path}: ${res.status} ${await res.text()}`);
  return res.json();
}
async function upload(token: string, channel: string, f: ViewerFile): Promise<string> {
  const res = await fetch(`http://${getConfig().daemonAddr}/api/v1/channels/${channel}/attachments?filename=${f.name}`, {
    method: 'POST',
    headers: { Authorization: `Bearer ${token}`, 'Content-Type': f.mimeType },
    body: new Uint8Array(f.buffer),
  });
  if (!res.ok) throw new Error(`upload: ${res.status} ${await res.text()}`);
  return ((await res.json()) as { attachment: { id: string } }).attachment.id;
}
const start = async (token: string, channel: string, title: string, file: ViewerFile, body?: string): Promise<string> =>
  (await api(token, 'POST', '/live-designs', {
    channel, title, kind: 'artifact', attachment_id: await upload(token, channel, file), ...(body ? { message_body: body } : {}),
  })).id;
const publish = async (token: string, channel: string, id: string, file: ViewerFile) =>
  api(token, 'PATCH', `/live-designs/${id}`, { attachment_id: await upload(token, channel, file) });
const end = (token: string, id: string) => api(token, 'POST', `/live-designs/${id}/end`, {});

/** Opens the channel. The returned function cuts the connection, and keeps new ones from being made. */
async function open(page: Page, channel: string): Promise<() => Promise<void>> {
  let live: WebSocketRoute | undefined;
  let cut = false;
  await page.routeWebSocket(/\/ws$/, (ws) => {
    if (cut) return void ws.close();
    live = ws;
    ws.connectToServer();
  });
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${tokens().viewer}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  await expect(page.locator('void-compose-input')).toBeVisible();
  return async () => {
    cut = true;
    await live!.close();
  };
}

const card = (page: Page, title: string) => page.locator('.sf-design-card').filter({ hasText: title });
const pane = (page: Page) => page.locator('.sf-design-pane');
const viewer = (page: Page) => pane(page).locator('void-model-viewer');
const status = (page: Page) => pane(page).locator('.sf-design-pane__status');
const rendered = (page: Page) => expect(viewer(page)).toHaveAttribute('state', 'rendered', { timeout: 20_000 });
const box = async (l: Locator) => (await l.boundingBox())!;
const camera = (page: Page) => viewer(page).evaluate((el) => JSON.stringify((el as unknown as { camera: object }).camera));

/** Marks the 3D view's element and counts what it loads. */
const watchViewer = (page: Page) =>
  viewer(page).evaluate((el) => {
    const w = window as unknown as { kept: Element; loads: { x: number; y: number; z: number; triangles: number }[] };
    w.kept = el;
    w.loads = [];
    el.addEventListener('void-load', (e) => {
      const { size, triangles } = (e as CustomEvent).detail;
      w.loads.push({ ...size, triangles });
    });
  });
const loads = (page: Page) => page.evaluate(() => (window as unknown as { loads: unknown[] }).loads.length);
const sameViewer = (page: Page) =>
  viewer(page).evaluate((el) => (window as unknown as { kept: Element }).kept === el);

async function shot(page: Page, name: string): Promise<void> {
  if (!SHOTS) return;
  mkdirSync(SHOTS, { recursive: true });
  for (const scheme of ['dark', 'light'] as const) {
    await page.emulateMedia({ colorScheme: scheme });
    await page.waitForTimeout(400);
    await page.screenshot({ path: join(SHOTS, `${name}-${scheme}.png`) });
  }
}

test('LiveDesignPaneOpensFromCardUpdatesLiveAndPreservesView', async ({ page }) => {
  test.setTimeout(120_000);
  const { viewer: sam, cad, pcb } = tokens();
  const channel = await newChannel();
  await page.setViewportSize(DESKTOP);
  const disconnect = await open(page, channel);
  await request(getConfig(), sam, 'send_message', { channel, body: 'We need a phone stand for the front desk. It should hold a phone upright.' });

  // An ended design of before, a page.
  const order = await start(pcb, channel, 'Order page', PAGE);
  await end(pcb, order);
  const id = await start(cad, channel, 'Phone stand', stand(12), 'On it. I started a live design, so you can watch while I work.');

  await test.step('the card shows and the pane stays closed', async () => {
    await expect(card(page, 'Phone stand')).toContainText(`Live design by cad-agent-${test.info().project.name}`);
    await expect(card(page, 'Phone stand').locator('[data-icon=model]')).toBeVisible();
    await expect(card(page, 'Order page')).toContainText(/Ended at \d/);
    await expect(card(page, 'Order page').locator('[data-icon=page]')).toBeVisible();
    // The files are the pane's to show.
    await expect(page.locator('.sf-model')).toHaveCount(0);
    await page.waitForTimeout(500);
    await expect(pane(page)).toHaveCount(0);
  });

  await test.step('Open shows it beside the conversation', async () => {
    await card(page, 'Phone stand').getByRole('button', { name: 'Open' }).click();
    await rendered(page);
    await expect(status(page)).toHaveText('Live');
    await expect(card(page, 'Phone stand').getByRole('button', { name: 'Open' })).toHaveCount(0);
    const [p, chat, head, paneHead] = [
      await box(pane(page)), await box(page.locator('.sf-chat-col')), await box(page.locator('.sf-channel-view__head')),
      await box(pane(page).locator('.sf-design-view')),
    ];
    expect(p.x).toBeGreaterThanOrEqual(chat.x + chat.width - 1);
    expect(p.y).toBeCloseTo(head.y, 0);
    // Both headers are as high.
    expect(Math.abs(paneHead.y - (head.y + head.height))).toBeLessThanOrEqual(1);
  });

  await test.step('the hint goes with the first touch', async () => {
    const hint = pane(page).getByText('Drag to turn, scroll to zoom');
    await expect(hint).toBeVisible();
    const before = await camera(page);
    const v = await box(viewer(page));
    await page.mouse.move(v.x + v.width / 2, v.y + v.height / 2);
    await page.mouse.down();
    await page.mouse.move(v.x + v.width / 2 + 60, v.y + v.height / 2 + 20, { steps: 4 });
    await page.mouse.up();
    await expect(hint).toHaveCount(0);
    expect(await camera(page)).not.toBe(before);
  });

  await test.step('a new revision replaces the part and keeps the view', async () => {
    await watchViewer(page);
    const before = await camera(page);
    await publish(cad, channel, id, stand(16));
    await expect.poll(() => loads(page)).toBe(1);
    expect(await sameViewer(page)).toBe(true);
    expect(await camera(page)).toBe(before);
  });

  await test.step('a revision that fails leaves the last one, and only the owner hears of it', async () => {
    const before = await camera(page);
    const report = page.waitForRequest((r) => r.method() === 'POST' && r.url().endsWith(`/api/v1/live-designs/${id}/errors`));
    await publish(cad, channel, id, BROKEN);
    expect((await report).postDataJSON()).toMatchObject({ revision: 3 });
    await rendered(page);
    expect(await sameViewer(page)).toBe(true);
    expect(await camera(page)).toBe(before);
    // The good part was there all the time.
    await expect(viewer(page)).toHaveAttribute('data-failed', /./);
    expect(await loads(page)).toBe(1);
    await expect(pane(page).locator('[data-void-model-viewer=problem]')).toBeHidden();
    await expect(pane(page).getByRole('alert')).toHaveCount(0);
    await publish(cad, channel, id, stand(16));
    await expect.poll(() => loads(page)).toBe(2);
    await expect(viewer(page)).not.toHaveAttribute('data-failed');
  });

  await test.step('another design does not take the pane, and the title becomes a sorted menu', async () => {
    const board = await start(pcb, channel, 'Charger board', await drawnPng(page, 'board.png', 800, 500, 140));
    await expect(card(page, 'Charger board').getByRole('button', { name: 'Open' })).toBeVisible();
    await expect(pane(page).locator('.sf-design-pane__title')).toHaveText('Phone stand');
    expect(await sameViewer(page)).toBe(true);
    await pane(page).getByRole('button', { name: 'Phone stand' }).click();
    const rows = page.locator('.sf-design-menu__item');
    await expect(rows.locator('.sf-design-menu__title')).toHaveText(['Charger board', 'Phone stand', 'Order page']);
    await expect(rows.locator('.sf-design-menu__status')).toHaveText([/^Live, by pcb-agent/, /^Live, by cad-agent/, /^Ended at \d/]);
    await expect(rows.nth(1).locator('.sf-design-menu__check')).toBeVisible();
    await expect(page.locator('.sf-design-menu__check')).toHaveCount(1);
    // The selected row is a rounded box inside the menu's edge.
    const [list, row] = [await box(page.locator('.sf-design-menu__list')), await box(rows.nth(1))];
    expect(row.x - list.x).toBeGreaterThanOrEqual(4);
    expect(list.x + list.width - row.x - row.width).toBeGreaterThanOrEqual(4);
    expect(await rows.nth(1).evaluate((el) => parseFloat(getComputedStyle(el).borderTopLeftRadius))).toBeGreaterThan(0);
    await shot(page, 'desktop-menu');
    // Pick the picture, swap it, and go back.
    await rows.nth(0).click();
    const image = pane(page).locator('.sf-design-view__image');
    await expect(image).toBeVisible();
    const src = await image.getAttribute('src');
    await publish(pcb, channel, board, await drawnPng(page, 'board2.png', 800, 500, 200));
    await expect(image).not.toHaveAttribute('src', src!);
    // A model that can't be read does not take the picture away.
    const good = await image.getAttribute('src');
    const report = page.waitForRequest((r) => r.method() === 'POST' && r.url().endsWith(`/api/v1/live-designs/${board}/errors`));
    await publish(pcb, channel, board, BROKEN);
    await report;
    await expect(image).toBeVisible();
    await expect(image).toHaveAttribute('src', good!);
    await expect(viewer(page)).toHaveCount(0);
    await publish(pcb, channel, board, await drawnPng(page, 'board3.png', 800, 500, 260));
    await expect(image).not.toHaveAttribute('src', good!);
    await card(page, 'Order page').getByRole('button', { name: 'Open' }).click();
    await expect(pane(page).frameLocator('iframe').getByRole('heading', { name: 'Order page' })).toBeVisible();
    await expect(status(page)).toHaveText('Ended');
    await card(page, 'Phone stand').getByRole('button', { name: 'Open' }).click();
    await rendered(page);
  });

  await test.step('the dragged width stays after a reload', async () => {
    const before = await box(pane(page));
    const handle = await box(page.locator('.sf-design-handle'));
    await page.mouse.move(handle.x + handle.width / 2, handle.y + handle.height / 2);
    await page.mouse.down();
    await page.mouse.move(handle.x + handle.width / 2 + 150, handle.y + handle.height / 2, { steps: 5 });
    await page.mouse.up();
    const after = await box(pane(page));
    expect(after.width).toBeCloseTo(before.width - 150, 0);
    await page.reload();
    // Which design is open is not kept.
    await card(page, 'Phone stand').getByRole('button', { name: 'Open' }).click();
    await rendered(page);
    expect((await box(pane(page))).width).toBeCloseTo(after.width, 0);
    await expect(pane(page).getByText('Drag to turn')).toHaveCount(0);
  });

  await test.step('full screen and back keep the view', async () => {
    await watchViewer(page);
    await pane(page).getByRole('button', { name: 'Full screen', exact: true }).click();
    await expect.poll(async () => (await box(pane(page))).width).toBe(DESKTOP.width);
    await expect(status(page)).toHaveText('Live');
    await expect(status(page)).toBeVisible();
    await page.keyboard.press('Escape');
    await expect.poll(async () => (await box(pane(page))).width).toBeLessThan(DESKTOP.width);
    expect(await sameViewer(page)).toBe(true);
  });

  await test.step('on a phone it is above the conversation', async () => {
    await page.setViewportSize(PHONE);
    const list = page.locator('.sf-messages');
    await expect.poll(async () => (await box(pane(page))).width).toBe(PHONE.width);
    const [p, chat, input] = [await box(pane(page)), await box(list), await box(page.locator('void-compose-input'))];
    expect(p.y + p.height).toBeLessThanOrEqual(chat.y + 1);
    expect(input.y + input.height).toBeLessThanOrEqual(PHONE.height);
    for (const name of ['Full screen', 'Close']) {
      const b = await box(pane(page).getByRole('button', { name, exact: true }));
      expect(Math.min(b.width, b.height), name).toBeGreaterThanOrEqual(44);
    }
    // The keyboard: the design gives way, so that the message box stays in view.
    const keyboard = (height: number | null) =>
      page.evaluate((h) => {
        const vv = window.visualViewport!;
        if (h == null) delete (vv as unknown as { height?: number }).height;
        else Object.defineProperty(vv, 'height', { configurable: true, value: h });
        vv.dispatchEvent(new Event('resize'));
      }, height);
    await keyboard(500);
    await expect.poll(async () => (await box(pane(page))).height).toBeLessThan(p.height - 50);
    const typed = await box(page.locator('void-compose-input'));
    expect(typed.y + typed.height).toBeLessThanOrEqual(500);
    await expect(page.locator('.sf-msg').last()).toBeInViewport();
    await keyboard(null);
    await expect.poll(async () => (await box(pane(page))).height).toBeCloseTo(p.height, 0);

    await pane(page).getByRole('button', { name: 'Full screen', exact: true }).click();
    await expect.poll(async () => (await box(pane(page))).height).toBe(PHONE.height);
    await expect(pane(page).getByText('Phone stand')).toBeVisible();
    await expect(status(page)).toHaveText('Live');
    await expect(status(page)).toBeVisible();
    await expect(status(page).locator('.sf-design-dot[data-live]')).toBeVisible();
    await expect(pane(page).getByRole('button')).toHaveCount(1);
    await pane(page).getByRole('button', { name: 'Exit full screen' }).click();
    await page.setViewportSize(DESKTOP);
  });

  await test.step('Close closes it, and it opens again only from the card', async () => {
    await pane(page).getByRole('button', { name: 'Close', exact: true }).click();
    await expect(pane(page)).toHaveCount(0);
    await publish(cad, channel, id, stand(18));
    await page.waitForTimeout(300);
    await expect(pane(page)).toHaveCount(0);
    await card(page, 'Phone stand').getByRole('button', { name: 'Open' }).click();
    await rendered(page);
  });

  await test.step('an ended design keeps its last revision', async () => {
    await watchViewer(page);
    await end(cad, id);
    await expect(status(page)).toHaveText('Ended');
    await expect(card(page, 'Phone stand')).toContainText(/Ended at \d/);
    await rendered(page);
    expect(await sameViewer(page)).toBe(true);
  });

  await test.step('without a connection nothing looks live, and the last revision stays', async () => {
    await card(page, 'Charger board').getByRole('button', { name: 'Open' }).click();
    const image = pane(page).locator('.sf-design-view__image');
    await expect(image).toBeVisible();
    await expect(status(page)).toHaveText('Live');
    await disconnect();
    await expect(status(page)).toHaveText('Disconnected');
    await expect(page.locator('.sf-design-dot[data-live]')).toHaveCount(0);
    await expect(image).toBeVisible();
  });
});

test('a part that outgrows the view stays in it until the reader moves it, and then "Show all" brings it back', async ({ page, browser }) => {
  test.setTimeout(90_000);
  const { cad } = tokens();
  const channel = await newChannel();
  const id = await start(cad, channel, 'Phone stand', stand(12));
  await page.setViewportSize(DESKTOP);
  await open(page, channel);
  await card(page, 'Phone stand').getByRole('button', { name: 'Open' }).click();
  await rendered(page);
  const hint = pane(page).getByText('Drag to turn, scroll to zoom');
  const showAll = pane(page).getByRole('button', { name: 'Show all' });
  // The 3D view looks a moment after it has drawn.
  const settle = () => page.waitForTimeout(600);

  await test.step('nobody moved it: it is fitted again, above the hint', async () => {
    await watchViewer(page);
    const before = await camera(page);
    await publish(cad, channel, id, stand(240));
    await expect.poll(() => loads(page)).toBe(1);
    await settle();
    expect(await camera(page)).not.toBe(before);
    await expect(viewer(page)).not.toHaveAttribute('data-outside');
    await expect(showAll).toBeHidden();
    await expect(hint).toBeVisible();
  });

  await test.step('the reader moved it: the view stays, and the button fits the part', async () => {
    const v = await box(viewer(page));
    await page.mouse.move(v.x + v.width / 2, v.y + v.height / 2);
    await page.mouse.down();
    await page.mouse.move(v.x + v.width / 2 + 40, v.y + v.height / 2, { steps: 4 });
    await page.mouse.up();
    await expect(hint).toHaveCount(0);
    await settle();
    const before = await camera(page);
    await publish(cad, channel, id, stand(520));
    await expect(showAll).toBeVisible();
    expect(await camera(page)).toBe(before);
    await shot(page, 'desktop-show-all');
    await showAll.click();
    await expect(showAll).toBeHidden();
    // The button can go before the view has moved.
    await expect.poll(() => camera(page)).not.toBe(before);
    await shot(page, 'desktop-shown-all');
  });

  await test.step('on a phone the button is easy to hit', async () => {
    const context = await browser.newContext({ viewport: PHONE, hasTouch: true, isMobile: true, deviceScaleFactor: 2 });
    const phone = await context.newPage();
    await open(phone, channel);
    await card(phone, 'Phone stand').getByRole('button', { name: 'Open' }).tap();
    await rendered(phone);
    await viewer(phone).tap();
    await viewer(phone).evaluate((el) => {
      const view = el as unknown as { camera: { position: Record<'x' | 'y' | 'z', number>; target: Record<'x' | 'y' | 'z', number> } };
      const { position: p, target: t } = view.camera;
      view.camera = { ...view.camera, position: { x: (p.x + t.x) / 2, y: (p.y + t.y) / 2, z: (p.z + t.z) / 2 } };
    });
    const button = pane(phone).getByRole('button', { name: 'Show all' });
    await expect(button).toBeVisible();
    if (await phone.evaluate(() => matchMedia('(pointer: coarse)').matches)) expect((await box(button)).height).toBeGreaterThanOrEqual(44);
    await shot(phone, 'phone-show-all');
    await button.tap();
    await expect(button).toBeHidden();
    await context.close();
  });
});

test('an ended web page without a picture says so', async ({ page }) => {
  const { pcb } = tokens();
  const channel = await newChannel();
  await page.setViewportSize(DESKTOP);
  const { id } = await api(pcb, 'POST', '/live-designs', { channel, title: 'Order page', kind: 'web_preview', preview_ref: `prv-${channel}` });
  await end(pcb, id);
  await open(page, channel);
  await card(page, 'Order page').getByRole('button', { name: 'Open' }).click();
  await expect(pane(page).getByText('This page is no longer running.')).toBeVisible();
});

test('pictures for the design review', async ({ page, browser }) => {
  test.skip(!SHOTS, 'only with LIVE_DESIGN_SHOTS');
  const { viewer: sam, cad } = tokens();
  const channel = await newChannel();
  const say = (token: string, body: string) => request(getConfig(), token, 'send_message', { channel, body });
  await say(sam, 'We need a phone stand for the front desk. It should hold a phone upright.');
  const id = await start(cad, channel, 'Phone stand', stand(12), 'On it. I started a live design, so you can watch while I work.');
  await say(sam, 'Nice. Can you make the lip at the front a bit higher?');
  await say(cad, 'Yes, I am raising it from 12 to 16 mm now.');
  await page.setViewportSize(DESKTOP);
  await open(page, channel);
  await shot(page, 'desktop-closed');
  await card(page, 'Phone stand').getByRole('button', { name: 'Open' }).click();
  await rendered(page);
  await shot(page, 'desktop-single');
  await pane(page).getByRole('button', { name: 'Full screen', exact: true }).click();
  await shot(page, 'desktop-full');
  await page.keyboard.press('Escape');

  const context = await browser.newContext({ viewport: PHONE, hasTouch: true, isMobile: true, deviceScaleFactor: 2 });
  const phone = await context.newPage();
  await open(phone, channel);
  await card(phone, 'Phone stand').getByRole('button', { name: 'Open' }).tap();
  await rendered(phone);
  await shot(phone, 'phone');
  await pane(phone).getByRole('button', { name: 'Full screen', exact: true }).tap();
  await shot(phone, 'phone-full');
  await end(cad, id);
  await expect(status(phone)).toHaveText('Ended');
  await shot(phone, 'phone-full-ended');
  await pane(phone).getByRole('button', { name: 'Exit full screen' }).tap();
  await shot(phone, 'phone-ended');
  await expect(status(page)).toHaveText('Ended');
  await shot(page, 'desktop-ended');
  await context.close();
});
