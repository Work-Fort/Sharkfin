// Chat while it loads, mounted as in Scope: grey shapes from its first frame until the first
// messages are there, each in the place of what comes after it.
import { test, expect, type Page } from '@playwright/test';
import { mkdirSync } from 'fs';
import { join } from 'path';
import { archiveChannel, channelWith } from './image-viewer';
import { getConfig, openScopeHost } from './scope-host';

/** Set to a directory to save pictures of each state, in both color schemes. */
const SHOTS = process.env.LOADING_SHOTS;

async function shot(page: Page, name: string) {
  if (!SHOTS) return;
  mkdirSync(SHOTS, { recursive: true });
  for (const scheme of ['light', 'dark']) {
    await page.evaluate((s) => (document.documentElement.dataset.theme = s), scheme);
    await page.screenshot({ path: join(SHOTS, `${name}-${scheme}.png`), animations: 'disabled' });
  }
}

/** Holds back the server's answers to some requests until `release`. */
async function holdAnswers(page: Page) {
  const held = new Map<string, (() => void)[]>();
  const refs = new Map<string, string>();
  const open = new Set<string>();
  await page.routeWebSocket(/\/ws(\?|$)/, (ws) => {
    const server = ws.connectToServer();
    ws.onMessage((raw) => {
      const { type, ref } = JSON.parse(String(raw));
      if (ref) refs.set(ref, type);
      server.send(raw);
    });
    server.onMessage((raw) => {
      const type = refs.get(JSON.parse(String(raw)).ref) ?? '';
      if (!['capabilities', 'channel_list', 'history'].includes(type) || open.has(type)) return ws.send(raw);
      held.set(type, [...(held.get(type) ?? []), () => ws.send(raw)]);
    });
  });
  return {
    release(type: string) {
      open.add(type);
      for (const send of held.get(type) ?? []) send();
    },
  };
}

/** Counts the frames in which Chat's page or sidebar had nothing to see. */
async function countEmptyFrames(page: Page) {
  await page.addInitScript(() => {
    const w = window as unknown as { __empty: string[]; __frames: number };
    w.__empty = [];
    w.__frames = 0;
    const seen = (sel: string) => [...document.querySelectorAll(sel)].some(
        (el) => el.getBoundingClientRect().height > 0 && getComputedStyle(el.closest('.sf-messages__shapes') ?? el).opacity !== '0',
      );
    const look = () => {
      if (document.querySelector('#chat > *')) {
        w.__frames++;
        if (!seen('#chat .sf-shapes__message, #chat .sf-msg')) w.__empty.push('page');
        if (!seen('#sidebar .sf-sidebar-shapes, #sidebar [data-channel]')) w.__empty.push('sidebar');
      }
      requestAnimationFrame(look);
    };
    requestAnimationFrame(look);
  });
  return () =>
    page.evaluate(() => {
      const w = window as unknown as { __empty: string[]; __frames: number };
      return { empty: w.__empty, frames: w.__frames };
    });
}

/** A channel with a screenful of one-line messages, each from another sender than the one before. */
async function fullChannel(): Promise<string> {
  const config = getConfig();
  const channel = await channelWith(config, 'shapes', [config.aliceToken]);
  for (let i = 0; i < 24; i++) {
    const res = await fetch(`http://${config.daemonAddr}/api/v1/channels/${channel}/messages`, {
      method: 'POST',
      headers: { Authorization: `Bearer ${i % 2 ? config.aliceToken : config.adminToken}`, 'Content-Type': 'application/json' },
      body: JSON.stringify({ body: `Message ${i + 1}` }),
    });
    expect(res.ok).toBe(true);
  }
  return channel;
}

type Box = { x: number; y: number; width: number; height: number };
const boxes = (page: Page, selector: string): Promise<Box[]> =>
  page.locator(selector).evaluateAll((els) =>
    els.map((el) => {
      const { x, y, width, height } = el.getBoundingClientRect();
      return { x, y, width, height };
    }),
  );

function expectSamePlace(name: string, shape: Box | undefined, real: Box | undefined, sides: (keyof Box)[]) {
  expect(shape, `${name}: shape`).toBeTruthy();
  expect(real, `${name}: real`).toBeTruthy();
  for (const side of sides) {
    expect(Math.abs(shape![side] - real![side]), `${name} ${side}: shape ${shape![side]}, real ${real![side]}`).toBeLessThanOrEqual(1.5);
  }
}

