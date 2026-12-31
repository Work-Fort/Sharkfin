// User cards: on message avatars and author names (#sharkfin#857), and on @mentions (#sharkfin#1076).
import { test, expect, type Locator, type Page } from '@playwright/test';
import axe from 'axe-core';
import { readFileSync } from 'fs';
import { tmpdir } from 'os';
import { join } from 'path';
import WebSocket from 'ws';
import { openScopeHost } from './scope-host';

const CHANNEL = `cards-${Date.now().toString(36)}`;
const AGENT = 'ApiKey-v1 agent-key';
const LIVE = {
  model: 'model-a',
  provider: 'provider-a',
  harness: 'harness-a',
  harness_version: '2.1.0',
  runtime: 'adjutant-acp',
  adjutant_version: '0.9.0',
};
let agentWs: WebSocket;

interface Config {
  daemonAddr: string;
  adminToken: string;
  cardTokens: { viewer: string; one: string; two: string };
}

function getConfig(): Config {
  const path = process.env.SHARKFIN_E2E_CONFIG || join(tmpdir(), 'sharkfin-e2e-config.json');
  return JSON.parse(readFileSync(path, 'utf-8'));
}

async function api(method: string, path: string, authorization: string, body: object) {
  const res = await fetch(`http://${getConfig().daemonAddr}${path}`, {
    method,
    headers: { Authorization: authorization, 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  });
  if (!res.ok) throw new Error(`${method} ${path}: ${res.status} ${await res.text()}`);
}

const setLive = (metadata: object) => api('PUT', '/api/v1/me/metadata', AGENT, metadata);

test.beforeAll(async () => {
  const admin = `Bearer ${getConfig().adminToken}`;
  const messages = `/api/v1/channels/${CHANNEL}/messages`;
  await api('POST', '/api/v1/channels', admin, { name: CHANNEL, public: true });

  // Stays connected, so the agent is online and reports a work item.
  agentWs = new WebSocket(`ws://${getConfig().daemonAddr}/ws`, { headers: { Authorization: AGENT } });
  await new Promise<void>((resolve, reject) => {
    agentWs.once('open', () => resolve());
    agentWs.once('error', reject);
  });
  agentWs.send(JSON.stringify({ type: 'set_state', d: { state: 'working', work_item: 'wi_card' }, ref: 's1' }));

  await setLive({});
  await api('POST', messages, AGENT, { body: 'sent before metadata' });
  await api('POST', messages, admin, { body: 'a person speaks' });
  await setLive(LIVE);
  await api('POST', messages, AGENT, { body: 'sent with metadata' });
});

test.afterAll(async () => {
  agentWs?.close();
  // Other specs measure the sidebar, which this channel would make longer.
  await api('POST', `/api/v1/channels/${CHANNEL}/archive`, `Bearer ${getConfig().adminToken}`, {});
});
test.beforeEach(() => setLive(LIVE));

async function open(page: Page, theme: 'dark' | 'light' = 'dark') {
  const { daemonAddr, adminToken } = getConfig();
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${adminToken}` });
  await page.goto(`http://${daemonAddr}/ui/?channel=${CHANNEL}`);
  await page.evaluate((t) => {
    document.documentElement.dataset.theme = t;
    document.documentElement.dataset.voidTheme = 'aurora';
  }, theme);
  await expect(page.getByText('sent with metadata')).toBeVisible();
  await page.mouse.move(0, 0);
}

/** Position of every row and header, to prove that opening the card moves nothing. */
const layout = (page: Page) =>
  page.evaluate(() => [
    ...[...document.querySelectorAll('.sf-msg, .sf-msg__header, .sf-msg__avatar, .sf-input')].map((el) => {
      const r = el.getBoundingClientRect();
      return [r.x, r.y, r.width, r.height];
    }),
    [document.documentElement.scrollWidth, document.documentElement.scrollHeight],
  ]);

async function expectInViewport(page: Page, surface: Locator) {
  const box = (await surface.boundingBox())!;
  const { width, height } = page.viewportSize()!;
  expect(box.x).toBeGreaterThanOrEqual(0);
  expect(box.y).toBeGreaterThanOrEqual(0);
  expect(box.x + box.width).toBeLessThanOrEqual(width);
  expect(box.y + box.height).toBeLessThanOrEqual(height);
}

for (const theme of ['dark', 'light'] as const) {
  test(`avatar hover shows recorded and live details (${theme})`, async ({ page }, testInfo) => {
    await open(page, theme);
    const row = page.locator('.sf-msg', { hasText: 'sent with metadata' });
    const card = page.locator('.sf-user-card');
    await page.evaluate(() => document.fonts.ready);
    const before = await layout(page);

    await row.locator('.sf-msg__avatar').hover();
    await expect(card).toBeVisible();
    await expect(card.locator('void-badge')).toHaveText('agent');
    await expect(card.locator('.sf-user-card__status')).toContainText('Working');
    await expect(card.locator('.sf-user-card__work-item')).toHaveText('wi_card');
    await expect(card.locator('dd')).toHaveText([
      'model-a', 'provider-a', 'harness-a 2.1.0', 'adjutant-acp (Adjutant 0.9.0)',
    ]);
    await expect(card).not.toContainText('Currently:');
    expect(await layout(page)).toEqual(before);

    // The pointer can move onto the card without closing it.
    await card.hover();
    await page.waitForTimeout(600);
    await expect(card).toBeVisible();

    // A model change reaches the open card; the recorded model stays.
    await setLive({ ...LIVE, model: 'model-b' });
    await expect(card.locator('.sf-user-card__current')).toHaveText('Currently: model-b');
    await expect(card.locator('dd').first()).toHaveText('model-a');
    expect(await layout(page)).toEqual(before);
    await expectInViewport(page, page.locator('void-hover-card-content:popover-open'));

    await page.evaluate(axe.source);
    const violations = await page.evaluate(async () =>
      (await (window as unknown as { axe: typeof axe }).axe.run('.sf-messages')).violations.map(
        (v) => `${v.id}: ${v.nodes.map((n) => `${n.target.join(' ')} ${n.failureSummary}`).join('; ')}`,
      ),
    );
    expect(violations).toEqual([]);
    await page.screenshot({ path: testInfo.outputPath(`card-${theme}.png`) });

    await page.mouse.move(0, 0);
    await expect(card).toHaveCount(0);
  });
}

// requested_model and resolved_model (#sharkfin#2528): an alias model shows the requested one beside it.
for (const theme of ['dark', 'light'] as const) {
  test(`card shows the requested model beside an alias (${theme})`, async ({ page }, testInfo) => {
    const messages = `/api/v1/channels/${CHANNEL}/messages`;
    const alias = { ...LIVE, model: 'opus', requested_model: 'claude-opus-5-5' };
    const full = { ...LIVE, model: 'claude-opus-5-5' };
    // A person's message between them starts a new group, so each agent message has its avatar.
    const admin = `Bearer ${getConfig().adminToken}`;
    await api('POST', messages, admin, { body: `before alias ${theme}` });
    await api('POST', messages, AGENT, { body: `alias model ${theme}`, metadata: { sender_metadata: alias } });
    await api('POST', messages, admin, { body: `before full ${theme}` });
    await api('POST', messages, AGENT, { body: `full model ${theme}`, metadata: { sender_metadata: full } });
    await setLive(alias);
    await open(page, theme);
    await page.evaluate(() => document.fonts.ready);
    const card = page.locator('.sf-user-card');
    const surface = page.locator('void-hover-card-content:popover-open');
    for (const [kind, want] of [
      ['alias', ['opus', 'claude-opus-5-5', 'provider-a', 'harness-a 2.1.0', 'adjutant-acp (Adjutant 0.9.0)']],
      ['full', ['claude-opus-5-5', 'provider-a', 'harness-a 2.1.0', 'adjutant-acp (Adjutant 0.9.0)']],
    ] as const) {
      await page.locator('.sf-msg', { hasText: `${kind} model ${theme}` }).locator('.sf-msg__avatar').hover();
      await expect(card).toBeVisible();
      await expect(card.locator('dt')).toHaveText(
        kind === 'alias' ? ['Model', 'Requested', 'Provider', 'Harness', 'Runtime'] : ['Model', 'Provider', 'Harness', 'Runtime'],
      );
      await expect(card.locator('dd')).toHaveText([...want]);
      await page.waitForTimeout(400);
      await surface.screenshot({ path: testInfo.outputPath(`model-${kind}-${theme}.png`) });
      await page.mouse.move(0, 0);
      await expect(card).toHaveCount(0);
    }
  });
}

// The provider account recorded with a message; the sender's live account is never shown for it.
for (const theme of ['dark', 'light'] as const) {
  test(`card shows the recorded account only (${theme})`, async ({ page }, testInfo) => {
    const messages = `/api/v1/channels/${CHANNEL}/messages`;
    const admin = `Bearer ${getConfig().adminToken}`;
    await setLive({ ...LIVE, account: 'claude-home', profile_revision: '14' });
    const own = { ...LIVE, account: 'claude-work', profile_revision: '13' };
    // A person's message between them starts a new group, so each agent message has its avatar.
    await api('POST', messages, admin, { body: `before account ${theme}` });
    await api('POST', messages, AGENT, { body: `recorded account ${theme}`, metadata: { sender_metadata: own } });
    await api('POST', messages, admin, { body: `before none ${theme}` });
    await api('POST', messages, AGENT, { body: `unknown account ${theme}` });
    await open(page, theme);
    await page.evaluate(() => document.fonts.ready);
    const card = page.locator('.sf-user-card');
    const surface = page.locator('void-hover-card-content:popover-open');
    for (const [kind, labels] of [
      ['recorded', ['Model', 'Provider', 'Account', 'Harness', 'Runtime']],
      ['unknown', ['Model', 'Provider', 'Harness', 'Runtime']],
    ] as const) {
      await page.locator('.sf-msg', { hasText: `${kind} account ${theme}` }).locator('.sf-msg__avatar').hover();
      await expect(card).toBeVisible();
      await expect(card.locator('dt')).toHaveText([...labels]);
      if (kind === 'recorded') await expect(card.locator('dd').nth(2)).toHaveText('claude-work');
      await expect(card).not.toContainText('claude-home');
      await page.waitForTimeout(400);
      await surface.screenshot({ path: testInfo.outputPath(`account-${kind}-${theme}.png`) });
      await page.mouse.move(0, 0);
      await expect(card).toHaveCount(0);
    }
  });
}

test('author name opens the card, and unrecorded metadata is labelled current', async ({ page }) => {
  await open(page);
  const card = page.locator('.sf-user-card');
  await page.locator('.sf-msg', { hasText: 'sent before metadata' }).locator('.sf-msg__author').hover();
  await expect(card).toContainText('Current, not recorded for this message');
  await expect(card.locator('dd').first()).toHaveText('model-a');
});

test('keyboard focus opens the card and Escape closes it', async ({ page }) => {
  await open(page);
  const card = page.locator('.sf-user-card');
  const avatar = page.locator('.sf-msg', { hasText: 'a person speaks' }).getByRole('img', { name: 'admin' });
  await avatar.focus();
  await expect(card).toContainText('admin');
  await expect(card.locator('dl')).toHaveCount(0);
  await page.keyboard.press('Escape');
  await expect(card).toHaveCount(0);
  await expect(avatar).toBeFocused();
});

test('works in the Latest feed on a narrow screen', async ({ page }) => {
  await open(page);
  await page.locator('.sf-sidebar__feed-item', { hasText: 'Latest feed' }).filter({ visible: true }).click();
  // The feed also holds messages from other runs of this file against the same daemon.
  const row = page.locator('.sf-msg', { hasText: 'sent with metadata' }).last();
  await expect(row.locator('.sf-msg__channel-tag')).toBeVisible();
  await page.setViewportSize({ width: 360, height: 420 });
  // Tapping focuses the avatar, which keeps the card open while the compact action row appears.
  await row.locator('.sf-msg__avatar').click();
  await expect(page.locator('.sf-user-card dd').first()).toHaveText('model-a');
  await expectInViewport(page, page.locator('void-hover-card-content:popover-open'));
});

test.describe('mention cards', () => {
  const ROOM = `mcards-${Date.now().toString(36)}`;
  const ONE = 'agent-mcard-one';
  const TWO = 'agent-mcard-two';
  const PEOPLE = 'please ask @card-viewer, then (@agent-mcard-one)!';
  const ROLES = 'over to @mcard and @mcard-idle';
  const NO_CARD = 'hello @all and @nobody-here';
  const RICH = [
    '## Plan for @agent-mcard-one',
    '',
    `Ask @mcard, (@card-viewer), **@agent-mcard-two** or *@mcard-idle*. ${'Some words to fill the line, @mcard; '.repeat(8)}`,
    '',
    '- @mcard: first, then @card-viewer.',
    '- second @all',
    '',
    '> quoted @mcard',
    '',
    '[link with @mcard](https://example.com/)',
    '',
    '| who | what |',
    '| --- | --- |',
    '| @mcard | @card-viewer, review |',
  ].join('\n');
  let dm: string;
  let sockets: WebSocket[] = [];

  const bearer = (who: 'viewer' | 'one' | 'two') => `Bearer ${getConfig().cardTokens[who]}`;
  const claim = (who: 'one' | 'two') => api('POST', '/api/v1/handles/mcard/claim', bearer(who), {});

  /** Connects a user, who stays online until the tests are done. */
  async function connect(authorization: string) {
    const ws = new WebSocket(`ws://${getConfig().daemonAddr}/ws`, { headers: { Authorization: authorization } });
    sockets.push(ws);
    await new Promise<void>((resolve, reject) => {
      ws.once('open', () => resolve());
      ws.once('error', reject);
    });
    let ref = 0;
    return (type: string, d: object) =>
      new Promise<any>((resolve, reject) => {
        const id = `card-${++ref}`;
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
  }

  let oneRequest: Awaited<ReturnType<typeof connect>>;
  let viewerRequest: Awaited<ReturnType<typeof connect>>;
  let twoRequest: Awaited<ReturnType<typeof connect>>;

  test.beforeAll(async () => {
    const admin = `Bearer ${getConfig().adminToken}`;
    const viewer = await connect(bearer('viewer'));
    oneRequest = await connect(bearer('one'));
    const two = await connect(bearer('two'));
    viewerRequest = viewer;
    twoRequest = two;
    await api('PUT', '/api/v1/me/metadata', bearer('one'), { model: 'model-one' });
    await api('PUT', '/api/v1/me/metadata', bearer('two'), { model: 'model-two' });
    await claim('one');
    await api('POST', '/api/v1/handles/mcard-idle/claim', admin, {});
    await api('POST', '/api/v1/handles/mcard-idle/release', admin, {});

    await api('POST', '/api/v1/channels', admin, { name: ROOM, public: true });
    for (const join of [viewer, two]) await join('channel_join', { channel: ROOM });
    // Sent by an agent with recorded metadata, which must never show on these cards.
    for (const body of [PEOPLE, ROLES, NO_CARD, RICH]) await two('send_message', { channel: ROOM, body });
    dm = (await two('dm_open', { username: 'card-viewer' })).channel;
    await two('send_message', { channel: dm, body: `${ROOM} just us, @mcard` });
  });

  // Other specs measure the sidebar, which this channel would make longer.
  test.afterAll(async () => {
    const admin = `Bearer ${getConfig().adminToken}`;
    await (await connect(admin))('channel_archive', { channel: ROOM });
    await api('POST', '/api/v1/handles/mcard/release', admin, {});
    for (const ws of sockets) ws.close();
    sockets = [];
  });

  test.beforeEach(async () => {
    await claim('one');
    await oneRequest('set_state', { state: 'working' });
  });

  const card = (page: Page) => page.locator('.sf-user-card');
  const rowWith = (page: Page, text: string) => page.locator('.sf-msg', { hasText: text });
  const mentionIn = (page: Page, row: string, name: string) =>
    rowWith(page, row).locator('.sf-mention').getByText(`@${name}`, { exact: true });

  const hosts = {
    standalone: async (page: Page, channel: string) => {
      const { daemonAddr, cardTokens } = getConfig();
      await page.setExtraHTTPHeaders({ Authorization: `Bearer ${cardTokens.viewer}` });
      await page.goto(`http://${daemonAddr}/ui/?channel=${encodeURIComponent(channel)}`);
    },
    Scope: async (page: Page, channel: string) => {
      await openScopeHost(page, { token: getConfig().cardTokens.viewer, channel });
    },
  };

  async function openRoom(page: Page, host: keyof typeof hosts, theme: 'dark' | 'light' = 'dark') {
    await hosts[host](page, ROOM);
    await page.evaluate((t) => {
      document.documentElement.dataset.theme = t;
      document.documentElement.dataset.voidTheme = 'aurora';
    }, theme);
    await expect(rowWith(page, 'please ask').locator('.sf-mention[tabindex]')).toHaveCount(2);
    await expect(rowWith(page, 'over to').locator('.sf-mention[tabindex]')).toHaveCount(2);
    await page.evaluate(() => document.fonts.ready);
    await page.mouse.move(0, 0);
  }

  for (const host of ['standalone', 'Scope'] as const) {
    test(`hover opens the card of a person, an agent and a role (${host})`, async ({ page }) => {
      // High enough for every message: hover() would scroll to one that is off screen.
      await page.setViewportSize({ width: 1280, height: 1200 });
      await openRoom(page, host);
      const before = await layout(page);

      await mentionIn(page, 'please ask', 'card-viewer').hover();
      await expect(card(page).locator('.sf-user-card__name')).toHaveText('card-viewer');
      await expect(card(page).locator('void-badge')).toHaveText('user');
      await expect(card(page).locator('dl')).toHaveCount(0);
      expect(await layout(page)).toEqual(before);
      await expectInViewport(page, page.locator('void-hover-card-content:popover-open'));
      await page.mouse.move(0, 0);
      await expect(card(page)).toHaveCount(0);

      await mentionIn(page, 'please ask', ONE).hover();
      await expect(card(page).locator('.sf-user-card__runtime > .sf-muted')).toHaveText('Current');
      await expect(card(page).locator('dd')).toHaveText(['model-one']);
      await expect(card(page).locator('.sf-user-card__handle')).toHaveCount(0);
      await page.mouse.move(0, 0);
      await expect(card(page)).toHaveCount(0);

      await mentionIn(page, 'over to', 'mcard-idle').hover();
      await expect(card(page)).toContainText('@mcard-idle');
      await expect(card(page)).toContainText('Nobody holds this role right now');
      await page.mouse.move(0, 0);
      await expect(card(page)).toHaveCount(0);

      // The open card follows presence and the holder.
      const role = mentionIn(page, 'over to', 'mcard');
      await expect(role).not.toHaveAttribute('title');
      await role.hover();
      await expect(card(page).locator('.sf-user-card__handle')).toHaveText('Holds @mcard');
      await expect(card(page).locator('.sf-user-card__name')).toHaveText(ONE);
      await oneRequest('set_state', { state: 'idle' });
      await expect(card(page).locator('.sf-user-card__status')).toContainText('Idle');
      await claim('two');
      await expect(card(page).locator('.sf-user-card__name')).toHaveText(TWO);
      await expect(card(page).locator('dd')).toHaveText(['model-two']);
      await page.mouse.move(0, 0);
      await expect(card(page)).toHaveCount(0);
    });

    test(`the keyboard opens and closes mention cards (${host})`, async ({ page }) => {
      await openRoom(page, host);
      const first = mentionIn(page, 'please ask', 'card-viewer');
      await first.focus();
      await expect(card(page).locator('.sf-user-card__name')).toHaveText('card-viewer');
      await page.keyboard.press('Tab');
      await expect(mentionIn(page, 'please ask', ONE)).toBeFocused();
      await expect(card(page)).toHaveCount(1);
      await expect(card(page).locator('.sf-user-card__name')).toHaveText(ONE);
      await page.keyboard.press('Escape');
      await expect(card(page)).toHaveCount(0);
      await expect(mentionIn(page, 'please ask', ONE)).toBeFocused();
    });

    for (const width of [1280, 420]) {
      test(`mentions look and copy like plain ones (${host}, ${width}px)`, async ({ page }) => {
        await page.setViewportSize({ width, height: 1400 });
        await openRoom(page, host);
        const text = rowWith(page, 'Plan for').locator('.sf-msg__text');
        await expect(text.locator('.sf-mention[tabindex]')).toHaveCount(19);
        // The cards are mounted once the pointer reaches the message.
        await expect(text.locator('void-hover-card')).toHaveCount(0);

        /** Every line of text and every mention, placed within the message, with the mention's look. */
        const snapshot = () =>
          text.evaluate((el) => {
            const origin = el.getBoundingClientRect();
            const boxes: unknown[] = [[origin.width, origin.height, el.scrollWidth, el.scrollHeight]];
            const place = (r: DOMRect) => [r.x - origin.x, r.y - origin.y, r.width, r.height].map((n) => Math.round(n * 100) / 100);
            const walker = document.createTreeWalker(el, NodeFilter.SHOW_TEXT);
            while (walker.nextNode()) {
              if (walker.currentNode.parentElement!.closest('void-hover-card-content')) continue;
              const range = document.createRange();
              range.selectNodeContents(walker.currentNode);
              for (const r of range.getClientRects()) boxes.push([walker.currentNode.textContent, ...place(r)]);
            }
            for (const m of el.querySelectorAll('.sf-mention')) {
              const s = getComputedStyle(m);
              const look = [s.color, s.backgroundColor, s.borderTopColor, s.fontSize, s.fontWeight, s.fontStyle, s.cursor, s.userSelect];
              boxes.push([...place(m.getBoundingClientRect()), ...look]);
            }
            getSelection()!.selectAllChildren(el);
            const copied = getSelection()!.toString();
            getSelection()!.removeAllRanges();
            return { boxes, copied };
          });

        const unmounted = await snapshot();
        await rowWith(page, 'Plan for').hover({ position: { x: 3, y: 3 } });
        await expect(text.locator('void-hover-card')).toHaveCount(19);
        await page.mouse.move(0, 0);
        const closed = await snapshot();
        await text.locator('.sf-mention', { hasText: '@card-viewer' }).first().hover();
        await expect(card(page)).toBeVisible();
        const opened = await snapshot();
        await page.mouse.move(0, 0);
        await expect(card(page)).toHaveCount(0);
        // What a mention was before it had a card: the bare span.
        await text.evaluate((el) => {
          for (const wrapper of el.querySelectorAll('void-hover-card')) {
            const span = wrapper.querySelector('.sf-mention')!.cloneNode(true) as HTMLElement;
            span.removeAttribute('tabindex');
            wrapper.replaceWith(span);
          }
        });
        const plain = await snapshot();

        expect(plain.copied).toContain('Ask @mcard, (@card-viewer), @agent-mcard-two or @mcard-idle.');
        expect(unmounted).toEqual(plain);
        expect(closed).toEqual(plain);
        expect(opened.boxes).toEqual(plain.boxes);
        // The card's text is left out. Chromium still ends the line after a mention whose card is open.
        const words = (copied: string) => copied.replace(/\s+/g, '');
        expect(words(opened.copied)).toBe(words(plain.copied));
      });
    }
  }

  test('@all and unknown names have no card', async ({ page }) => {
    await openRoom(page, 'standalone');
    const row = rowWith(page, 'hello');
    await expect(row.locator('.sf-mention')).toHaveText(['@all']);
    await row.locator('.sf-mention').hover();
    await page.waitForTimeout(600);
    await expect(card(page)).toHaveCount(0);
  });

  test('a card in a heading, bold or italic text looks like any other', async ({ page }) => {
    await openRoom(page, 'standalone');
    const look = async (mention: Locator) => {
      await mention.hover();
      const value = card(page).locator('.sf-muted').first();
      await expect(value).toBeVisible();
      const style = await value.evaluate((el) => {
        const s = getComputedStyle(el);
        return [s.font, s.letterSpacing, s.color, s.textAlign];
      });
      await page.mouse.move(0, 0);
      await expect(card(page)).toHaveCount(0);
      return style;
    };
    const rich = rowWith(page, 'Plan for');
    const expected = await look(mentionIn(page, 'please ask', ONE));
    for (const place of ['h2', 'strong', 'em', 'blockquote', 'a']) {
      expect(await look(rich.locator(`${place} .sf-mention`).first()), place).toEqual(expected);
    }
  });

  test('works in a DM and in the Latest feed', async ({ page }) => {
    await hosts.standalone(page, dm);
    await mentionIn(page, `${ROOM} just us`, 'mcard').hover();
    await expect(card(page).locator('.sf-user-card__handle')).toHaveText('Holds @mcard');
    await page.mouse.move(0, 0);
    await expect(card(page)).toHaveCount(0);

    await page.locator('.sf-sidebar__feed-item', { hasText: 'Latest feed' }).filter({ visible: true }).click();
    // The feed may also hold messages from another run of this file.
    const row = rowWith(page, 'please ask').last();
    await expect(row.locator('.sf-msg__channel-tag')).toBeVisible();
    await row.locator('.sf-mention', { hasText: ONE }).hover();
    await expect(card(page).locator('.sf-user-card__name')).toHaveText(ONE);
  });

  /**
   * Follows the hover card around `trigger` on every frame: a live update must neither close it nor
   * put a new one in its place (#sharkfin#1507).
   */
  async function watchCard(trigger: Locator): Promise<() => Promise<{ frames: number; closed: number; detached: number }>> {
    await trigger.evaluate((el) => {
      const card = el.closest('void-hover-card') as (HTMLElement & { open: boolean }) | null;
      const log = { frames: 0, closed: 0, detached: 0, stop: false };
      (window as unknown as { sfCardWatch: typeof log }).sfCardWatch = log;
      if (!card) return void (log.detached = 1);
      card.addEventListener('void-close', () => log.closed++);
      const tick = () => {
        if (log.stop) return;
        log.frames++;
        if (!card.isConnected) log.detached++;
        else if (!card.open) log.closed++;
        requestAnimationFrame(tick);
      };
      requestAnimationFrame(tick);
    });
    return () =>
      trigger.page().evaluate(() => {
        const log = (window as unknown as { sfCardWatch: { frames: number; closed: number; detached: number; stop: boolean } }).sfCardWatch;
        log.stop = true;
        return { frames: log.frames, closed: log.closed, detached: log.detached };
      });
  }

  test('an open card stays open, without flicker, across a reaction and a presence change', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 1200 });
    await openRoom(page, 'standalone');
    const { messages } = await viewerRequest('history', { channel: ROOM, limit: 50 });
    const target = messages.find((m: { body: string }) => m.body === PEOPLE);
    const row = rowWith(page, 'please ask');
    let reactions = 0;

    // An @mention in the message's text, then the message's author.
    for (const [what, trigger, who] of [
      ['mention', mentionIn(page, 'please ask', ONE), ONE],
      ['author', row.locator('.sf-msg__author'), TWO],
    ] as const) {
      await trigger.hover();
      await expect(card(page).locator('.sf-user-card__name')).toHaveText(who);
      const stop = await watchCard(trigger);
      await viewerRequest('reaction_add', { message_id: target.id, emoji: ['🎉', '👀'][reactions++] });
      await expect(row.locator('void-reaction')).toHaveCount(reactions);
      await (what === 'mention' ? oneRequest : twoRequest)('set_state', { state: 'idle' });
      await page.waitForTimeout(600);
      const log = await stop();
      expect(log.frames, `${what}: frames watched`).toBeGreaterThan(5);
      expect(log, `${what}: the same card, open on every frame`).toMatchObject({ closed: 0, detached: 0 });
      await expect(card(page)).toHaveCount(1);
      await page.mouse.move(0, 0);
      await expect(card(page)).toHaveCount(0);
    }
    await twoRequest('set_state', { state: 'working' });
  });

  for (const theme of ['dark', 'light'] as const) {
    test(`mention cards are accessible (${theme})`, async ({ page }, testInfo) => {
      await openRoom(page, 'standalone', theme);
      await page.evaluate(axe.source);
      for (const [row, name] of [['please ask', 'card-viewer'], ['over to', 'mcard'], ['over to', 'mcard-idle']] as const) {
        await mentionIn(page, row, name).hover();
        await expect(card(page)).toBeVisible();
        // Contrast counts once the card has faded in.
        // WebKit may not have started the transition yet, so wait for the end value rather than for animations.
        await expect(page.locator('void-hover-card-content:popover-open')).toHaveCSS('opacity', '1');
        const violations = await page.evaluate(async () =>
          (await (window as unknown as { axe: typeof axe }).axe.run('.sf-msg__text')).violations.map(
            (v) => `${v.id}: ${v.nodes.map((n) => `${n.target.join(' ')} ${n.failureSummary}`).join('; ')}`,
          ),
        );
        expect(violations).toEqual([]);
        await page.screenshot({ path: testInfo.outputPath(`mention-${name}-${theme}.png`) });
        await page.mouse.move(0, 0);
        await expect(card(page)).toHaveCount(0);
      }
    });
  }
});
