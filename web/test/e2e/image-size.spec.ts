// How large files are in messages: never wider than the message pane, and images by the reader's own setting.
import { test, expect, type Locator, type Page } from '@playwright/test';
import { fixture, imageLoaded, png, post, request, type TestFile } from './files';
import { routeUntilClosed } from './route';
import { getConfig, openScopeHost, type HostOptions } from './scope-host';
import { chatStorage, installPreferences } from './host-bridges';

const SIZES = {
  small: { share: 0.25, narrowShare: 0.45, least: 12, tall: 0.2 },
  medium: { share: 0.4, narrowShare: 0.8, least: 16, tall: 0.3 },
  large: { share: 0.65, narrowShare: 1, least: 20, tall: 0.5 },
} as const;
type Size = keyof typeof SIZES;

const token = () => getConfig().uploaderTokens[`${test.info().project.name}-size`]!;
const LONG = 'a-name-that-goes-on-and-on-without-a-single-space-until-it-is-wider-than-any-narrow-pane';
const CLIP: TestFile = { name: 'clip.webm', mimeType: 'video/webm', buffer: fixture('clip.webm') };
const PICTURES = [
  ['screenshot.png', 1600, 1000],
  ['wide.png', 3000, 500],
  ['tall.png', 600, 2400],
  ['small.png', 120, 80],
] as const;

let channel: string;

/** One message per kind of file, with enough text around them to scroll. Ten uploads: a user has 30 per minute, for retries too. */
test.beforeAll(async ({ browser }) => {
  test.setTimeout(150_000); // post() may wait out the upload limit.
  channel = `sizes-${test.info().project.name}-${Date.now().toString(36)}`;
  await request('channel_create', { name: channel, public: true }, getConfig().adminToken);
  await request('channel_join', { channel }, token());
  const page = await browser.newPage();
  const say = async (text: string) => {
    for (let i = 0; i < 6; i++) await post(channel, `${text} ${i}: ${'some words that wrap when it is narrow '.repeat(4)}`, [], token());
  };
  const pictures: TestFile[] = [];
  for (const [name, width, height] of PICTURES) pictures.push(await png(page, name, width, height));
  await page.close();
  await say('before');
  for (const picture of pictures) await post(channel, picture.name, [picture], token());
  await post(channel, 'video', [CLIP], token());
  await post(channel, 'large video', [{ ...CLIP, size: [1920, 1080] }], token());
  await post(channel, 'audio', [{ name: `${LONG}.mp3`, mimeType: 'audio/mpeg', buffer: fixture('tone.mp3') }], token());
  await post(channel, 'file', [{ name: `${LONG}.txt`, mimeType: 'text/plain', buffer: Buffer.from('hello') }], token());
  await post(channel, 'several', [pictures[0]!, pictures[2]!], token());
  await say('after');
});

// Other specs measure the sidebar, which this channel would make longer.
test.afterAll(async () => {
  await request('channel_archive', { channel }, getConfig().adminToken);
});

async function openStandalone(page: Page): Promise<void> {
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${token()}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  await expect(page.locator('.sf-msg void-image')).toHaveCount(6);
}

async function openScope(page: Page, options: HostOptions = {}): Promise<void> {
  await openScopeHost(page, { token: token(), channel, ...options });
  await expect(page.locator('.sf-msg void-image')).toHaveCount(6);
}

const MOUNTS = [
  ['standalone', openStandalone],
  ['in Scope', openScope],
  ["in a Scope whose theme doesn't know files yet", (page: Page) => openScope(page, { oldTheme: true })],
] as const;

const image = (page: Page, name: string) =>
  page.locator('.sf-msg__files:not(.sf-msg__files--several) void-image', { has: page.locator(`img[alt="${name}"]`) });

async function loadAll(page: Page): Promise<void> {
  for (const img of await page.locator('.sf-msg void-image > img').all()) {
    await img.scrollIntoViewIfNeeded();
    await imageLoaded(img);
  }
}

