// Sharkfin mounted as a Scope module-federation remote.
//
// The host page imitates Scope's shell: it loads the Voidable theme, registers
// @voidable/ui eagerly, shares an *uninitialised* @workfort/auth singleton (as
// Scope does), and mounts the chat and sidebar from the real remoteEntry.js
// under /forts/<fort>/. Requests to /forts/<fort>/api/sharkfin/** are forwarded
// (and the WebSocket to /ws) the way Scope's BFF does, so the remote's own
// base-URL handling is exercised end to end.
import { test, expect, type Page, type TestInfo } from '@playwright/test';
import { createServer, request as httpRequest } from 'http';
import type { AddressInfo } from 'net';
import { mkdirSync, readFileSync, writeFileSync } from 'fs';
import { tmpdir } from 'os';
import { dirname, join } from 'path';
import { fileURLToPath } from 'url';
import { checkSidebarHoverStable } from './sidebar-metrics';
import { checkSwitcherKeepsSelectionInView, seedManyChannels } from './switcher-scroll';

interface Config {
  daemonAddr: string;
  adminToken: string;
  aliceToken: string;
}

const FORT = 'home';
const BFF = `/forts/${FORT}/api/sharkfin`;
const WEB_ROOT = join(dirname(fileURLToPath(import.meta.url)), '..', '..');
const THEME_DIR = join(WEB_ROOT, 'node_modules', '@voidable', 'theme', 'dist');

function getConfig(): Config {
  const path = process.env.SHARKFIN_E2E_CONFIG || join(tmpdir(), 'sharkfin-e2e-config.json');
  return JSON.parse(readFileSync(path, 'utf-8'));
}

