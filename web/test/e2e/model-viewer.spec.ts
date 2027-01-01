// 3D models in messages, against a real daemon: their pictures, made as they are attached, and the 3D view they open
// in, standalone and in the Scope module-federation mount.
import { test, expect, type Locator, type Page } from '@playwright/test';
import { mkdirSync } from 'fs';
import { hideCameras } from './no-cameras';
import { channelWith, archiveChannel, postFiles, request, type ViewerFile } from './image-viewer';
import { modelObj, modelStep, modelStepConstruction, modelStepIncomplete, modelStl, model3mf } from './model-files';
import { BFF, getConfig, openScopeHost } from './scope-host';

// These tests pick files with the paperclip; camera.spec.ts has its menu.
test.beforeEach(({ page }) => hideCameras(page));

const STL: ViewerFile = { name: 'bracket.stl', mimeType: '', buffer: modelStl() };
const OBJ: ViewerFile = { name: 'wedge.obj', mimeType: '', buffer: modelObj() };
const THREE_MF: ViewerFile = { name: 'plate.3mf', mimeType: '', buffer: model3mf() };
const STEP: ViewerFile = { name: 'flange.step', mimeType: '', buffer: modelStep() };
const STEP_CONSTRUCTION: ViewerFile = { name: 'flange-construction.step', mimeType: '', buffer: modelStepConstruction() };
const STP: ViewerFile = { name: 'flange-incomplete.stp', mimeType: '', buffer: modelStepIncomplete() };
const BROKEN_STEP: ViewerFile = { name: 'broken.step', mimeType: '', buffer: Buffer.from('ISO-10303-21;\nHEADER;\nENDSEC;\nEND-ISO-10303-21;\n') };
const BROKEN: ViewerFile = { name: 'broken.stl', mimeType: '', buffer: Buffer.from('solid broken\n  facet normal 0 0 1\n') };

const tokens = () => getConfig().modelTokens[test.info().project.name]!;

const channels: string[] = [];
test.afterAll(async () => {
  for (const channel of channels.splice(0)) await archiveChannel(getConfig(), channel);
});

async function newChannel(): Promise<string> {
  const { reader, poster } = tokens();
  const channel = await channelWith(getConfig(), 'models', [reader, poster]);
  channels.push(channel);
  return channel;
}

/** Counts the WebGL contexts the page asks for. */
async function countContexts(page: Page): Promise<() => Promise<number>> {
  await page.addInitScript(() => {
    const w = window as unknown as { glContexts: number };
    w.glContexts = 0;
    for (const proto of [HTMLCanvasElement.prototype, globalThis.OffscreenCanvas?.prototype]) {
      if (!proto) continue;
      const get = proto.getContext as (...args: unknown[]) => unknown;
      proto.getContext = function (this: unknown, ...args: unknown[]) {
        if (String(args[0]).startsWith('webgl')) w.glContexts++;
        return get.apply(this, args);
      } as never;
    }
  });
  return () => page.evaluate(() => (window as unknown as { glContexts: number }).glContexts);
}

/** The addresses the page gets the STEP reader from, and those of the workers it runs in. */
function stepReader(page: Page): { wasm: string[]; workers: string[] } {
  const seen: { wasm: string[]; workers: string[] } = { wasm: [], workers: [] };
  page.on('response', (r) => {
    if (r.url().includes('step.wasm')) seen.wasm.push(`${r.status()} ${new URL(r.url()).pathname}`);
  });
  page.on('worker', (w) => {
    if (w.url().includes('step-worker')) seen.workers.push(new URL(w.url()).pathname);
  });
  return seen;
}

async function openStandalone(page: Page, channel: string, token = tokens().reader): Promise<void> {
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${token}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  await expect(page.locator('void-compose-input')).toBeVisible();
}

/** Sends a model from the message box, which takes one file at a time, once its picture is drawn. */
async function send(page: Page, file: ViewerFile, body: string): Promise<void> {
  const chooser = page.waitForEvent('filechooser');
  await page.getByRole('button', { name: 'Attach files' }).click();
  await (await chooser).setFiles(file);
  // The tray shows the picture too.
  const chip = page.locator('.sf-upload-tray void-file-chip');
  await expect(chip).toHaveAttribute('thumbnail', /^blob:/, { timeout: 20_000 });
  await expect(page.locator('body > void-model-viewer')).toHaveCount(0);
  await page.locator('void-compose-input textarea').fill(body);
  await page.getByRole('button', { name: 'Send' }).click();
  await expect(card(page, file.name)).toBeVisible();
  await expect(chip).toHaveCount(0);
}