/** What sticks out of the message pane or lost its shape, read in one go: that is what a frame shows. */
const misfits = (page: Page) =>
  page.evaluate(() => {
    const list = document.querySelector('.sf-messages')!;
    const pane = list.getBoundingClientRect();
    const found: string[] = [];
    if (list.scrollWidth > list.clientWidth) found.push(`sideways scrolling by ${list.scrollWidth - list.clientWidth}`);
    for (const el of list.querySelectorAll('.sf-msg__files, .sf-msg__files *')) {
      if (el.closest('svg, dialog, [popover]')) continue;
      const { right, width } = el.getBoundingClientRect();
      if (width > 1 && right > pane.right + 0.5) found.push(`${el.localName} ${el.className} ends ${right - pane.right} past the pane`);
    }
    for (const img of list.querySelectorAll<HTMLImageElement>('void-image > img')) {
      const box = img.getBoundingClientRect();
      const [width, height] = ['width', 'height'].map((a) => Number(img.getAttribute(a))) as [number, number];
      // A very narrow picture stands in the middle of a box that is wide enough to press.
      const whole = getComputedStyle(img).objectFit === 'contain';
      if (!whole && Math.abs(box.width - (box.height * width) / height) > 2) found.push(`${img.alt} is ${box.width} x ${box.height}`);
      if (Math.min(box.width / width, box.height / height) > 1.01) found.push(`${img.alt} is blown up to ${box.width}`);
    }
    return found;
  });

/** The largest image allowed, in pixels. */
async function limits(page: Page, size: Size) {
  const { pane, whole, portrait, column, rem } = await page.locator('.sf-messages').evaluate((el) => ({
    whole: el.getBoundingClientRect().width,
    portrait: innerHeight >= innerWidth,
    column: el.querySelector('.sf-msg__files-box')!.clientWidth,
    // Without a scrollbar that takes room, which CI's browsers show and others lay over the content.
    pane: el.clientWidth,
    rem: parseFloat(getComputedStyle(document.documentElement).fontSize),
  }));
  const { share, narrowShare, least, tall } = SIZES[size];
  const narrow = portrait || whole < 52 * rem;
  const width = Math.max(pane * (narrow ? narrowShare : share), least * rem);
  // The frame around the image is inside the column.
  return { width: narrow ? Math.min(width, column - 2) : width, height: page.viewportSize()!.height * tall, column };
}

const nextFrames = (page: Page) =>
  page.evaluate(() => new Promise<void>((r) => requestAnimationFrame(() => requestAnimationFrame(() => r()))));

const settings = (page: Page) => page.getByRole('button', { name: 'Settings', exact: true });

async function choose(page: Page, size: string): Promise<void> {
  await settings(page).click();
  await page.getByRole('radiogroup', { name: 'Image size' }).getByRole('radio', { name: size }).click();
  await page.keyboard.press('Escape');
  await expect(page.getByRole('radiogroup', { name: 'Image size' })).toBeHidden();
}

/** The size the picture itself is drawn at, which object-fit keeps whole in the box of its element. */
async function drawn(img: Locator, width: number, height: number) {
  const box = (await img.locator('> img').boundingBox())!;
  const scale = Math.min(1, box.width / width, box.height / height);
  return { width: width * scale, height: height * scale };
}

for (const [name, open] of MOUNTS) {
  test.describe(name, () => {
    test('no file is wider than the message pane, opened at any width', async ({ page }) => {
      for (const width of [1600, 950, 800, 700, 380]) {
        await page.setViewportSize({ width, height: 750 });
        await open(page);
        await loadAll(page);
        expect(await misfits(page), `${width} wide`).toEqual([]);
      }
    });

    test('no file is wider than the message pane while it is resized', async ({ page }) => {
      await page.setViewportSize({ width: 1600, height: 750 });
      await open(page);
      await loadAll(page);
      for (const size of ['small', 'large'] as const) {
        await page.setViewportSize({ width: 1600, height: 750 });
        await choose(page, size === 'small' ? 'Small' : 'Large');
        for (const width of [1400, 1000, 950, 800, 660, 500, 340, 900, 1600]) {
          await page.setViewportSize({ width, height: 750 });
          expect(await misfits(page), `${size}, ${width} wide`).toEqual([]);
        }
      }
    });

    test('shows images at the size set, and small ones as they are', async ({ page }) => {
      await page.setViewportSize({ width: 1200, height: 750 });
      await open(page);
      await loadAll(page);
      for (const size of ['medium', 'small', 'large'] as const) {
        if (size !== 'medium') await choose(page, size === 'small' ? 'Small' : 'Large');
        for (const [width, height] of [[1600, 750], [1200, 750], [950, 750], [700, 750], [900, 1440], [1400, 1600]] as const) {
          await page.setViewportSize({ width, height });
          await nextFrames(page);
          const limit = await limits(page, size);
          for (const [file, w, h] of PICTURES) {
            const scale = Math.min(1, limit.width / w, limit.height / h);
            const label = `${size} ${file} at ${width} x ${height}`;
            const shown = await drawn(image(page, file), w, h);
            expect(Math.abs(shown.width - w * scale), `${label}: ${shown.width} wide, not ${w * scale}`).toBeLessThanOrEqual(4);
            expect(Math.abs(shown.height - h * scale), `${label}: ${shown.height} tall, not ${h * scale}`).toBeLessThanOrEqual(4);
          }
          const one = (await image(page, 'screenshot.png').boundingBox())!;
          const among = (await page.locator('.sf-msg__files--several void-image').first().boundingBox())!;
          // Smaller among others, except where both fill the column.
          expect(among.width, `${size} at ${width} x ${height}`).toBeLessThanOrEqual(one.width);
          if (one.width < limit.column - 1) expect(among.width).toBeLessThan(one.width);
        }
      }
    });
  });
}