/** The chunk the remote falls back to for @voidable/ui; Scope registers the same package eagerly. */
function voidableChunk(): string {
  const entry = readFileSync(join(WEB_ROOT, 'dist', 'remoteEntry.js'), 'utf-8');
  const match = entry.match(/"@voidable\/ui":async\(\)=>await \w+\(\(\)=>import\("\.\/(assets\/[^"]+\.js)"\)/);
  if (!match) throw new Error('could not find the @voidable/ui chunk in remoteEntry.js');
  return match[1];
}

function hostHtml(): string {
  return `<!doctype html>
<html lang="en" data-theme="dark" data-void-theme="aurora">
<head>
  <meta charset="utf-8">
  <link rel="stylesheet" href="/host-assets/void.css">
  <link rel="stylesheet" href="/host-assets/aurora.css">
  <style>
    @layer base {
      html, body, #app { height: 100%; margin: 0; overflow: hidden;
        font-family: var(--void-font-sans); font-size: var(--void-text-base);
        background: var(--void-color-bg); color: var(--void-color-text); }
    }
    #app { display: grid; grid-template-columns: 240px minmax(0, 1fr); }
    #sidebar { overflow: auto; border-right: 1px solid var(--void-color-border); }
    main { display: flex; flex-direction: column; min-height: 0; }
  </style>
</head>
<body>
  <div id="app"><aside id="sidebar"></aside><main><div id="chat" style="display:contents"></div></main></div>
  <script type="module">
    // Scope's BFF proxies ${BFF}/ws to the daemon's /ws.
    const NativeWebSocket = window.WebSocket;
    window.WebSocket = class extends NativeWebSocket {
      constructor(url, protocols) {
        const rewritten = String(url).replace('${BFF}/ws', '/ws');
        // WebKit rejects an explicit undefined protocols argument.
        if (protocols !== undefined) super(rewritten, protocols);
        else super(rewritten);
      }
    };
    // Scope shares @workfort/auth but never calls init(), so getUser() is null.
    const auth = {
      getAuthClient: () => ({
        getUser: () => null, getSession: () => null, isAuthenticated: false,
        on() {}, off() {}, init: async () => {}, refresh: async () => {}, logout: async () => {},
      }),
    };
    await import('${BFF}/ui/${voidableChunk()}');
    const container = await import('${BFF}/ui/remoteEntry.js');
    await container.init({
      '@workfort/auth': {
        '0.1.1': {
          version: '0.1.1', from: 'scope', loaded: true, scope: ['default'],
          get: () => Promise.resolve(() => auth),
          shareConfig: { singleton: true, requiredVersion: '^0.1.1' },
        },
      },
    });
    const remote = (await container.get('./index'))();
    window.__sharkfinRemote = remote;
    remote.mount(document.getElementById('chat'), { connected: true, route: '/chat' });
    remote.mountSidebar(document.getElementById('sidebar'));
  </script>
</body>
</html>`;
}

async function openScopeHost(page: Page) {
  const { daemonAddr, aliceToken } = getConfig();
  const origin = `http://${daemonAddr}`;
  const errors: string[] = [];
  page.on('pageerror', (err) => errors.push(err.message));

  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${aliceToken}` });
  await page.route(`${origin}/host-assets/*.css`, (route) => {
    const name = new URL(route.request().url()).pathname.endsWith('aurora.css') ? 'themes/aurora.css' : 'void.css';
    return route.fulfill({ contentType: 'text/css', body: readFileSync(join(THEME_DIR, name), 'utf-8') });
  });
  // Scope's BFF: strip the fort prefix and forward to the daemon.
  await page.route(`${origin}${BFF}/**`, async (route) => {
    const url = new URL(route.request().url());
    url.pathname = url.pathname.slice(BFF.length);
    const response = await route.fetch({ url: url.toString() });
    await route.fulfill({ response });
  });
  await page.route(`${origin}/forts/${FORT}/chat**`, (route) =>
    route.fulfill({ contentType: 'text/html', body: hostHtml() }),
  );

  await page.goto(`${origin}/forts/${FORT}/chat?channel=lounge`);
  await expect(page.getByText('Welcome', { exact: false }).first()).toBeVisible();
  return errors;
}

/**
 * Replaces Web Audio with a silent fake that counts chimes: every chime builds
 * exactly one lowpass filter, so `window.__chimes` is the number played.
 */
async function installChimeCounter(page: Page) {
  await page.addInitScript(() => {
    const w = window as unknown as { __chimes: number; AudioContext: unknown; webkitAudioContext: unknown };
    w.__chimes = 0;
    const param = () => ({
      setValueAtTime() {},
      linearRampToValueAtTime() {},
      exponentialRampToValueAtTime() {},
    });
    const node = () => ({ connect() {} });
    class FakeAudioContext {
      state = 'running';
      currentTime = 0;
      destination = {};
      resume() {
        return Promise.resolve();
      }
      createPeriodicWave() {
        return {};
      }
      createBiquadFilter() {
        w.__chimes++;
        return { ...node(), type: 'lowpass', frequency: param(), Q: param() };
      }
      createGain() {
        return { ...node(), gain: param() };
      }
      createOscillator() {
        return { ...node(), type: 'sine', frequency: param(), setPeriodicWave() {}, start() {}, stop() {} };
      }
    }
    w.AudioContext = FakeAudioContext;
    w.webkitAudioContext = FakeAudioContext;
  });
}

async function postAsAdmin(channel: string, body: string) {
  const { daemonAddr, adminToken } = getConfig();
  const res = await fetch(`http://${daemonAddr}/api/v1/channels/${channel}/messages`, {
    method: 'POST',
    headers: { Authorization: `Bearer ${adminToken}`, 'Content-Type': 'application/json' },
    body: JSON.stringify({ body }),
  });
  expect(res.ok).toBe(true);
}

test.describe('Scope module-federation mount', () => {
  test('chimes once with chat + sidebar, and keeps chiming after the chat unmounts', async ({ page }) => {
    await installChimeCounter(page);
    await openScopeHost(page);
    const chimes = () => page.evaluate(() => (window as unknown as { __chimes: number }).__chimes);
    expect(await chimes()).toBe(0);

    // Not the lounge: other tests count its mentions. random is joined, notify all.
    const stamp = Date.now();
    await postAsAdmin('random', `chime check ${stamp} (both mounted)`);
    await expect.poll(chimes).toBe(1);

    // Kaz switches to another Scope app: the chat root unmounts, the sidebar stays.
    await page.evaluate(() => {
      const w = window as unknown as { __sharkfinRemote: { unmount(el: HTMLElement): void } };
      w.__sharkfinRemote.unmount(document.getElementById('chat')!);
    });
    await expect(page.locator('#chat').getByText('Welcome', { exact: false })).toHaveCount(0);
    // Past the chime cooldown.
    await page.waitForTimeout(1300);

    await postAsAdmin('random', `chime check ${stamp} (sidebar only)`);
    await expect.poll(chimes).toBe(2);
    // No late duplicate from a leaked chat listener.
    await page.waitForTimeout(300);
    expect(await chimes()).toBe(2);
  });

  test('highlights mentions of the signed-in user', async ({ page }) => {
    const errors = await openScopeHost(page);

    // admin's "Welcome @alice" mentions the viewer; alice's "Thanks @admin" does not.
    const selfChip = page.locator('.sf-mention--self');
    await expect(selfChip).toHaveCount(1);
    await expect(selfChip).toHaveText('@alice');
    await expect(page.locator('.sf-msg--mentioned')).toHaveCount(1);
    await expect(page.locator('.sf-msg--mentioned')).toContainText('Welcome');
    // The orange comes from the remote's own stylesheet, so this also proves it loaded.
    const bg = await selfChip.evaluate((el) => getComputedStyle(el).backgroundColor);
    expect(bg).not.toMatch(/^rgba\(0, 0, 0, 0\)$|^transparent$/);

    expect(errors).toEqual([]);
  });

  test('sidebar and DM dialog know who the user is', async ({ page }) => {
    await openScopeHost(page);
    const sidebar = page.locator('#sidebar');

    await sidebar.getByText('DMs', { exact: true }).click();
    const dm = sidebar.locator('.sf-dm-item');
    await expect(dm).toHaveCount(1);
    await expect(dm).toContainText('admin');
    await expect(dm).not.toContainText('alice');

    await sidebar.getByRole('button', { name: 'New DM' }).click();
    const dialog = page.locator('void-dialog[open]').last();
    await expect(dialog).toContainText('admin');
    await expect(dialog).not.toContainText('alice');
  });

  test('sender card opens on avatar hover and keyboard focus', async ({ page }) => {
    const errors = await openScopeHost(page);
    const row = page.locator('.sf-msg', { hasText: 'Welcome' });
    const card = page.locator('.sf-user-card');

    await row.locator('.sf-msg__avatar').hover();
    await expect(card).toBeVisible();
    await expect(card).toContainText('admin');
    await expect(card.locator('.sf-user-card__status')).toBeVisible();
    await page.mouse.move(0, 0);
    await expect(card).toHaveCount(0);

    await row.locator('.sf-msg__avatar').focus();
    await expect(card).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(card).toHaveCount(0);
    expect(errors).toEqual([]);
  });

  test('hovering sidebar channels and DMs does not shift rows', async ({ page }) => {
    await openScopeHost(page);
    const sidebar = page.locator('#sidebar');
    await expect(sidebar.locator('void-list-item[selected]').first()).toBeVisible();
    await checkSidebarHoverStable(page, sidebar, 'random', { expectAddSub: false });
  });

  test('arrow keys keep the selected quick switcher row in view', async ({ page }) => {
    const { daemonAddr, adminToken } = getConfig();
    const cleanup = await seedManyChannels(daemonAddr, adminToken);
    try {
      await openScopeHost(page);
      await checkSwitcherKeepsSelectionInView(page);
    } finally {
      await cleanup();
    }
  });

  const composeStates = [
    { state: 'empty', text: '' },
    { state: '1-line', text: 'line one' },
    { state: '2-lines', text: 'line one\nline two' },
  ];
  for (const { state, text } of composeStates) {
    test(`compose box metrics (focused, ${state})`, async ({ page, browserName }, testInfo) => {
      await openScopeHost(page);
      const textarea = page.locator('void-compose-input textarea').first();
      await textarea.fill(text);
      await textarea.focus();

      const metrics = await page.evaluate(() => {
        const pick = (el: Element | null, props: string[]) =>
          el ? Object.fromEntries(props.map((p) => [p, getComputedStyle(el).getPropertyValue(p)])) : null;
        const compose = document.querySelector('void-compose-input');
        const ta = compose?.querySelector('textarea') as HTMLTextAreaElement | null;
        return {
          compose: pick(compose, ['border-top-width', 'border-top-color', 'box-shadow', 'outline-style', 'outline-width']),
          textarea: pick(ta, [
            'border-top-width', 'border-top-style', 'appearance', 'overflow-x', 'overflow-y', 'height', 'min-block-size',
            'field-sizing', 'outline-style', 'outline-width', 'box-shadow',
          ]),
          textareaScroll: ta
            ? {
                scrollWidth: ta.scrollWidth, clientWidth: ta.clientWidth, offsetWidth: ta.offsetWidth,
                scrollHeight: ta.scrollHeight, clientHeight: ta.clientHeight, offsetHeight: ta.offsetHeight,
              }
            : null,
          fieldSizing: CSS.supports('field-sizing', 'content'),
          userAgent: navigator.userAgent,
        };
      });
      await report(testInfo, `${state}-${browserName}`, metrics, await page.locator('.sf-input').first().screenshot());

      // No scrollbars in any engine (Scope Desktop on Linux runs WebKitGTK).
      const s = metrics.textareaScroll!;
      expect(metrics.textarea?.['border-top-width']).toBe('0px');
      expect(s.scrollWidth).toBeLessThanOrEqual(s.clientWidth);
      expect(s.scrollHeight).toBeLessThanOrEqual(s.clientHeight);
      expect(s.offsetHeight - s.clientHeight).toBe(0);
      expect(s.offsetWidth - s.clientWidth).toBe(0);
    });
  }
});

async function report(testInfo: TestInfo, slug: string, metrics: unknown, screenshot: Buffer) {
  const json = JSON.stringify(metrics);
  // Kept for passing runs too; CI uploads web/test-results/ as an artifact.
  const dir = join(WEB_ROOT, 'test-results', 'scope-mfe');
  mkdirSync(dir, { recursive: true });
  writeFileSync(join(dir, `compose-${slug}.json`), json);
  writeFileSync(join(dir, `compose-${slug}.png`), screenshot);
  await testInfo.attach(`compose-${slug}.json`, { body: json, contentType: 'application/json' });
  await testInfo.attach(`compose-${slug}.png`, { body: screenshot, contentType: 'image/png' });
  // Surfaces as a check-run annotation on GitHub, readable without log access.
  if (process.env.GITHUB_ACTIONS) console.log(`::notice title=compose metrics (${slug})::${json}`);
}

/**
 * Stands in for the desktop app's media proxy: another origin, which forwards to the daemon and
 * wants a secret header on POST and DELETE only.
 */
async function startMediaProxy(token: string) {
  const { daemonAddr } = getConfig();
  const seen: { method: string; path: string; secret: boolean }[] = [];
  const server = createServer((req, res) => {
    const path = req.url!.slice(BFF.length);
    res.setHeader('Access-Control-Allow-Origin', '*');
    res.setHeader('Access-Control-Allow-Headers', 'content-type, x-media-secret');
    res.setHeader('Access-Control-Allow-Methods', 'GET, POST, DELETE');
    if (req.method === 'OPTIONS') return void res.writeHead(204).end();
    const secret = req.headers['x-media-secret'] === 's3cret';
    seen.push({ method: req.method!, path, secret });
    if (req.method !== 'GET' && !secret) return void res.writeHead(403).end();
    const headers = { ...req.headers, authorization: `Bearer ${token}`, host: daemonAddr };
    const out = httpRequest(`http://${daemonAddr}${path}`, { method: req.method, headers }, (reply) => {
      res.writeHead(reply.statusCode!, reply.headers);
      reply.pipe(res);
    });
    out.on('error', () => res.destroy());
    req.pipe(out);
  });
  await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve));
  return { port: (server.address() as AddressInfo).port, seen, close: () => server.close() };
}

