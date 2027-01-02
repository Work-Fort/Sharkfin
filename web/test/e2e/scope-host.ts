// The host page of the Scope module-federation tests. It imitates Scope's shell: it loads the
// Voidable theme, registers @voidable/ui eagerly, shares nothing else, and mounts the
// chat and sidebar from the real remoteEntry.js.
import { expect, type Page } from '@playwright/test';
import { readFileSync } from 'fs';
import { tmpdir } from 'os';
import { dirname, join } from 'path';
import { fileURLToPath } from 'url';
import { routeUntilClosed } from './route';

interface Config {
  daemonAddr: string;
  /** Signs the tokens below in; a spec that starts a daemon of its own passes it on. */
  passportUrl: string;
  adminToken: string;
  agentToken: string;
  superAdminToken: string;
  aliceToken: string;
  uploaderTokens: Record<string, string>;
  typistTokens: Record<string, string>;
  notifTokens: Record<string, string>;
  deskLeadToken: string;
  everydayTokens: Record<string, { reader: string; writer: string }>;
  viewerTokens: Record<string, { reader: string; poster: string }>;
  replyHolderTokens: Record<string, string>;
  askTokens: Record<string, { asker: string; layoutAsker: string; answerer: string; bystander: string }>;
  askVideoTokens: Record<string, { asker: string; noteAsker: string; answerer: string }>;
  askGalleryTokens: Record<string, { asker: string; answerer: string; bystander: string }>;
  docTokens: Record<string, { reader: string; poster: string }>;
  htmlTokens: Record<string, { reader: string; poster: string }>;
  modelTokens: Record<string, { reader: string; poster: string }>;
  designTokens: Record<string, { viewer: string; cad: string; pcb: string }>;
  videoTokens: Record<string, { reader: string; poster: string }>;
  teamMediaTokens: Record<string, { member: string; mate: string; outsider: string }>;
  statsTokens: Record<string, { reader: string; writer: string }>;
  /** Per browser, one agent for each attempt of the spec, none of whom has connected before. */
  newcomerTokens: Record<string, string[]>;
  serviceTokens: Record<string, { icon: string; plain: string; reader: string }>;
}

const FORT = 'home';
export const BFF = `/forts/${FORT}/api/sharkfin`;
export const WEB_ROOT = join(dirname(fileURLToPath(import.meta.url)), '..', '..');
const THEME_DIR = join(WEB_ROOT, 'node_modules', '@voidable', 'theme', 'dist');
/** An older Scope's Voidable, which Chat runs on until Scope upgrades. */
const OLD_VOIDABLE = '0.28';
/** The @voidable/ui Scope ships today (0.48.0), older than the A2UI package this build needs (0.66.0). */
const SCOPE_VOIDABLE = '0.48';
/** The @voidable/ui in the Scope releases v0.79.0 to v0.81.0: its ghost buttons are filled at rest (0.52.0 to 0.56.0). */
const FILLED_GHOST_VOIDABLE = '0.55';
/** The @voidable/ui (0.58.1) in Scope v0.81.1: its ghost buttons draw nothing at rest. */
const QUIET_GHOST_VOIDABLE = '0.58';
type VoidableVersion = typeof OLD_VOIDABLE | typeof SCOPE_VOIDABLE | typeof FILLED_GHOST_VOIDABLE | typeof QUIET_GHOST_VOIDABLE;
const themeDir = (v: VoidableVersion) => join(WEB_ROOT, 'node_modules', '@voidable', `theme-${v}`, 'dist');

const bundles = new Map<VoidableVersion, Promise<string>>();
/** An older @voidable/ui as one module, as Scope's shell would have registered it. */
function oldVoidableBundle(version: VoidableVersion): Promise<string> {
  let cached = bundles.get(version);
  if (cached) return cached;
  cached = import('vite').then(async ({ build }) => {
    const out = await build({
      configFile: false,
      logLevel: 'silent',
      root: WEB_ROOT,
      build: {
        write: false,
        minify: false,
        lib: {
          entry: join(WEB_ROOT, 'node_modules', '@voidable', `ui-${version}`, 'dist', 'index.js'),
          formats: ['es'],
          fileName: 'voidable',
        },
        rolldownOptions: { output: { codeSplitting: false } },
      },
    });
    const [result] = Array.isArray(out) ? out : [out];
    return (result as { output: { code?: string }[] }).output[0]!.code!;
  });
  bundles.set(version, cached);
  return cached;
}

export function getConfig(): Config {
  const path = process.env.SHARKFIN_E2E_CONFIG || join(tmpdir(), 'sharkfin-e2e-config.json');
  return JSON.parse(readFileSync(path, 'utf-8'));
}

