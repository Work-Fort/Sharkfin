// An imitation of Scope's shell, for mounting Sharkfin as a module-federation remote.
//
// The host page imitates Scope's shell: it loads the Voidable theme, registers
// @voidable/ui eagerly, shares an *uninitialised* @workfort/auth singleton (as
// Scope does), and mounts the chat and sidebar from the real remoteEntry.js
// under /forts/<fort>/. Requests to /forts/<fort>/api/sharkfin/** are forwarded
// (and the WebSocket to /ws) the way Scope's BFF does, so the remote's own
// base-URL handling is exercised end to end.
import { expect, type Page } from '@playwright/test';
import { readFileSync } from 'fs';
import { dirname, join } from 'path';
import { fileURLToPath } from 'url';
import { getConfig } from './config';

const FORT = 'home';
export const BFF = `/forts/${FORT}/api/sharkfin`;
export const WEB_ROOT = join(dirname(fileURLToPath(import.meta.url)), '..', '..');
const THEME_DIR = join(WEB_ROOT, 'node_modules', '@voidable', 'theme', 'dist');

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
    @media (max-width: 640px) {
      #app { grid-template-columns: minmax(0, 1fr); }
      #sidebar { position: fixed; inset: 0 auto 0 0; width: 280px; transform: translateX(-100%); }
    }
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

export interface HostOptions {
  /** Who is signed in; alice by default. */
  token?: string;
  channel?: string;
  /** A host whose Voidable is older than void-image, void-player and void-file-chip: its theme has no rules for them. */
  oldTheme?: boolean;
}

/** Opens the chat in an imitation of Scope's shell. Returns the page's errors, which keep coming in. */
export async function openScopeHost(page: Page, options: HostOptions = {}): Promise<string[]> {
  const { daemonAddr, aliceToken } = getConfig();
  const { token = aliceToken, channel = 'lounge', oldTheme = false } = options;
  const origin = `http://${daemonAddr}`;
  const errors: string[] = [];
  page.on('pageerror', (err) => errors.push(err.message));

  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${token}` });
  await page.route(`${origin}/host-assets/*.css`, (route) => {
    const name = new URL(route.request().url()).pathname.endsWith('aurora.css') ? 'themes/aurora.css' : 'void.css';
    const css = readFileSync(join(THEME_DIR, name), 'utf-8');
    const body = oldTheme ? css.replace(/(?<!--)void-(image|player|file-chip)\b/g, 'not-yet-$1') : css;
    return route.fulfill({ contentType: 'text/css', body });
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

  await page.goto(`${origin}/forts/${FORT}/chat?channel=${channel}`);
  await expect(page.locator('.sf-msg').first()).toBeVisible();
  return errors;
}
