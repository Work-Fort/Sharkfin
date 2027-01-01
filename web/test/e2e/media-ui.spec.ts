// Attaching files in the composer and showing them in messages, against a real daemon.
import { test, expect, type Locator, type Page } from '@playwright/test';
import { readFileSync } from 'fs';
import { hideCameras } from './no-cameras';
import { routeUntilClosed } from './route';
import { getConfig } from './scope-host';
import { fixture, imageLoaded, png, post as postAs, request as requestAs, type TestFile } from './files';
import { drawnPng, expectViewerSaves, expireFirstDownloadLinks } from './image-viewer';
import { LONG_AUDIO, LONG_VIDEO, STEP, duration, expectPaused, focusedIn, loaded, pauseAt, position, pressPlay } from './seek-keys';

// These tests pick files with the paperclip; camera.spec.ts has its menu.
test.beforeEach(({ page }) => hideCameras(page));

const CLIP: TestFile = { name: 'clip.webm', mimeType: 'video/webm', buffer: fixture('clip.webm') };
const PORTRAIT: TestFile = { name: 'phone.webm', mimeType: 'video/webm', buffer: fixture('portrait.webm'), size: [1080, 1920] };
const H264: TestFile = { name: 'screen recording.mp4', mimeType: 'video/mp4', buffer: fixture('h264.mp4') };
const TONE: TestFile = { name: 'tone.mp3', mimeType: 'audio/mpeg', buffer: fixture('tone.mp3') };
/** 6.0 s of Opus: the last page's granule position less the pre-skip, (288312 - 312) / 48000. */
const VOICE: TestFile = { name: 'voice-clip.ogg', mimeType: 'audio/ogg', buffer: fixture('voice-clip.ogg') };

/** The user these tests run as. */
const userToken = () => getConfig().uploaderTokens[test.info().project.name]!;
/** Who posts the many files of the layout tests, so that they don't use up the other tests' uploads. */
const layoutToken = () => getConfig().uploaderTokens[`${test.info().project.name}-layout`]!;
/** Who posts the files of the playback and portrait tests, for the same reason. */
const playerToken = () => getConfig().uploaderTokens[`${test.info().project.name}-player`]!;
/** Who attaches as many files as a message takes, for the same reason. */
const multiToken = () => getConfig().uploaderTokens[`${test.info().project.name}-multi`]!;

const request = (type: string, d: object, token = userToken()) => requestAs(type, d, token);
const post = (channel: string, body: string, files: TestFile[], token = userToken()) => postAs(channel, body, files, token);

const created: string[] = [];
async function newChannel(): Promise<string> {
  const name = `files-${Date.now().toString(36)}-${created.length}`;
  await request('channel_create', { name, public: true }, getConfig().adminToken);
  await request('channel_join', { channel: name });
  await request('channel_join', { channel: name }, layoutToken());
  await request('channel_join', { channel: name }, playerToken());
  await request('channel_join', { channel: name }, multiToken());
  created.push(name);
  return name;
}

// Other specs measure the sidebar, which these channels would make longer than the window.
test.afterAll(async () => {
  for (const channel of created.splice(0)) {
    await request('channel_archive', { channel }, getConfig().adminToken);
  }
});

