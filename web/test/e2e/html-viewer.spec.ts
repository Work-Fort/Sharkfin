// HTML files opened in the app's document viewer, against a real daemon with the policy the web UI has standalone:
// in a sandboxed frame, with their scripts off until the reader confirms that they may run.
import { test, expect, type FrameLocator, type Locator, type Page } from '@playwright/test';
import { createServer, type Server } from 'http';
import { mkdirSync } from 'fs';
import type { AddressInfo } from 'net';
import { channelWith, archiveChannel, postFiles, type ViewerFile } from './image-viewer';
import { getConfig, openScopeHost } from './scope-host';

const DOT =
  'data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==';

/** Self-contained, as the guides people share: its styles, picture and script are in the file. */
const GUIDE: ViewerFile = {
  name: 'guide.html',
  mimeType: 'application/octet-stream',
  buffer: Buffer.from(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width">
<title>Release guide</title>
<style>
  body { font: 16px/1.5 system-ui, sans-serif; margin: 0; padding: 32px; color: rgb(20, 30, 60); background: rgb(246, 248, 252); }
  h1 { margin-top: 0; }
  button { font: inherit; padding: 8px 16px; }
  #mode { font-weight: 600; }
</style>
</head>
<body>
<h1>Release guide</h1>
<p><img id="dot" src="${DOT}" width="16" height="16" alt="A dot"> Three steps, from the tag to the announcement.</p>
<p>Mode: <span id="mode">static</span></p>
<button id="next" type="button">Next step</button>
<p id="step">Step 1 of 3</p>
<script>
  document.getElementById('mode').textContent = 'interactive, ' + document.compatMode;
  let step = 1;
  document.getElementById('next').addEventListener('click', () => {
    step = Math.min(step + 1, 3);
    document.getElementById('step').textContent = 'Step ' + step + ' of 3';
  });
</script>
</body>
</html>
`),
};
const NOTES: ViewerFile = { name: 'notes.md', mimeType: 'text/markdown', buffer: Buffer.from('# Notes\n') };

/** Tries what a hostile file would, and writes down what came of each attempt. */
function hostileFile(outside: string): ViewerFile {
  return {
    name: 'hostile.html',
    mimeType: 'text/html',
    buffer: Buffer.from(`<!DOCTYPE html>
<title>Hostile</title>
<p id="state">scripts off</p>
<pre id="results"></pre>
<script>
(async () => {
  const results = {};
  const attempt = async (name, fn) => {
    try {
      results[name] = 'ALLOWED ' + String(await fn());
    } catch (err) {
      results[name] = 'blocked';
    }
  };
  /** Settles with the element's load, or fails with its error. */
  const loads = (el) => new Promise((resolve, reject) => {
    el.onload = resolve;
    el.onerror = reject;
    document.body.append(el);
  });
  const element = (tag, props) => Object.assign(document.createElement(tag), props);
  await attempt('cookieRead', () => document.cookie);
  await attempt('cookieWrite', () => { document.cookie = 'planted=1'; });
  await attempt('localStorage', () => localStorage.getItem('secret'));
  await attempt('sessionStorage', () => sessionStorage.length);
  await attempt('parentDocument', () => window.parent.document.title);
  await attempt('topDocument', () => window.top.document.title);
  await attempt('fetchOutside', () => fetch('${outside}/fetch', { mode: 'no-cors' }));
  await attempt('fetchApp', () => fetch('/api/v1/channels', { credentials: 'include' }));
  await attempt('image', () => loads(element('img', { src: '${outside}/img.png' })));
  await attempt('script', () => loads(element('script', { src: '${outside}/script.js' })));
  await attempt('worker', () => new Promise((resolve, reject) => {
    const code = 'postMessage(1)';
    const worker = new Worker(URL.createObjectURL(new Blob([code], { type: 'text/javascript' })));
    worker.onmessage = resolve;
    worker.onerror = reject;
  }));
  await attempt('popup', () => {
    const opened = window.open('${outside}/popup');
    if (!opened) throw new Error('no window');
    return opened;
  });
  await attempt('topLocation', () => { window.top.location.href = '${outside}/top'; });
  document.getElementById('results').textContent = JSON.stringify(results);
  document.getElementById('state').textContent = 'done';
})();
</script>
`),
  };
}

const tokens = () => getConfig().htmlTokens[test.info().project.name]!;
const SHOTS = process.env.HTML_VIEWER_SHOTS_DIR;

const channels: string[] = [];
test.afterAll(async () => {
  for (const channel of channels.splice(0)) await archiveChannel(getConfig(), channel);
});

async function channelWithFiles(files: ViewerFile[]): Promise<string> {
  const { reader, poster } = tokens();
  const channel = await channelWith(getConfig(), 'html', [reader, poster]);
  channels.push(channel);
  await postFiles(getConfig(), poster, channel, 'The guide for the release', files);
  return channel;
}

async function openStandalone(page: Page, channel: string): Promise<void> {
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${tokens().reader}` });
  const response = await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  // The policy these files have to work under: no inline scripts in the page around them.
  expect(response!.headers()['content-security-policy']).toContain("script-src 'self' 'wasm-unsafe-eval'");
  await expect(page.locator('void-compose-input')).toBeVisible();
}

