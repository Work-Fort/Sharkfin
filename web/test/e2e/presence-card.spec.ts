// The shared profile card in Chat: every state of an agent and a person, in words and by its dot (#flow#6580).
import { test, expect } from '@playwright/test';
import { readFileSync } from 'fs';
import { tmpdir } from 'os';
import { join } from 'path';
import WebSocket from 'ws';

const ROOM = `presence-${Date.now().toString(36)}`;
const AGENT = 'agent-mcard-two';
const PERSON = 'card-viewer';

const config = () =>
  JSON.parse(readFileSync(process.env.SHARKFIN_E2E_CONFIG || join(tmpdir(), 'sharkfin-e2e-config.json'), 'utf-8')) as {
    daemonAddr: string;
    adminToken: string;
    cardTokens: { viewer: string; two: string };
  };
const tokenOf = (who: string) => (who === AGENT ? config().cardTokens.two : config().cardTokens.viewer);

async function api(method: string, path: string, token: string, body: object) {
  const res = await fetch(`http://${config().daemonAddr}${path}`, {
    method,
    headers: { Authorization: `Bearer ${token}`, 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  });
  if (!res.ok) throw new Error(`${method} ${path}: ${res.status} ${await res.text()}`);
}

/** Connects somebody, which makes them online until the socket closes. */
async function connect(who: string): Promise<WebSocket> {
  const ws = new WebSocket(`ws://${config().daemonAddr}/ws`, { headers: { Authorization: `Bearer ${tokenOf(who)}` } });
  await new Promise<void>((resolve, reject) => {
    ws.once('open', () => resolve());
    ws.once('error', reject);
  });
  return ws;
}

const STATES = [
  { who: AGENT, label: 'Working', dot: 'online', online: true, state: 'working' },
  { who: AGENT, label: 'Idle', dot: 'away', online: true, state: 'idle' },
  { who: AGENT, label: 'Waking', dot: 'offline', online: false, state: 'waking' },
  { who: AGENT, label: 'Offline', dot: 'offline', online: false },
  { who: PERSON, label: 'Online', dot: 'online', online: true, state: 'active' },
  { who: PERSON, label: 'Away', dot: 'away', online: true, state: 'idle' },
  { who: PERSON, label: 'Offline', dot: 'offline', online: false },
] as const;

test.beforeAll(async () => {
  const { adminToken } = config();
  for (const who of [AGENT, PERSON]) (await connect(who)).close(); // Makes their accounts.
  await api('PUT', '/api/v1/me/metadata', tokenOf(AGENT), { model: 'model-two', harness: 'harness-a', harness_version: '2.1.0' });
  await api('POST', '/api/v1/channels', adminToken, { name: ROOM, public: true });
  await api('POST', `/api/v1/channels/${ROOM}/messages`, adminToken, { body: `Ask @${AGENT} or @${PERSON} about it, says @admin.` });
});

// Other specs measure the sidebar, which this channel would make longer.
test.afterAll(() => api('POST', `/api/v1/channels/${ROOM}/archive`, config().adminToken, {}));

for (const theme of ['dark', 'light'] as const) {
  for (const [width, height] of [[1440, 900], [390, 844]] as const) {
    test(`every state has its words and dot (${theme}, ${width}px)`, async ({ page }, testInfo) => {
      const { daemonAddr, adminToken } = config();
      await page.setViewportSize({ width, height });
      await page.setExtraHTTPHeaders({ Authorization: `Bearer ${adminToken}` });
      await page.goto(`http://${daemonAddr}/ui/?channel=${ROOM}`);
      await page.evaluate((t) => {
        document.documentElement.dataset.theme = t;
        document.documentElement.dataset.voidTheme = 'aurora';
      }, theme);
      const card = page.locator('.sf-user-card');

      for (const { who, label, dot, online, ...set } of STATES) {
        const ws = await connect(who);
        if ('state' in set && online) await api('PUT', '/api/v1/me/state', tokenOf(who), { state: set.state });
        if (!online) {
          const closed = new Promise((resolve) => ws.once('close', resolve));
          ws.close();
          await closed;
          if ('state' in set) await api('PUT', '/api/v1/me/state', tokenOf(who), { state: set.state });
        }
        const mention = page.locator('.sf-msg .sf-mention', { hasText: `@${who}` });
        await mention.hover();
        const status = card.locator('.sf-user-card__status');
        await expect(status.locator('span')).toHaveText(label);
        await expect(status.locator('void-status-dot')).toHaveAttribute('status', dot);
        await expect(card.locator('.sf-user-card__name')).toHaveText(who);
        await expect(page.locator('void-hover-card-content:popover-open')).toHaveCSS('opacity', '1');
        const kind = who === AGENT ? 'agent' : 'person';
        await page.screenshot({ path: testInfo.outputPath(`${kind}-${label.toLowerCase()}-${theme}-${width}.png`) });
        await page.mouse.move(0, 0);
        await expect(card).toHaveCount(0);
        ws.close();
      }
    });
  }
}