const card = (page: Page, name: string) => page.locator('.sf-model').filter({ hasText: name });

/** Opens a model with a press on its picture, and waits until it is drawn. */
async function view(page: Page, name: string): Promise<Locator> {
  await card(page, name).getByRole('button', { name: `View ${name} in 3D` }).click();
  const dialog = page.getByRole('dialog', { name });
  await expect(dialog).toBeVisible();
  await expect(dialog.locator('.sf-viewer-header__file')).toHaveText(name);
  await expect(dialog.locator('void-model-viewer')).toHaveAttribute('state', 'rendered', { timeout: 20_000 });
  return dialog;
}

/** The share of a picture's or view's pixels that something is drawn on. */
const drawnShare = (img: Locator) =>
  img.evaluate((el: HTMLImageElement) => {
    const c = document.createElement('canvas');
    c.width = 160;
    c.height = 120;
    const ctx = c.getContext('2d')!;
    ctx.drawImage(el, 0, 0, c.width, c.height);
    const { data } = ctx.getImageData(0, 0, c.width, c.height);
    let drawn = 0;
    for (let i = 3; i < data.length; i += 4) if (data[i]! > 128) drawn++;
    return drawn / (data.length / 4);
  });

/** How many different greys a picture has, in 16 steps, where something is drawn. */
const shades = (img: Locator) =>
  img.evaluate((el: HTMLImageElement) => {
    const c = document.createElement('canvas');
    c.width = 160;
    c.height = 120;
    const ctx = c.getContext('2d')!;
    ctx.drawImage(el, 0, 0, c.width, c.height);
    const { data } = ctx.getImageData(0, 0, c.width, c.height);
    const seen = new Set<number>();
    for (let i = 0; i < data.length; i += 4) if (data[i + 3]! > 250) seen.add((data[i]! + data[i + 1]! + data[i + 2]!) >> 4);
    return seen.size;
  });

test('a model attached in the app gets a picture, which others see without any 3D', async ({ page, browser }) => {
  const channel = await newChannel();
  await openStandalone(page, channel, tokens().poster);
  for (const file of [STL, THREE_MF, OBJ, STEP]) await send(page, file, 'A part');

  const context = await browser.newContext();
  const reader = await context.newPage();
  const contexts = await countContexts(reader);
  await openStandalone(reader, channel);
  for (const { name } of [STL, THREE_MF, OBJ, STEP]) {
    const poster = card(reader, name).locator('.sf-model__poster');
    await poster.scrollIntoViewIfNeeded();
    await expect.poll(() => poster.evaluate((el: HTMLImageElement) => el.naturalWidth)).toBe(640);
    expect(await drawnShare(poster)).toBeGreaterThan(0.03);
  }
  expect(await contexts()).toBe(0);
  await context.close();
});

/** Waits for the picture the page draws of a model that has none on the server, and checks that there is a part in it. */
async function drawnHere(page: Page, name: string): Promise<Locator> {
  const poster = card(page, name).locator('.sf-model__poster[src^="blob:"]');
  await expect(poster).toBeVisible({ timeout: 40_000 });
  await expect.poll(() => poster.evaluate((el: HTMLImageElement) => el.complete && el.naturalWidth)).toBe(640);
  const share = await drawnShare(poster);
  expect(share).toBeGreaterThan(0.03);
  expect(share).toBeLessThan(0.97);
  // Shaded, not a flat shape.
  expect(await shades(poster)).toBeGreaterThan(3);
  await expect(card(page, name).locator('.sf-model__icon')).toHaveCount(0);
  return poster;
}

test('a model sent without a picture gets one from the page, and opens in 3D', async ({ page }) => {
  const channel = await newChannel();
  await postFiles(getConfig(), tokens().poster, channel, 'From the CLI', [STL, THREE_MF, OBJ]);
  await page.addInitScript(() => {
    // The most viewers at once, and whether any of them ever took up room or could be seen.
    const seen = { most: 0, visible: false };
    (window as unknown as { viewers: typeof seen }).viewers = seen;
    const look = () => {
      const all = [...document.querySelectorAll('body > void-model-viewer')];
      seen.most = Math.max(seen.most, all.length);
      if (all.some((v) => v.getClientRects().length > 0)) seen.visible = true;
    };
    new MutationObserver(look).observe(document, { childList: true, subtree: true });
    const frame = () => {
      look();
      requestAnimationFrame(frame);
    };
    frame();
  });
  const contexts = await countContexts(page);
  await openStandalone(page, channel);
  for (const { name } of [STL, THREE_MF, OBJ]) await drawnHere(page, name);
  await expect(page.locator('void-model-viewer')).toHaveCount(0);
  expect(await page.evaluate(() => (window as unknown as { viewers: object }).viewers)).toEqual({ most: 1, visible: false });
  // The viewers took turns with one context.
  expect(await contexts()).toBe(1);

  await view(page, STL.name);
  await page.keyboard.press('Escape');
  await expect(page.locator('void-model-viewer')).toHaveCount(0);
  await expect(card(page, STL.name).locator('.sf-model__poster')).toBeVisible();
});

