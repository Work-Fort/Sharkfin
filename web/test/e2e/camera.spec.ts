// Taking a photo from the paperclip's menu, with made-up cameras that show a drawing. With CAMERA_SHOTS_DIR set
// it also saves a picture of each step, on a laptop and a phone, dark and light.
import { test, expect, type Page } from '@playwright/test';
import { mkdirSync } from 'fs';
import { getConfig } from './scope-host';
import { request } from './files';

const SHOTS = process.env.CAMERA_SHOTS_DIR;
const token = () => getConfig().uploaderTokens[`${test.info().project.name}-camera`]!;
const LAPTOP = { width: 1440, height: 900 };
const PHONE = { width: 390, height: 844 };
const THEMES = ['dark', 'light'] as const;

let channel = '';
test.beforeAll(async () => {
  channel = `camera-${Date.now().toString(36)}`;
  await request('channel_create', { name: channel, public: true }, getConfig().adminToken);
  await request('channel_join', { channel }, token());
  for (const body of ['Is the new bracket finished?', 'Yes, it just came off the printer.', 'Show me!']) {
    await request('send_message', { channel, body }, token());
  }
});
test.afterAll(async () => {
  await request('channel_archive', { channel }, getConfig().adminToken);
});

type Cameras = 'phone' | 'laptop' | 'none';

/** Cameras whose picture is red on the left and blue on the right, with a word in the middle. */
async function fakeCameras(page: Page, kind: Cameras): Promise<void> {
  await page.addInitScript((kind) => {
    const list = {
      none: [],
      phone: [
        { deviceId: 'back', label: 'Back Camera', facingMode: 'environment', torch: true },
        { deviceId: 'front', label: 'Front Camera', facingMode: 'user', torch: false },
      ],
      laptop: [
        { deviceId: 'laptop', label: 'Laptop camera', facingMode: undefined, torch: false },
        { deviceId: 'desk', label: 'Desk camera', facingMode: undefined, torch: false },
      ],
    }[kind] as { deviceId: string; label: string; facingMode?: string; torch: boolean }[];
    const state = { denied: false, tracks: [] as MediaStreamTrack[] };
    (window as any).__cameras = state;
    const open = (camera: (typeof list)[number]) => {
      const canvas = document.createElement('canvas');
      [canvas.width, canvas.height] = kind === 'phone' ? [720, 1280] : [1280, 720];
      const ctx = canvas.getContext('2d')!;
      const draw = () => {
        const { width: w, height: h } = canvas;
        ctx.fillStyle = '#b03030';
        ctx.fillRect(0, 0, w / 2, h);
        ctx.fillStyle = '#3050b0';
        ctx.fillRect(w / 2, 0, w / 2, h);
        ctx.fillStyle = '#fff';
        ctx.font = 'bold 90px sans-serif';
        ctx.textAlign = 'center';
        ctx.fillText('BRACKET', w / 2, h / 2);
      };
      draw();
      const stream = canvas.captureStream(15);
      const track = stream.getVideoTracks()[0]!;
      const timer = setInterval(() => (track.readyState === 'live' ? draw() : clearInterval(timer)), 60);
      track.getSettings = () => ({ deviceId: camera.deviceId, facingMode: camera.facingMode });
      track.getCapabilities = () => ({ torch: camera.torch }) as MediaTrackCapabilities;
      track.applyConstraints = async () => {};
      state.tracks.push(track);
      return stream;
    };
    const devices = Object.assign(new EventTarget(), {
      enumerateDevices: async () => list.map((c) => ({ ...c, kind: 'videoinput', groupId: '' })),
      getUserMedia: async ({ video }: any) => {
        if (state.denied) throw new DOMException('denied', 'NotAllowedError');
        const facing = video.facingMode?.exact ?? video.facingMode?.ideal;
        const camera = video.deviceId
          ? list.find((c) => c.deviceId === video.deviceId.exact)
          : (list.find((c) => c.facingMode === facing) ?? list[0]);
        if (!camera) throw new DOMException('none', 'NotFoundError');
        return open(camera);
      },
    });
    Object.defineProperty(navigator, 'mediaDevices', { configurable: true, value: devices });
  }, kind);
}