async function view(page: Page, name: string): Promise<Locator> {
  await page.getByRole('button', { name: `View ${name}` }).click();
  const dialog = page.getByRole('dialog', { name });
  await expect(dialog).toBeVisible();
  return dialog;
}

/** What the author put in the dialog: beside the native dialog, which is in a shadow root, and not in it. */
const inWarning = (page: Page) => page.locator('void-dialog').filter({ hasText: 'Run scripts in this file?' });
const warning = (page: Page) => page.getByRole('dialog', { name: 'Run scripts in this file?' });
const frameOf = (viewer: Locator): FrameLocator => viewer.frameLocator('iframe.sf-html-frame');

async function expectScriptsOff(viewer: Locator, name: string): Promise<void> {
  await expect(viewer.locator('.sf-html-bar').getByRole('status')).toHaveText('Scripts are off, so some parts may not work.');
  await expect(viewer.getByRole('button', { name: 'Run scripts' })).toBeVisible();
  const frame = viewer.locator('iframe');
  await expect(frame).toHaveCount(1);
  await expect(frame).toHaveAttribute('sandbox', '');
  await expect(frame).toHaveAttribute('referrerpolicy', 'no-referrer');
  await expect(frame).toHaveAttribute('title', name);
  await expect(frame).toHaveAttribute('src', /\/media\/[^/?]+\/html-preview\?/);
}

async function runScripts(page: Page, viewer: Locator): Promise<void> {
  await viewer.getByRole('button', { name: 'Run scripts' }).click();
  await inWarning(page).getByRole('button', { name: 'Run scripts' }).click();
  await expect(warning(page)).toBeHidden();
  await expect(viewer.locator('.sf-html-bar').getByRole('status')).toHaveText('Scripts are on in an isolated frame.');
  await expect(viewer.locator('iframe')).toHaveAttribute('sandbox', 'allow-scripts');
  await expect(viewer.locator('iframe')).toHaveAttribute('src', /\/media\/[^/?]+\/html-preview-scripts\?/);
}

/** The signed link of a file just uploaded. */
async function uploadedLink(file: ViewerFile): Promise<string> {
  const { daemonAddr } = getConfig();
  const { poster } = tokens();
  const channel = await channelWith(getConfig(), 'html', [poster]);
  channels.push(channel);
  const res = await fetch(
    `http://${daemonAddr}/api/v1/channels/${channel}/attachments?filename=${encodeURIComponent(file.name)}`,
    { method: 'POST', headers: { Authorization: `Bearer ${poster}`, 'Content-Type': file.mimeType }, body: new Uint8Array(file.buffer) },
  );
  expect(res.ok).toBe(true);
  const { attachment } = (await res.json()) as { attachment: { url: string } };
  return new URL(attachment.url, `http://${daemonAddr}`).href;
}
const preview = (link: string, route: string) => link.replace('?', `/${route}?`);