test('a model far up the channel is fetched only when the reader comes near it', async ({ page }) => {
  const channel = await newChannel();
  await postFiles(getConfig(), tokens().poster, channel, 'From the CLI', [STL]);
  for (let i = 0; i < 40; i++) await request(getConfig(), tokens().poster, 'send_message', { channel, body: `Later message ${i}` });
  const fetched: string[] = [];
  page.on('request', (r) => {
    if (/\/media\/[^/?]+\?/.test(r.url())) fetched.push(r.url());
  });
  await openStandalone(page, channel);
  await expect(page.getByText('Later message 39')).toBeVisible();
  await expect(card(page, STL.name)).toHaveCount(1);
  await page.waitForTimeout(1000);
  expect(fetched).toEqual([]);
  await card(page, STL.name).scrollIntoViewIfNeeded();
  await drawnHere(page, STL.name);
  expect(fetched).toHaveLength(1);
});

test('models open in 3D one at a time, in the gallery of their message', async ({ page }) => {
  const channel = await newChannel();
  await postFiles(getConfig(), tokens().poster, channel, 'Parts to check', [STL, THREE_MF, OBJ]);
  await openStandalone(page, channel);
  await expect(card(page, STL.name).locator('.sf-model__format')).toHaveText('STL');
  for (const { name } of [STL, THREE_MF, OBJ]) await drawnHere(page, name);

  const dialog = await view(page, STL.name);
  // The view fits the stage with its line of dimensions, without scrolling.
  const fits = await dialog.locator('.sf-model-lightbox').evaluate((el) => {
    const v = el.querySelector('void-model-viewer')!.getBoundingClientRect();
    const box = el.getBoundingClientRect();
    return v.bottom <= box.bottom + 1 && v.height > box.height * 0.8 && v.width > box.width * 0.9;
  });
  expect(fits).toBe(true);
  // The arrow keys turn the model while the view has the focus: they don't browse the gallery.
  const camera = () => dialog.locator('void-model-viewer').evaluate((el) => JSON.stringify((el as unknown as { camera: object }).camera));
  const before = await camera();
  await dialog.locator('void-model-viewer canvas').focus();
  await page.keyboard.press('ArrowRight');
  await expect.poll(camera).not.toBe(before);
  await expect(dialog.locator('.sf-viewer-header__file')).toHaveText(STL.name);

  // The next model takes the place of the first.
  await dialog.getByRole('button', { name: /^Next/ }).click();
  const next = page.getByRole('dialog', { name: THREE_MF.name });
  await expect(next.locator('void-model-viewer')).toHaveAttribute('state', 'rendered', { timeout: 20_000 });
  await expect(page.locator('void-model-viewer')).toHaveCount(1);

  const saved = page.waitForEvent('download');
  await next.getByRole('link', { name: /^Download/ }).click();
  expect((await saved).suggestedFilename()).toBe(THREE_MF.name);

  await page.keyboard.press('Escape');
  await expect(next).toBeHidden();
  await expect(page.locator('void-model-viewer')).toHaveCount(0);
});