async function open(page: Page, kind: Cameras, size: { width: number; height: number }): Promise<void> {
  await fakeCameras(page, kind);
  await page.setViewportSize(size);
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${token()}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  await expect(paperclip(page)).toBeVisible();
  await expect(page.getByText('Show me!')).toBeVisible();
}

const paperclip = (page: Page) => page.getByRole('button', { name: 'Attach files' });
const menuItem = (page: Page, name: string) => page.getByRole('menuitem', { name });
const button = (page: Page, name: string) => page.getByRole('button', { name, exact: true });
const surface = (page: Page) => page.getByRole('dialog', { name: 'Take a photo' });
const shutter = (page: Page) => button(page, 'Take photo');
const running = (page: Page) =>
  page.evaluate(() => (window as any).__cameras.tracks.filter((t: MediaStreamTrack) => t.readyState === 'live').length);
const size = async (page: Page, name: string) => {
  const { width, height } = (await button(page, name).boundingBox())!;
  return [Math.round(width), Math.round(height)];
};

async function openCamera(page: Page): Promise<void> {
  await expect(page.locator('.sf-attach-menu')).toBeAttached();
  await paperclip(page).click();
  await menuItem(page, 'Camera').click();
}
async function live(page: Page): Promise<void> {
  await expect(shutter(page)).not.toHaveAttribute('aria-disabled');
}

async function shot(page: Page, name: string): Promise<void> {
  if (!SHOTS) return;
  mkdirSync(SHOTS, { recursive: true });
  for (const theme of THEMES) {
    await page.evaluate((t) => {
      document.documentElement.dataset.theme = t;
    }, theme);
    await page.waitForTimeout(350);
    await page.screenshot({ path: `${SHOTS}/${test.info().project.name}-${name}-${theme}.png` });
  }
}

test('without a camera the paperclip opens the files directly', async ({ page }) => {
  await open(page, 'none', LAPTOP);
  const chooser = page.waitForEvent('filechooser');
  await paperclip(page).click();
  await chooser;
  await expect(page.getByRole('menu')).toHaveCount(0);
});

for (const [name, viewport, row] of [['laptop', LAPTOP, 44], ['phone', PHONE, 48]] as const) {
  test(`the paperclip's menu on a ${name}`, async ({ page }) => {
    await open(page, name, viewport);
    await expect(page.locator('.sf-attach-menu')).toBeAttached();
    const before = (await page.locator('void-compose-input').boundingBox())!;
    await paperclip(page).click();
    await expect(menuItem(page, 'Files')).toBeFocused();
    const panel = (await page.locator('.sf-attach-menu > void-popover-content').boundingBox())!;
    expect(Math.round(panel.width)).toBe(200);
    expect(panel.y + panel.height).toBeLessThanOrEqual((await paperclip(page).boundingBox())!.y);
    expect((await menuItem(page, 'Camera').boundingBox())!.height).toBe(row);
    expect(await page.locator('void-compose-input').boundingBox()).toEqual(before);
    await shot(page, `1-menu-${name}`);

    const chooser = page.waitForEvent('filechooser');
    await menuItem(page, 'Files').click();
    await chooser;
    await expect(page.getByRole('menu')).toHaveCount(0);
  });
}

