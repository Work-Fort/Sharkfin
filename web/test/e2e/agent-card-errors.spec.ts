// A card that doesn't draw is told to the server, so the agent can repair it, but never anything that depends on what
// a person typed: only errors of the card exactly as the agent sent it, before this person entered or changed anything.
import { test, expect, type Page } from '@playwright/test';
import { getConfig } from './scope-host';
import { request } from './files';

const tokens = () => getConfig().askTokens[test.info().project.name]!;
const CATALOG = 'https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json';

const created: string[] = [];
async function newChannel(): Promise<string> {
  const name = `err-${Date.now().toString(36)}-${created.length}`;
  await request('channel_create', { name, public: true }, getConfig().adminToken);
  for (const t of Object.values(tokens())) await request('channel_join', { channel: name }, t);
  created.push(name);
  return name;
}
test.afterAll(async () => {
  for (const channel of created.splice(0)) await request('channel_archive', { channel }, getConfig().adminToken);
});

const fields = (extra: object[] = []) => ({
  body: 'A form (plain text)',
  a2ui: [
    {
      version: '1.0',
      createSurface: {
        surfaceId: 'main',
        catalogId: CATALOG,
        sendDataModel: true,
        dataModel: { name: '', agree: false, pick: ['a'] },
        components: [
          { id: 'root', component: 'Column', children: ['title', 'name', 'agree', 'pick', ...extra.map((c) => (c as { id: string }).id)] },
          { id: 'title', component: 'Text', text: 'Form v1' },
          { id: 'name', component: 'TextField', label: 'Name', value: { '@path': '/name' } },
          { id: 'agree', component: 'CheckBox', label: 'Agree', value: { '@path': '/agree' } },
          {
            id: 'pick', component: 'ChoicePicker', label: 'Pick', variant: 'mutuallyExclusive', displayStyle: 'chips',
            options: [{ label: 'Alpha', value: 'a' }, { label: 'Beta', value: 'b' }], value: { '@path': '/pick' },
          },
          ...extra,
        ],
      },
    },
  ],
});
// A check whose condition can't run: the card as the agent sent it is broken.
const broken = () =>
  fields([
    {
      id: 'bad', component: 'TextField', label: 'Code', value: { '@path': '/name' },
      '@checks': [{ condition: { '@call': 'regex', args: { value: { '@path': '/name' }, pattern: '(' } }, message: 'bad' }],
    },
  ]);

async function send(channel: string, card: object): Promise<number> {
  return (await request('send_message', { channel, ...card }, tokens().asker)).seq as number;
}
async function openAs(page: Page, channel: string, state = 'ready'): Promise<void> {
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${tokens().answerer}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  await expect(page.locator('void-compose-input')).toBeVisible();
  await expect(page.locator('.sf-agent-card').last()).toHaveAttribute('data-agent-card-state', state);
}
const surface = (page: Page) => page.locator('void-a2ui-surface').last();
/** What the sender reads: the reports of the latest revision. */
async function reported(channel: string, seq: number): Promise<string[]> {
  const r = await fetch(`http://${getConfig().daemonAddr}/api/v1/channels/${channel}/messages/${seq}/card-errors`, { headers: { Authorization: `Bearer ${tokens().asker}` } });
  expect(r.status).toBe(200);
  const body = (await r.json()) as { errors: { error: { code: string } }[] };
  return body.errors.map((e) => e.error.code);
}
/** The card fails to draw something: the renderer's own event, as it would arrive from a component. */
async function fail(page: Page, componentId: string): Promise<void> {
  await surface(page).evaluate((el, id) => {
    el.dispatchEvent(new CustomEvent('void-a2ui-error', { bubbles: true, composed: true, detail: { code: 'VALIDATION_FAILED', message: 'typed secret', surfaceId: 'main', componentId: id } }));
  }, componentId);
}
const quiet = (page: Page) => page.waitForTimeout(600);

test('a card broken as the agent sent it is reported, and the agent reads it', async ({ page }) => {
  const channel = await newChannel();
  const seq = await send(channel, broken());
  await openAs(page, channel, 'failed'); // a card that can't draw shows its plain text
  await expect.poll(() => reported(channel, seq)).toContain('EXPRESSION_ERROR');
  // Nobody was woken and nothing was posted.
  const history = await (await fetch(`http://${getConfig().daemonAddr}/api/v1/channels/${channel}/messages?limit=20`, { headers: { Authorization: `Bearer ${tokens().asker}` } })).json();
  expect(((history.messages ?? history) as unknown[]).length).toBe(1);
});

test("a failing expression's report names its component, once", async ({ page }) => {
  const channel = await newChannel();
  const seq = await send(channel, broken());
  await openAs(page, channel, 'failed');
  await expect.poll(() => reported(channel, seq)).not.toEqual([]);
  await quiet(page);
  const r = await fetch(`http://${getConfig().daemonAddr}/api/v1/channels/${channel}/messages/${seq}/card-errors`, { headers: { Authorization: `Bearer ${tokens().asker}` } });
  const raw = await r.text();
  const errors = (JSON.parse(raw) as { errors: { error: Record<string, unknown> }[] }).errors.map((e) => e.error);
  expect(errors, raw).toHaveLength(1);
  expect(errors[0]!.code).toBe('EXPRESSION_ERROR');
  expect(errors[0]!.message).toBe('the card failed to draw at component bad');
});

test('an error before any input is reported', async ({ page }) => {
  const channel = await newChannel();
  const seq = await send(channel, fields());
  await openAs(page, channel);
  await fail(page, 'title');
  await expect.poll(() => reported(channel, seq)).toEqual(['VALIDATION_FAILED']);
});

test('the same error after typing is not reported, also when the text is undone', async ({ page }) => {
  for (const undo of [false, true]) {
    const channel = await newChannel();
    const seq = await send(channel, fields());
    await openAs(page, channel);
    await surface(page).getByLabel('Name').fill('only this value breaks it');
    if (undo) await surface(page).getByLabel('Name').fill('');
    await fail(page, 'name');
    await quiet(page);
    expect(await reported(channel, seq)).toEqual([]);
  }
});

test('a tick box or a choice closes the reports too', async ({ page }) => {
  for (const act of [
    (p: Page) => surface(p).locator('void-checkbox').first().click(),
    (p: Page) => surface(p).getByText('Beta', { exact: true }).click(),
  ]) {
    const channel = await newChannel();
    const seq = await send(channel, fields());
    await openAs(page, channel);
    await act(page);
    await fail(page, 'agree');
    await quiet(page);
    expect(await reported(channel, seq)).toEqual([]);
  }
});

test('after an update that carries typed text over, the new revision reports nothing', async ({ page }) => {
  const channel = await newChannel();
  const seq = await send(channel, fields());
  await openAs(page, channel);
  await surface(page).getByLabel('Name').fill('typed');
  await request('a2ui_card_update', { channel, seq, a2ui: [{ version: '1.0', updateComponents: { surfaceId: 'main', components: [{ id: 'title', component: 'Text', text: 'Form v2' }] } }] }, tokens().asker);
  await expect(page.getByText('Form v2')).toBeVisible();
  await expect(surface(page).getByLabel('Name')).toHaveValue('typed');
  await fail(page, 'title');
  await quiet(page);
  expect(await reported(channel, seq)).toEqual([]);
});