test('follows the sidebar as it is dragged wider', async ({ page }) => {
  await page.setViewportSize({ width: 950, height: 750 });
  await openStandalone(page);
  await loadAll(page);
  const before = (await page.locator('.sf-messages').boundingBox())!.width;
  const handle = (await page.getByRole('separator', { name: 'Resize sidebar' }).boundingBox())!;
  await page.mouse.move(handle.x + 2, 300);
  await page.mouse.down();
  for (let x = 20; x <= 180; x += 20) {
    await page.mouse.move(handle.x + x, 300);
    expect(await misfits(page)).toEqual([]);
  }
  await page.mouse.up();
  await expect.poll(async () => (await page.locator('.sf-messages').boundingBox())!.width).toBeLessThan(before - 150);
  expect(await misfits(page)).toEqual([]);
});

test('reserves the space before an image has loaded, at every size', async ({ page }) => {
  let release!: () => void;
  const held = new Promise<void>((r) => (release = r));
  await routeUntilClosed(page, /\/media\/(?!config)/, async (route) => {
    await held;
    await route.continue();
  });
  await page.setViewportSize({ width: 950, height: 750 });
  await openStandalone(page);
  const measure = () => page.locator('.sf-msg void-image').evaluateAll((els) => els.map((el) => [el.clientWidth, el.clientHeight]));
  const reserved: Record<string, number[][]> = {};
  for (const size of ['Small', 'Medium', 'Large']) {
    await choose(page, size);
    reserved[size] = await measure();
  }
  release();
  await loadAll(page);
  for (const size of ['Small', 'Medium', 'Large']) {
    await choose(page, size);
    expect(await measure(), size).toEqual(reserved[size]);
  }
});

test('remembers the size, and falls back to medium', async ({ page }) => {
  await installPreferences(page);
  await openStandalone(page);
  const list = page.locator('.sf-messages');
  await expect(list).toHaveAttribute('data-image-size', 'medium');
  await choose(page, 'Large');
  await expect(list).toHaveAttribute('data-image-size', 'large');
  await page.reload();
  await expect(list).toHaveAttribute('data-image-size', 'large');
  await settings(page).click();
  await expect(page.getByRole('radio', { name: 'Large' })).toBeChecked();
  expect(await chatStorage(page)).toEqual([]);
  await page.evaluate(() => {
    const w = window as unknown as { __WORKFORT_PREFERENCES__: { patch(ns: string, v: object): Promise<void> } };
    return w.__WORKFORT_PREFERENCES__.patch('sharkfin', { imageSize: 'enormous' });
  });
  await page.reload();
  await expect(list).toHaveAttribute('data-image-size', 'medium');
});

test('changes the size in every open window at once', async ({ page, context }) => {
  await installPreferences(context);
  const other = await context.newPage();
  await openStandalone(page);
  await openStandalone(other);
  await choose(page, 'Small');
  await expect(other.locator('.sf-messages')).toHaveAttribute('data-image-size', 'small');
  await settings(other).click();
  await expect(other.getByRole('radio', { name: 'Small' })).toBeChecked();
});