for (const [width, height] of [[1440, 900], [390, 844]] as const) {
  test(`shapes stay until the first messages and lie where those come, ${width}px`, async ({ page }) => {
    const channel = await fullChannel();
    try {
      await page.setViewportSize({ width, height });
      // As Scope has it.
      await page.addInitScript(() => document.addEventListener('DOMContentLoaded', () => (document.documentElement.style.fontSize = '87.5%')));
      const emptyFrames = await countEmptyFrames(page);
      const answers = await holdAnswers(page);
      const opened = openScopeHost(page, { channel });

      // Connected, and waiting for the permissions.
      await expect(page.locator('#chat .sf-shapes__message')).toHaveCount(7);
      await expect(page.locator('#sidebar .sf-sidebar-shapes')).toHaveCount(1);
      await expect(page.getByRole('status').filter({ hasText: 'Loading Chat' })).toHaveCount(1);
      await shot(page, `loading-${width}`);
      const shapes = {
        line: await boxes(page, '#chat .sf-shapes > void-divider'),
        avatars: await boxes(page, '#chat .sf-shapes__avatar'),
        rows: await boxes(page, '#chat .sf-shapes__message'),
        names: await boxes(page, '#chat .sf-shapes__name'),
        texts: await boxes(page, '#chat .sf-shapes__text'),
        box: await boxes(page, '#chat .sf-shapes__composer > div'),
        filter: await boxes(page, '#sidebar .sf-sidebar-shapes__filter'),
        tabs: await boxes(page, '#sidebar .sf-sidebar-shapes__tabs'),
        pages: await boxes(page, '#sidebar .sf-sidebar-shapes__pages .sf-shapes__row'),
        footer: await boxes(page, '#sidebar .sf-sidebar-shapes__footer .sf-shapes__row'),
      };

      // Waiting for the channels, and then for the messages.
      answers.release('capabilities');
      await expect(page.locator('#chat .sf-channel-view, #chat .sf-shapes')).toHaveCount(1);
      await expect(page.locator('#chat .sf-shapes__message')).toHaveCount(7);
      answers.release('channel_list');
      await opened;
      await expect(page.locator('#sidebar .sf-sidebar-shapes')).toHaveCount(0);
      expect(await boxes(page, '#chat .sf-messages__shapes .sf-shapes__message')).toEqual(shapes.rows);
      await shot(page, `messages-loading-${width}`);

      answers.release('history');
      await expect(page.locator('#chat .sf-msg').last()).toBeVisible();
      await expect(page.locator('#chat .sf-shapes__message, .sf-loading-notice')).toHaveCount(0);
      await shot(page, `ready-${width}`);

      const { empty, frames } = await emptyFrames();
      expect(frames).toBeGreaterThan(5);
      expect(empty).toEqual([]);

      const last = async (selector: string) => (await boxes(page, selector)).at(-1);
      expectSamePlace('line', shapes.line[0], (await boxes(page, '#chat .sf-channel-view__head > void-divider'))[0], ['x', 'y', 'width']);
      expectSamePlace('avatar', shapes.avatars.at(-1), await last('#chat .sf-msg__avatar'), ['x', 'y', 'width', 'height']);
      expectSamePlace('avatar before', shapes.avatars.at(-2), (await boxes(page, '#chat .sf-msg__avatar')).at(-2), ['x', 'y']);
      expectSamePlace('name', shapes.names.at(-1), await last('#chat .sf-msg__header'), ['x', 'y', 'height']);
      expectSamePlace('text', shapes.texts.at(-1), await last('#chat .sf-msg__text'), ['x', 'y', 'height']);
      expectSamePlace('message box', shapes.box[0], await last('#chat void-compose-input'), ['x', 'y', 'width', 'height']);
      if (width > 640) {
        // With many channels (earlier specs leave some) the sidebar has scrolled down to the open one.
        await page.locator('#sidebar').evaluate((el) => (el.scrollTop = 0));
        expectSamePlace('filter', shapes.filter[0], await last('#sidebar .sf-sidebar__top void-input'), ['x', 'y', 'width', 'height']);
        expectSamePlace('first page', shapes.pages[0], (await boxes(page, '#sidebar .sf-sidebar__feed > a'))[0], ['x', 'y', 'height']);
        expectSamePlace('tabs', shapes.tabs[0], (await boxes(page, '#sidebar void-tabs-list'))[0], ['x', 'y', 'width', 'height']);
      }
    } finally {
      await archiveChannel(getConfig(), channel);
    }
  });
}

test('after 5 seconds a box on top of the shapes offers a reload', async ({ page }) => {
  for (const [width, height] of [[1440, 900], [390, 844]] as const) {
    await page.setViewportSize({ width, height });
    if (width === 1440) {
      await page.clock.install();
      await holdAnswers(page);
      void openScopeHost(page).catch(() => {}); // never gets to the messages
    }
    await expect(page.locator('#chat .sf-shapes__message')).toHaveCount(7);
    if (width === 1440) {
      await expect(page.getByRole('button', { name: 'Reload' })).toHaveCount(0);
      await page.clock.runFor(5_100);
    }
    await expect(page.getByRole('button', { name: 'Reload' })).toBeVisible();
    await shot(page, `slow-${width}`);
  }
  const reloaded = page.waitForRequest((r) => r.isNavigationRequest());
  await page.getByRole('button', { name: 'Reload' }).click();
  await reloaded;
});

test('the shapes pulse in step, and stand still for people who turned motion off', async ({ page }) => {
  await holdAnswers(page);
  void openScopeHost(page).catch(() => {});
  await expect(page.locator('#chat .sf-shapes__message')).toHaveCount(7);
  const starts = () =>
    page.evaluate(() => ['#chat', '#sidebar'].flatMap((s) => document.querySelector(s)!.getAnimations({ subtree: true }).map((a) => a.startTime)));
  // All from the start of the page, as Scope's shapes before them.
  expect((await starts()).length).toBeGreaterThan(40);
  expect(new Set(await starts())).toEqual(new Set([0]));
  await page.emulateMedia({ reducedMotion: 'reduce' });
  expect(await starts()).toEqual([]);
});
