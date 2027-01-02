import { execSync, spawn, type ChildProcess } from 'child_process';
import { mkdtempSync, writeFileSync } from 'fs';
import { tmpdir } from 'os';
import { join, dirname } from 'path';
import { fileURLToPath } from 'url';
import * as jose from 'jose';
import { createServer, type Server } from 'http';
import net from 'net';
import WebSocket from 'ws';
import { startFakeFlow } from './fake-flow';

let daemon: ChildProcess;
let holdsDaemon: ChildProcess;
let hive: ChildProcess;
let jwksServer: Server;
const __filename = fileURLToPath(import.meta.url);
const __dirname = dirname(__filename);
const PROJECT_ROOT = join(__dirname, '..', '..', '..');

export async function findFreePort(): Promise<number> {
  return new Promise((resolve, reject) => {
    const srv = net.createServer();
    srv.listen(0, '127.0.0.1', () => {
      const port = (srv.address() as net.AddressInfo).port;
      srv.close(() => resolve(port));
    });
    srv.on('error', reject);
  });
}

/** Opens a WS session and returns a request helper that fails on any error reply. */
async function session(daemonAddr: string, token: string) {
  const ws = new WebSocket(`ws://${daemonAddr}/ws`, { headers: { Authorization: `Bearer ${token}` } });
  await new Promise<void>((resolve, reject) => {
    ws.once('open', () => resolve());
    ws.once('error', reject);
  });
  let ref = 0;
  const request = (type: string, d: object) =>
    new Promise<any>((resolve, reject) => {
      const id = `seed-${++ref}`;
      const onMessage = (raw: unknown) => {
        const msg = JSON.parse(String(raw));
        if (msg.ref !== id) return;
        ws.off('message', onMessage);
        if (msg.ok) resolve(msg.d);
        else reject(new Error(`${type}: ${JSON.stringify(msg.d)}`));
      };
      ws.on('message', onMessage);
      ws.send(JSON.stringify({ type, d, ref: id }));
    });
  return { request, close: () => ws.close() };
}

/** Returns alice's session, left open so she shows as online in the UI. */
async function seed(daemonAddr: string, adminToken: string, aliceToken: string) {
  const admin = await session(daemonAddr, adminToken);
  const alice = await session(daemonAddr, aliceToken);
  for (const name of ['lounge', 'releases', 'random']) {
    await admin.request('channel_create', { name, public: true });
    await alice.request('channel_join', { channel: name });
    for (const member of [admin, alice]) await member.request('channel_notify', { channel: name, level: 'all' });
  }
  await admin.request('channel_create', { name: 'design', public: true, parent: 'lounge' });
  await admin.request('send_message', { channel: 'lounge', body: 'Welcome @alice, see #releases and `code`.' });
  await alice.request('send_message', { channel: 'lounge', body: 'Thanks @admin, reading https://example.com now.' });
  await alice.request('send_message', { channel: 'releases', body: '@admin the release is ready' });
  await alice.request('send_message', { channel: 'random', body: 'unread chatter' });
  const dm = await alice.request('dm_open', { username: 'admin' });
  await alice.request('send_message', { channel: dm.channel, body: 'a direct hello' });
  admin.close();
  return alice;
}