test('a photo on a phone: full screen and black, back and front camera, flash', async ({ page }) => {
  await open(page, 'phone', PHONE);
  await openCamera(page);
  await live(page);
  // It grows a little as it opens.
  await expect.poll(() => surface(page).boundingBox()).toEqual({ x: 0, y: 0, ...PHONE });
  for (const theme of THEMES) {
    await page.evaluate((t) => (document.documentElement.dataset.theme = t), theme);
    await expect(surface(page)).toHaveCSS('background-color', 'rgb(0, 0, 0)');
  }
  expect(await size(page, 'Close')).toEqual([48, 48]);
  expect(await size(page, 'Flash')).toEqual([52, 52]);
  expect(await size(page, 'Take photo')).toEqual([76, 76]);
  expect(await size(page, 'Switch camera')).toEqual([52, 52]);
  const centre = async () => {
    const box = (await shutter(page).boundingBox())!;
    return Math.round(box.x + box.width / 2);
  };
  expect(await centre()).toBe(PHONE.width / 2);
  await button(page, 'Flash').click();
  await expect(button(page, 'Flash')).toHaveAttribute('aria-pressed', 'true');
  await button(page, 'Flash').click();
  await shot(page, '2-camera-phone');

  const video = page.locator('.sf-camera video');
  await expect(video).toHaveCSS('transform', 'none');
  await button(page, 'Switch camera').click();
  await live(page);
  await expect(video).toHaveCSS('transform', 'matrix(-1, 0, 0, 1, 0, 0)');
  await expect(button(page, 'Flash')).toHaveCount(0);
  expect(await centre()).toBe(PHONE.width / 2);
  expect(await running(page)).toBe(1);

  await shutter(page).click();
  await expect(button(page, 'Use photo')).toBeVisible();
  expect(await running(page)).toBe(0);
  await shot(page, '3-photo-phone');
});

test('a photo on a laptop goes with the message, unmirrored', async ({ page }) => {
  await open(page, 'laptop', LAPTOP);
  await openCamera(page);
  await live(page);
  await expect.poll(async () => (await surface(page).boundingBox())!.width).toBe(860);
  await expect(page.locator('.sf-camera__select')).toBeVisible();
  await expect(page.locator('.sf-camera video')).toHaveCSS('transform', 'matrix(-1, 0, 0, 1, 0, 0)');
  await shot(page, '2-camera-laptop');

  await shutter(page).click();
  await expect(button(page, 'Use photo')).toBeFocused();
  await shot(page, '3-photo-laptop');
  // The picture is red on the left, as the camera saw it.
  const left = await page.locator('.sf-camera__picture--photo').evaluate(async (img: HTMLImageElement) => {
    await img.decode();
    const canvas = document.createElement('canvas');
    [canvas.width, canvas.height] = [img.naturalWidth, img.naturalHeight];
    const ctx = canvas.getContext('2d')!;
    ctx.drawImage(img, 0, 0);
    return [...ctx.getImageData(20, 20, 1, 1).data];
  });
  expect(left[0]).toBeGreaterThan(left[2]! + 60);

  await button(page, 'Retake').click();
  await live(page);
  expect(await running(page)).toBe(1);
  await shutter(page).click();
  await button(page, 'Use photo').click();
  await expect(surface(page)).toHaveCount(0);
  const chips = page.locator('void-attachment-tray void-file-chip');
  await expect(chips).toHaveCount(1);
  await expect(chips).toContainText(/photo-\d{8}-\d{6}\.jpg/);

  // Another one can follow. Escape closes the camera and turns it off.
  await openCamera(page);
  await live(page);
  await page.keyboard.press('Escape');
  await expect(surface(page)).toHaveCount(0);
  expect(await running(page)).toBe(0);
  await expect(chips).toHaveCount(1);
  await page.locator('void-button[aria-label="Send message"]').click();
  await expect(chips).toHaveCount(0);
  await expect(page.locator('.sf-msg').last().locator('void-image')).toBeVisible();
});

for (const [name, viewport] of [['laptop', LAPTOP], ['phone', PHONE]] as const) {
  test(`a camera that is not allowed on a ${name}`, async ({ page }) => {
    await open(page, name, viewport);
    await page.evaluate(() => ((window as any).__cameras.denied = true));
    await openCamera(page);
    await expect(page.getByText("Chat can't use the camera")).toBeVisible();
    await expect(page.getByText('Allow camera access in your browser, then try again.')).toBeVisible();
    await shot(page, `4-not-allowed-${name}`);

    await page.evaluate(() => ((window as any).__cameras.denied = false));
    await button(page, 'Try again').click();
    await live(page);
    await page.keyboard.press('Escape');

    await page.evaluate(() => ((window as any).__cameras.denied = true));
    await openCamera(page);
    const chooser = page.waitForEvent('filechooser');
    await button(page, 'Choose a file').click();
    await chooser;
    await expect(surface(page)).toHaveCount(0);
  });
}
