// Cards agents send with `a2ui` (sharkfin send --a2ui), against a real daemon: one card per basic component, two
// messages sharing a surfaceId, the strict surface, and what the server refuses.
import { test, expect, type Page } from '@playwright/test';
import { mkdirSync } from 'fs';
import { getConfig } from './scope-host';
import { request } from './files';

const tokens = () => getConfig().askTokens[test.info().project.name]!;
const SHOTS = process.env.AGENT_CARD_SHOTS_DIR;
const CATALOG = 'https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json';

const created: string[] = [];
async function newChannel(): Promise<string> {
  const name = `card-${Date.now().toString(36)}-${created.length}`;
  await request('channel_create', { name, public: true }, getConfig().adminToken);
  for (const t of Object.values(tokens())) await request('channel_join', { channel: name }, t);
  created.push(name);
  return name;
}
test.afterAll(async () => {
  for (const channel of created.splice(0)) await request('channel_archive', { channel }, getConfig().adminToken);
});

const card = (components: object[], surfaceId = 'main') => [{ version: '1.0', createSurface: { surfaceId, catalogId: CATALOG, components } }];
const send = (channel: string, body: string, a2ui: object) => request('send_message', { channel, body, a2ui }, tokens().asker);

async function open(page: Page, channel: string): Promise<void> {
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${tokens().answerer}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  await expect(page.locator('void-compose-input')).toBeVisible();
}

// One card per displayable basic component (Button needs an action: refused until part 2).
const perComponent: Record<string, { components: object[]; shows: string }> = {
  Text: { components: [{ id: 'root', component: 'Text', text: 'Text component **bold**' }], shows: 'Text component' },
  Icon: { components: [{ id: 'root', component: 'Column', children: ['i', 't'] }, { id: 'i', component: 'Icon', name: 'home' }, { id: 't', component: 'Text', text: 'Icon card' }], shows: 'Icon card' },
  Row: { components: [{ id: 'root', component: 'Row', children: ['t'] }, { id: 't', component: 'Text', text: 'Row card' }], shows: 'Row card' },
  Column: { components: [{ id: 'root', component: 'Column', children: ['t'] }, { id: 't', component: 'Text', text: 'Column card' }], shows: 'Column card' },
  List: { components: [{ id: 'root', component: 'List', children: ['t'] }, { id: 't', component: 'Text', text: 'List card' }], shows: 'List card' },
  Card: { components: [{ id: 'root', component: 'Card', child: 't' }, { id: 't', component: 'Text', text: 'Card card' }], shows: 'Card card' },
  Tabs: { components: [{ id: 'root', component: 'Tabs', tabs: [{ title: 'One', child: 't' }] }, { id: 't', component: 'Text', text: 'Tabs card' }], shows: 'One' },
  Modal: { components: [{ id: 'root', component: 'Modal', trigger: 't', content: 'c' }, { id: 't', component: 'Text', text: 'Modal trigger' }, { id: 'c', component: 'Text', text: 'Modal body' }], shows: 'Modal trigger' },
  Divider: { components: [{ id: 'root', component: 'Column', children: ['t', 'd'] }, { id: 't', component: 'Text', text: 'Divider card' }, { id: 'd', component: 'Divider' }], shows: 'Divider card' },
  TextField: { components: [{ id: 'root', component: 'TextField', label: 'Your name', value: '' }], shows: 'Your name' },
  CheckBox: { components: [{ id: 'root', component: 'CheckBox', label: 'Tick me', value: false }], shows: 'Tick me' },
  ChoicePicker: { components: [{ id: 'root', component: 'ChoicePicker', label: 'Pick one', options: [{ label: 'Alpha', value: 'a' }], value: [] }], shows: 'Pick one' },
  Slider: { components: [{ id: 'root', component: 'Slider', label: 'Volume', min: 0, max: 10, value: 3 }], shows: 'Volume' },
  DateTimeInput: { components: [{ id: 'root', component: 'DateTimeInput', label: 'When', value: '2026-12-20' }], shows: 'When' },
};

for (const [name, c] of Object.entries(perComponent)) {
  test(`a ${name} card is drawn by the strict surface`, async ({ page }) => {
    const channel = await newChannel();
    await send(channel, `plain text of the ${name} card`, card(c.components));
    await open(page, channel);
    const msg = page.locator('.sf-msg').filter({ has: page.locator('void-a2ui-surface') }).last();
    await expect(msg.locator('.sf-agent-card')).toHaveAttribute('data-agent-card-state', 'ready');
    await expect(msg.locator('void-a2ui-surface')).toContainText(c.shows);
    await expect(msg.locator('void-a2ui-surface')).toHaveJSProperty('strict', true);
  });
}

test('two messages with the same surfaceId do not affect each other; screenshots', async ({ page }) => {
  const channel = await newChannel();
  await send(channel, 'first plain', card([{ id: 'root', component: 'Text', text: 'FIRST card' }]));
  await send(channel, 'second plain', card([{ id: 'root', component: 'Text', text: 'SECOND card' }]));
  await open(page, channel);
  const surfaces = page.locator('void-a2ui-surface');
  await expect(surfaces).toHaveCount(2);
  await expect(surfaces.nth(0)).toContainText('FIRST card');
  await expect(surfaces.nth(0)).not.toContainText('SECOND card');
  await expect(surfaces.nth(1)).toContainText('SECOND card');
  if (SHOTS) {
    mkdirSync(SHOTS, { recursive: true });
    for (const theme of ['dark', 'light']) {
      await page.evaluate((t) => {
        document.documentElement.dataset.theme = t;
        document.documentElement.dataset.voidTheme = 'aurora';
      }, theme);
      await page.waitForTimeout(250);
      await page.screenshot({ path: `${SHOTS}/${test.info().project.name}-cards-${theme}.png` });
    }
  }
});

test('a card the server refuses is not posted, and says why', async () => {
  const channel = await newChannel();
  const refusals: [string, string, object][] = [
    ['no plain text', '', card([{ id: 'root', component: 'Text', text: 'x' }])],
    ['v0.9', 'x', [{ version: 'v0.9', createSurface: { surfaceId: 'main', catalogId: CATALOG, components: [] } }]],
    ['action', 'x', card([{ id: 'root', component: 'Button', child: 't', action: { event: { name: 'go' } } }, { id: 't', component: 'Text', text: 'x' }])],
    ['remote image', 'x', card([{ id: 'root', component: 'Image', url: 'https://example.com/a.png' }])],
    ['unknown attachment', 'x', card([{ id: 'root', component: 'Image', url: 'attachment:nope.png' }])],
    ['password field', 'x', card([{ id: 'root', component: 'TextField', label: 'Pw', variant: 'obscured', value: '' }])],
    ['other catalog', 'x', [{ version: '1.0', createSurface: { surfaceId: 'main', catalogId: 'https://example.com/c.json', components: [{ id: 'root', component: 'Text', text: 'x' }] } }]],
    ['two messages', 'x', [...card([{ id: 'root', component: 'Text', text: 'x' }]), ...card([{ id: 'root', component: 'Text', text: 'y' }], 'other')]],
  ];
  for (const [name, body, a2ui] of refusals) {
    await expect(send(channel, body, a2ui), name).rejects.toThrow();
  }
});