export default async function globalSetup() {
  // 1. Build web UI.
  execSync('pnpm build', { cwd: join(PROJECT_ROOT, 'web'), stdio: 'inherit' });

  // 2. Build Go binary.
  execSync('go build -o /tmp/sharkfin-e2e .', { cwd: PROJECT_ROOT, stdio: 'inherit' });

  // 3. Start JWKS stub.
  const { privateKey, publicKey } = await jose.generateKeyPair('RS256');
  const publicJWK = await jose.exportJWK(publicKey);
  publicJWK.kid = 'test-key-1';
  publicJWK.alg = 'RS256';
  const jwks = { keys: [publicJWK] };

  jwksServer = createServer((req, res) => {
    if (req.url === '/v1/jwks') {
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify(jwks));
    } else if (req.url === '/v1/verify-api-key' && req.method === 'POST') {
      let body = '';
      req.on('data', (chunk) => (body += chunk));
      req.on('end', () => {
        const [username, name, type] = body.includes('agent-key') ? ['helper', 'Helper', 'agent'] : ['bridge', 'Bridge', 'service'];
        res.writeHead(200, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify({
          valid: true,
          key: { userId: `${username}-id`, metadata: { username, name, display_name: name, type } },
        }));
      });
    } else {
      res.writeHead(404);
      res.end();
    }
  });
  const jwksPort = await findFreePort();
  await new Promise<void>((resolve) => jwksServer.listen(jwksPort, '127.0.0.1', resolve));

  // 4. Sign JWTs.
  async function signJWT(sub: string, username: string, name: string, type: string): Promise<string> {
    return new jose.SignJWT({ username, name, display_name: name, type })
      .setProtectedHeader({ alg: 'RS256', kid: 'test-key-1' })
      .setSubject(sub)
      .setIssuer('passport-stub')
      .setAudience('sharkfin')
      .setIssuedAt()
      .setExpirationTime('1h')
      .sign(privateKey);
  }

  const adminToken = await signJWT('admin-id', 'admin', 'Admin', 'user');
  const aliceToken = await signJWT('alice-id', 'alice', 'Alice', 'user');
  const agentToken = await signJWT('helper-id', 'helper', 'Helper', 'agent');

  // The only super admin; the admin above is a delegated one.
  const superAdminToken = await signJWT('overseer-id', 'overseer', 'Overseer', 'user');

  // Uploads are limited per user and minute, so each browser's run of the files spec has users of its own.
  const uploaderTokens = {
    chromium: await signJWT('uploader-1-id', 'uploader-chromium', 'Uploader', 'user'),
    webkit: await signJWT('uploader-2-id', 'uploader-webkit', 'Uploader', 'user'),
    'chromium-layout': await signJWT('uploader-3-id', 'layout-chromium', 'Layout', 'user'),
    'webkit-layout': await signJWT('uploader-4-id', 'layout-webkit', 'Layout', 'user'),
    'chromium-multi': await signJWT('uploader-13-id', 'multi-chromium', 'Multi', 'user'),
    'webkit-multi': await signJWT('uploader-14-id', 'multi-webkit', 'Multi', 'user'),
    'chromium-player': await signJWT('uploader-5-id', 'player-chromium', 'Player', 'user'),
    'webkit-player': await signJWT('uploader-6-id', 'player-webkit', 'Player', 'user'),
    'chromium-remote': await signJWT('uploader-7-id', 'remote-chromium', 'Remote', 'user'),
    'webkit-remote': await signJWT('uploader-8-id', 'remote-webkit', 'Remote', 'user'),
    'chromium-size': await signJWT('uploader-9-id', 'size-chromium', 'Size', 'user'),
    'webkit-size': await signJWT('uploader-10-id', 'size-webkit', 'Size', 'user'),
    'chromium-seek': await signJWT('uploader-11-id', 'seek-chromium', 'Seek', 'user'),
    'webkit-seek': await signJWT('uploader-12-id', 'seek-webkit', 'Seek', 'user'),
    'chromium-camera': await signJWT('uploader-15-id', 'camera-chromium', 'Camera', 'user'),
    'webkit-camera': await signJWT('uploader-16-id', 'camera-webkit', 'Camera', 'user'),
  };

  // The mention cards have users of their own. Both agents may claim @mcard.
  const cardTokens = {
    viewer: await signJWT('card-viewer-id', 'card-viewer', 'Card Viewer', 'user'),
    one: await signJWT('card-one-id', 'agent-mcard-one', 'Card One', 'agent'),
    two: await signJWT('card-two-id', 'agent-mcard-two', 'Card Two', 'agent'),
  };

  // The sidebar tooltip spec opens a DM and joins channels, so it has users of its own.
  const tooltipTokens = {
    viewer: await signJWT('tooltip-1-id', 'tooltip-viewer', 'Viewer', 'user'),
    peer: await signJWT('tooltip-2-id', 'tooltip-peer-long-name', 'Peer', 'user'),
  };

  // The sidebar width spec: who looks at the sidebar and who fills it with unreads, in each browser.
  const widthTokens: Record<string, { viewer: string; peer: string }> = {};
  for (const [i, browser] of ['chromium', 'webkit'].entries()) {
    widthTokens[browser] = {
      viewer: await signJWT(`width-viewer-${i}-id`, `width-viewer-${browser}`, 'Width Viewer', 'user'),
      peer: await signJWT(`width-peer-${i}-id`, `width-peer-with-a-very-long-user-name-${browser}`, 'Width Peer', 'user'),
    };
  }

  // The multi-device unread sync spec: one user signed in twice, and who sends them unreads, in each browser.
  const syncTokens: Record<string, { viewer: string; peer: string }> = {};
  for (const [i, browser] of ['chromium', 'webkit'].entries()) {
    syncTokens[browser] = {
      viewer: await signJWT(`sync-viewer-${i}-id`, `sync-viewer-${browser}`, 'Sync Viewer', 'user'),
      peer: await signJWT(`sync-peer-${i}-id`, `sync-peer-${browser}`, 'Sync Peer', 'user'),
    };
  }

  // Who types in the name completion spec.
  const typistTokens = {
    chromium: await signJWT('typist-1-id', 'typist-chromium', 'Typist', 'user'),
    webkit: await signJWT('typist-2-id', 'typist-webkit', 'Typist', 'user'),
  };
  // The notification preferences spec changes its user's own modes, so each browser has a fresh one.
  const notifTokens = {
    chromium: await signJWT('notif-1-id', 'notif-chromium', 'Notif', 'user'),
    webkit: await signJWT('notif-2-id', 'notif-webkit', 'Notif', 'user'),
  };
  // The everyday actions spec: who reads and who writes to them, in each browser.
  const everydayTokens: Record<string, { reader: string; writer: string }> = {};
  for (const [i, browser] of ['chromium', 'webkit'].entries()) {
    everydayTokens[browser] = {
      reader: await signJWT(`everyday-reader-${i}-id`, `reader-${browser}`, 'Reader', 'user'),
      writer: await signJWT(`everyday-writer-${i}-id`, `writer-${browser}`, 'Writer', 'user'),
    };
  }
  // The large view of images in the Scope spec: who looks at them, and who posts them, in each browser.
  const viewerTokens: Record<string, { reader: string; poster: string }> = {};
  for (const [i, browser] of ['chromium', 'webkit'].entries()) {
    viewerTokens[browser] = {
      reader: await signJWT(`viewer-reader-${i}-id`, `viewer-${browser}`, 'Viewer', 'user'),
      poster: await signJWT(`viewer-poster-${i}-id`, `helper-${browser}`, 'Helper', 'agent'),
    };
  }
  // Questions in chat: who asks (an agent), who may answer, and who only looks, in each browser.
  // The layout tests at the end of question.spec.ts have a second asker, for the per-minute upload limit.
  const askTokens: Record<string, { asker: string; layoutAsker: string; answerer: string; bystander: string }> = {};
  for (const [i, browser] of ['chromium', 'webkit'].entries()) {
    askTokens[browser] = {
      asker: await signJWT(`ask-asker-${i}-id`, `asker-${browser}`, 'Asker', 'agent'),
      layoutAsker: await signJWT(`ask-layout-asker-${i}-id`, `layout-asker-${browser}`, 'Layout Asker', 'agent'),
      answerer: await signJWT(`ask-answerer-${i}-id`, `answerer-${browser}`, 'Answerer', 'user'),
      bystander: await signJWT(`ask-bystander-${i}-id`, `bystander-${browser}`, 'Bystander', 'user'),
    };
  }
  // Who sends the decision cards, in each browser: their uploads would use up alice's per-minute limit for decisions.spec.ts, which runs next.
  const decisionAskerTokens: Record<string, string> = {};
  for (const [i, browser] of ['chromium', 'webkit'].entries()) {
    decisionAskerTokens[browser] = await signJWT(`decision-asker-${i}-id`, `decision-asker-${browser}`, 'Decision Asker', 'user');
  }
  // Videos in questions: an asker and answerer of their own, so these uploads do not use up the askTokens asker's per-minute upload limit before question.spec.ts runs.
  // The questions with a note have a second asker, for the same limit.
  const askVideoTokens: Record<string, { asker: string; noteAsker: string; answerer: string }> = {};
  for (const [i, browser] of ['chromium', 'webkit'].entries()) {
    askVideoTokens[browser] = {
      asker: await signJWT(`askv-asker-${i}-id`, `askv-asker-${browser}`, 'Asker', 'agent'),
      noteAsker: await signJWT(`askv-note-asker-${i}-id`, `askv-note-asker-${browser}`, 'Note Asker', 'agent'),
      answerer: await signJWT(`askv-answerer-${i}-id`, `askv-answerer-${browser}`, 'Answerer', 'user'),
    };
  }
  // Answering from a question's gallery: an asker of its own for its uploads (per-minute upload limit), an answerer and a bystander.
  const askGalleryTokens: Record<string, { asker: string; answerer: string; bystander: string }> = {};
  // The zoom spec uploads as other users than the specs that run right before it: uploads are limited per user and minute.
  for (const [i, who] of ['chromium', 'webkit', 'chromium-zoom', 'webkit-zoom'].entries()) {
    askGalleryTokens[who] = {
      asker: await signJWT(`askg-asker-${i}-id`, `askg-asker-${who}`, 'Asker', 'agent'),
      answerer: await signJWT(`askg-answerer-${i}-id`, `askg-answerer-${who}`, 'Answerer', 'user'),
      bystander: await signJWT(`askg-bystander-${i}-id`, `askg-bystander-${who}`, 'Bystander', 'user'),
    };
  }
  // The document viewer: who reads the files and who posts them, in each browser, with uploads of their own.
  const docTokens: Record<string, { reader: string; poster: string }> = {};
  for (const [i, browser] of ['chromium', 'webkit'].entries()) {
    docTokens[browser] = {
      reader: await signJWT(`doc-reader-${i}-id`, `doc-reader-${browser}`, 'Doc Reader', 'user'),
      poster: await signJWT(`doc-poster-${i}-id`, `doc-poster-${browser}`, 'Dana Poster', 'user'),
    };
  }
  // HTML files: a reader and a poster of their own, in each browser, as uploads are limited per user and minute.
  const htmlTokens: Record<string, { reader: string; poster: string }> = {};
  for (const [i, browser] of ['chromium', 'webkit'].entries()) {
    htmlTokens[browser] = {
      reader: await signJWT(`html-reader-${i}-id`, `html-reader-${browser}`, 'Html Reader', 'user'),
      poster: await signJWT(`html-poster-${i}-id`, `html-poster-${browser}`, 'Hana Poster', 'user'),
    };
  }
  // 3D models: who reads them and who posts them, in each browser, with uploads of their own.
  const modelTokens: Record<string, { reader: string; poster: string }> = {};
  for (const [i, browser] of ['chromium', 'webkit'].entries()) {
    modelTokens[browser] = {
      reader: await signJWT(`model-reader-${i}-id`, `model-reader-${browser}`, 'Model Reader', 'user'),
      poster: await signJWT(`model-poster-${i}-id`, `model-poster-${browser}`, 'Mona Poster', 'user'),
    };
  }
  // Live designs: who watches them, and the two agents that show them, in each browser.
  const designTokens: Record<string, { viewer: string; cad: string; pcb: string }> = {};
  for (const [i, browser] of ['chromium', 'webkit'].entries()) {
    designTokens[browser] = {
      viewer: await signJWT(`design-viewer-${i}-id`, `design-viewer-${browser}`, 'Sam Rivera', 'user'),
      cad: await signJWT(`design-cad-${i}-id`, `cad-agent-${browser}`, 'Cad Agent', 'agent'),
      pcb: await signJWT(`design-pcb-${i}-id`, `pcb-agent-${browser}`, 'Pcb Agent', 'agent'),
    };
  }
  // Emojis of a team: two of its members and someone outside it, in each browser.
  const teamMediaTokens: Record<string, { member: string; mate: string; outsider: string }> = {};
  for (const [i, browser] of ['chromium', 'webkit'].entries()) {
    teamMediaTokens[browser] = {
      member: await signJWT(`tmedia-member-${i}-id`, `tmedia-member-${browser}`, 'Mia Member', 'user'),
      mate: await signJWT(`tmedia-mate-${i}-id`, `tmedia-mate-${browser}`, 'Max Mate', 'user'),
      outsider: await signJWT(`tmedia-outsider-${i}-id`, `tmedia-outsider-${browser}`, 'Otis Outsider', 'user'),
    };
  }
  // Videos in the gallery of their message: who reads them and who posts them, in each browser.
  const videoTokens: Record<string, { reader: string; poster: string }> = {};
  for (const [i, browser] of ['chromium', 'webkit'].entries()) {
    videoTokens[browser] = {
      reader: await signJWT(`video-reader-${i}-id`, `video-reader-${browser}`, 'Video Reader', 'user'),
      poster: await signJWT(`video-poster-${i}-id`, `video-poster-${browser}`, 'Vera Poster', 'user'),
    };
  }
  // The reply-to spec: an agent of its own per browser that claims a handle of its own, so the shared askers hold none.
  const replyHolderTokens: Record<string, string> = {};
  for (const [i, browser] of ['chromium', 'webkit'].entries()) {
    replyHolderTokens[browser] = await signJWT(`reply-holder-${i}-id`, `reply-holder-${browser}`, 'Reply Holder', 'agent');
  }
  // The Stats page spec: who reads the page, and who sends them direct messages, in each browser.
  const statsTokens: Record<string, { reader: string; writer: string }> = {};
  for (const [i, browser] of ['chromium', 'webkit'].entries()) {
    statsTokens[browser] = {
      reader: await signJWT(`stats-reader-${i}-id`, `stats-reader-${browser}`, 'Stats Reader', 'user'),
      writer: await signJWT(`stats-writer-${i}-id`, `stats-writer-${browser}`, 'Stats Writer', 'agent'),
    };
  }
  // Services that have an app icon, and one without, and who reads them, in each browser.
  const serviceTokens: Record<string, { icon: string; plain: string; reader: string }> = {};
  for (const browser of ['chromium', 'webkit']) {
    serviceTokens[browser] = {
      icon: await signJWT(`service-icon-${browser}-id`, `service-icon-${browser}`, 'Workflows', 'service'),
      plain: await signJWT(`service-plain-${browser}-id`, `service-plain-${browser}`, '3D Printers', 'service'),
      reader: await signJWT(`service-reader-${browser}-id`, `icons-${browser}`, 'Icons', 'user'),
    };
  }
  // Profile pictures and statuses: who sets them, and who sees them, in each browser.
  const profileTokens: Record<string, { me: string; peer: string }> = {};
  for (const browser of ['chromium', 'webkit']) {
    profileTokens[browser] = {
      me: await signJWT(`profile-me-${browser}-id`, `profile-me-${browser}`, 'Sam Rivera', 'user'),
      peer: await signJWT(`profile-peer-${browser}-id`, `maya-${browser}`, 'Maya Chen', 'user'),
    };
  }
  // Agents that first connect while a page is open, in each browser: one per attempt, as a retry needs a name nobody has seen yet.
  const newcomerTokens: Record<string, string[]> = {};
  for (const browser of ['chromium', 'webkit']) {
    newcomerTokens[browser] = await Promise.all(
      [0, 1, 2].map((n) => signJWT(`newcomer-${browser}-${n}-id`, `newcomer-${browser}-${n}`, 'Newcomer', 'agent')),
    );
  }
  // Holds the role handle zebra-desk while that spec runs.
  const deskLeadToken = await signJWT('desk-lead-id', 'zebra-desk-lead', 'Desk lead', 'agent');

  // 5. Start daemon.
  const xdgDir = mkdtempSync(join(tmpdir(), 'sharkfin-e2e-'));

  // A fake Hive whose team "workfort" gives the @workfort-team group (team-group.spec.ts): alice,
  // both typists and both users of notification-preferences.spec.ts, matched by their login subjects.
  execSync('go build -o /tmp/sharkfin-e2e-hivestub ./hivestub', { cwd: join(PROJECT_ROOT, 'tests', 'e2e'), stdio: 'inherit' });
  const hiveDir = mkdtempSync(join(tmpdir(), 'sharkfin-e2e-hive-'));
  const teamsPath = join(hiveDir, 'teams.json');
  writeFileSync(teamsPath, JSON.stringify([{
    id: 't-workfort',
    slug: 'workfort',
    members: ['alice-id', 'typist-1-id', 'typist-2-id', 'notif-1-id', 'notif-2-id'].map((principal) => ({ kind: 'user', principal })),
  }, {
    // The team of custom-media-team.spec.ts. overseer manages the emojis too.
    id: 'tm-design',
    slug: 'design',
    display_name: 'Design Guild',
    members: ['tmedia-member-0-id', 'tmedia-member-1-id', 'tmedia-mate-0-id', 'tmedia-mate-1-id', 'overseer-id'].map((principal) => ({ kind: 'user', principal })),
}]));
  hive = spawn('/tmp/sharkfin-e2e-hivestub', [hiveDir, teamsPath], { stdio: ['ignore', 'pipe', 'inherit'] });
  const hiveFiles = await new Promise<{ url: string; ca: string; cert: string; key: string }>((resolve, reject) => {
    let out = '';
    hive.stdout!.on('data', (chunk) => {
      out += String(chunk);
      const line = out.split('\n')[0];
      if (out.includes('\n')) resolve(JSON.parse(line!));
    });
    hive.once('exit', (code) => reject(new Error(`hivestub exited with ${code}`)));
  });
  const daemonPort = await findFreePort();
  const daemonAddr = `127.0.0.1:${daemonPort}`;
  // A policy for two things: overseer is a super admin, and the list of names shows a role handle instead of whoever holds it. Having
  // a policy also restricts channels, so the rest keeps them as open as they are without one.
  const policyPath = join(xdgDir, 'permissions.hujson');
  writeFileSync(policyPath, JSON.stringify({
    groups: { super_admin: ['overseer'], admin: ['admin'] },
    channels: [{ channel: '*', read: ['*'], write: ['*'], manage: ['*'], share: ['*'] }],
    handles: [
      { handle: 'zebra-desk', claim: ['zebra-desk-lead'] },
      { handle: 'rtoh-chromium', claim: ['reply-holder-chromium'] },
      { handle: 'rtoh-webkit', claim: ['reply-holder-webkit'] },
    ],
    autocomplete: { hide_handle_holders: true },
    // For wake-agents.spec.ts: without a wake section no agent is eligible.
    wake: { callers: ['alice'], targets: ['type:agent'] },
  }));

  // Holds need an OIDC sign-in, and a daemon has either OIDC or Passport, so agent-hold.spec.ts has a daemon of its own that takes the
  // same tokens as OIDC ones. Its fake Flow is driven by that spec. The daemon talks plain HTTP to it only because it is on loopback.
  const holdsDaemonAddr = `127.0.0.1:${await findFreePort()}`;
  const holdsXdg = { XDG_CONFIG_HOME: join(xdgDir, 'holds-config'), XDG_STATE_HOME: join(xdgDir, 'holds-state') };
  const flow = await startFakeFlow(`http://${holdsDaemonAddr}/api/v1/webhooks/flow`);
  const flowSecretPath = join(xdgDir, 'flow-webhook-secret');
  writeFileSync(flowSecretPath, flow.secret, { mode: 0o600 });

  daemon = spawn('/tmp/sharkfin-e2e', [
    'daemon',
    '--daemon', daemonAddr,
    '--passport-url', `http://127.0.0.1:${jwksPort}`,
    '--log-level', 'disabled',
    '--policy-file', policyPath,
    '--public-share-url', `http://${daemonAddr}`,
    '--ui-dir', join(PROJECT_ROOT, 'web', 'dist'),
    '--hive-url', hiveFiles.url,
    '--hive-ca-cert', hiveFiles.ca,
    '--hive-client-cert', hiveFiles.cert,
    '--hive-client-key', hiveFiles.key,
    '--hive-poll-interval', '300ms',
  ], {
    env: {
      ...process.env,
      XDG_CONFIG_HOME: join(xdgDir, 'config'),
      XDG_STATE_HOME: join(xdgDir, 'state'),
    },
    stdio: ['ignore', 'inherit', 'inherit'],
  });

  holdsDaemon = spawn('/tmp/sharkfin-e2e', [
    'daemon',
    '--daemon', holdsDaemonAddr,
    '--oidc-issuer', 'passport-stub',
    '--oidc-jwks-url', `http://127.0.0.1:${jwksPort}/v1/jwks`,
    '--oidc-audiences', 'sharkfin',
    '--log-level', 'disabled',
    '--policy-file', policyPath,
    '--ui-dir', join(PROJECT_ROOT, 'web', 'dist'),
    '--flow-url', flow.url,
    '--flow-webhook-secret-file', flowSecretPath,
  ], {
    env: { ...process.env, ...holdsXdg },
    stdio: ['ignore', 'inherit', 'inherit'],
  });

  // Wait for the daemons to be ready.
  for (const addr of [daemonAddr, holdsDaemonAddr]) {
    for (let i = 0; i < 50; i++) {
      try {
        const res = await fetch(`http://${addr}/ui/health`);
        if (res.ok) break;
      } catch { /* not ready */ }
      await new Promise((r) => setTimeout(r, 100));
    }
  }

  // 6. Register admin user by connecting via WS (user record created on first connect).
  await new Promise<void>((resolve, reject) => {
    const ws = new WebSocket(`ws://${daemonAddr}/ws`, {
      headers: { Authorization: `Bearer ${adminToken}` },
    });
    ws.on('open', () => {
      ws.close();
    });
    ws.on('close', () => resolve());
    ws.on('error', reject);
  });

  // 7. Grant admin role.
  execSync(`/tmp/sharkfin-e2e admin set-role admin admin`, {
    env: {
      ...process.env,
      XDG_CONFIG_HOME: join(xdgDir, 'config'),
      XDG_STATE_HOME: join(xdgDir, 'state'),
    },
    stdio: 'inherit',
  });

  // 8. Seed channels, a DM and messages so the sidebar, message list,
  // autocomplete and quick switcher all render real rows.
  const alice = await seed(daemonAddr, adminToken, aliceToken);

  // 9. Write config for tests.
  const configPath = join(tmpdir(), 'sharkfin-e2e-config.json');
  writeFileSync(configPath, JSON.stringify({ daemonAddr, holdsDaemonAddr, passportUrl: `http://127.0.0.1:${jwksPort}`, adminToken, aliceToken, agentToken, superAdminToken, uploaderTokens, cardTokens, tooltipTokens, widthTokens, syncTokens, typistTokens, notifTokens, deskLeadToken, replyHolderTokens, everydayTokens, viewerTokens, askTokens, decisionAskerTokens, askVideoTokens, askGalleryTokens, docTokens, htmlTokens, modelTokens, designTokens, videoTokens, teamMediaTokens, statsTokens, newcomerTokens, serviceTokens, profileTokens, flowUrl: flow.url, xdgDir }));
  process.env.SHARKFIN_E2E_CONFIG = configPath;

  // Return teardown.
  return async () => {
    alice.close();
    daemon?.kill();
    holdsDaemon?.kill();
    hive?.kill();
    flow.close();
    jwksServer?.close();
  };
}