test('uses the desktop app\'s media address for uploads, deletes and links only', async ({ page }) => {
  const proxy = await startMediaProxy(getConfig().aliceToken);
  try {
    await page.addInitScript((port) => {
      window.__WORKFORT_MEDIA__ = {
        baseUrl: (fort, service) => `http://127.0.0.1:${port}/forts/${fort}/api/${service}`,
        uploadHeaders: { 'X-Media-Secret': 's3cret' },
      };
    }, proxy.port);
    const toPage: string[] = [];
    page.on('request', (r) => {
      if (new URL(r.url()).port !== String(proxy.port)) {
        toPage.push(`${r.method()} ${r.url()} ${JSON.stringify(r.headers())}`);
      }
    });
    await openScopeHost(page);
    const pick = async (name: string) => {
      const chooser = page.waitForEvent('filechooser');
      await page.getByRole('button', { name: 'Attach files' }).click();
      await (await chooser).setFiles({ name, mimeType: 'video/webm', buffer: clip });
      await expect(page.getByRole('button', { name: `Remove ${name}` })).toBeVisible();
      await expect(page.locator('void-file-chip [role="progressbar"]')).toHaveCount(0);
    };
    const clip = readFileSync(join(WEB_ROOT, 'test', 'e2e', 'fixtures', 'clip.webm'));
    await pick('unwanted.webm');
    await page.getByRole('button', { name: 'Remove unwanted.webm' }).click();
    await expect.poll(() => proxy.seen.some((r) => r.method === 'DELETE')).toBe(true);
    await pick('clip.webm');
    await page.locator('void-compose-input textarea').fill('from the desktop');
    await page.keyboard.press('Enter');

    const video = page.locator('.sf-msg').last().locator('video');
    await expect(video).toHaveAttribute('src', new RegExp(`^http://127\\.0\\.0\\.1:${proxy.port}${BFF}/media/`));
    await expect.poll(() => proxy.seen.some((r) => r.method === 'GET')).toBe(true);
    expect(proxy.seen.filter((r) => r.method === 'GET' && (r.secret || !r.path.startsWith('/media/')))).toEqual([]);
    expect(proxy.seen.filter((r) => r.method !== 'GET').map((r) => [r.method, r.secret])).toEqual([
      ['POST', true],
      ['DELETE', true],
      ['POST', true],
    ]);
    expect(toPage.filter((r) => /s3cret|\/attachments|\/media\/(?!config)/i.test(r))).toEqual([]);
    expect(toPage.some((r) => r.includes('/api/v1/media/config'))).toBe(true);
    expect(await page.evaluate(() => JSON.stringify([{ ...localStorage }, { ...sessionStorage }]))).not.toContain('s3cret');
  } finally {
    proxy.close();
  }
});
