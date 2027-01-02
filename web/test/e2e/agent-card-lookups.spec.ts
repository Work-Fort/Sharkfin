// Lookups: an open card asks its agent for a value (A2UI callAgentFunction). What a person types leaves the page only
// when they act (Enter or a lookup button), or after typing once they turned live search on; never by itself. These
// tests count what is really sent, not what the card looks like.
import { mkdirSync } from 'fs';
import { dirname, join } from 'path';
import { fileURLToPath } from 'url';
import { test, expect, type Page } from '@playwright/test';
import { build } from 'vite';
import WebSocket from 'ws';
import { getConfig } from './scope-host';
import { request } from './files';
import { installPreferences } from './host-bridges';

const SHOTS = process.env.AGENT_CARD_SHOTS_DIR;
const tokens = () => getConfig().askTokens[test.info().project.name]!;
const BASIC = 'https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json';
const OWN = 'https://agents.example.com/orders.json';
const TIMEOUT_TEXT = "Agent didn't respond in time. You can try again or keep editing.";
const OFFLINE_TEXT = 'Agent is offline. You can try again later or keep editing.';
/** Longer than the surface waits after an edit (400 ms) before it sends with live search on. */
const QUIET_MS = 1000;

const created: string[] = [];
async function newChannel(): Promise<string> {
  const name = `look-${Date.now().toString(36)}-${created.length}`;
  await request('channel_create', { name, public: true }, getConfig().adminToken);
  for (const t of Object.values(tokens())) await request('channel_join', { channel: name }, t);
  created.push(name);
  return name;
}

const agents: WebSocket[] = [];
test.afterEach(() => {
  for (const ws of agents.splice(0)) ws.close();
});
test.afterAll(async () => {
  for (const channel of created.splice(0)) await request('channel_archive', { channel }, getConfig().adminToken);
});

/** The agent, online for calls. `answer` gives the value, or undefined to leave the call without an answer. */
async function agent(answer: (query: string) => string | undefined): Promise<string[]> {
  const queries: string[] = [];
  const ws = new WebSocket(`ws://${getConfig().daemonAddr}/ws`, { headers: { Authorization: `Bearer ${tokens().asker}` } });
  agents.push(ws);
  await new Promise<void>((resolve, reject) => {
    ws.once('error', reject);
    ws.once('open', () => ws.send(JSON.stringify({ type: 'card_function_handler', d: { registered: true }, ref: 'reg' })));
    ws.on('message', (raw) => {
      const m = JSON.parse(String(raw));
      if (m.ref === 'reg') return m.ok ? resolve() : reject(new Error(JSON.stringify(m.d)));
      if (m.type !== 'card.function_call') return;
      const { functionCallId, callFunction } = m.d.call.callAgentFunction;
      const query = String(callFunction.args.query);
      queries.push(query);
      const value = answer(query);
      if (value === undefined) return;
      ws.send(JSON.stringify({
        type: 'card_function_respond', ref: `r${queries.length}`,
        d: { call_id: m.d.call_id, response: { version: '1.0', agentFunctionResponse: { functionCallId, value } } },
      }));
    });
  });
  return queries;
}

const lookup = { '@call': 'lookupCustomer', catalogId: OWN, args: { query: { '@path': '/q' } } };
const card = (q = '') => ({
  body: 'Customer search (plain text)',
  a2ui: [{
    version: '1.0',
    createSurface: {
      surfaceId: 'main',
      catalogId: BASIC,
      sendDataModel: true,
      dataModel: { q, note: '' },
      components: [
        { id: 'root', component: 'Card', child: 'col' },
        { id: 'col', component: 'Column', children: ['title', 'q', 'found', 'note', 'actions'] },
        { id: 'title', component: 'Text', text: 'Customer search v1' },
        { id: 'q', component: 'TextField', label: 'Customer', value: { '@path': '/q' } },
        { id: 'found', component: 'Text', text: lookup },
        { id: 'note', component: 'TextField', label: 'Note', value: { '@path': '/note' } },
        { id: 'actions', component: 'Row', children: ['look', 'submit', 'site'] },
        { id: 'look', component: 'Button', child: 'look_t', action: { functionCall: lookup } },
        { id: 'look_t', component: 'Text', text: 'Look up' },
        { id: 'submit', component: 'Button', child: 'submit_t', action: { event: { name: 'submit', userMessage: 'Submit' } } },
        { id: 'submit_t', component: 'Text', text: 'Submit' },
        { id: 'site', component: 'Button', child: 'site_t', action: { functionCall: { '@call': 'openUrl', args: { url: 'https://example.com/orders' } } } },
        { id: 'site_t', component: 'Text', text: 'Open site' },
      ],
    },
  }],
});
const update = (title: string) => [
  { version: '1.0', updateComponents: { surfaceId: 'main', components: [{ id: 'title', component: 'Text', text: title }] } },
];

