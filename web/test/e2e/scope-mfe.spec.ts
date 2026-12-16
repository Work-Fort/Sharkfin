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
import { crc32, deflateSync } from 'zlib';
import WebSocket from 'ws';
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

// A linked message has to be on screen, not only highlighted: #infrastructure#1354 was a jump
// that worked, after which a resized pane and the refresh on window focus moved the message away.
test.describe('a linked message stays on screen', () => {
  const run = Date.now().toString(36);
  const TEXT = `link-text-${run}`;
  const IMAGES = `link-images-${run}`;
  let newest: Sent;

  interface Sent {
    id: number;
    seq: number;
  }

  /** Runs requests one after another on one connection. */
  async function withSession(token: string, use: (request: (type: string, d: object) => Promise<any>) => Promise<void>) {
    const ws = new WebSocket(`ws://${getConfig().daemonAddr}/ws`, { headers: { Authorization: `Bearer ${token}` } });
    await new Promise<void>((resolve, reject) => {
      ws.once('open', () => resolve());
      ws.once('error', reject);
    });
    let ref = 0;
    try {
      await use(
        (type, d) =>
          new Promise((resolve, reject) => {
            const id = `link-${++ref}`;
            const onMessage = (raw: unknown) => {
              const msg = JSON.parse(String(raw));
              if (msg.ref !== id) return;
              ws.off('message', onMessage);
              if (msg.ok) resolve(msg.d);
              else reject(new Error(`${type}: ${JSON.stringify(msg.d)}`));
            };
            ws.on('message', onMessage);
            ws.send(JSON.stringify({ type, d, ref: id }));
          }),
      );
    } finally {
      ws.close();
    }
  }

  const filler = (i: number) => `message ${i} ${'with enough words to wrap in a narrow pane '.repeat(2 + 2 * (i % 5))}`;

  function grayPng(width: number, height: number): Buffer {
    const chunk = (type: string, data: Buffer) => {
      const body = Buffer.concat([Buffer.from(type), data]);
      const out = Buffer.alloc(body.length + 8);
      out.writeUInt32BE(data.length, 0);
      body.copy(out, 4);
      out.writeUInt32BE(crc32(body), body.length + 4);
      return out;
    };
    const header = Buffer.alloc(13);
    header.writeUInt32BE(width, 0);
    header.writeUInt32BE(height, 4);
    header[8] = 8; // bits per sample, grayscale
    return Buffer.concat([
      Buffer.from('89504e470d0a1a0a', 'hex'),
      chunk('IHDR', header),
      chunk('IDAT', deflateSync(Buffer.alloc((width + 1) * height, 0x80))),
      chunk('IEND', Buffer.alloc(0)),
    ]);
  }

  async function uploadImage(channel: string): Promise<string> {
    const { daemonAddr, adminToken } = getConfig();
    const res = await fetch(`http://${daemonAddr}/api/v1/channels/${channel}/attachments?filename=picture.png`, {
      method: 'POST',
      headers: { Authorization: `Bearer ${adminToken}`, 'Content-Type': 'image/png' },
      body: new Uint8Array(grayPng(300, 700)),
    });
    expect(res.ok).toBe(true);
    return ((await res.json()) as { attachment: { id: string } }).attachment.id;
  }

  test.beforeAll(async () => {
    const { adminToken, aliceToken } = getConfig();
    await withSession(adminToken, async (request) => {
      for (const name of [TEXT, IMAGES]) await request('channel_create', { name, public: true });
      for (let i = 1; i < 120; i++) await request('send_message', { channel: TEXT, body: filler(i) });
      newest = await request('send_message', { channel: TEXT, body: 'the newest message' });
    });
    await withSession(aliceToken, async (request) => {
      for (const channel of [TEXT, IMAGES]) await request('channel_join', { channel });
    });
  });

  // Other tests measure the sidebar, which these channels would make longer.
  test.afterAll(async () => {
    await withSession(getConfig().adminToken, async (request) => {
      for (const channel of [TEXT, IMAGES]) await request('channel_archive', { channel });
    });
  });

  const row = (page: Page, message: Sent) => page.locator(`.sf-msg[data-message-id="${message.id}"]`);

  /** Opens the link the way Scope's shell hands it to a mounted chat. */
  async function followLink(page: Page, channel: string, message: Sent) {
    await page.evaluate(
      (detail) => window.dispatchEvent(new CustomEvent('workfort:deep-link', { detail })),
      { channel, seq: message.seq },
    );
  }

  async function openLink(page: Page, channel: string, message: Sent) {
    await openScopeHost(page);
    await followLink(page, channel, message);
    await expect(row(page, message)).toHaveClass(/sf-msg--highlighted/);
    await expectOnScreen(page, message);
  }

  /** How far the row sticks out of the visible part of the list, in pixels; 0 is fully on screen. */
  const offScreenBy = (page: Page, message: Sent) =>
    row(page, message).evaluate((el) => {
      const pane = el.closest('.sf-messages')!.getBoundingClientRect();
      const box = el.getBoundingClientRect();
      if (pane.height === 0 || box.height === 0) return Infinity;
      return Math.round(Math.max(0, pane.top - box.top, box.bottom - pane.bottom));
    });

  async function expectOnScreen(page: Page, message: Sent) {
    await expect.poll(() => offScreenBy(page, message), { timeout: 2000 }).toBe(0);
  }

  /** What Chat does when its window gets the focus back; resolves once the older messages are in. */
  async function focusRefresh(page: Page) {
    const rows = page.locator('.sf-msg');
    const before = await rows.count();
    expect(before).toBeLessThan(50);
    // Refreshes less than 500 ms apart are skipped.
    await expect(async () => {
      await page.evaluate(() => window.dispatchEvent(new Event('focus')));
      expect(await rows.count()).toBeGreaterThanOrEqual(50);
    }).toPass({ intervals: [100], timeout: 3000 });
  }

  /** On screen while it is highlighted, and still there once the highlight is gone. */
  async function expectStaysOnScreen(page: Page, message: Sent) {
    await expect(row(page, message)).toHaveClass(/sf-msg--highlighted/);
    await expectOnScreen(page, message);
    await page.waitForTimeout(300);
    expect(await offScreenBy(page, message)).toBe(0);
    await expect(row(page, message)).not.toHaveClass(/sf-msg--highlighted/);
    await page.waitForTimeout(200);
    expect(await offScreenBy(page, message)).toBe(0);
  }

  for (const [name, from, to] of [
    ['taller', { width: 1280, height: 900 }, { width: 1280, height: 1000 }],
    ['wider', { width: 900, height: 900 }, { width: 1280, height: 900 }],
  ] as const) {
    test(`when the pane gets ${name} and the window focus refreshes the channel`, async ({ page }) => {
      await page.setViewportSize(from);
      await openLink(page, TEXT, newest);
      await page.setViewportSize(to);
      await focusRefresh(page);
      await expectStaysOnScreen(page, newest);
    });
  }

  test('when it gets a reaction before the refresh', async ({ page }) => {
    await openLink(page, TEXT, newest);
    await withSession(getConfig().adminToken, async (request) => {
      await request('reaction_toggle', { message_id: newest.id, emoji: '👍' });
    });
    await expect(row(page, newest).locator('void-reaction')).toBeVisible();
    await focusRefresh(page);
    await expectStaysOnScreen(page, newest);
  });

  test('when the pane has no size until after the link', async ({ page }) => {
    await openScopeHost(page);
    const show = (display: string) =>
      page.evaluate((d) => void (document.querySelector('main')!.style.display = d), display);
    await show('none');
    await followLink(page, TEXT, newest);
    await expect(row(page, newest)).toHaveClass(/sf-msg--highlighted/);
    await page.waitForTimeout(200);
    await show('');
    await expectOnScreen(page, newest);
    await focusRefresh(page);
    await expectStaysOnScreen(page, newest);
  });

  test('when images above and below it change height', async ({ page }) => {
    let between!: Sent;
    await withSession(getConfig().adminToken, async (request) => {
      const post = (body: string, ids: string[] = []): Promise<Sent> =>
        request('send_message', { channel: IMAGES, body, attachment_ids: ids });
      for (let i = 1; i <= 60; i++) await post(filler(i));
      const image = async () => [await uploadImage(IMAGES)];
      for (let i = 0; i < 2; i++) await post('a picture above', await image());
      between = await post('the message between pictures');
      for (let i = 0; i < 2; i++) await post('a picture below', await image());
    });
    await openScopeHost(page);
    // Loading leaves an image's frame as it is; failing to load swaps it for a shorter note.
    let fail!: () => void;
    const held = new Promise<void>((resolve) => (fail = resolve));
    await page.route(/\/media\/(?!config)/, async (route) => {
      await held;
      await route.fulfill({ status: 404 });
    });
    await followLink(page, IMAGES, between);
    await expect(row(page, between)).toHaveClass(/sf-msg--highlighted/);
    await expect(page.locator('.sf-msg void-image')).toHaveCount(4);
    await expectOnScreen(page, between);

    const height = () => page.locator('.sf-messages').evaluate((el) => el.scrollHeight);
    const before = await height();
    fail();
    await expect(page.locator('.sf-media-failed')).toHaveCount(4);
    expect(await height()).toBeLessThan(before - 300);
    await expectOnScreen(page, between);
    await page.setViewportSize({ width: 1280, height: 820 });
    await focusRefresh(page);
    await expectStaysOnScreen(page, between);
  });

  // The browser's own search, for one, scrolls the list without any wheel, pointer or key event.
  for (const how of ['wheel', 'no input event'] as const) {
    test(`unless the reader scrolls away during the highlight (${how})`, async ({ page }) => {
      await page.setViewportSize({ width: 1000, height: 600 });
      await openLink(page, TEXT, newest);
      const list = page.locator('.sf-messages');
      const top = await list.evaluate((el) => el.scrollTop);
      if (how === 'wheel') {
        await list.hover();
        await page.mouse.wheel(0, -700);
      } else {
        await list.evaluate((el) => void (el.scrollTop -= 700));
      }
      await expect.poll(() => list.evaluate((el) => el.scrollTop)).toBeLessThan(top - 600);
      await page.waitForTimeout(150);
      expect(await offScreenBy(page, newest)).toBeGreaterThan(0);

      // Whatever the reader is looking at now has to stay, also through a resize and a refresh.
      const reading = await list.evaluate((el) => {
        const pane = el.getBoundingClientRect();
        const rows = [...el.querySelectorAll<HTMLElement>('.sf-msg')];
        return Number(rows.find((r) => r.getBoundingClientRect().top >= pane.top)!.dataset.messageId);
      });
      await page.setViewportSize({ width: 1000, height: 680 });
      await focusRefresh(page);
      await page.waitForTimeout(200);
      await expect(row(page, newest)).toHaveClass(/sf-msg--highlighted/);
      expect(await offScreenBy(page, { id: reading, seq: 0 })).toBe(0);
      expect(await offScreenBy(page, newest)).toBeGreaterThan(0);
    });
  }
});