for (const [name, open] of MOUNTS.slice(0, 2)) {
  test(`someone without admin rights gets only the tabs everyone has: ${name}`, async ({ page }) => {
    const asked: string[] = [];
    page.on('request', (r) => {
      if (/\/admin\/|include_archived/.test(r.url())) asked.push(r.url());
    });
    page.on('websocket', (ws) =>
      ws.on('framesent', ({ payload }) => {
        if (/settings/.test(JSON.parse(String(payload)).type)) asked.push(String(payload));
      }),
    );
    await open(page);
    await settings(page).click();
    const dialog = page.locator('void-dialog[open]');
    await expect(dialog.getByRole('radiogroup', { name: 'Image size' })).toBeVisible();
    await expect(dialog.getByRole('tab')).toHaveText(['Preferences', 'Notifications', 'Groups', 'Handles', 'Webhooks']);
    await expect(dialog.getByRole('button', { name: 'Save' })).toHaveCount(0);
    await expect(dialog.locator('void-tabs-content')).toHaveCount(5);
    await page.waitForTimeout(300);
    expect(asked).toEqual([]);
  });
}

/** The message at the top of the pane, and how much of it is above the edge. */
const place = (page: Page) =>
  page.locator('.sf-messages').evaluate((list) => {
    const top = list.getBoundingClientRect().top;
    const row = [...list.querySelectorAll<HTMLElement>('.sf-msg')].find((r) => r.getBoundingClientRect().bottom > top + 1)!;
    const box = row.getBoundingClientRect();
    return { id: row.dataset.messageId, hidden: (top - box.top) / box.height };
  });

for (const [name, open] of MOUNTS.slice(0, 2)) {
  test(`keeps the reader's place when images change size: ${name}`, async ({ page }) => {
    await page.setViewportSize({ width: 1200, height: 500 });
    await open(page);
    await loadAll(page);
    for (const at of ['wide.png', 'small.png']) {
      await page.setViewportSize({ width: 1200, height: 500 });
      // The middle of this picture's message is at the top edge.
      await image(page, at).evaluate((el) => {
        const list = el.closest('.sf-messages')!;
        const row = el.closest('.sf-msg')!.getBoundingClientRect();
        list.scrollTop += row.top + row.height / 2 - list.getBoundingClientRect().top;
      });
      await page.waitForTimeout(100);
      const before = await place(page);
      const same = async (label: string) => {
        await page.waitForTimeout(150);
        const now = await place(page);
        expect(now.id, label).toBe(before.id);
        expect(Math.abs(now.hidden - before.hidden), label).toBeLessThan(0.05);
      };
      for (const size of ['Large', 'Small', 'Medium']) {
        await choose(page, size);
        await same(size);
      }
      for (const width of [950, 700, 1200]) {
        await page.setViewportSize({ width, height: 500 });
        await same(`${width} wide`);
      }
    }
  });
}

test('stays at the newest message when images change size', async ({ page }) => {
  await page.setViewportSize({ width: 1200, height: 500 });
  await openStandalone(page);
  await loadAll(page);
  const list = page.locator('.sf-messages');
  await list.evaluate((el) => void (el.scrollTop = el.scrollHeight));
  for (const size of ['Large', 'Small', 'Medium']) {
    await choose(page, size);
    await expect.poll(() => list.evaluate((el) => el.scrollHeight - el.clientHeight - el.scrollTop)).toBeLessThanOrEqual(1);
  }
});

test('still shows an image with the pointer on it', async ({ page }) => {
  await openStandalone(page);
  const picture = image(page, 'screenshot.png');
  await picture.scrollIntoViewIfNeeded();
  await imageLoaded(picture.locator('> img'));
  await picture.hover();
  await page.waitForTimeout(400);
  const { data } = await page.evaluate(
    async (png) => {
      const bitmap = await createImageBitmap(await (await fetch(`data:image/png;base64,${png}`)).blob());
      const ctx = new OffscreenCanvas(bitmap.width, bitmap.height).getContext('2d')!;
      ctx.drawImage(bitmap, 0, 0);
      return { data: [...ctx.getImageData(bitmap.width / 2, bitmap.height / 2, 1, 1).data] };
    },
    (await picture.screenshot()).toString('base64'),
  );
  // The picture is #3b82f6; a light tint over it is fine.
  for (const [i, c] of [0x3b, 0x82, 0xf6].entries()) expect(Math.abs(data[i]! - c), String(data)).toBeLessThan(40);
});