/** The text of each lookup the page sends, over the socket or REST. */
function sentLookups(page: Page): string[] {
  const sent: string[] = [];
  page.on('websocket', (ws) =>
    ws.on('framesent', ({ payload }) => {
      const text = String(payload);
      if (text.includes('"card_function_call"')) sent.push(JSON.parse(text).d.call.callAgentFunction.callFunction.args.query);
    }),
  );
  page.on('request', (r) => {
    if (r.url().includes('/card-function-calls')) sent.push(`REST ${r.url()}`);
  });
  return sent;
}

async function openCard(page: Page, opts: { q?: string; live?: boolean; as?: 'answerer' | 'bystander'; for?: string[] } = {}) {
  const channel = await newChannel();
  const { seq } = await request('send_message', { channel, ...card(opts.q), ...(opts.for ? { for: opts.for } : {}) }, tokens().asker);
  await installPreferences(page, { liveSearch: Boolean(opts.live) });
  const sent = sentLookups(page);
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${tokens()[opts.as ?? 'answerer']}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  await ready(page);
  return { channel, seq: seq as number, sent };
}
const ready = (page: Page) => expect(page.locator('.sf-agent-card').last()).toHaveAttribute('data-agent-card-state', 'ready');
const surface = (page: Page) => page.locator('void-a2ui-surface').last();
const field = (page: Page, label = 'Customer') => surface(page).getByLabel(label);
const btn = (page: Page, label: string) => surface(page).getByRole('button', { name: label, exact: true });
const cardSwitch = (page: Page) => page.getByRole('switch', { name: 'Live search', exact: true });
const settingSwitch = (page: Page) => page.getByRole('switch', { name: 'Live search while typing in cards', exact: true });
const problem = (page: Page) => page.getByTestId('agent-card-lookup-problem');
const replies = (page: Page) => page.locator('.sf-msg').filter({ has: page.getByTestId('card-action-mark') });
/** Marks the surface element, to see later that it is still the same one. */
const mark = (page: Page) => surface(page).evaluate((el) => void ((el as unknown as { mark: boolean }).mark = true));
const quiet = (page: Page) => page.waitForTimeout(QUIET_MS);

async function setSetting(page: Page, on: boolean): Promise<void> {
  await page.getByRole('button', { name: 'Settings', exact: true }).click();
  const s = settingSwitch(page);
  await expect(s).toBeChecked({ checked: !on });
  await s.click();
  await expect(s).toBeChecked({ checked: on });
  await page.keyboard.press('Escape');
  await expect(page.getByRole('dialog', { name: 'Settings', exact: true })).toBeHidden();
}

async function shots(page: Page, name: string): Promise<void> {
  if (!SHOTS) return;
  mkdirSync(SHOTS, { recursive: true });
  for (const theme of ['dark', 'light']) {
    await page.evaluate((t) => {
      document.documentElement.dataset.theme = t;
      document.documentElement.dataset.voidTheme = 'aurora';
    }, theme);
    await page.mouse.move(0, 0);
    await page.waitForTimeout(350);
    await page.screenshot({ path: `${SHOTS}/${test.info().project.name}-lookup-${name}-${theme}.png` });
  }
}

test('NoLookupOnMountOrRestoredInput', async ({ page }) => {
  const queries = await agent((q) => `Found ${q}`);
  const { channel, seq, sent } = await openCard(page, { q: 'restored', live: true });
  await expect(surface(page)).toHaveJSProperty('agentCalls', 'live');
  await expect(field(page)).toHaveValue('restored');
  await quiet(page);
  expect(sent).toEqual([]);

  // Scrolled away and back.
  for (let i = 0; i < 30; i++) await request('send_message', { channel, body: `filler ${i}` }, tokens().asker);
  await expect(page.getByText('filler 29')).toBeVisible();
  await surface(page).evaluate((el) => el.scrollIntoView());
  await page.getByText('filler 29').scrollIntoViewIfNeeded();
  await surface(page).evaluate((el) => el.scrollIntoView());
  await quiet(page);
  expect(sent).toEqual([]);

  // Another channel and back: the card is mounted again.
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=lounge`);
  await expect(page.locator('void-a2ui-surface')).toHaveCount(0);
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}&seq=${seq}`);
  await ready(page);
  await quiet(page);
  expect(sent).toEqual([]);

  // A new revision right after typing: it takes the text over, and what typing had queued is dropped.
  await field(page).fill('carried');
  await request('a2ui_card_update', { channel, seq, a2ui: update('Customer search v2') }, tokens().asker);
  await expect(page.getByText('Customer search v2')).toBeVisible();
  await expect(field(page)).toHaveValue('carried');
  const before = sent.length; // on a slow machine the update can come after the pause: then one was sent for the edit
  await quiet(page);
  expect(sent.length).toBe(before);
  expect(queries).toEqual(sent);
});

