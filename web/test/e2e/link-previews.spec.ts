// Cards of the links in messages, for an invented site: the page's socket gets the previews from here, so that no test
// reads a page from the internet. With LINK_PREVIEW_SHOTS_DIR set, it also saves pictures of them. Those can show a
// real page: LINK_PREVIEW_FIXTURE is then a folder outside the repository with preview.json, image and icon.
import { test, expect, type Page, type WebSocketRoute } from '@playwright/test';
import { existsSync, mkdirSync, readFileSync } from 'fs';
import { join } from 'path';
import { getConfig } from './scope-host';
import { png, request } from './files';
import { routeUntilClosed } from './route';

const SHOTS = process.env.LINK_PREVIEW_SHOTS_DIR;
const FIXTURE = process.env.LINK_PREVIEW_FIXTURE;
const SITE = 'https://bikes.example/';
const tokens = () => getConfig().everydayTokens[test.info().project.name]!;

type Preview = Record<string, string | number>;
const BIKE: Preview = {
  url: SITE, site_name: 'Bolt Bikes', title: 'The new city bike is here', theme_color: '#ff5a00', card_type: 'large',
  description: 'Light, quiet and ready for every season. Order now, ride next week.', image_width: 1200, image_height: 630, image_alt: 'A bike',
};
const NOTES: Preview = {
  url: 'https://notes.example/plan', site_name: 'Pixel Notes', title: 'How to plan a small game in four weeks', theme_color: '#16a34a',
  card_type: 'text', description: 'Start with one idea, cut it in half, and build that first.',
};

type State = { link_previews?: Preview[]; link_previews_pending?: boolean; link_previews_removed?: boolean };

/** Puts previews into what the server tells the page. `states` is by message ID. */
async function fakePreviews(page: Page) {
  const states = new Map<number, State>();
  const sockets = new Set<WebSocketRoute>();
  const removed: number[] = [];
  let holdImages = Promise.resolve();
  const withUrls = (id: number, state: State): State => ({
    ...state,
    ...(state.link_previews && {
      link_previews: state.link_previews.map((p, i) => {
        const base = `/api/v1/messages/${id}/link-previews/${i}`;
        return { ...p, icon_url: `${base}/icon`, ...(p.card_type === 'text' ? {} : { image_url: `${base}/image` }) };
      }),
    }),
  });
  const fill = (value: any): void => {
    if (!value || typeof value !== 'object') return;
    if (typeof value.id === 'number' && states.has(value.id)) Object.assign(value, withUrls(value.id, states.get(value.id)!));
    for (const v of Object.values(value)) fill(v);
  };
  await page.routeWebSocket(/\/ws(\?|$)/, (ws) => {
    sockets.add(ws);
    const server = ws.connectToServer();
    server.onMessage((raw) => {
      const msg = JSON.parse(String(raw));
      // What the server itself found at an address that doesn't exist.
      if (msg.type === 'message.link_previews') return;
      fill(msg.d);
      ws.send(JSON.stringify(msg));
    });
  });
  const files = {
    image: FIXTURE ? { contentType: 'image/jpeg', body: readFileSync(join(FIXTURE, 'image')) } : { contentType: 'image/png', body: (await png(page, 'i', 1200, 630, '#ff5a00')).buffer },
    icon: { contentType: 'image/png', body: FIXTURE && existsSync(join(FIXTURE, 'icon')) ? readFileSync(join(FIXTURE, 'icon')) : (await png(page, 'i', 64, 64, '#ffcc33')).buffer },
  };
  await routeUntilClosed(page, /\/link-previews(\/|$)/, async (route, req) => {
    const [, id, asset] = /messages\/(\d+)\/link-previews(?:\/\d+\/(image|icon))?/.exec(req.url())!;
    if (req.method() === 'DELETE') {
      removed.push(Number(id));
      await route.fulfill({ status: 204 });
      push(Number(id), { link_previews_removed: true });
      return;
    }
    await holdImages;
    await route.fulfill(files[asset as 'image' | 'icon']);
  });
  function push(id: number, state: State): void {
    states.set(id, state);
    const d = { channel, message_id: id, link_previews: [], ...withUrls(id, state) };
    for (const ws of sockets) ws.send(JSON.stringify({ type: 'message.link_previews', d }));
  }
  return { states, push, removed, holdImages: (until: Promise<void>) => void (holdImages = until) };
}

let channel: string;
const say = async (body: string, token = tokens().writer): Promise<number> => (await request('send_message', { channel, body }, token)).id;