async function open(page: Page, channel: string, token = userToken()): Promise<void> {
  const { daemonAddr } = getConfig();
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${token}` });
  await page.goto(`http://${daemonAddr}/ui/?channel=${channel}`);
  await expect(page.locator('void-compose-input')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Attach files' })).toBeVisible();
}

async function pick(page: Page, files: TestFile[]): Promise<void> {
  const chooser = page.waitForEvent('filechooser');
  await page.getByRole('button', { name: 'Attach files' }).click();
  await (await chooser).setFiles(files);
}

/** Pastes into the composer, or drops on it, the way a browser reports it. */
async function transfer(page: Page, kind: 'paste' | 'drop', files: TestFile[], text?: string): Promise<void> {
  const input = files.map((f) => ({ name: f.name, type: f.mimeType, data: f.buffer.toString('base64') }));
  await page.locator('void-compose-input textarea').evaluate(
    (el, { kind, input, text }) => {
      const data = new DataTransfer();
      for (const f of input) {
        const bytes = Uint8Array.from(atob(f.data), (c) => c.charCodeAt(0));
        data.items.add(new File([bytes], f.name, { type: f.type }));
      }
      if (text) data.setData('text/plain', text);
      if (kind === 'paste') {
        el.dispatchEvent(new ClipboardEvent('paste', { clipboardData: data, bubbles: true, cancelable: true }));
        return;
      }
      for (const type of ['dragenter', 'dragover', 'drop']) {
        el.dispatchEvent(new DragEvent(type, { dataTransfer: data, bubbles: true, cancelable: true }));
      }
    },
    { kind, input, text },
  );
}

const tray = (page: Page) => page.locator('void-attachment-tray void-file-chip');
const sendButton = (page: Page) => page.locator('void-button[aria-label="Send message"]');
const lastMessage = (page: Page) => page.locator('.sf-msg').last();

async function send(page: Page, text: string): Promise<void> {
  await expect(sendButton(page)).not.toHaveAttribute('disabled');
  await page.locator('void-compose-input textarea').fill(text);
  await sendButton(page).click();
  await expect(tray(page)).toHaveCount(0);
  await expect(page.locator('.sf-msg').filter({ hasText: text })).toHaveCount(1);
}

test('picks, pastes and drops a file, and shows each after a reload', async ({ page }) => {
  await open(page, await newChannel());
  await pick(page, [await png(page, 'wide.png', 1600, 400)]);
  await send(page, 'picked');
  await transfer(page, 'paste', [await png(page, 'image.png', 800, 500)]);
  await expect(tray(page)).toContainText(/image-\d{4}-\d{2}-\d{2}/);
  await send(page, 'pasted');
  await transfer(page, 'drop', [{ name: 'notes.txt', mimeType: 'text/plain', buffer: Buffer.from('hello') }]);
  await send(page, 'dropped');

  for (const reload of [false, true]) {
    if (reload) await page.reload();
    const images = page.locator('.sf-msg void-image > img');
    await expect(images).toHaveCount(2);
    for (const img of await images.all()) await imageLoaded(img);
    await expect(images.first()).toHaveAttribute('alt', 'wide.png');
    // The newest message stays in view while the pictures load.
    await expect(lastMessage(page).getByRole('link', { name: 'Download notes.txt' })).toBeInViewport();
  }
});

test('takes one file per message when the server says so, however it comes', async ({ page }) => {
  const channel = await newChannel();
  await page.route('**/media/config', async (route) => {
    const response = await route.fetch();
    await route.fulfill({ response, json: { ...(await response.json()), max_attachments: 1 } });
  });
  await open(page, channel);
  const note = (name: string): TestFile => ({ name, mimeType: 'text/plain', buffer: Buffer.from(name) });
  const alert = page.locator('.sf-upload-error');
  const ways = {
    pick: (files: TestFile[]) => pick(page, files),
    paste: (files: TestFile[]) => transfer(page, 'paste', files),
    drop: (files: TestFile[]) => transfer(page, 'drop', files),
  };
  for (const [way, attach] of Object.entries(ways)) {
    await attach([note(`${way}-1.txt`), note(`${way}-2.txt`), note(`${way}-3.txt`)]);
    await expect(alert).toHaveText(new RegExp(`${way}-2.txt, ${way}-3.txt: You can attach one file per message\\.`));
    await expect(tray(page)).toHaveCount(1);
    await alert.getByRole('button', { name: 'Dismiss' }).click();

    await attach([note(`${way}-4.txt`)]);
    await expect(alert).toHaveText(new RegExp(`${way}-4.txt: You can attach one file per message\\.`));
    await expect(tray(page)).toHaveCount(1);
    await expect(tray(page)).toContainText(`${way}-1.txt`);

    // The next message has room again, and the reason goes with the one it was about.
    await send(page, `by ${way}`);
    await expect(alert).toHaveCount(0);
  }
  const { messages } = await request('history', { channel, limit: 5 });
  expect(messages.map((m: any) => m.attachments.length)).toEqual([1, 1, 1]);
});

test('ComposerAttachesMultipleImagesMatchingServerLimit', async ({ page }) => {
  const channel = await newChannel();
  await open(page, channel, multiToken());
  const { daemonAddr } = getConfig();
  const res = await fetch(`http://${daemonAddr}/api/v1/media/config`, { headers: { Authorization: `Bearer ${multiToken()}` } });
  const { max_attachments: limit } = (await res.json()) as { max_attachments: number };
  expect(limit).toBe(10);

  const shot = (name: string, i: number) => png(page, name, 320, 200, `hsl(${i * 36} 70% 50%)`);
  await pick(page, [await shot('picked-1.png', 0), await shot('picked-2.png', 1), await shot('picked-3.png', 2), await shot('picked-4.png', 3)]);
  await expect(tray(page)).toHaveCount(4);
  await transfer(page, 'drop', [await shot('dropped-1.png', 4), await shot('dropped-2.png', 5), await shot('dropped-3.png', 6)]);
  await expect(tray(page)).toHaveCount(7);
  // Screenshots are pasted one after another, all under the same name.
  for (const i of [7, 8]) {
    await transfer(page, 'paste', [await shot('image.png', i)]);
    await expect(tray(page)).toHaveCount(i + 1);
  }
  const alert = page.locator('.sf-upload-error');
  await expect(alert).toHaveCount(0);

  // One place left for two files: the first gets it.
  await transfer(page, 'drop', [await shot('last.png', 9), await shot('eleventh.png', 10)]);
  await expect(alert).toContainText(`eleventh.png: You can attach up to ${limit} files to a message.`);
  await expect(alert).not.toContainText('last.png');
  await expect(tray(page)).toHaveCount(limit);
  for (const [name, attach] of [
    ['more-picked.png', (f: TestFile) => pick(page, [f])],
    ['more-pasted.png', (f: TestFile) => transfer(page, 'paste', [f])],
  ] as const) {
    await attach(await shot(name, 10));
    await expect(alert).toContainText(`${name}: You can attach up to ${limit} files to a message.`);
    await expect(tray(page)).toHaveCount(limit);
  }

  // The files wrap in the tray, which scrolls rather than grow, with none over another.
  for (const width of [1280, 380]) {
    await page.setViewportSize({ width, height: 800 });
    const layout = await page.locator('void-attachment-tray').evaluate((el) => {
      const boxes = [...el.querySelectorAll('void-file-chip')].map((c) => c.getBoundingClientRect());
      const overlaps = boxes.flatMap((a, i) =>
        boxes.slice(i + 1).filter((b) => a.left < b.right - 1 && b.left < a.right - 1 && a.top < b.bottom - 1 && b.top < a.bottom - 1),
      );
      return { sideways: el.scrollWidth - el.clientWidth, height: el.getBoundingClientRect().height, overlaps: overlaps.length };
    });
    expect(layout.sideways, `${width}`).toBe(0);
    expect(layout.overlaps, `${width}`).toBe(0);
    expect(layout.height, `${width}`).toBeLessThanOrEqual(12 * REM);
  }
  await page.setViewportSize({ width: 1280, height: 800 });

  await send(page, 'all together');
  await expect(alert).toHaveCount(0);
  await expect(page.locator('.sf-msg')).toHaveCount(1);
  const images = lastMessage(page).locator('void-image > img');
  await expect(images).toHaveCount(limit);
  for (const img of await images.all()) await imageLoaded(img);
  await lastMessage(page).getByRole('button', { name: 'View image: picked-1.png' }).click();
  await expect(page.getByRole('dialog', { name: 'Image viewer' })).toContainText(`1 / ${limit}`);

  const { messages } = await request('history', { channel, limit: 5 });
  expect(messages).toHaveLength(1);
  expect(messages[0].attachments.map((a: any) => a.filename)).toEqual([
    'picked-1.png', 'picked-2.png', 'picked-3.png', 'picked-4.png',
    'dropped-1.png', 'dropped-2.png', 'dropped-3.png',
    expect.stringMatching(/^image-.*\.png$/), expect.stringMatching(/^image-.*\.png$/),
    'last.png',
  ]);
});

const REM = 16;
const BORDER = 2;
/** The size of a file's frame, and of the picture or video in it. */
async function sizes(file: Locator) {
  const frame = (await file.boundingBox())!;
  const media = (await file.locator('> :is(img, video)').boundingBox())!;
  return { frame, media };
}

test('keeps a preview small, in its own shape and easy to click', async ({ page }) => {
  // Wide enough beside the sidebar for 40% of the pane to be the 384px of wide.png.
  await page.setViewportSize({ width: 1224, height: 750 });
  const channel = await newChannel();
  await open(page, channel);
  const cases = [
    { name: 'screenshot.png', size: [1600, 1000], shown: [360, 225] },
    { name: 'square.png', size: [900, 900], shown: [225, 225] },
    { name: 'wide.png', size: [3000, 100], shown: [384, 13] },
    { name: 'tall.png', size: [100, 2400], shown: [9, 225] },
    { name: 'tiny.png', size: [8, 8], shown: [8, 8] },
    { name: 'small.png', size: [200, 120], shown: [200, 120] },
  ] as const;
  let release!: () => void;
  const held = new Promise<void>((r) => (release = r));
  await routeUntilClosed(page, /\/media\/(?!config)/, async (route) => {
    await held;
    await route.continue();
  });
  const imageOf = (name: string) => page.locator('void-image', { has: page.locator(`img[alt="${name}"]`) });
  const reserved = new Map<string, object>();
  for (const c of cases) {
    await post(channel, '', [await png(page, c.name, c.size[0], c.size[1])], layoutToken());
    const { width, height } = (await imageOf(c.name).boundingBox())!;
    reserved.set(c.name, { width, height });
  }
  release();
  for (const c of cases) {
    const image = imageOf(c.name);
    await image.scrollIntoViewIfNeeded();
    await imageLoaded(image.locator('> img'));
    await expect(image).not.toHaveAttribute('aria-busy');
    const { frame, media } = await sizes(image);
    expect({ width: frame.width, height: frame.height }, c.name).toEqual(reserved.get(c.name));
    expect(frame.width, c.name).toBeLessThanOrEqual(24 * REM + BORDER);
    expect(frame.height, c.name).toBeLessThanOrEqual(0.3 * 750 + BORDER);
    expect(Math.min(frame.width, frame.height), c.name).toBeGreaterThanOrEqual(32);
    // The picture is drawn whole in the box of its element.
    const scale = Math.min(media.width / c.size[0], media.height / c.size[1], 1);
    expect(Math.abs(c.size[0] * scale - c.shown[0]), c.name).toBeLessThanOrEqual(2);
    expect(Math.abs(c.size[1] * scale - c.shown[1]), c.name).toBeLessThanOrEqual(2);
  }
  await page.getByRole('button', { name: 'View image: wide.png' }).click();
  await expect(page.getByRole('dialog', { name: 'Image viewer' })).toBeVisible();
});

/** Posts a video and has the server report this size for it. */
async function postVideo(page: Page, channel: string, body: string, width: number, height: number): Promise<Locator> {
  videoSize = { width, height };
  await post(channel, body, [CLIP], layoutToken());
  const player = page.locator('.sf-msg').filter({ hasText: body }).locator('void-player');
  await expect(player).toBeVisible();
  return player;
}
let videoSize = { width: 0, height: 0 };

test('keeps a video small and in its own shape', async ({ page }) => {
  const channel = await newChannel();
  await page.routeWebSocket('**/ws', (ws) => {
    const server = ws.connectToServer();
    ws.onMessage((m) => server.send(m));
    server.onMessage((m) => {
      const msg = JSON.parse(String(m));
      for (const a of msg.d?.attachments ?? []) Object.assign(a, videoSize);
      ws.send(JSON.stringify(msg));
    });
  });
  // Only the space it gets is tested here, which must not wait for the file.
  await page.route(/\/media\/(?!config)/, () => {});
  await open(page, channel);
  for (const [body, size, shown] of [
    ['landscape', [1920, 1080], [480, 270]],
    ['square', [1000, 1000], [272, 272]],
    ['panorama', [2400, 400], [480, 80]],
    ['thumbnail', [320, 180], [320, 180]],
  ] as const) {
    const { frame, media } = await sizes(await postVideo(page, channel, body, size[0], size[1]));
    expect(frame.width, body).toBeLessThanOrEqual(30 * REM + BORDER);
    expect(frame.height, body).toBeLessThanOrEqual(17 * REM + BORDER);
    const scale = Math.min(media.width / size[0], media.height / size[1], 1);
    expect(Math.abs(size[0] * scale - shown[0]), body).toBeLessThanOrEqual(4);
    expect(Math.abs(size[1] * scale - shown[1]), body).toBeLessThanOrEqual(4);
  }
});

/** The least width at which WebKit has a seek bar (204) and Chromium its own full screen button (197). */
const CONTROLS_WIDTH = 204;

test('makes a portrait video wide enough for its controls', async ({ page }) => {
  const channel = await newChannel();
  let release!: () => void;
  const held = new Promise<void>((r) => (release = r));
  await routeUntilClosed(page, /\/media\/(?!config)/, async (route) => {
    await held;
    await route.continue();
  });
  await open(page, channel);
  await post(channel, 'from a phone', [PORTRAIT], playerToken());
  const player = lastMessage(page).locator('void-player');
  await expect(player).toBeVisible();
  const before = await sizes(player);
  expect(before.media.width).toBeGreaterThanOrEqual(CONTROLS_WIDTH);
  expect(Math.abs(before.frame.height - 24 * REM)).toBeLessThanOrEqual(BORDER);
  expect(before.media.width / before.media.height).toBeCloseTo(9 / 16, 2);

  release();
  await expect.poll(() => player.locator('video').evaluate((el: HTMLVideoElement) => el.videoHeight)).toBe(1920);
  expect(await sizes(player)).toEqual(before);

  // With other files it keeps that width, and the others stay small.
  await post(channel, 'the set', [await png(page, 'shot.png', 1600, 1000), PORTRAIT], playerToken());
  const msg = lastMessage(page);
  await expect(msg.locator('void-player')).toBeVisible();
  expect((await sizes(msg.locator('void-player'))).media.width).toBeGreaterThanOrEqual(CONTROLS_WIDTH);
  expect((await sizes(msg.locator('void-image'))).frame.height).toBeLessThanOrEqual(12 * REM + BORDER);
  await page.setViewportSize({ width: 380, height: 900 });
  expect((await sizes(msg.locator('void-player'))).media.width).toBeGreaterThanOrEqual(CONTROLS_WIDTH);
  expect(await page.locator('.sf-messages').evaluate((el) => el.scrollWidth - el.clientWidth)).toBe(0);
});

test('centers a very tall or tiny portrait video in a player wide enough for its controls', async ({ page }) => {
  const channel = await newChannel();
  await page.route(/\/media\/(?!config)/, () => {});
  await open(page, channel);
  for (const size of [[1080, 2400], [360, 1440], [90, 160]] as const) {
    const body = size.join(' by ');
    await post(channel, body, [{ ...PORTRAIT, size }], playerToken());
    const player = page.locator('.sf-msg').filter({ hasText: body }).locator('void-player');
    await expect(player).toBeVisible();
    const { frame, media } = await sizes(player);
    expect(media.width, body).toBeGreaterThanOrEqual(CONTROLS_WIDTH);
    expect(frame.width, body).toBeLessThanOrEqual(CONTROLS_WIDTH + 2 * BORDER);
    expect(frame.height, body).toBeLessThanOrEqual(24 * REM + BORDER);
    const fit = await player.locator('video').evaluate((el) => {
      const { objectFit, objectPosition } = getComputedStyle(el);
      return [objectFit, objectPosition];
    });
    expect(fit, body).toEqual(['contain', '50% 50%']);
  }
});

test('leaves space above and below every file', async ({ page }) => {
  const channel = await newChannel();
  const text: TestFile = { name: 'notes.txt', mimeType: 'text/plain', buffer: Buffer.from('hello') };
  const picture = await png(page, 'shot.png', 640, 400);
  for (const file of [picture, CLIP, TONE, text]) {
    await post(channel, `with text: ${file.name}`, [file], layoutToken());
    const { messages } = await request('history', { channel, limit: 1 });
    await request('reaction_add', { message_id: messages[0].id, emoji: '🎉' });
    await post(channel, '', [file], layoutToken());
  }
  await post(channel, 'the end', [], layoutToken());

  const gaps = () =>
    page.locator('.sf-msg').evaluateAll((rows) =>
      rows
        .filter((row) => row.querySelector('.sf-msg__files'))
        .map((row) => {
          const files = row.querySelector('.sf-msg__files')!.getBoundingClientRect();
          const box = (el?: Element | null) => el?.getBoundingClientRect();
          const above = box(row.querySelector('.sf-msg__text'))?.bottom ?? box(row.querySelector('.sf-msg__header'))?.bottom;
          const below = box(row.querySelector('.sf-msg__reactions'))?.top ?? row.getBoundingClientRect().bottom;
          return Math.min(files.top - (above ?? row.getBoundingClientRect().top), below - files.bottom);
        }),
    );
  await open(page, channel);
  await expect(page.locator('void-reaction')).toHaveCount(4);
  expect(await gaps()).toHaveLength(8);
  for (const gap of await gaps()) expect(gap).toBeGreaterThanOrEqual(8);

  await page.locator('.sf-sidebar__feed-item', { hasText: 'Latest feed' }).filter({ visible: true }).click();
  await expect(page.locator('.sf-msg', { hasText: `with text: ${TONE.name}` })).toBeVisible();
  expect((await gaps()).length).toBeGreaterThanOrEqual(8);
  for (const gap of await gaps()) expect(gap).toBeGreaterThanOrEqual(8);
});

test('shows several files as a wrapped row of small previews', async ({ page }) => {
  const channel = await newChannel();
  await open(page, channel);
  const files: TestFile[] = [];
  for (const [i, [w, h]] of [[1600, 1000], [600, 1200], [900, 900], [1200, 800]].entries()) {
    files.push(await png(page, `shot-${i}.png`, w!, h!));
  }
  await post(channel, 'the set', [...files, CLIP], layoutToken());
  const msg = lastMessage(page);
  await expect(msg.locator('void-image, void-player')).toHaveCount(5);
  for (const img of await msg.locator('void-image > img').all()) await imageLoaded(img);
  for (const width of [1280, 380]) {
    await page.setViewportSize({ width, height: 900 });
    const boxes = await Promise.all((await msg.locator('void-image, void-player').all()).map(async (f) => (await f.boundingBox())!));
    // Somewhat smaller than the 30% of the window's height that one image may have.
    for (const box of boxes) expect(box.height).toBeLessThanOrEqual(0.8 * 0.3 * 900 + BORDER);
    if (width === 1280) expect(boxes[1]!.y).toBe(boxes[0]!.y);
    expect(boxes.at(-1)!.y).toBeGreaterThan(boxes[0]!.y);
    expect(await page.locator('.sf-messages').evaluate((el) => el.scrollWidth - el.clientWidth)).toBe(0);
  }
});

test('fits a narrow window, and stays at the bottom while sizes are unknown', async ({ page }) => {
  await page.setViewportSize({ width: 380, height: 700 });
  const channel = await newChannel();
  await open(page, channel);
  // Posted through the API, so the video has no size.
  await post(channel, 'narrow', [await png(page, 'wide.png', 2000, 300), CLIP, TONE]);
  await page.reload();
  const msg = lastMessage(page);
  await expect(msg.locator('void-image, void-player')).toHaveCount(3);
  await expect.poll(() => msg.locator('audio').evaluate((el: HTMLMediaElement) => el.readyState)).toBeGreaterThan(0);
  const metrics = await page.locator('.sf-messages').evaluate((el) => ({
    sideways: el.scrollWidth - el.clientWidth,
    below: el.scrollHeight - el.clientHeight - el.scrollTop,
    outside: [...el.querySelectorAll('void-image, void-player')].filter(
      (m) => m.getBoundingClientRect().right > el.getBoundingClientRect().right,
    ).length,
  }));
  expect(metrics.sideways).toBe(0);
  expect(metrics.outside).toBe(0);
  expect(metrics.below).toBeLessThanOrEqual(1);
});

test('opens the images of a message as one gallery', async ({ page }) => {
  const channel = await newChannel();
  await open(page, channel);
  await post(channel, 'earlier', [await png(page, 'other.png', 50, 50)]);
  await post(channel, 'gallery', [await png(page, 'one.png', 600, 400), await png(page, 'two.png', 400, 600)]);
  const msg = page.locator('.sf-msg').filter({ hasText: 'gallery' });
  await msg.getByRole('button', { name: 'View image: one.png' }).click();
  const viewer = page.getByRole('dialog', { name: 'Image viewer' });
  await expect(viewer).toContainText('1 / 2');
  await page.keyboard.press('ArrowRight');
  await expect(viewer).toContainText('two.png');

  // A reaction gives the message a new object; the open gallery must survive it.
  const { messages } = await request('history', { channel, limit: 1 });
  await request('reaction_add', { message_id: messages[0].id, emoji: '🎉' });
  await expect(page.locator('void-reaction')).toHaveCount(1);
  await expect(viewer).toContainText('2 / 2');
  await page.keyboard.press('Escape');
  await expect(viewer).toBeHidden();
});

test.describe('the large view', () => {
  test('saves the original of each image of a gallery under its own name, also once its first link has expired', async ({ page }) => {
    await expireFirstDownloadLinks(page);
    const channel = await newChannel();
    await open(page, channel);
    const files = [
      await drawnPng(page, 'Straße am Fluss – 1.png', 640, 400, 200),
      await drawnPng(page, 'zwei.png', 400, 640, 20),
    ];
    await post(channel, 'two to save', files);
    await imageLoaded(lastMessage(page).locator('void-image > img').first());
    await expectViewerSaves(page, lastMessage(page), files);
  });

  test('shows who sent the picture, when, and the message text, only in the viewer', async ({ page }) => {
    const channel = await newChannel();
    await open(page, channel);
    const caption = 'The waterfall was the best part of the weekend.';
    await post(channel, caption, [await drawnPng(page, 'falls.png', 900, 600, 120)]);
    const msg = lastMessage(page);
    const frame = msg.locator('void-image');
    await imageLoaded(frame.locator('img'));
    // On the page they take no room and aren't read out a second time.
    for (const part of ['void-image-header', 'void-image-caption']) {
      await expect(frame.locator(part)).toBeHidden();
      expect(await frame.locator(part).evaluate((el) => el.getBoundingClientRect().height)).toBe(0);
    }
    const [frameHeight, imgHeight] = await frame.evaluate((el) => [el.getBoundingClientRect().height, el.querySelector('img')!.getBoundingClientRect().height]);
    expect(frameHeight - imgHeight).toBeLessThanOrEqual(BORDER);
    await expect(page.getByText(caption, { exact: true }).filter({ visible: true })).toHaveCount(1);

    await msg.getByRole('button', { name: 'View image: falls.png' }).click();
    const viewer = page.getByRole('dialog', { name: 'Image viewer' });
    const header = viewer.locator('void-image-header');
    await expect(header).toBeVisible();
    await expect(header).toContainText(/uploader-\w+/);
    await expect(header.locator('time')).toHaveText(/^Today at \d/);
    await expect(header.locator('void-avatar')).toBeVisible();
    await expect(viewer.locator('void-image-caption')).toHaveText(caption);
    // The header sits above the picture, the caption below it.
    const [h, img, c] = await Promise.all(
      [header, viewer.locator('.void-lightbox-viewer-stage img'), viewer.locator('void-image-caption')].map(async (l) => (await l.boundingBox())!),
    );
    expect(h.y + h.height).toBeLessThanOrEqual(img.y);
    expect(c.y).toBeGreaterThanOrEqual(img.y + img.height);
    await page.keyboard.press('Escape');
    await expect(viewer).toBeHidden();
    await expect(frame.locator('void-image-header')).toBeHidden();
  });

  test('cuts a long message text short under the picture', async ({ page }) => {
    const channel = await newChannel();
    await open(page, channel);
    const text = Array.from({ length: 40 }, (_, i) => `Sentence **number ${i + 1}** of a \`message\` for @someone that goes on and on.`).join(' ');
    await post(channel, text, [await drawnPng(page, 'long.png', 600, 400, 300)]);
    await lastMessage(page).getByRole('button', { name: 'View image: long.png' }).click();
    const caption = page.getByRole('dialog', { name: 'Image viewer' }).locator('void-image-caption');
    await expect(caption).toBeVisible();
    await expect(caption.locator('strong').first()).toHaveText('number 1');
    await expect(caption).not.toContainText('**');
    const lines = await caption.evaluate((el) => {
      const text = el.firstElementChild!;
      return text.getBoundingClientRect().height / parseFloat(getComputedStyle(text).lineHeight);
    });
    expect(lines).toBeGreaterThan(1);
    expect(lines).toBeLessThanOrEqual(3.05);
    await page.keyboard.press('Escape');
  });
});

test('refuses files it cannot send and says why', async ({ page }) => {
  await open(page, await newChannel());
  await page.evaluate(() => {
    const data = new DataTransfer();
    data.items.add(new File([new Uint8Array(50 * 1024 * 1024 + 1)], 'huge.bin'));
    data.items.add(new File([], 'empty.txt'));
    data.items.add(new File(['ok'], 'fine.txt'));
    document
      .querySelector('void-compose-input textarea')!
      .dispatchEvent(new DragEvent('drop', { dataTransfer: data, bubbles: true, cancelable: true }));
  });
  const alert = page.locator('.sf-upload-error');
  await expect(alert).toContainText('huge.bin: This file is too large. The limit is 50 MB.');
  await expect(alert).toContainText('empty.txt: This file is empty.');
  await expect(tray(page)).toHaveCount(1);
  await page.getByRole('button', { name: 'Remove fine.txt' }).click();
  await expect(tray(page)).toHaveCount(0);
});

test('a drop without files does nothing, and pasted text stays text', async ({ page }) => {
  await open(page, await newChannel());
  // What the desktop app reported: a drag that says it has files, and a drop with none.
  const dragging = await page.locator('void-compose-input textarea').evaluate((el) => {
    const zone = el.closest('void-dropzone')!;
    const fire = (type: string) => {
      const e = new DragEvent(type, { bubbles: true, cancelable: true });
      const data = { types: ['Files'], files: [], items: [], dropEffect: 'none' };
      Object.defineProperty(e, 'dataTransfer', { value: data });
      el.dispatchEvent(e);
    };
    fire('dragenter');
    fire('dragover');
    const during = zone.hasAttribute('dragging');
    fire('drop');
    return [during, zone.hasAttribute('dragging')];
  });
  expect(dragging).toEqual([true, false]);
  await expect(tray(page)).toHaveCount(0);
  await expect(page.locator('.sf-upload-error')).toHaveCount(0);

  const { daemonAddr } = getConfig();
  await transfer(page, 'paste', [], `http://${daemonAddr}/ui/?channel=lounge&seq=1`);
  await expect(page.locator('void-compose-input textarea')).toHaveValue(/#lounge#1/);
  await expect(tray(page)).toHaveCount(0);
});

test('keeps Send off until the server has stored the file, and retries a failed upload', async ({ page }) => {
  await open(page, await newChannel());
  let release!: () => void;
  const stored = new Promise<void>((r) => (release = r));
  let attempts = 0;
  await routeUntilClosed(page, '**/attachments?*', async (route) => {
    if (++attempts === 1) return route.fulfill({ status: 504, contentType: 'text/html', body: '<h1>Gateway Timeout</h1>' });
    await stored;
    await route.continue();
  });
  await pick(page, [{ name: 'fw v2.bin', mimeType: 'application/octet-stream', buffer: Buffer.alloc(2048, 7) }]);
  await expect(tray(page)).toContainText('The upload took too long.');
  await expect(tray(page)).not.toContainText('Gateway');
  await expect(sendButton(page)).toHaveAttribute('disabled');

  await page.getByRole('button', { name: 'Retry fw v2.bin' }).click();
  await expect(tray(page)).not.toContainText('too long');
  // The text is kept: Enter must not send while a file isn't ready.
  await page.locator('void-compose-input textarea').fill('firmware');
  await page.keyboard.press('Enter');
  await expect(page.locator('void-compose-input textarea')).toHaveValue('firmware');
  await expect(page.locator('.sf-msg')).toHaveCount(0);
  release();
  await send(page, 'firmware');
});

test('sends files without text', async ({ page }) => {
  await open(page, await newChannel());
  const textarea = page.locator('void-compose-input textarea');
  await textarea.focus();
  await page.keyboard.press('Enter');
  await pick(page, [await png(page, 'alone.png', 300, 200)]);
  await expect(page.locator('void-compose-input')).toHaveAttribute('allow-empty');
  await textarea.focus();
  await page.keyboard.press('Enter');
  await expect(tray(page)).toHaveCount(0);
  await expect(page.locator('.sf-msg')).toHaveCount(1);
  await imageLoaded(lastMessage(page).locator('void-image > img'));
  await expect(lastMessage(page).locator('.sf-msg__text')).toHaveCount(0);
  await expect(page.locator('void-compose-input')).not.toHaveAttribute('allow-empty');
});

test('downloads any file unchanged under its own name, and never renders it', async ({ page }) => {
  const channel = await newChannel();
  await open(page, channel);
  const files: TestFile[] = [
    { name: 'Überblick 2026 – final.pdf', mimeType: 'application/pdf', buffer: Buffer.from('%PDF-1.4\n%âãÏÓ\n', 'latin1') },
    { name: 'firmware v1.2.bin', mimeType: 'application/octet-stream', buffer: Buffer.from([...Array(512).keys()].map((n) => n % 256)) },
    { name: 'archive.zip', mimeType: 'application/zip', buffer: Buffer.from('504b0506000000000000000000000000000000000000', 'hex') },
    { name: 'LICENSE', mimeType: '', buffer: Buffer.from('no extension') },
    { name: 'page.html', mimeType: 'text/html', buffer: Buffer.from('<script>document.title="pwned"</script>') },
    { name: 'logo.svg', mimeType: 'image/svg+xml', buffer: Buffer.from('<svg xmlns="http://www.w3.org/2000/svg"><script>document.title="pwned"</script></svg>') },
    { name: 'clip.mov', mimeType: 'video/quicktime', buffer: Buffer.from('000000146674797071742020000000007174202000000008776964650000000c6d64617400000000', 'hex') },
  ];
  await post(channel, 'all sorts', files);
  const msg = lastMessage(page);
  await expect(msg.locator('void-file-chip')).toHaveCount(files.length);
  await expect(msg.locator('void-image, void-player')).toHaveCount(0);
  const url = page.url();
  for (const file of files) {
    const started = page.waitForEvent('download');
    await msg.getByLabel(`Download ${file.name}`, { exact: true }).click();
    const download = await started;
    expect(download.suggestedFilename()).toBe(file.name);
    expect(readFileSync(await download.path()).equals(file.buffer)).toBe(true);
  }
  expect(page.url()).toBe(url);
  expect(await page.title()).not.toContain('pwned');
});

for (const file of [CLIP, H264, TONE, VOICE]) {
  test(`plays and seeks ${file.name}, through an expiring and a dead link`, async ({ page }) => {
    const channel = await newChannel();
    await post(channel, 'listen', [file], playerToken());

    // The server signs links for an hour. Hand the page one that is about to expire instead, then one that
    // stops working: its own replies to attachment_urls stay real.
    let dead = false;
    await page.routeWebSocket('**/ws', (ws) => {
      const server = ws.connectToServer();
      ws.onMessage((m) => server.send(m));
      server.onMessage((m) => {
        const msg = JSON.parse(String(m));
        for (const entry of msg.d?.messages ?? []) {
          for (const a of entry.attachments ?? []) {
            a.url += '&old=1';
            a.url_expires_at = new Date(Date.now() + 33_000).toISOString();
          }
        }
        ws.send(JSON.stringify(msg));
      });
    });
    await routeUntilClosed(page, '**/media/*old=1*', (route) => (dead ? route.fulfill({ status: 403 }) : route.continue()));

    await open(page, channel);
    const media = page.locator('void-player > :is(audio, video)');
    const playable = await media.evaluate((el: HTMLMediaElement, type) => el.canPlayType(type) !== '', file.mimeType);
    const codecs = file === H264 ? await media.evaluate((el: HTMLMediaElement) => el.canPlayType('video/mp4; codecs="avc1.42E01E"') !== '') : true;
    test.skip(!playable || !codecs, 'this browser build has no codec for it');

    await expect(media).toHaveAttribute('aria-label', file.name);
    await expect.poll(() => media.evaluate((el: HTMLMediaElement) => el.readyState)).toBeGreaterThan(0);
    const ended = await media.evaluate(async (el: HTMLMediaElement) => {
      (window as any).player = el;
      el.muted = true;
      el.currentTime = 5;
      await el.play();
      return el.ended;
    });
    expect(ended).toBe(false);
    dead = true;
    await expect(media).not.toHaveAttribute('src', /old=1/, { timeout: 10_000 });
    await expect
      .poll(() =>
        media.evaluate((el: HTMLMediaElement) => [
          el === (window as any).player,
          !el.paused || el.ended,
          el.currentTime >= 5,
        ]),
      )
      .toEqual([true, true, true]);
    await media.evaluate((el: HTMLMediaElement) => {
      el.pause();
      el.currentTime = 2;
    });
    await expect.poll(() => media.evaluate((el: HTMLMediaElement) => !el.seeking && Math.round(el.currentTime))).toBe(2);
  });
}

const skipWithoutOgg = async (page: Page) =>
  test.skip(
    !(await page.evaluate(() => new Audio().canPlayType('audio/ogg; codecs="opus"') !== '')),
    'this browser build has no codec for it',
  );

test('shows the true length of a voice clip before it plays', async ({ page }) => {
  const channel = await newChannel();
  await post(channel, 'listen', [VOICE], playerToken());
  await open(page, channel);
  await skipWithoutOgg(page);
  const audio = page.locator('void-player > audio');
  await expect.poll(() => audio.evaluate((el: HTMLMediaElement) => el.readyState)).toBeGreaterThan(0);
  const length = () => audio.evaluate((el: HTMLMediaElement) => Math.abs(el.duration - 6));
  await expect.poll(length).toBeLessThanOrEqual(0.2);
  expect(await audio.evaluate((el: HTMLMediaElement) => [el.paused, el.currentTime])).toEqual([true, 0]);
});

test('downloads a voice clip only once it is near the visible part of the list', async ({ page }) => {
  const channel = await newChannel();
  await post(channel, 'far up', [VOICE], playerToken());
  for (let i = 0; i < 12; i++) await post(channel, Array(12).fill(`line ${i}`).join('\n\n'), []);
  await post(channel, 'at the end', [VOICE], playerToken());
  await open(page, channel);
  await skipWithoutOgg(page);
  const audio = page.locator('void-player > audio');
  await expect(audio).toHaveCount(2);
  const ready = (i: number) => audio.nth(i).evaluate((el: HTMLMediaElement) => el.readyState);
  await expect.poll(() => ready(1)).toBeGreaterThan(0);
  expect(await ready(0)).toBe(0);
  await audio.first().scrollIntoViewIfNeeded();
  await expect.poll(() => ready(0)).toBeGreaterThan(0);
});

for (const kind of ['image', 'video', 'audio'] as const) {
  test(`gives up on a file that never loads, and can try again: ${kind}`, async ({ page }) => {
    const channel = await newChannel();
    await open(page, channel);
    const file = kind === 'image' ? await png(page, 'lost.png', 300, 200) : kind === 'video' ? CLIP : TONE;
    if (kind !== 'image') {
      const playable = await page.evaluate(
        ([tag, type]) => (document.createElement(tag!) as HTMLMediaElement).canPlayType(type!) !== '',
        [kind, file.mimeType],
      );
      test.skip(!playable, 'this browser build has no codec for it');
    }
    let requests = 0;
    let broken = true;
    await routeUntilClosed(page, '**/media/**', (route) => {
      requests++;
      return broken ? route.fulfill({ status: 403 }) : route.continue();
    });
    await post(channel, 'broken', [file], playerToken());
    const msg = lastMessage(page);
    await expect(msg).toContainText(/couldn't be (loaded|played here)\./);
    await page.waitForTimeout(1500);
    expect(requests).toBeLessThanOrEqual(4);

    // Still broken: trying again asks the server again, and gives up again.
    const before = requests;
    await msg.getByText('Try again').click();
    await expect.poll(() => requests).toBeGreaterThan(before);
    await expect(msg).toContainText(/couldn't be (loaded|played here)\./);
    await page.waitForTimeout(1500);
    expect(requests).toBeLessThanOrEqual(before + 4);

    broken = false;
    const failed = requests;
    await msg.getByText('Try again').click();
    if (kind === 'image') await imageLoaded(msg.locator('void-image > img'));
    else {
      const media = msg.locator('void-player > :is(audio, video)');
      await expect.poll(() => media.evaluate((el: HTMLMediaElement) => el.readyState)).toBeGreaterThan(0);
    }
    expect(requests).toBeGreaterThan(failed);
    await expect(msg).not.toContainText("couldn't be");
  });
}

// Commands from outside the page: media keys, and desktop tools such as dictation apps, reach a page's players
// through the Media Session API. Chat claims the Media Session only while a clip plays or waits for the "play" that
// resumes it after a "pause" from outside; a clip that is merely shown offers nothing to the desktop.
test.describe('commands from outside the page', () => {
  /** Who posts the clips of these tests, so that they don't use up the other tests' uploads. */
  const remoteToken = () => getConfig().uploaderTokens[`${test.info().project.name}-remote`]!;
  type Action = 'play' | 'pause' | 'stop';

  /**
   * Keeps the handlers the page registers, so a test can call them like the browser would.
   *
   * It wraps `MediaSession.prototype.setActionHandler`, not the method on the `navigator.mediaSession` object the init
   * script sees: WebKit doesn't keep that JS object alive when only its own property points back to it, so after a
   * garbage collection `navigator.mediaSession` hands the page a new object without the wrapper and the page's
   * handlers would go to the browser unseen.
   *
   * It also counts every `playbackState` the page writes (`__remoteStateWrites`, the last in `__remoteLastState`), so a
   * test tells Chat's writes apart from the browser's own: WebKit sets `playbackState` to "paused" by itself when an
   * unplayed clip loads in a channel shown again, without the page writing anything.
   */
  async function catchHandlers(page: Page): Promise<void> {
    await page.addInitScript(() => {
      const handlers: Record<string, ((d: object) => void) | null> = {};
      const w = window as any;
      w.__remote = handlers;
      w.__remoteCalls = 0;
      w.__remoteStateWrites = 0;
      w.__remoteLastState = null;
      if (typeof MediaSession === 'undefined') return;
      const original = MediaSession.prototype.setActionHandler;
      MediaSession.prototype.setActionHandler = function (action, handler) {
        w.__remoteCalls++;
        handlers[action] = handler as ((d: object) => void) | null;
        original.call(this, action, handler);
      };
      const state = Object.getOwnPropertyDescriptor(MediaSession.prototype, 'playbackState');
      if (!state?.set || !state.get) return;
      Object.defineProperty(MediaSession.prototype, 'playbackState', {
        ...state,
        set(value: MediaSessionPlaybackState) {
          w.__remoteStateWrites++;
          w.__remoteLastState = value;
          state.set!.call(this, value);
        },
      });
    });
  }

  /** What Chat has done to the Media Session so far: its `setActionHandler` calls and `playbackState` writes. */
  const writes = (page: Page) =>
    page.evaluate(() => {
      const w = window as any;
      return { calls: w.__remoteCalls as number, states: w.__remoteStateWrites as number, last: w.__remoteLastState as string | null };
    });
  /** Forgets what Chat has done so far, so a test counts only what comes next. */
  const resetWrites = (page: Page) =>
    page.evaluate(() => {
      const w = window as any;
      w.__remoteCalls = 0;
      w.__remoteStateWrites = 0;
      w.__remoteLastState = null;
    });
  /**
   * The `playbackState` the browser reports while Chat has left the Media Session alone. Chromium keeps "none"; WebKit
   * reports "paused" by itself once an unplayed clip loads in a channel shown again (#sharkfin#1099), which Scope
   * handles at the desktop (MPRIS) layer. Either way, Chat wrote nothing: the tests check that with `writes`.
   */
  const idleStates = () => (test.info().project.name === 'webkit' ? ['none', 'paused'] : ['none']);

  const handler = (page: Page, action: Action) =>
    page.evaluate((a) => typeof (window as any).__remote[a] === 'function', action);

  /** Chat has let go of the Media Session: none of its handlers, and nothing playing for the browser to offer. */
  async function released(page: Page): Promise<void> {
    for (const a of ['play', 'pause', 'stop'] as const) expect(await handler(page, a), `a handler for "${a}"`).toBe(false);
    expect(await page.evaluate(() => navigator.mediaSession?.playbackState ?? 'none')).toBe('none');
  }

  /** Calls a handler the way the browser does for a command from outside. */
  async function command(page: Page, action: Action): Promise<void> {
    expect(await handler(page, action), `a handler for "${action}"`).toBe(true);
    await page.evaluate((a) => (window as any).__remote[a]({ action: a }), action);
  }

  async function channelWith(files: TestFile[]): Promise<string> {
    const { adminToken } = getConfig();
    const name = `remote-${Date.now().toString(36)}-${created.length}`;
    await request('channel_create', { name, public: true }, adminToken);
    await request('channel_join', { channel: name });
    await request('channel_join', { channel: name }, remoteToken());
    created.push(name);
    if (files.length) await post(name, 'watch', files, remoteToken());
    else await request('send_message', { channel: name, body: 'nothing to play here' }, remoteToken());
    return name;
  }

  async function switchTo(page: Page, channel: string): Promise<void> {
    await page.locator('void-list-item').filter({ has: page.locator('.sf-channel__name', { hasText: channel }) }).first().click();
    await expect(page).toHaveURL(new RegExp(`channel=${channel}`));
  }

  for (const file of [CLIP, TONE]) {
    const kind = file === CLIP ? 'video' : 'audio';

    test.describe(kind, () => {
      let channel: string;
      let other: string;
      test.beforeAll(async () => {
        channel = await channelWith([file]);
        other = await channelWith([]);
      });

      /** Opens the channel with the clip, from another channel, the way it happens in Scope. */
      async function show(page: Page): Promise<Locator> {
        await catchHandlers(page);
        await open(page, other);
        await switchTo(page, channel);
        const media = page.locator(`void-player > ${kind}`);
        await expect(media).toHaveCount(1);
        const playable = await media.evaluate((el: HTMLMediaElement, type) => el.canPlayType(type) !== '', file.mimeType);
        test.skip(!playable, 'this browser build has no codec for it');
        await expect.poll(() => media.evaluate((el: HTMLMediaElement) => el.readyState)).toBeGreaterThan(0);
        await media.evaluate((el: HTMLMediaElement) => {
          el.muted = true;
        });
        return media;
      }

      const paused = (media: Locator) => media.evaluate((el: HTMLMediaElement) => el.paused);
      /** What the person does: their own play and pause. */
      const play = (media: Locator) => media.evaluate((el: HTMLMediaElement) => el.play());
      const pause = (media: Locator) => media.evaluate((el: HTMLMediaElement) => el.pause());
      const playing = async (media: Locator) => {
        await play(media);
        await expect.poll(() => paused(media)).toBe(false);
      };
      /** Gives a wrongly started clip the time to show it. */
      const staysPaused = async (media: Locator) => {
        await media.page().waitForTimeout(500);
        expect(await paused(media)).toBe(true);
      };

      test('leaves the Media Session alone for a clip that is only shown, also in a channel shown again', async ({ page }) => {
        const media = await show(page);
        await switchTo(page, other);
        await expect(media).toHaveCount(0);
        await switchTo(page, channel);
        await expect(media).toHaveCount(1);
        await expect.poll(() => media.evaluate((el: HTMLMediaElement) => el.readyState)).toBeGreaterThan(0);
        await staysPaused(media);
        // Chat neither registered a handler nor wrote a playbackState.
        expect(await writes(page)).toEqual({ calls: 0, states: 0, last: null });
        expect(idleStates()).toContain(await page.evaluate(() => navigator.mediaSession?.playbackState ?? 'none'));
        expect(await media.evaluate((el: HTMLMediaElement) => el.currentTime)).toBe(0);
      });

      test('pauses and resumes a clip that is playing', async ({ page }) => {
        const media = await show(page);
        await playing(media);
        await command(page, 'pause');
        expect(await paused(media)).toBe(true);
        await command(page, 'play');
        await expect.poll(() => paused(media)).toBe(false);
        // And again, the way a dictation tool does it each time.
        await command(page, 'pause');
        expect(await paused(media)).toBe(true);
        await command(page, 'play');
        await expect.poll(() => paused(media)).toBe(false);
      });

      test('never resumes a clip the person paused', async ({ page }) => {
        const media = await show(page);
        await playing(media);
        await pause(media);
        // Nothing of Chat's plays or waits, so the commands aren't Chat's.
        await expect.poll(() => handler(page, 'play')).toBe(false);
        await released(page);
        await staysPaused(media);
      });

      test('never resumes a clip the person touched after the pause from outside', async ({ page }) => {
        const media = await show(page);
        await playing(media);
        await command(page, 'pause');
        await media.evaluate((el: HTMLMediaElement) => {
          el.currentTime = 1;
        });
        await expect.poll(() => media.evaluate((el: HTMLMediaElement) => el.seeking)).toBe(false);
        await released(page);
        await staysPaused(media);

        // Played and paused again by the person.
        await playing(media);
        await command(page, 'pause');
        await playing(media);
        await pause(media);
        await expect.poll(() => handler(page, 'play')).toBe(false);
        await released(page);
        await staysPaused(media);
      });

      test('never restarts a clip that has ended', async ({ page }) => {
        const media = await show(page);
        await media.evaluate(async (el: HTMLMediaElement) => {
          el.currentTime = Math.max(0, el.duration - 0.3);
          await el.play();
        });
        await expect.poll(() => media.evaluate((el: HTMLMediaElement) => el.ended), { timeout: 10_000 }).toBe(true);
        await expect.poll(() => handler(page, 'play')).toBe(false);
        await released(page);
        await staysPaused(media);
        // Nor when the pause from outside came just before it ended.
        await media.evaluate(async (el: HTMLMediaElement) => {
          el.currentTime = Math.max(0, el.duration - 0.3);
          await el.play();
        });
        await command(page, 'pause');
        await media.evaluate((el: HTMLMediaElement) => el.play());
        await expect.poll(() => media.evaluate((el: HTMLMediaElement) => el.ended), { timeout: 10_000 }).toBe(true);
        await expect.poll(() => handler(page, 'play')).toBe(false);
        await released(page);
        await staysPaused(media);
      });

      test('stops a clip for good on a stop from outside', async ({ page }) => {
        const media = await show(page);
        await playing(media);
        await command(page, 'stop');
        expect(await paused(media)).toBe(true);
        await released(page);
        await staysPaused(media);
      });

      test('keeps the Media Session while the arrow keys seek a playing clip, and never resumes one seeked after a pause from outside', async ({ page }) => {
        const media = await show(page);
        await media.evaluate((el: HTMLMediaElement) => {
          el.currentTime = 1;
        });
        await playing(media);
        await media.focus();
        await page.keyboard.press('ArrowRight');
        // Sooner than it could play that far by itself.
        await expect.poll(() => media.evaluate((el: HTMLMediaElement) => el.currentTime), { timeout: 1500 }).toBeGreaterThanOrEqual(1 + STEP);
        expect(await paused(media)).toBe(false);
        // Still Chat's to control, and playing.
        expect(await handler(page, 'pause'), 'a handler for "pause"').toBe(true);
        expect((await writes(page)).last).toBe('playing');

        await command(page, 'pause');
        expect(await paused(media)).toBe(true);
        expect(await handler(page, 'play'), 'a handler for "play"').toBe(true);
        // A seek by the person after the pause from outside: a later "play" from outside mustn't resume it.
        await page.keyboard.press('ArrowLeft');
        await expect.poll(() => handler(page, 'play')).toBe(false);
        await released(page);
        await staysPaused(media);
      });

      test('never starts a clip in a channel shown again', async ({ page }) => {
        const media = await show(page);
        await playing(media);
        await command(page, 'pause');
        await switchTo(page, other);
        await expect(media).toHaveCount(0);
        // Without a player, Chat leaves the commands to the rest of the page, and says nothing plays: its last write is
        // "none". WebKit may still report "paused" by itself once the paused clip leaves the page (#sharkfin#1099).
        for (const a of ['play', 'pause', 'stop'] as const) expect(await handler(page, a), `a handler for "${a}"`).toBe(false);
        expect((await writes(page)).last).toBe('none');
        expect(idleStates()).toContain(await page.evaluate(() => navigator.mediaSession?.playbackState ?? 'none'));
        await resetWrites(page);

        await switchTo(page, channel);
        await expect(media).toHaveCount(1);
        await expect.poll(() => media.evaluate((el: HTMLMediaElement) => el.readyState)).toBeGreaterThan(0);
        await staysPaused(media);
        // The clip shown again claims nothing: no handler, no playbackState from Chat.
        expect(await writes(page)).toEqual({ calls: 0, states: 0, last: null });
        for (const a of ['play', 'pause', 'stop'] as const) expect(await handler(page, a), `a handler for "${a}"`).toBe(false);
        expect(idleStates()).toContain(await page.evaluate(() => navigator.mediaSession?.playbackState ?? 'none'));
      });
    });
  }
});

// Every file of a message can be saved, whatever it is: a file card, a document's Download, an image's viewer,
// and the Download below a clip. Each saves from a fresh download link under the file's own name, in the same window.

/** Records the attributes of each link the page presses to save a file, before it is gone again. */
async function recordSaves(page: Page): Promise<() => Promise<Array<{ href: string; download: string | null; target: string | null }>>> {
  await page.addInitScript(() => {
    const saves: Array<{ href: string; download: string | null; target: string | null }> = [];
    Object.assign(window, { sfSaves: saves });
    document.addEventListener(
      'click',
      (e) => {
        const a = (e.composedPath()[0] as Element | undefined)?.closest?.('a[download]') as HTMLAnchorElement | null;
        if (a?.hidden) saves.push({ href: a.href, download: a.getAttribute('download'), target: a.getAttribute('target') });
      },
      true,
    );
  });
  return () => page.evaluate(() => (window as unknown as { sfSaves: never[] }).sfSaves.slice());
}

/** A clip of each kind this browser can play, under a long name. */
async function playable(page: Page): Promise<{ video: TestFile; audio: TestFile }> {
  const can = (tag: string, type: string) =>
    page.evaluate(([t, m]) => (document.createElement(t!) as HTMLMediaElement).canPlayType(m!) !== '', [tag, type]);
  const video = (await can('video', H264.mimeType)) ? H264 : CLIP;
  const audio = (await can('audio', TONE.mimeType)) ? TONE : VOICE;
  test.skip(!(await can('video', video.mimeType)) || !(await can('audio', audio.mimeType)), 'this browser build has no codec for it');
  const ext = (f: TestFile) => f.name.slice(f.name.lastIndexOf('.'));
  return {
    video: { ...video, name: `Quarterly planning walkthrough - recorded on the seventeenth of December${ext(video)}` },
    audio: { ...audio, name: `Voice note from the stand-up about the attachment download links${ext(audio)}` },
  };
}

const MEDIA_SHOTS = process.env.MEDIA_SHOTS_DIR;

/** The message in both colour schemes, at the window's width and at a phone's, for a person to look at. */
async function mediaShots(page: Page, msg: Locator, name: string): Promise<void> {
  if (!MEDIA_SHOTS) return;
  const size = page.viewportSize()!;
  await page.mouse.move(0, 0);
  for (const theme of ['dark', 'light']) {
    await page.evaluate((t) => {
      document.documentElement.dataset.theme = t;
      document.documentElement.dataset.voidTheme = 'aurora';
    }, theme);
    for (const [label, width] of [['desktop', size.width], ['narrow', 390]] as const) {
      await page.setViewportSize({ width, height: size.height });
      await page.waitForTimeout(300);
      await msg.scrollIntoViewIfNeeded();
      // As wide as the pane: in a narrow one the files reach the message's own edge, which would cut off their border.
      const [box, pane] = [await msg.boundingBox(), await page.locator('.sf-messages').boundingBox()];
      await page.screenshot({
        path: `${MEDIA_SHOTS}/${test.info().project.name}-${name}-${theme}-${label}.png`,
        clip: { x: pane!.x, y: box!.y, width: pane!.width, height: box!.height },
      });
    }
  }
  await page.setViewportSize(size);
}

test('saves every kind of file of a message under its own name from a fresh download link', async ({ page }) => {
  const saves = await recordSaves(page);
  const channel = await newChannel();
  await open(page, channel);
  const { video, audio } = await playable(page);
  const zip: TestFile = { name: 'archive 2026.zip', mimeType: 'application/zip', buffer: Buffer.from('504b0506000000000000000000000000000000000000', 'hex') };
  const doc: TestFile = { name: 'release notes.md', mimeType: 'text/markdown', buffer: Buffer.from('# Notes\n\nAll files download.\n') };
  const picture = await png(page, 'sunset.png', 640, 400);
  await post(channel, 'everything', [zip, doc, picture, video, audio], layoutToken());
  const msg = lastMessage(page);
  await imageLoaded(msg.locator('void-image > img'));

  // The players' own menus don't offer a download of their own, nor, on a desktop, a video's fullscreen.
  const media = msg.locator('void-player > :is(video, audio)');
  await expect(media).toHaveCount(2);
  await expect(media.nth(0)).toHaveAttribute('controlslist', 'nodownload nofullscreen');
  await expect(media.nth(1)).toHaveAttribute('controlslist', 'nodownload');
  await expect(msg.locator('.sf-media-player__meta')).toHaveCount(2);
  await mediaShots(page, msg, 'all-kinds');

  const url = page.url();
  const tabs: Page[] = [];
  page.context().on('page', (p) => tabs.push(p));
  const expectSaved = async (file: TestFile, press: () => Promise<void>) => {
    const started = page.waitForEvent('download');
    await press();
    const download = await started;
    expect(download.url(), file.name).toContain('disp=attachment');
    expect(download.suggestedFilename()).toBe(file.name);
    expect(readFileSync((await download.path())!).equals(file.buffer), file.name).toBe(true);
  };
  await expectSaved(zip, () => msg.getByLabel(`Download ${zip.name}`, { exact: true }).click());
  await expectSaved(doc, () => msg.locator('.sf-doc-file').getByRole('button', { name: `Download ${doc.name}` }).click());
  for (const clip of [video, audio]) {
    const button = msg.getByRole('button', { name: `Download ${clip.name}` });
    // Below its own player, inside the player's width.
    const box = msg.locator('.sf-media-player').filter({ hasText: clip.name });
    const [player, row] = [await box.locator('void-player').boundingBox(), await box.locator('.sf-media-player__meta').boundingBox()];
    expect(row!.y).toBeGreaterThanOrEqual(player!.y + player!.height - 1);
    expect(row!.x + row!.width).toBeLessThanOrEqual(player!.x + player!.width + 1);
    await expectSaved(clip, () => button.click());
  }
  await msg.getByRole('button', { name: `View image: ${picture.name}` }).click();
  const viewer = page.getByRole('dialog', { name: 'Image viewer' });
  const save = viewer.getByRole('link', { name: 'Download image' });
  await expect(save).toHaveAttribute('href', /disp=attachment/);
  await expectSaved(picture, () => save.click());
  await page.keyboard.press('Escape');

  // Pressed links: the fresh link, the file's name, and no new window (Scope follows them only in place).
  const pressed = await saves();
  expect(pressed.map((s) => s.download)).toEqual([doc.name, video.name, audio.name, picture.name]);
  for (const s of pressed) {
    expect(s.href).toContain('disp=attachment');
    expect(s.target).toBeNull();
  }
  expect(tabs).toEqual([]);
  expect(page.url()).toBe(url);
});

test('says so below a clip when its download link cannot be had, and saves on a later press', async ({ page }) => {
  let refuse = true;
  await page.routeWebSocket(/\/ws$/, (ws) => {
    const server = ws.connectToServer();
    ws.onMessage((m) => {
      try {
        const msg = JSON.parse(String(m));
        if (refuse && msg.type === 'attachment_urls' && msg.d?.disposition === 'attachment') {
          ws.send(JSON.stringify({ type: 'error', ref: msg.ref, ok: false, d: { message: 'unavailable' } }));
          return;
        }
      } catch {
        // Not ours to read.
      }
      server.send(m);
    });
    server.onMessage((m) => ws.send(m));
  });
  const channel = await newChannel();
  await open(page, channel);
  const { video, audio } = await playable(page);
  await post(channel, 'clips', [video, audio], layoutToken());
  const msg = lastMessage(page);
  for (const clip of [video, audio]) {
    const box = msg.locator('.sf-media-player').filter({ hasText: clip.name });
    await box.getByRole('button', { name: `Download ${clip.name}` }).click();
    await expect(box.locator('.sf-media-player__error')).toHaveText("Couldn't get this file. Try again.");
    await expect(box.locator('void-player')).toBeVisible();
  }
  await mediaShots(page, msg, 'download-failed');
  refuse = false;
  const started = page.waitForEvent('download');
  await msg.getByRole('button', { name: `Download ${audio.name}` }).click();
  expect((await started).suggestedFilename()).toBe(audio.name);
  await expect(msg.locator('.sf-media-player').filter({ hasText: audio.name }).locator('.sf-media-player__error')).toHaveCount(0);
});

test('at a phone width a clip stays inside the window, flush with the row below it', async ({ page }) => {
  const channel = await newChannel();
  await open(page, channel);
  const { video, audio } = await playable(page);
  const zip: TestFile = { name: 'archive 2026.zip', mimeType: 'application/zip', buffer: Buffer.from('504b0506000000000000000000000000000000000000', 'hex') };
  await post(channel, 'clips', [zip, await png(page, 'sunset.png', 640, 400), video, audio], layoutToken());
  const msg = lastMessage(page);
  await expect(msg.locator('.sf-media-player__meta')).toHaveCount(2);
  // Narrowed with the message on screen, as a phone turned or a window dragged.
  await page.setViewportSize({ width: 390, height: 844 });
  for (const clip of [audio, video]) {
    const box = msg.locator('.sf-media-player').filter({ hasText: clip.name });
    await expect(box.locator('.sf-media-player__meta')).toBeVisible();
    await box.scrollIntoViewIfNeeded();
    for (const el of [box.locator('void-player'), box.locator('void-player > :is(audio, video)')]) {
      const [player, row] = [await el.boundingBox(), await box.locator('.sf-media-player__meta').boundingBox()];
      expect(player!.x + player!.width, `${clip.name}: inside the window`).toBeLessThanOrEqual(390);
      expect(Math.abs(player!.x + player!.width - (row!.x + row!.width)), `${clip.name}: flush with its row`).toBeLessThanOrEqual(1);
    }
  }
});

// ArrowLeft and ArrowRight seek a clip 5 s back and on (Voidable's `<void-player>`), once a click on the clip's own
// controls gave it the focus: never past its start or end, never with Alt, Control or Meta, and never in the message box.
test.describe('ArrowLeft and ArrowRight in a clip', () => {
  /** Who posts these clips, with uploads of their own. */
  const seekToken = () => getConfig().uploaderTokens[`${test.info().project.name}-seek`]!;

  async function show(page: Page, file: TestFile): Promise<{ player: Locator; media: Locator }> {
    const channel = await newChannel();
    await request('channel_join', { channel }, seekToken());
    await post(channel, 'have a listen', [file], seekToken());
    await open(page, channel);
    const player = lastMessage(page).locator('.sf-media-player > void-player');
    const media = player.locator(':is(audio, video)');
    await expect(media).toHaveAttribute('aria-label', file.name);
    test.skip(!(await media.evaluate((el: HTMLMediaElement, type) => el.canPlayType(type) !== '', file.mimeType)), 'this browser build has no codec for it');
    await loaded(media);
    expect(await duration(media)).toBeGreaterThanOrEqual(12);
    await media.evaluate((el: HTMLMediaElement) => {
      el.muted = true;
    });
    return { player, media };
  }

  for (const file of [LONG_VIDEO, LONG_AUDIO]) {
    const kind = file === LONG_VIDEO ? 'video' : 'audio';

    test(`${kind}: 5 s on and back from a click on its controls, clamped to the clip`, async ({ page }) => {
      const { player, media } = await show(page, file);
      await expectPaused(media, false, await pressPlay(media));
      // The click leaves the focus with the clip, so the keys reach its player.
      expect(await focusedIn(player)).toBe(true);
      const end = await duration(media);

      await pauseAt(media, 6);
      await page.keyboard.press('ArrowRight');
      await position(media).toBe(6 + STEP);
      await page.keyboard.press('ArrowRight');
      await position(media).toBe(6 + 2 * STEP);
      await page.keyboard.press('ArrowLeft');
      await position(media).toBe(6 + STEP);
      await page.keyboard.press('ArrowLeft');
      await position(media).toBe(6);
      await page.keyboard.press('ArrowLeft');
      await position(media).toBe(6 - STEP);
      // Never before the start…
      await page.keyboard.press('ArrowLeft');
      await position(media).toBe(0);
      // …nor past the end (an mp3's length may firm up as more of it loads).
      await pauseAt(media, end - 2);
      await page.keyboard.press('ArrowRight');
      await expect
        .poll(() => media.evaluate((el: HTMLMediaElement) => !el.seeking && Math.abs(el.currentTime - el.duration) < 0.05))
        .toBe(true);
      await pauseAt(media, 6);
      await page.keyboard.press('ArrowLeft');
      await position(media).toBe(6 - STEP);

      // Playing, it carries on from 5 s further on.
      await pauseAt(media, 2);
      await media.evaluate((el: HTMLMediaElement) => el.play());
      await page.keyboard.press('ArrowRight');
      // Sooner than it could play that far by itself.
      await expect.poll(() => media.evaluate((el: HTMLMediaElement) => el.currentTime), { timeout: 1500 }).toBeGreaterThanOrEqual(2 + STEP);
      expect(await media.evaluate((el: HTMLMediaElement) => el.currentTime)).toBeLessThan(2 + 2 * STEP);
      expect(await media.evaluate((el: HTMLMediaElement) => el.paused)).toBe(false);

      // Paused again with the same button, the keys still seek it.
      await expectPaused(media, true, await pressPlay(media));
      await pauseAt(media, 6);
      await page.keyboard.press('ArrowRight');
      await position(media).toBe(6 + STEP);
    });

    test(`${kind}: leaves Alt, Control and Meta with an arrow to the browser`, async ({ page }) => {
      const { player, media } = await show(page, file);
      await pressPlay(media);
      expect(await focusedIn(player)).toBe(true);
      // Alt+ArrowLeft is the browser's Back: only Forward, which goes nowhere here, is pressed with Alt.
      for (const key of ['Alt+ArrowRight', 'Control+ArrowRight', 'Control+ArrowLeft', 'Meta+ArrowRight', 'Meta+ArrowLeft']) {
        await pauseAt(media, 6);
        await page.keyboard.press(key);
        await page.waitForTimeout(200);
        const now = await media.evaluate((el: HTMLMediaElement) => el.currentTime);
        expect([6 + STEP, 6 - STEP], key).not.toContain(Math.round(now * 100) / 100);
      }
    });
  }

  test("leaves the clip's controls to the keyboard that went into them", async ({ page, browserName }) => {
    test.skip(browserName !== 'chromium', "Shift+Tab into a clip goes into its controls in Chromium's");
    const { player, media } = await show(page, LONG_AUDIO);
    // Back from the Download button below it, into the clip: onto the last of its controls, not the clip itself.
    await lastMessage(page).getByRole('button', { name: `Download ${LONG_AUDIO.name}` }).focus();
    await page.keyboard.press('Shift+Tab');
    expect(await focusedIn(player)).toBe(true);
    await page.waitForTimeout(300);
    expect(await media.evaluate((el) => [el.matches(':focus'), el.matches(':focus-within')])).toEqual([false, true]);
  });

  test('the arrows move the cursor in the message box while a clip plays', async ({ page }) => {
    const { media } = await show(page, LONG_AUDIO);
    await pressPlay(media);
    await pauseAt(media, 2);
    await media.evaluate((el: HTMLMediaElement) => el.play());
    const box = page.locator('void-compose-input textarea');
    await box.click();
    await box.fill('hello world');
    await box.press('End');
    const before = await media.evaluate((el: HTMLMediaElement) => el.currentTime);
    for (let i = 0; i < 3; i++) await page.keyboard.press('ArrowLeft');
    expect(await box.evaluate((el: HTMLTextAreaElement) => [el.selectionStart, el.selectionEnd])).toEqual([8, 8]);
    await page.keyboard.press('ArrowRight');
    expect(await box.evaluate((el: HTMLTextAreaElement) => [el.selectionStart, el.selectionEnd])).toEqual([9, 9]);
    // The clip played on, unseeked.
    const after = await media.evaluate((el: HTMLMediaElement) => [el.currentTime, el.paused] as const);
    expect(after[1]).toBe(false);
    expect(after[0]).toBeGreaterThanOrEqual(before);
    expect(after[0]).toBeLessThan(before + STEP - 1);
    await expect(box).toHaveValue('hello world');
  });
});
