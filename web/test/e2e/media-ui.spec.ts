// Attaching files in the composer and showing them in messages, against a real daemon.
import { test, expect, type Locator, type Page } from '@playwright/test';
import { readFileSync } from 'fs';
import { tmpdir } from 'os';
import { dirname, join } from 'path';
import { fileURLToPath } from 'url';
import WebSocket from 'ws';

interface Config {
  daemonAddr: string;
  adminToken: string;
  uploaderTokens: Record<string, string>;
}

function getConfig(): Config {
  const path = process.env.SHARKFIN_E2E_CONFIG || join(tmpdir(), 'sharkfin-e2e-config.json');
  return JSON.parse(readFileSync(path, 'utf-8'));
}

const fixture = (name: string) =>
  readFileSync(join(dirname(fileURLToPath(import.meta.url)), 'fixtures', name));

type TestFile = { name: string; mimeType: string; buffer: Buffer };
const CLIP: TestFile = { name: 'clip.webm', mimeType: 'video/webm', buffer: fixture('clip.webm') };
const H264: TestFile = { name: 'screen recording.mp4', mimeType: 'video/mp4', buffer: fixture('h264.mp4') };
const TONE: TestFile = { name: 'tone.mp3', mimeType: 'audio/mpeg', buffer: fixture('tone.mp3') };
/** 6.0 s of Opus: the last page's granule position less the pre-skip, (288312 - 312) / 48000. */
const VOICE: TestFile = { name: 'voice-clip.ogg', mimeType: 'audio/ogg', buffer: fixture('voice-clip.ogg') };

/** The user these tests run as. */
const userToken = () => getConfig().uploaderTokens[test.info().project.name]!;

async function request(type: string, d: object, token = userToken()): Promise<any> {
  const { daemonAddr } = getConfig();
  const ws = new WebSocket(`ws://${daemonAddr}/ws`, { headers: { Authorization: `Bearer ${token}` } });
  try {
    return await new Promise((resolve, reject) => {
      ws.once('error', reject);
      ws.once('open', () => ws.send(JSON.stringify({ type, d, ref: '1' })));
      ws.on('message', (raw) => {
        const msg = JSON.parse(String(raw));
        if (msg.ref !== '1') return;
        if (msg.ok) resolve(msg.d);
        else reject(new Error(`${type}: ${JSON.stringify(msg.d)}`));
      });
    });
  } finally {
    ws.close();
  }
}

/** Posts a message with files through the API, without the size hints the web UI adds. */
async function post(channel: string, body: string, files: TestFile[]): Promise<void> {
  const { daemonAddr } = getConfig();
  const ids: string[] = [];
  for (const f of files) {
    const res = await fetch(
      `http://${daemonAddr}/api/v1/channels/${channel}/attachments?filename=${encodeURIComponent(f.name)}`,
      {
        method: 'POST',
        headers: { Authorization: `Bearer ${userToken()}`, 'Content-Type': f.mimeType },
        body: new Uint8Array(f.buffer),
      },
    );
    expect(res.ok).toBe(true);
    ids.push(((await res.json()) as { attachment: { id: string } }).attachment.id);
  }
  await request('send_message', { channel, body, attachment_ids: ids });
}

const created: string[] = [];
async function newChannel(): Promise<string> {
  const name = `files-${Date.now().toString(36)}-${created.length}`;
  await request('channel_create', { name, public: true }, getConfig().adminToken);
  await request('channel_join', { channel: name });
  created.push(name);
  return name;
}

// Other specs measure the sidebar, which these channels would make longer than the window.
test.afterAll(async () => {
  for (const channel of created.splice(0)) {
    await request('channel_archive', { channel }, getConfig().adminToken);
  }
});

async function open(page: Page, channel: string): Promise<void> {
  const { daemonAddr } = getConfig();
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${userToken()}` });
  await page.goto(`http://${daemonAddr}/ui/?channel=${channel}`);
  await expect(page.locator('void-compose-input')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Attach files' })).toBeVisible();
}

/** A picture drawn in the page, as a file. */
async function png(page: Page, name: string, width: number, height: number): Promise<TestFile> {
  const data = await page.evaluate(
    ([w, h]) => {
      const canvas = document.createElement('canvas');
      canvas.width = w!;
      canvas.height = h!;
      const ctx = canvas.getContext('2d')!;
      ctx.fillStyle = '#3b82f6';
      ctx.fillRect(0, 0, w!, h!);
      return canvas.toDataURL('image/png').split(',')[1]!;
    },
    [width, height],
  );
  return { name, mimeType: 'image/png', buffer: Buffer.from(data, 'base64') };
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

const imageLoaded = (img: Locator) =>
  expect.poll(() => img.evaluate((el: HTMLImageElement) => el.complete && el.naturalWidth > 0)).toBe(true);

test('picks, pastes and drops files, and shows them after a reload', async ({ page }) => {
  const channel = await newChannel();
  await open(page, channel);
  await pick(page, [await png(page, 'wide.png', 1600, 400), await png(page, 'tall.png', 300, 2400)]);
  await transfer(page, 'paste', [await png(page, 'image.png', 800, 500)]);
  await transfer(page, 'drop', [{ name: 'notes.txt', mimeType: 'text/plain', buffer: Buffer.from('hello') }]);
  await expect(tray(page)).toHaveCount(4);
  await expect(tray(page).nth(2)).toContainText(/image-\d{4}-\d{2}-\d{2}/);
  await send(page, 'four files');

  for (const reload of [false, true]) {
    if (reload) await page.reload();
    const msg = lastMessage(page);
    await expect(msg).toContainText('four files');
    const images = msg.locator('void-image > img');
    await expect(images).toHaveCount(3);
    for (const img of await images.all()) await imageLoaded(img);
    await expect(images.first()).toHaveAttribute('alt', 'wide.png');
    await expect(msg.getByRole('link', { name: 'Download notes.txt' })).toBeVisible();
    for (const box of await msg.locator('void-image').all()) {
      expect((await box.boundingBox())!.height).toBeLessThanOrEqual(24 * 16 + 2);
    }
    // The newest message stays in view while its pictures load.
    await expect(msg.locator('void-file-chip')).toBeInViewport();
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
  await page.route('**/attachments?*', async (route) => {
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
  await pick(page, files);
  await expect(tray(page)).toHaveCount(files.length);
  await send(page, 'all sorts');
  const msg = lastMessage(page);
  await expect(msg.locator('void-file-chip')).toHaveCount(files.length);
  await expect(msg.locator('void-image, void-player')).toHaveCount(0);
  const url = page.url();
  for (const file of files) {
    const started = page.waitForEvent('download');
    await msg.getByRole('link', { name: `Download ${file.name}`, exact: true }).click();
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
    await post(channel, 'listen', [file]);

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
    await page.route('**/media/*old=1*', (route) => (dead ? route.fulfill({ status: 403 }) : route.continue()));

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
  await post(channel, 'listen', [VOICE]);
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
  await post(channel, 'far up', [VOICE]);
  for (let i = 0; i < 12; i++) await post(channel, Array(12).fill(`line ${i}`).join('\n\n'), []);
  await post(channel, 'at the end', [VOICE]);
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
    await page.route('**/media/**', (route) => {
      requests++;
      return broken ? route.fulfill({ status: 403 }) : route.continue();
    });
    await post(channel, 'broken', [file]);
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