test.beforeEach(async () => {
  channel = `links-${test.info().project.name}-${Date.now().toString(36)}`;
  await request('channel_create', { name: channel, public: true }, getConfig().adminToken);
  for (const t of Object.values(tokens())) await request('channel_join', { channel }, t);
});
// Other specs measure the sidebar, which these channels would make longer.
test.afterEach(async () => {
  await request('channel_archive', { channel }, getConfig().adminToken);
});

async function open(page: Page): Promise<void> {
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${tokens().reader}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  await expect(page.locator('.sf-msg').first()).toBeVisible();
}
const row = (page: Page, id: number) => page.locator(`.sf-msg[data-message-id="${id}"]`);
const topOf = (page: Page, id: number) => row(page, id).evaluate((el) => el.getBoundingClientRect().top);
const fromEnd = (page: Page) => page.locator('.sf-messages').evaluate((el) => el.scrollHeight - el.clientHeight - el.scrollTop);
const WORDS = 'some words that wrap when it is narrow '.repeat(8);

test('the messages in view stay where they are when a card comes above them', async ({ page }) => {
  await page.setViewportSize({ width: 1200, height: 600 });
  const fake = await fakePreviews(page);
  for (let i = 0; i < 4; i++) await say(`before ${i} ${WORDS}`);
  const link = await say(`${WORDS} ${SITE}`);
  const after: number[] = [];
  for (let i = 0; i < 14; i++) after.push(await say(`after ${i} ${WORDS}`));
  fake.states.set(link, { link_previews_pending: true });
  await open(page);
  await expect(row(page, link).locator('void-link-preview[loading]')).toBeAttached();

  // Out of view above, and cut off by the top edge.
  for (const [name, cutOff] of [['out of view', -40], ['cut off', 30]] as const) {
    fake.push(link, {});
    await expect(row(page, link).locator('void-link-preview')).toHaveCount(0);
    await row(page, link).hover({ trial: true });
    await page.mouse.move(0, 0);
    await page.locator('.sf-messages').evaluate((list, { id, px }) => {
      const r = list.querySelector(`[data-message-id="${id}"]`)!.getBoundingClientRect();
      list.scrollTop += r.bottom - px - list.getBoundingClientRect().top;
    }, { id: link, px: cutOff });
    await page.waitForTimeout(1200); // The reader has long stopped scrolling.
    const before = await topOf(page, after[1]!);
    fake.push(link, { link_previews: [BIKE] });
    await expect(row(page, link).locator('void-link-preview > img')).toBeAttached();
    await page.waitForTimeout(200);
    expect(Math.abs((await topOf(page, after[1]!)) - before), `${name}: card came`).toBeLessThanOrEqual(1);
    fake.push(link, {});
    await expect(row(page, link).locator('void-link-preview')).toHaveCount(0);
    await page.waitForTimeout(200);
    expect(Math.abs((await topOf(page, after[1]!)) - before), `${name}: card went`).toBeLessThanOrEqual(1);
  }
});

test('the list stays at its end when a card comes, and keeps its height while the picture loads', async ({ page }) => {
  await page.setViewportSize({ width: 1200, height: 600 });
  const fake = await fakePreviews(page);
  let release!: () => void;
  fake.holdImages(new Promise<void>((r) => (release = r)));
  for (let i = 0; i < 10; i++) await say(`before ${i} ${WORDS}`);
  const link = await say(SITE);
  await open(page);
  fake.push(link, { link_previews: [BIKE] });
  const card = row(page, link).locator('void-link-preview');
  await expect(card).toBeVisible();
  await expect.poll(() => fromEnd(page)).toBeLessThanOrEqual(1);
  const height = (await card.boundingBox())!.height;
  expect(height).toBeGreaterThan(300);
  release();
  await expect.poll(() => card.locator('> img').evaluate((el: HTMLImageElement) => el.naturalWidth)).toBeGreaterThan(0);
  expect((await card.boundingBox())!.height).toBe(height);
  expect(await fromEnd(page)).toBeLessThanOrEqual(1);
});

test('the author removes the preview from the menu of the message', async ({ page }) => {
  await page.setViewportSize({ width: 1200, height: 800 });
  const fake = await fakePreviews(page);
  const theirs = await say(SITE);
  const own = await say(`mine ${SITE}`, tokens().reader);
  for (const id of [theirs, own]) fake.states.set(id, { link_previews: [BIKE] });
  await open(page);
  const menu = async (id: number) => {
    await row(page, id).locator('.sf-msg__text').hover();
    await row(page, id).getByRole('button', { name: 'Reply options' }).click();
    await expect(page.getByRole('menuitem', { name: 'Message info' })).toBeVisible();
  };
  await menu(theirs);
  await expect(page.getByRole('menuitem', { name: 'Remove preview' })).toHaveCount(0);
  await page.keyboard.press('Escape');
  await menu(own);
  await page.getByRole('menuitem', { name: 'Remove preview' }).click();
  await expect(row(page, own).locator('void-link-preview')).toHaveCount(0);
  await expect(row(page, theirs).locator('void-link-preview')).toBeVisible();
  expect(fake.removed).toEqual([own]);
});