test('a STEP part opens in 3D, and only then is its reader loaded', async ({ page }) => {
  const channel = await newChannel();
  // With their pictures on the server: a STEP file without one needs the reader for that.
  await openStandalone(page, channel, tokens().poster);
  for (const file of [STL, STEP]) await send(page, file, 'From CAD');
  await page.goto('about:blank');
  const reader = stepReader(page);
  await openStandalone(page, channel);
  await expect(card(page, STEP.name).locator('.sf-model__poster')).toBeVisible();
  await view(page, STL.name);
  await page.keyboard.press('Escape');
  await expect(page.locator('void-model-viewer')).toHaveCount(0);
  expect(reader.wasm).toEqual([]);

  const viewer = (await view(page, STEP.name)).locator('void-model-viewer');
  await expect(viewer).toHaveAttribute('data-size', '60x40x30');
  await expect(viewer).not.toHaveAttribute('data-incomplete');
  expect(reader.wasm).toHaveLength(1);
  expect(reader.wasm[0]).toMatch(/^200 \/ui\/assets\//);
  expect(reader.workers).toHaveLength(1);
});

test('a whole STEP part with an unused construction solid has no warning', async ({ page }) => {
  const channel = await newChannel();
  await postFiles(getConfig(), tokens().poster, channel, 'From CAD', [STEP_CONSTRUCTION]);
  await openStandalone(page, channel);
  const dialog = await view(page, STEP_CONSTRUCTION.name);
  await expect(dialog.locator('void-model-viewer')).toHaveAttribute('data-size', '60x40x30');
  await expect(dialog.locator('void-model-viewer')).not.toHaveAttribute('data-incomplete');
  await expect(dialog.getByText('Some of this model could not be read.')).toHaveCount(0);
});

test('a STEP part that is read in part is shown, and says so', async ({ page }) => {
  const channel = await newChannel();
  await postFiles(getConfig(), tokens().poster, channel, 'From CAD', [STP]);
  await openStandalone(page, channel);
  const dialog = await view(page, STP.name);
  await expect(dialog.locator('void-model-viewer')).toHaveAttribute('data-incomplete');
  const note = dialog.getByText('Some of this model could not be read.');
  await expect(note).toBeVisible();
  // The view makes room for the line: its frame stays whole.
  const over = await dialog.locator('.sf-model-lightbox').evaluate(
    (el) => el.querySelector('void-model-viewer')!.getBoundingClientRect().bottom - el.getBoundingClientRect().bottom,
  );
  expect(over).toBeLessThanOrEqual(1);
  await expect(dialog.getByRole('alert')).toHaveCount(0);
});

test('Download is in the options menu of the card', async ({ page }) => {
  const channel = await newChannel();
  await postFiles(getConfig(), tokens().poster, channel, 'One part', [STL]);
  await openStandalone(page, channel);
  await card(page, STL.name).getByRole('button', { name: `More options for ${STL.name}` }).click();
  const saved = page.waitForEvent('download');
  await page.getByRole('menuitem', { name: 'Download' }).click();
  expect((await saved).suggestedFilename()).toBe(STL.name);
});

test('a model that cannot be shown says so and offers the file', async ({ page }) => {
  const channel = await newChannel();
  await postFiles(getConfig(), tokens().poster, channel, 'Trouble', [BROKEN, BROKEN_STEP]);
  await openStandalone(page, channel);
  await expect(card(page, BROKEN_STEP.name).locator('.sf-model__format')).toHaveText('STEP');
  for (const { name } of [BROKEN, BROKEN_STEP]) {
    await expect(card(page, name).locator('.sf-model__icon')).toBeVisible({ timeout: 40_000 });
    await expect(card(page, name).locator('void-spinner, .sf-model__poster')).toHaveCount(0);
    await card(page, name).getByRole('button', { name: `View ${name} in 3D` }).click();
    const dialog = page.getByRole('dialog', { name });
    await expect(dialog.getByRole('alert')).toBeVisible({ timeout: 20_000 });
    const saved = page.waitForEvent('download');
    await dialog.locator('.sf-doc-state').getByRole('button', { name: 'Download' }).click();
    expect((await saved).suggestedFilename()).toBe(name);
    await page.keyboard.press('Escape');
    await expect(dialog).toBeHidden();
  }
});

for (const oldVoidable of [false, true]) {
  test(`models open in Scope${oldVoidable ? ' with an older Voidable, or are files to download' : ''}`, async ({ page }) => {
    const channel = await newChannel();
    await postFiles(getConfig(), tokens().poster, channel, 'In Scope', [STL]);
    const errors = await openScopeHost(page, { token: tokens().reader, channel, oldVoidable });
    if (oldVoidable && (await page.locator(`void-file-chip[name="${STL.name}"], .sf-model`).first().getAttribute('class')) !== 'sf-model') {
      await expect(page.locator(`void-file-chip[name="${STL.name}"]`)).toBeVisible();
    } else {
      await drawnHere(page, STL.name);
      await view(page, STL.name);
      await page.keyboard.press('Escape');
      await expect(page.locator('void-model-viewer')).toHaveCount(0);
    }
    expect(errors).toEqual([]);
  });
}

test('a STEP part opens in Scope, with its reader from under the remote', async ({ page }) => {
  const channel = await newChannel();
  await postFiles(getConfig(), tokens().poster, channel, 'In Scope', [STEP]);
  const reader = stepReader(page);
  const errors = await openScopeHost(page, { token: tokens().reader, channel });
  await drawnHere(page, STEP.name);
  const dialog = await view(page, STEP.name);
  await expect(dialog.locator('void-model-viewer')).toHaveAttribute('data-size', '60x40x30');
  // For the picture, and for the 3D view.
  expect(reader.wasm.length).toBeGreaterThan(0);
  for (const from of reader.wasm) expect(from.startsWith(`200 ${BFF}/ui/assets/`)).toBe(true);
  // In a worker: a large part would hold up the whole page otherwise.
  expect(reader.workers).toHaveLength(2);
  for (const from of reader.workers) expect(from.startsWith(`${BFF}/ui/assets/`)).toBe(true);
  expect(errors).toEqual([]);
});

// Pictures for the review, when asked for: MODEL_SHOTS=<directory>.
for (const scheme of ['dark', 'light'] as const) {
  test(`screenshots, ${scheme}`, async ({ page }) => {
    const dir = process.env.MODEL_SHOTS;
    test.skip(!dir, 'MODEL_SHOTS is not set');
    mkdirSync(dir!, { recursive: true });
    const channel = await newChannel();
    await page.emulateMedia({ colorScheme: scheme });
    await openStandalone(page, channel, tokens().poster);
    await send(page, STL, 'The bracket, ready to print');
    await send(page, STEP, 'And the flange, from CAD');
    await expect(page.locator('.sf-model__poster')).toHaveCount(2);
    await postFiles(getConfig(), tokens().poster, channel, 'From the CLI', [STP]);
    await expect(page.locator('.sf-model')).toHaveCount(3);
    await drawnHere(page, STP.name);
    const name = `${dir}/${test.info().project.name}-${scheme}`;
    await page.screenshot({ path: `${name}-inline.png` });
    await card(page, STL.name).getByRole('button', { name: /^More options/ }).click();
    await expect(page.getByRole('menuitem', { name: 'Download' })).toBeVisible();
    await page.screenshot({ path: `${name}-menu.png` });
    await page.keyboard.press('Escape');
    await view(page, STL.name);
    await page.screenshot({ path: `${name}-viewer.png` });
    for (const [file, shot] of [[STEP, 'step'], [STP, 'step-incomplete']] as const) {
      await page.keyboard.press('Escape');
      await expect(page.locator('void-model-viewer')).toHaveCount(0);
      await view(page, file.name);
      await page.screenshot({ path: `${name}-${shot}.png` });
    }
  });
}

// The same card in both layouts and themes, for a model that came without a picture. One message for all: the daemon
// limits how fast someone uploads.
let cliChannel: Promise<string> | undefined;
async function fromCli(): Promise<string> {
  const channel = await newChannel();
  await postFiles(getConfig(), tokens().poster, channel, 'From the CLI', [STL]);
  return channel;
}
for (const where of ['standalone', 'scope'] as const) {
  for (const size of ['desktop', 'phone'] as const) {
    for (const scheme of ['dark', 'light'] as const) {
      test(`screenshots of a model from the CLI, ${where}, ${size}, ${scheme}`, async ({ page }) => {
        const dir = process.env.MODEL_SHOTS;
        test.skip(!dir, 'MODEL_SHOTS is not set');
        mkdirSync(dir!, { recursive: true });
        const channel = await (cliChannel ??= fromCli());
        await page.setViewportSize(size === 'phone' ? { width: 390, height: 844 } : { width: 1280, height: 800 });
        await page.emulateMedia({ colorScheme: scheme });
        if (where === 'scope') {
          // The host page is dark. Before the model is drawn: its plate takes the colours of the theme.
          await page.addInitScript((theme) => {
            new MutationObserver((_, observer) => {
              if (!document.documentElement) return;
              document.documentElement.dataset.theme = theme;
              observer.disconnect();
            }).observe(document, { childList: true });
          }, scheme);
          await openScopeHost(page, { token: tokens().reader, channel });
        } else await openStandalone(page, channel);
        const name = `${dir}/${test.info().project.name}-cli-${where}-${size}-${scheme}`;
        await drawnHere(page, STL.name);
        await page.screenshot({ path: `${name}-inline.png` });
        await view(page, STL.name);
        await page.screenshot({ path: `${name}-viewer.png` });
      });
    }
  }
}