/** The chunk the remote falls back to for @voidable/ui; Scope registers the same package eagerly. */
function voidableChunk(): string {
  // @module-federation/vite 1.26 keeps the shared-module loaders in a separate
  // localSharedImportMap chunk that remoteEntry.js imports.
  const entry = readFileSync(join(WEB_ROOT, 'dist', 'remoteEntry.js'), 'utf-8');
  const mapFile = entry.match(/import\([`"]\.\/(assets\/_virtual_mf-localSharedImportMap[^`"]+\.js)[`"]\)/)?.[1];
  if (!mapFile) throw new Error('could not find the shared import map in remoteEntry.js');
  const map = readFileSync(join(WEB_ROOT, 'dist', mapFile), 'utf-8');
  const match = map.match(/"@voidable\/ui":async\(\)=>await \w+\(\(\)=>import\([`"]\.\/([^`"]+\.js)[`"]\)/);
  if (!match) throw new Error(`could not find the @voidable/ui chunk in ${mapFile}`);
  return `assets/${match[1]}`;
}

/**
 * What the host page allows scripts to do: its own inline script, and WebAssembly for the STEP reader, but no eval.
 * Stricter than Scope Desktop, whose policy has 'unsafe-eval' (Scope on the web sends none).
 */
const HOST_CSP = "script-src 'self' 'unsafe-inline' 'wasm-unsafe-eval'";

function hostHtml(old: boolean, muted: boolean): string {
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
    ${muted ? "// Scope's mute toggle or quiet hours.\n    window.__WORKFORT_NOTIFICATIONS_MUTED__ = true;\n    document.documentElement.dataset.notificationsMuted = 'true';" : ''}
    ${old ? "await import('/host-assets/voidable.js');" : ''}
    await import('${BFF}/ui/${voidableChunk()}');
    const container = await import('${BFF}/ui/remoteEntry.js');
    await container.init({});
    const remote = (await container.get('./index'))();
    window.__sharkfinRemote = remote;
    remote.mount(document.getElementById('chat'), { connected: true, route: '/chat' });
    remote.mountSidebar(document.getElementById('sidebar'));
  </script>
</body>
</html>`;
}

export interface HostOptions {
  /** Where the host page and the daemon behind it are served, if not at the daemon itself (see scope-bff.ts). */
  addr?: string;
  /** Who is signed in; alice by default. */
  token?: string;
  channel?: string;
  /** A message in the channel to open, as a deep link in the page URL (`&seq=`). */
  seq?: number;
  /** A host whose Voidable is older than void-image, void-player and void-file-chip: its theme has no rules for them. */
  oldTheme?: boolean;
  /** A host that registers Voidable 0.28's elements and theme first, like a Scope that hasn't upgraded yet. */
  oldVoidable?: boolean;
  /** A host that registers Voidable 0.48.0 (what Scope ships now) first, under this build's 0.66.0 A2UI package. */
  scopeVoidable?: boolean;
  /** A host that registers Voidable 0.55.0 (Scope v0.81.0) first. */
  filledGhostVoidable?: boolean;
  /** A host that registers Voidable 0.58.1 (Scope v0.81.1) first. */
  quietGhostVoidable?: boolean;
  /** A Scope with notifications muted: sets window.__WORKFORT_NOTIFICATIONS_MUTED__ before mounting. */
  notificationsMuted?: boolean;
}

/** Opens a channel in the host page, as alice in the lounge unless told otherwise. Returns the page's errors, which keep coming in. */
export async function openScopeHost(page: Page, options: HostOptions = {}): Promise<string[]> {
  const { daemonAddr, aliceToken } = getConfig();
  const { addr = daemonAddr, token = aliceToken, channel = 'lounge', seq, oldTheme = false, oldVoidable = false, scopeVoidable = false, filledGhostVoidable = false, quietGhostVoidable = false, notificationsMuted = false } = options;
  const origin = `http://${addr}`;
  const hostVersion: VoidableVersion | null = quietGhostVoidable ? QUIET_GHOST_VOIDABLE : filledGhostVoidable ? FILLED_GHOST_VOIDABLE : scopeVoidable ? SCOPE_VOIDABLE : oldVoidable ? OLD_VOIDABLE : null;
  const errors: string[] = [];
  page.on('pageerror', (err) => errors.push(err.message));

  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${token}` });
  await routeUntilClosed(page, `${origin}/host-assets/*.css`, (route) => {
    const name = new URL(route.request().url()).pathname.endsWith('aurora.css') ? 'themes/aurora.css' : 'void.css';
    const dir = hostVersion ? themeDir(hostVersion) : THEME_DIR;
    const css = readFileSync(join(dir, name), 'utf-8');
    const body = oldTheme ? css.replace(/(?<!--)void-(image|player|file-chip)\b/g, 'not-yet-$1') : css;
    return route.fulfill({ contentType: 'text/css', body });
  });
  if (hostVersion) {
    const bundle = await oldVoidableBundle(hostVersion);
    await routeUntilClosed(page, `${origin}/host-assets/voidable.js`, (route) =>
      route.fulfill({ contentType: 'text/javascript', body: bundle }),
    );
  }
  // Scope's BFF: strip the fort prefix and forward to the daemon.
  await routeUntilClosed(page, `${origin}${BFF}/**`, async (route) => {
    const url = new URL(route.request().url());
    url.pathname = url.pathname.slice(BFF.length);
    const response = await route.fetch({ url: url.toString() });
    await route.fulfill({ response });
  });
  await routeUntilClosed(page, `${origin}/forts/${FORT}/chat**`, (route) =>
    route.fulfill({ contentType: 'text/html', headers: { 'Content-Security-Policy': HOST_CSP }, body: hostHtml(hostVersion !== null, notificationsMuted) }),
  );

  await page.goto(`${origin}/forts/${FORT}/chat?channel=${channel}${seq != null ? `&seq=${seq}` : ''}`);
  if (channel === 'lounge') await expect(page.getByText('Welcome', { exact: false }).first()).toBeVisible();
  else await expect(page.locator('void-compose-input')).toBeVisible();
  return errors;
}