test('the switch under Image size hides the cards, and nothing is kept in the browser', async ({ page }) => {
  const fake = await fakePreviews(page);
  const link = await say(SITE);
  fake.states.set(link, { link_previews: [BIKE] });
  await open(page);
  await expect(page.locator('void-link-preview')).toBeVisible();
  await page.getByRole('button', { name: 'Settings', exact: true }).click();
  const rows = page.locator('void-tabs-content[value="preferences"] void-row');
  await expect(rows.nth(0)).toContainText('Image size');
  await expect(rows.nth(1)).toContainText('Show preview cards for links in messages, on this device.');
  const stored = () => page.evaluate(() => JSON.stringify([{ ...localStorage }, { ...sessionStorage }]));
  const before = await stored();
  await page.getByRole('switch', { name: 'Link previews' }).click();
  await expect(page.locator('void-link-preview')).toHaveCount(0);
  expect(await stored()).toBe(before);
});

test('no card is wider than its message on a phone', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  const fake = await fakePreviews(page);
  const link = await say(SITE);
  fake.states.set(link, { link_previews: [BIKE, NOTES] });
  await open(page);
  for (const card of await page.locator('void-link-preview').all()) {
    const box = (await card.boundingBox())!;
    const body = (await row(page, link).locator('.sf-msg__body').boundingBox())!;
    expect(box.x + box.width).toBeLessThanOrEqual(body.x + body.width + 0.5);
  }
  expect(await page.locator('.sf-messages').evaluate((el) => el.scrollWidth - el.clientWidth)).toBe(0);
});

test('pictures for the designer', async ({ page }) => {
  test.skip(!SHOTS, 'only when LINK_PREVIEW_SHOTS_DIR is set');
  test.setTimeout(120_000);
  mkdirSync(SHOTS!, { recursive: true });
  const main: Preview = FIXTURE ? JSON.parse(readFileSync(join(FIXTURE, 'preview.json'), 'utf8')) : BIKE;
  const fake = await fakePreviews(page);
  await say('What are we building next?');
  const own = await say(`We join this one: ${main.url}`, tokens().reader);
  fake.states.set(own, { link_previews: [main] });
  await say('Nice, that is enough time for a small one.');
  const shot = async (name: string) => {
    for (const theme of ['dark', 'light']) {
      await page.evaluate((t) => void (document.documentElement.dataset.theme = t), theme);
      await page.waitForTimeout(300);
      await page.screenshot({ path: join(SHOTS!, `${name}-${theme}.png`) });
    }
  };
  const loaded = () => expect.poll(() => page.locator('void-link-preview > img').evaluate((el: HTMLImageElement) => el.naturalWidth)).toBeGreaterThan(0);
  await page.setViewportSize({ width: 1440, height: 900 });
  await open(page);
  await loaded();
  const settings = page.getByRole('button', { name: 'Settings', exact: true });
  for (const size of ['Small', 'Large', 'Medium']) {
    await settings.click();
    await page.getByRole('radiogroup', { name: 'Image size' }).getByRole('radio', { name: size }).click();
    await page.keyboard.press('Escape');
    await page.mouse.move(700, 5);
    await shot(`1-${size.toLowerCase()}-1440`);
  }
  await settings.click();
  await shot('4-preferences');
  await page.keyboard.press('Escape');
  await row(page, own).locator('.sf-msg__text').hover();
  await row(page, own).getByRole('button', { name: 'Reply options' }).click();
  await expect(page.getByRole('menuitem', { name: 'Remove preview' })).toBeVisible();
  await shot('5-menu');
  await page.keyboard.press('Escape');
  await page.setViewportSize({ width: 390, height: 844 });
  await open(page);
  await loaded();
  await shot('2-medium-390');
  const text = await say(`A good read: ${NOTES.url}`);
  fake.push(text, { link_previews: [NOTES] });
  await page.setViewportSize({ width: 1440, height: 900 });
  await expect(row(page, text).locator('void-link-preview')).toBeVisible();
  await page.mouse.move(700, 5);
  await shot('3-text-only-1440');
});