test('EnterLookupPreservesDraft', async ({ page }) => {
  const queries = await agent((q) => `Found ${q}`);
  const { sent } = await openCard(page);
  await expect(surface(page)).toHaveJSProperty('agentCalls', 'action');
  await mark(page);
  await field(page, 'Note').fill('my draft');
  await field(page).pressSequentially('Ada');
  await quiet(page);
  expect(sent).toEqual([]);

  await field(page).press('Enter');
  await expect(surface(page).getByText('Found Ada')).toBeVisible();
  expect(sent).toEqual(['Ada']);

  // The lookup button asks once too, also though a binding makes the same call.
  await field(page).fill('Grace');
  await quiet(page);
  expect(sent).toEqual(['Ada']);
  await btn(page, 'Look up').click();
  await expect(surface(page).getByText('Found Grace')).toBeVisible();
  await quiet(page);
  expect(sent).toEqual(['Ada', 'Grace']);
  expect(queries).toEqual(['Ada', 'Grace']);

  // Neither submitted, closed nor drawn again.
  await expect(surface(page)).toHaveJSProperty('mark', true);
  await expect(field(page)).toHaveValue('Grace');
  await expect(field(page, 'Note')).toHaveValue('my draft');
  await expect(replies(page)).toHaveCount(0);
  await expect(page.getByTestId('agent-card-notice')).toHaveCount(0);
  await expect(problem(page)).toHaveCount(0);
});

test('LiveOptInOnlyOnNewEdit', async ({ page }) => {
  await agent((q) => `Found ${q}`);
  const { sent } = await openCard(page);
  await field(page).fill('typed before');
  const readers = page.getByTestId('agent-card-readers');
  await expect(readers).toContainText('What you type is sent only when you press Enter or a button. It can then be read by');
  await shots(page, 'card-off');
  await cardSwitch(page).click();
  await expect(cardSwitch(page)).toBeChecked();
  await expect(readers).toContainText(`Live search is on: what you type in a search field is sent to @asker-${test.info().project.name} while you type. Other fields are sent only when you press a button. It can then be read by`);
  await expect(surface(page)).toHaveJSProperty('agentCalls', 'live');
  await quiet(page);
  expect(sent).toEqual([]);

  await field(page).fill('Ada');
  await expect(surface(page).getByText('Found Ada')).toBeVisible();
  expect(sent).toEqual(['Ada']);
  await shots(page, 'card-on');

  // Off again right after an edit: what it queued is not sent.
  await field(page).fill('never sent');
  await cardSwitch(page).evaluate((el) => (el as HTMLElement).click());
  await expect(surface(page)).toHaveJSProperty('agentCalls', 'action');
  await quiet(page);
  await field(page).fill('nor this');
  await quiet(page);
  expect(sent).toEqual(['Ada']);

  // The setting for all cards does the same, and takes the place of the card's own switch.
  await setSetting(page, true);
  await expect(page.getByTestId('agent-card-live')).toHaveCount(0);
  await expect(surface(page)).toHaveJSProperty('agentCalls', 'live');
  await quiet(page);
  expect(sent).toEqual(['Ada']);
  await field(page).fill('Grace');
  await expect(surface(page).getByText('Found Grace')).toBeVisible();
  expect(sent).toEqual(['Ada', 'Grace']);

  // It is kept over a reload, which sends nothing either.
  await page.reload();
  await ready(page);
  await expect(surface(page)).toHaveJSProperty('agentCalls', 'live');
  await quiet(page);
  expect(sent).toEqual(['Ada', 'Grace']);
  await setSetting(page, false);
  await expect(cardSwitch(page)).not.toBeChecked();
  await field(page).fill('typed after');
  await quiet(page);
  expect(sent).toEqual(['Ada', 'Grace']);
});

let harness: Promise<string> | undefined;
/** The A2UI library's catalog classes as a script. */
const a2uiHarness = () => (harness ??= build({
  configFile: false,
  logLevel: 'error',
  define: { 'process.env.NODE_ENV': '"production"' },
  build: { write: false, lib: { entry: join(dirname(fileURLToPath(import.meta.url)), 'a2ui-harness.ts'), formats: ['iife'], name: 'harness' } },
}).then((out) => (out as { output: { type: string; code?: string }[] }[])[0]!.output.find((o) => o.type === 'chunk')!.code!));