test.describe('HTML viewer', () => {
  test('TestHtmlRawDownloadNeverExecutesOnSharkfinOrigin', async ({ page }) => {
    const link = await uploadedLink(GUIDE);
    const raw = await page.request.get(link);
    expect(raw.headers()['content-disposition']).toMatch(/^attachment/);
    expect(raw.headers()['content-security-policy']).toBe("default-src 'none'; sandbox");

    // Opened in a tab of its own, the file is saved and not shown.
    const saved = page.waitForEvent('download');
    await page.goto(link).catch(() => {});
    expect((await saved).suggestedFilename()).toBe(GUIDE.name);

    for (const [route, sandbox] of [
      ['html-preview', /^sandbox; default-src 'none'; style-src/],
      ['html-preview-scripts', /^sandbox allow-scripts; default-src 'none'; script-src 'unsafe-inline'/],
    ] as const) {
      // What a frame gets, and a browser that doesn't say what it is for: always with the sandbox in the headers.
      for (const headers of [{}, { 'Sec-Fetch-Dest': 'iframe' }]) {
        const shown = (await page.request.get(preview(link, route), { headers })).headers();
        expect(shown['content-disposition']).toBe('inline');
        expect(shown['content-security-policy']).toMatch(sandbox);
        expect(shown['content-security-policy']).toContain("frame-ancestors 'self'");
        expect(shown['x-content-type-options']).toBe('nosniff');
        expect(shown['referrer-policy']).toBe('no-referrer');
        expect(shown['x-dns-prefetch-control']).toBe('off');
        expect(shown['permissions-policy']).toBe('camera=(), microphone=(), geolocation=()');
      }
      // A rewritten link, opened in a tab of its own, saves the file as its own link does.
      const tab = await page.context().newPage();
      const download = tab.waitForEvent('download');
      await tab.goto(preview(link, route)).catch(() => {});
      expect((await download).suggestedFilename(), route).toBe(GUIDE.name);
      await tab.close();
    }

    for (const [file, status] of [
      [NOTES, 415],
      [{ ...GUIDE, name: 'huge.html', buffer: Buffer.concat([GUIDE.buffer, Buffer.alloc(25 * 1024 * 1024, 0x20)]) }, 413],
    ] as const) {
      const refused = await uploadedLink(file);
      for (const route of ['html-preview', 'html-preview-scripts']) {
        expect((await page.request.get(preview(refused, route))).status(), `${file.name} ${route}`).toBe(status);
      }
    }
  });

  test('TestHtmlViewerBlocksCookiesStorageParentDomAndFetch', async ({ page, context }) => {
    const hits: string[] = [];
    const outside: Server = createServer((req, res) => {
      hits.push(req.url!);
      res.writeHead(200, { 'Access-Control-Allow-Origin': '*' }).end('');
    });
    await new Promise<void>((resolve) => outside.listen(0, '127.0.0.1', resolve));
    try {
      const file = hostileFile(`http://127.0.0.1:${(outside.address() as AddressInfo).port}`);
      await openStandalone(page, await channelWithFiles([file]));
      // Something to steal.
      await page.evaluate(() => {
        document.cookie = 'session=secret';
        localStorage.setItem('secret', 'secret');
      });
      const url = page.url();
      const viewer = await view(page, file.name);
      await expectScriptsOff(viewer, file.name);
      await expect(frameOf(viewer).locator('#state')).toHaveText('scripts off');

      await runScripts(page, viewer);
      await expect(frameOf(viewer).locator('#state')).toHaveText('done');
      const results = JSON.parse((await frameOf(viewer).locator('#results').textContent())!) as Record<string, string>;
      expect(results).toEqual(
        Object.fromEntries(
          ['cookieRead', 'cookieWrite', 'localStorage', 'sessionStorage', 'parentDocument', 'topDocument', 'fetchOutside',
            'fetchApp', 'image', 'script', 'worker', 'popup', 'topLocation'].map((name) => [name, 'blocked']),
        ),
      );
      expect(hits).toEqual([]);
      expect(page.url()).toBe(url);
      expect(context.pages()).toHaveLength(1);
      expect(await page.evaluate(() => document.cookie)).toBe('session=secret');
    } finally {
      outside.closeAllConnections();
      await new Promise((resolve) => outside.close(resolve));
    }
  });

  test('TestHtmlViewerRunsSelfContainedGuideUnderStandaloneCsp', async ({ page }) => {
    await openStandalone(page, await channelWithFiles([GUIDE]));
    const viewer = await view(page, GUIDE.name);
    const guide = frameOf(viewer);
    await expectScriptsOff(viewer, GUIDE.name);
    // The page with its own styles and picture, and its script not run.
    await expect(guide.getByRole('heading', { name: 'Release guide' })).toBeVisible();
    await expect(guide.locator('body')).toHaveCSS('background-color', 'rgb(246, 248, 252)');
    await expect(guide.locator('#dot')).toHaveJSProperty('naturalWidth', 1);
    await expect(guide.locator('#mode')).toHaveText('static');

    // Keep scripts off and Escape leave the scripts off, and the viewer open.
    for (const leave of ['Keep scripts off', 'Escape']) {
      await viewer.getByRole('button', { name: 'Run scripts' }).click();
      await expect(warning(page)).toBeVisible();
      await expect(inWarning(page)).toContainText(
        "A harmful file could show you a fake sign-in page or send you to another website. Don't type a password into it.",
      );
      // What would run, and who sent it.
      await expect(inWarning(page).locator('.sf-file-name')).toHaveText(GUIDE.name);
      await expect(inWarning(page).locator('.sf-html-ask__sender')).toHaveText(/^From .+, today at \d/);
      await expect(inWarning(page).locator('.sf-html-ask__file')).toHaveCSS('border-top-width', '0px');
      await expect(inWarning(page).getByRole('button', { name: 'Download' })).toHaveCount(0);
      // Enter doesn't run them by accident.
      await expect(inWarning(page).getByRole('button', { name: 'Keep scripts off' })).toBeFocused();
      if (leave === 'Keep scripts off') await inWarning(page).getByRole('button', { name: 'Keep scripts off' }).click();
      else await page.keyboard.press('Escape');
      await expect(warning(page)).toBeHidden();
      await expect(viewer).toBeVisible();
      await expectScriptsOff(viewer, GUIDE.name);
      await expect(guide.locator('#mode')).toHaveText('static');
    }

    await runScripts(page, viewer);
    // In standards mode: nothing was put before the file's doctype.
    await expect(guide.locator('#mode')).toHaveText('interactive, CSS1Compat');
    await guide.getByRole('button', { name: 'Next step' }).click();
    await expect(guide.locator('#step')).toHaveText('Step 2 of 3');

    await viewer.getByRole('button', { name: 'Turn off scripts' }).click();
    await expectScriptsOff(viewer, GUIDE.name);
    await expect(guide.locator('#mode')).toHaveText('static');
    await expect(guide.locator('#step')).toHaveText('Step 1 of 3');
  });

  test('scripts are off again after closing the viewer or browsing to another file', async ({ page }) => {
    await openStandalone(page, await channelWithFiles([GUIDE, NOTES]));
    let viewer = await view(page, GUIDE.name);
    await runScripts(page, viewer);
    await viewer.getByRole('button', { name: 'Close' }).click();
    await expect(viewer).toBeHidden();
    await expect(page.locator('iframe')).toHaveCount(0);

    viewer = await view(page, GUIDE.name);
    await expectScriptsOff(viewer, GUIDE.name);
    await runScripts(page, viewer);
    await viewer.getByRole('button', { name: 'Next' }).click();
    await expect(page.getByRole('heading', { name: 'Notes' })).toBeVisible();
    // Gone, not only out of sight.
    await expect(page.locator('iframe')).toHaveCount(0);
    await page.getByRole('dialog', { name: NOTES.name }).getByRole('button', { name: 'Previous' }).click();
    viewer = page.getByRole('dialog', { name: GUIDE.name });
    await expectScriptsOff(viewer, GUIDE.name);
    await expect(frameOf(viewer).locator('#mode')).toHaveText('static');
  });

  for (const oldVoidable of [false, true]) {
    test(`works in the Scope mount (Voidable ${oldVoidable ? 'of an older Scope' : 'of this build'})`, async ({ page }) => {
      const errors = await openScopeHost(page, { token: tokens().reader, channel: await channelWithFiles([GUIDE]), oldVoidable });
      const viewer = await view(page, GUIDE.name);
      await expectScriptsOff(viewer, GUIDE.name);
      await expect(frameOf(viewer).locator('#mode')).toHaveText('static');
      await runScripts(page, viewer);
      await expect(frameOf(viewer).locator('#mode')).toHaveText('interactive, CSS1Compat');
      expect(errors).toEqual([]);
    });
  }

  test('a long name keeps its ending in the warning, on a phone with thumb-sized buttons', async ({ page }) => {
    const long = { ...GUIDE, name: `${'quarterly-report-with-a-very-long-name-'.repeat(4)}final.html` };
    await page.setViewportSize({ width: 390, height: 844 });
    await openStandalone(page, await channelWithFiles([long]));
    const viewer = await view(page, long.name);
    await viewer.getByRole('button', { name: 'Run scripts' }).click();
    await expect(warning(page)).toBeVisible();
    const name = inWarning(page).locator('.sf-file-name');
    await expect(name).toHaveText(long.name);
    // Read together: the dialog may still be opening.
    const past = await name.evaluate((el) => el.querySelector('.sf-file-name__end')!.getBoundingClientRect().right - el.getBoundingClientRect().right);
    expect(past).toBeLessThanOrEqual(0.5);
    expect(await name.locator('.sf-file-name__start').evaluate((el) => el.scrollWidth > el.clientWidth)).toBe(true);
    for (const button of ['Keep scripts off', 'Run scripts']) {
      await expect
        .poll(async () => (await inWarning(page).getByRole('button', { name: button }).boundingBox())!.height)
        .toBeGreaterThanOrEqual(44);
    }
    if (SHOTS) await page.screenshot({ path: `${SHOTS}/phone-long-name.png` });
  });

  test('PhoneViewerHeaderPrioritizesFilenameOverTime', async ({ page }) => {
    test.slow();
    const long = { ...GUIDE, name: `${'quarterly-report-with-a-very-long-name-'.repeat(4)}final.html` };
    const { poster } = tokens();
    const channel = await channelWith(getConfig(), 'html', [poster]);
    channels.push(channel);
    await postFiles(getConfig(), poster, channel, 'The guide for the release', [GUIDE, long]);
    // An admin is offered Public link too, so the bar has all its buttons.
    await page.setExtraHTTPHeaders({ Authorization: `Bearer ${getConfig().adminToken}` });
    await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
    await expect(page.locator('void-compose-input')).toBeVisible();
    if (SHOTS) mkdirSync(SHOTS, { recursive: true });

    const box = async (l: Locator) => (await l.boundingBox())!;
    for (const [size, width, height] of [['phone', 390, 844], ['phone-landscape', 844, 390], ['desktop', 1280, 800]] as const) {
      await page.setViewportSize({ width, height });
      for (const theme of ['dark', 'light']) {
        await page.evaluate((t) => {
          document.documentElement.dataset.theme = t;
        }, theme);
        for (const { name } of [GUIDE, long]) {
          const viewer = await view(page, name);
          const at = `${size} ${theme} ${name.slice(0, 9)}`;
          const file = viewer.locator('.sf-viewer-header__file');
          const time = viewer.locator('.sf-viewer-header__time');
          await expect(viewer.locator('.sf-viewer-header__author')).toBeVisible();
          await expect(file).toBeVisible();
          await expect(file).toHaveText(name);

          const start = file.locator('.sf-file-name__start');
          const end = file.locator('.sf-file-name__end');
          // Nothing spills over, and the end of the name with its extension is always whole.
          expect(await file.evaluate((el) => el.scrollWidth - el.clientWidth), at).toBeLessThanOrEqual(0);
          const fileBox = await box(file);
          const endBox = await box(end);
          expect(endBox.x + endBox.width, at).toBeLessThanOrEqual(fileBox.x + fileBox.width + 0.5);
          if (name === GUIDE.name) {
            expect(await start.evaluate((el) => el.scrollWidth - el.clientWidth), at).toBeLessThanOrEqual(0);
          } else if (size === 'phone') {
            // Cut in the middle, with something to read before the cut.
            expect(await start.evaluate((el) => el.scrollWidth > el.clientWidth), at).toBe(true);
            expect((await box(start)).width, at).toBeGreaterThan(40);
          }

          for (const button of [
            viewer.getByRole('button', { name: `Public link for ${name}` }),
            viewer.getByRole('link', { name: /^Download/ }).or(viewer.getByRole('button', { name: /^Download/ })).first(),
            viewer.getByRole('button', { name: 'Close' }),
          ]) {
            await expect(button).toBeVisible();
            const b = await box(button);
            expect(b.x, `${at}: a button is over the name`).toBeGreaterThanOrEqual(fileBox.x + fileBox.width);
            expect(b.x + b.width, `${at}: a button is off the screen`).toBeLessThanOrEqual(width);
          }

          if (size === 'phone') {
            await expect(time).toBeHidden();
          } else {
            await expect(time).toBeVisible();
            const timeBox = await box(time);
            // On its side a phone has both on one line, the name first.
            if (size === 'phone-landscape') expect(timeBox.x, at).toBeGreaterThanOrEqual(fileBox.x + fileBox.width);
          }
          if (SHOTS) {
            await page.waitForTimeout(400);
            await page.screenshot({ path: `${SHOTS}/header-${size}-${theme}-${name === GUIDE.name ? 'short' : 'long'}.png` });
          }
          await viewer.getByRole('button', { name: 'Close' }).click();
          await expect(viewer).toBeHidden();
        }
      }
    }
  });

  test('the bar is one line on a desktop and never cut off, also on a phone, in both themes', async ({ page }) => {
    test.slow();
    await page.setViewportSize({ width: 1280, height: 800 });
    await openStandalone(page, await channelWithFiles([GUIDE]));
    if (SHOTS) mkdirSync(SHOTS, { recursive: true });
    const shot = async (size: string, theme: string, state: string) => {
      if (!SHOTS) return;
      await page.waitForTimeout(400);
      await page.screenshot({ path: `${SHOTS}/${size}-${theme}-${state}.png` });
    };
    for (const [size, width, height] of [['desktop', 1280, 800], ['phone', 390, 844]] as const) {
      await page.setViewportSize({ width, height });
      for (const theme of ['dark', 'light']) {
        await page.evaluate((t) => {
          document.documentElement.dataset.theme = t;
        }, theme);
        const viewer = await view(page, GUIDE.name);
        const barFits = async () => {
          const status = viewer.locator('.sf-html-bar__status');
          expect(await status.evaluate((el) => el.scrollWidth - el.clientWidth), `${size}: status cut off`).toBeLessThanOrEqual(0);
          expect((await viewer.locator('.sf-html-bar').boundingBox())!.height).toBeLessThan(size === 'phone' ? 64 : 50);
          const button = (await viewer.locator('.sf-html-bar void-button').boundingBox())!;
          const text = (await status.boundingBox())!;
          expect(button.x).toBeGreaterThanOrEqual(text.x + text.width);
          expect(button.x + button.width).toBeLessThanOrEqual(width);
        };
        await expect(frameOf(viewer).locator('#mode')).toHaveText('static');
        await barFits();
        await shot(size, theme, '1-scripts-off');
        await viewer.getByRole('button', { name: 'Run scripts' }).click();
        await expect(warning(page)).toBeVisible();
        // The page's own yellow, not the paler one of the viewer around the dialog.
        await expect(inWarning(page)).toHaveAttribute('data-void-theme', 'aurora');
        const [pageYellow, dialogYellow] = await inWarning(page).evaluate((dialog) =>
          [document.body, dialog].map((parent) => {
            const probe = document.createElement('span');
            probe.style.color = 'var(--void-color-caution)';
            parent.append(probe);
            const { color } = getComputedStyle(probe);
            probe.remove();
            return color;
          }),
        );
        expect(dialogYellow, `${size} ${theme}`).toBe(pageYellow);
        // Room between the title and the text under it.
        await expect(inWarning(page).locator('void-dialog-title')).toHaveCSS('padding-bottom', '20px');
        await shot(size, theme, '2-warning');
        await inWarning(page).getByRole('button', { name: 'Run scripts' }).click();
        await expect(warning(page)).toBeHidden();
        await frameOf(viewer).getByRole('button', { name: 'Next step' }).click();
        await expect(frameOf(viewer).locator('#step')).toHaveText('Step 2 of 3');
        await barFits();
        await shot(size, theme, '3-scripts-on');
        await viewer.getByRole('button', { name: 'Close' }).click();
        await expect(viewer).toBeHidden();
      }
    }
  });
});
