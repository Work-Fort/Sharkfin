// A stand-in for what Scope and Pylon do for live design previews: Scope's /forts/{fort}/api/previews on the page's
// origin, and an origin of its own for the previews, where a ticket works once and is swapped for a cookie. The launch
// page follows Pylon's launch.js.
import { randomUUID } from 'crypto';
import { createServer, type IncomingMessage } from 'http';
import type { AddressInfo } from 'net';
import type { Page } from '@playwright/test';
import { WebSocketServer, type WebSocket } from 'ws';
import { routeUntilClosed } from './route';

const PREFIX = '/.well-known/workfort/preview-launch/';

const LAUNCH = (parentOrigin: string) => `<!doctype html><p id="message"></p><script>
const ticket = location.hash.slice(1);
history.replaceState(null, '', location.pathname);
(async () => {
  const fail = (code) => { if (parent !== window) parent.postMessage({ type: 'workfort.preview.failed', code }, ${JSON.stringify(parentOrigin)}); };
  const redeemed = await fetch('redeem', { method: 'POST', body: JSON.stringify({ ticket }) });
  if (!redeemed.ok) return fail('ticket_invalid');
  if (!(await fetch('session', { cache: 'no-store' })).ok) return fail('cookie_dropped');
  location.replace('/');
})();
</script>`;

/** A page like a development server's: an asset of its own, and a WebSocket that changes it without a reload. */
const APP = `<!doctype html><title>Order page</title><link rel="stylesheet" href="/app.css">
<main><header><b>Lakeside Coffee</b><nav>Menu&ensp;Orders&ensp;Account</nav></header>
<h1 id="title">Your order</h1>
<ul><li><span>Flat white</span><span>$4.50</span></li><li><span>Almond croissant</span><span>$3.75</span></li></ul>
<p class="total"><span>Total</span><span>$8.25</span></p><button>Place order</button></main>
<script>
window.loadedAt = performance.timeOrigin;
new WebSocket('ws://' + location.host + '/hmr').onmessage = (e) => { document.getElementById('title').textContent = e.data; };
</script>`;
const CSS = `body{margin:0;font:16px/1.5 system-ui,sans-serif;color:#2b211a;background:#faf6f1}main{max-width:30rem;margin:0 auto;padding:1.5rem}
header{display:flex;justify-content:space-between;padding-bottom:1rem;border-bottom:1px solid #e4d9cc}ul{padding:0;list-style:none}
li,.total{display:flex;justify-content:space-between;padding:.6rem 0;border-bottom:1px solid #e4d9cc}.total{font-weight:700;border:0}
button{width:100%;padding:.8rem;border:0;border-radius:.6rem;color:#fff;background:#7a4a2b;font:inherit}`;

interface Session {
  id: string;
  ref: string;
  ticket: string;
  cookie: string;
  sockets: Set<WebSocket>;
}

export interface PreviewFort {
  origin: string;
  /** What Scope was asked, in order: `POST <preview_ref>` and `DELETE <preview id>`. */
  calls: string[];
  /** The IDs of the previews that nobody has ended. */
  running(): string[];
  /** The launch addresses given out. */
  launches: string[];
  /** Requests that said which page the preview was opened from. */
  leaks: string[];
  /** Sends every page a change, as a development server does. */
  update(title: string): void;
  /** A browser that keeps no cookies of a frame. */
  dropCookies: boolean;
  /** What Pylon answers to a new preview, if not 201. */
  refuse: number;
  /** Holds the answers to new previews back until this resolves. */
  hold: Promise<void>;
  close(): Promise<void>;
}

/** Call before opening `page`. */
export async function previewFort(page: Page, pageOrigin: string): Promise<PreviewFort> {
  const sessions = new Map<string, Session>();
  const byCookie = (req: IncomingMessage) => {
    const value = /(?:^|; )pylon-preview=([^;]+)/.exec(req.headers.cookie ?? '')?.[1];
    return [...sessions.values()].find((s) => value && s.cookie === value);
  };
  const server = createServer((req, res) => {
    const path = new URL(req.url!, 'http://x').pathname;
    if (req.headers.referer?.startsWith(pageOrigin)) fort.leaks.push(`referer ${path}`);
    res.setHeader('Cache-Control', 'no-store');
    if (path === PREFIX) {
      res.setHeader('Content-Type', 'text/html');
      res.end(LAUNCH(pageOrigin));
    } else if (path === `${PREFIX}redeem`) {
      let body = '';
      req.on('data', (c) => (body += c));
      req.on('end', () => {
        const { ticket } = JSON.parse(body) as { ticket: string };
        const s = [...sessions.values()].find((x) => ticket && x.ticket === ticket);
        if (!s) return void res.writeHead(403).end();
        s.ticket = '';
        s.cookie = randomUUID();
        if (!fort.dropCookies) res.setHeader('Set-Cookie', `pylon-preview=${s.cookie}; Path=/; HttpOnly; SameSite=Strict`);
        res.writeHead(200).end();
      });
    } else if (!byCookie(req)) {
      res.writeHead(401).end('no session');
    } else if (path === `${PREFIX}session`) {
      res.writeHead(204).end();
    } else {
      res.setHeader('Content-Type', path === '/app.css' ? 'text/css' : 'text/html');
      res.end(path === '/app.css' ? CSS : APP);
    }
  });
  const wss = new WebSocketServer({ noServer: true });
  server.on('upgrade', (req, socket, head) => {
    const s = byCookie(req);
    if (!s) return void socket.destroy();
    wss.handleUpgrade(req, socket, head, (ws) => s.sockets.add(ws));
  });
  await new Promise<void>((done) => server.listen(0, '127.0.0.1', done));

  const fort: PreviewFort = {
    origin: `http://127.0.0.1:${(server.address() as AddressInfo).port}`,
    calls: [],
    launches: [],
    leaks: [],
    running: () => [...sessions.keys()],
    update: (title) => sessions.forEach((s) => s.sockets.forEach((ws) => ws.send(title))),
    dropCookies: false,
    refuse: 0,
    hold: Promise.resolve(),
    close: () =>
      new Promise((done) => {
        wss.clients.forEach((ws) => ws.terminate());
        server.close(() => done());
        server.closeAllConnections();
      }),
  };

  await routeUntilClosed(page, /\/forts\/[^/]+\/api\/previews(\/|$)/, async (route, request) => {
    const id = new URL(request.url()).pathname.split('/api/previews/')[1];
    if (request.method() === 'DELETE' && id) {
      fort.calls.push(`DELETE ${id}`);
      sessions.get(id)?.sockets.forEach((ws) => ws.close());
      sessions.delete(id);
      return route.fulfill({ status: 204 });
    }
    const body = request.postDataJSON() as { preview_ref: string };
    fort.calls.push(`POST ${body.preview_ref}`);
    await fort.hold;
    if (fort.refuse) return route.fulfill({ status: fort.refuse, json: { code: 'refused', message: 'Refused.' } });
    const s: Session = { id: `pv-${randomUUID()}`, ref: body.preview_ref, ticket: randomUUID(), cookie: '', sockets: new Set() };
    sessions.set(s.id, s);
    const launch_url = `${fort.origin}${PREFIX}#${s.ticket}`;
    fort.launches.push(launch_url);
    return route.fulfill({
      status: 201,
      json: { preview_id: s.id, origin: fort.origin, launch_url, expires_at: new Date(Date.now() + 12 * 3600_000).toISOString() },
    });
  });
  return fort;
}