test('ActivationRequiredEvenWithOptIn', async ({ page }) => {
  await agent((q) => `Found ${q}`);
  await page.addInitScript({ content: await a2uiHarness() });
  const { sent } = await openCard(page, { live: true });
  // A card can't bring a catalog (the server takes the basic one only), so the function is declared here, on the
  // app's own surface.
  await surface(page).evaluate(async (node, own) => {
    const { Catalog } = (window as any).a2uiHarness;
    const el = node as any;
    const declared = Catalog.fromJson({
      catalogId: own,
      functions: {
        lookupCustomer: {
          type: 'object',
          properties: { '@call': { const: 'lookupCustomer' }, args: { type: 'object', additionalProperties: true } },
          required: ['@call'],
          returnType: 'string',
          requiresUserActivation: true,
        },
      },
    }, '1.0');
    el.catalogs = [...el.catalogs.filter((c: { id: string }) => c.id !== own), declared];
    el.payload = structuredClone(el.payload);
    await el.updateComplete;
  }, OWN);
  await ready(page);
  await expect(surface(page)).toHaveJSProperty('agentCalls', 'live');

  await field(page).pressSequentially('Ada');
  await quiet(page);
  expect(sent).toEqual([]);
  await expect(field(page)).toHaveValue('Ada');
  // It waits for the person: Enter sends it, so the silence is not a broken card.
  await field(page).press('Enter');
  await expect(surface(page).getByText('Found Ada')).toBeVisible();
  expect(sent).toEqual(['Ada']);
});

test('OfflineAndTimeoutKeepTheDraft', async ({ page }) => {
  test.setTimeout(90_000); // the server gives an agent 25 seconds
  const { sent } = await openCard(page);
  await mark(page);
  await field(page, 'Note').fill('my draft');
  await field(page).fill('Ada');
  await field(page).press('Enter');
  await expect(problem(page)).toHaveText(OFFLINE_TEXT);
  await expect(field(page)).toHaveValue('Ada');
  await expect(field(page)).toBeEditable();
  await shots(page, 'offline');

  // The agent is back but doesn't answer the first time.
  let calls = 0;
  await agent((q) => (++calls === 1 ? undefined : `Found ${q}`));
  await field(page).press('Enter');
  await expect(problem(page)).toHaveCount(0);
  await expect.poll(() => sent.length).toBe(2);
  // The card can be edited while the call waits.
  await field(page, 'Note').fill('my longer draft');
  await expect(problem(page)).toHaveText(TIMEOUT_TEXT, { timeout: 35_000 });
  await expect(field(page)).toHaveValue('Ada');
  await expect(field(page, 'Note')).toHaveValue('my longer draft');

  // Trying again works, on the same card.
  await field(page).press('Enter');
  await expect(surface(page).getByText('Found Ada')).toBeVisible();
  await expect(problem(page)).toHaveCount(0);
  await expect(surface(page)).toHaveJSProperty('mark', true);
  await expect(field(page, 'Note')).toHaveValue('my longer draft');
  await expect(replies(page)).toHaveCount(0);
});

test('someone the card is not for sends no lookup, and the card stays', async ({ page }) => {
  await agent((q) => `Found ${q}`);
  const { sent } = await openCard(page, { live: true, as: 'bystander', for: [`answerer-${test.info().project.name}`] });
  await expect(page.getByTestId('agent-card-for')).toBeVisible();
  await expect(surface(page)).toHaveJSProperty('agentCalls', 'off');
  await field(page).fill('Ada');
  await field(page).press('Enter');
  await btn(page, 'Look up').click();
  await quiet(page);
  expect(sent).toEqual([]);
  await expect(page.getByTestId('agent-card-notice')).toContainText("you can't act on it");
  await expect(page.getByTestId('agent-card-live')).toHaveCount(0);
  await ready(page);
  await expect(field(page)).toHaveValue('Ada');
});

test('a link on a card with lookups is still shown before it opens', async ({ page, context }) => {
  await openCard(page);
  await btn(page, 'Open site').click();
  await expect(page.getByTestId('agent-card-open-url')).toHaveText('https://example.com/orders');
  await page.waitForTimeout(300);
  expect(context.pages()).toHaveLength(1);
});

test('the live search setting is off at first and says what it does', async ({ page }) => {
  await openCard(page);
  await page.getByRole('button', { name: 'Settings', exact: true }).click();
  await expect(settingSwitch(page)).not.toBeChecked();
  await expect(page.getByText("Sends text you type in card search fields to the card's agent before you press Enter or Submit.")).toBeVisible();
  await shots(page, 'setting');
});
