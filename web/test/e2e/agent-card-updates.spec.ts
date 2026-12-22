// Agents updating their cards: the update arrives live and after a reload, shows "updated" with the time, keeps what a
// person typed where it still applies, closes an open confirm step, is not clicked through within a second, and an old
// revision stays readable from the reply that refers to it.
import { test, expect, type Page } from '@playwright/test';
import { mkdirSync } from 'fs';
import { getConfig } from './scope-host';
import { request, png, imageLoaded } from './files';

const SHOTS = process.env.AGENT_CARD_SHOTS_DIR;
const tokens = () => getConfig().askTokens[test.info().project.name]!;
const CATALOG = 'https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json';

const created: string[] = [];
async function newChannel(): Promise<string> {
  const name = `upd-${Date.now().toString(36)}-${created.length}`;
  await request('channel_create', { name, public: true }, getConfig().adminToken);
  for (const t of Object.values(tokens())) await request('channel_join', { channel: name }, t);
  created.push(name);
  return name;
}
test.afterAll(async () => {
  for (const channel of created.splice(0)) await request('channel_archive', { channel }, getConfig().adminToken);
});

const button = (id: string, label: string, event: object) => [
  { id, component: 'Button', child: `${id}_t`, action: { event } },
  { id: `${id}_t`, component: 'Text', text: label },
];
const card = () => ({
  body: 'Release plan v1 (plain text)',
  a2ui: [
    {
      version: '1.0',
      createSurface: {
        surfaceId: 'main',
        catalogId: CATALOG,
        sendDataModel: true,
        dataModel: { name: '', note: 'agent first note' },
        components: [
          { id: 'root', component: 'Column', children: ['title', 'name', 'note', 'approve', 'send'] },
          { id: 'title', component: 'Text', text: 'Release v1' },
          { id: 'name', component: 'TextField', label: 'Name', value: { '@path': '/name' } },
          { id: 'note', component: 'TextField', label: 'Note', value: { '@path': '/note' } },
          ...button('approve', 'Approve', { name: 'approve', userMessage: 'Approve' }),
          ...button('send', 'Send', { name: 'say', userMessage: { '@path': '/note' } }),
        ],
      },
    },
  ],
});
const update = (title: string, note?: string) => [
  { version: '1.0', updateComponents: { surfaceId: 'main', components: [{ id: 'title', component: 'Text', text: title }] } },
  ...(note === undefined ? [] : [{ version: '1.0', updateDataModel: { surfaceId: 'main', path: '/note', value: note } }]),
];

async function send(channel: string): Promise<number> {
  const r = await request('send_message', { channel, ...card() }, tokens().asker);
  return r.seq as number;
}
const updateCard = (channel: string, seq: number, a2ui: unknown[]) => request('a2ui_card_update', { channel, seq, a2ui }, tokens().asker);

async function openAs(page: Page, channel: string): Promise<void> {
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${tokens().answerer}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  await expect(page.locator('void-compose-input')).toBeVisible();
  await expect(page.locator('.sf-agent-card').last()).toHaveAttribute('data-agent-card-state', 'ready');
}
const surface = (page: Page) => page.locator('void-a2ui-surface').last();
const field = (page: Page, label: string) => surface(page).getByLabel(label);
const btn = (page: Page, label: string) => surface(page).getByRole('button', { name: label, exact: true });
const replies = (page: Page) => page.locator('.sf-msg').filter({ has: page.getByTestId('card-action-mark') });

async function shots(page: Page, name: string): Promise<void> {
  if (!SHOTS) return;
  mkdirSync(SHOTS, { recursive: true });
  for (const [vp, size] of Object.entries({ desktop: { width: 1280, height: 800 }, phone: { width: 390, height: 780 } })) {
    await page.setViewportSize(size);
    for (const theme of ['dark', 'light']) {
      await page.evaluate((t) => {
        document.documentElement.dataset.theme = t;
        document.documentElement.dataset.voidTheme = 'aurora';
      }, theme);
      await page.evaluate(() => window.getSelection()?.removeAllRanges());
      await page.mouse.move(0, 0);
      await page.waitForTimeout(350);
      await page.screenshot({ path: `${SHOTS}/${test.info().project.name}-update-${name}-${vp}-${theme}.png` });
    }
  }
}

test('an update arrives live and after a reload with "updated" and the time; typed text survives where it applies', async ({ page }) => {
  const channel = await newChannel();
  const seq = await send(channel);
  await openAs(page, channel);
  await expect(page.getByTestId('agent-card-updated')).toHaveCount(0);
  await expect(page.getByText('Release v1')).toBeVisible();

  await field(page, 'Name').fill('Ada');
  await field(page, 'Note').fill('my own note');
  // The agent changes the title and the note's value; it leaves the name alone.
  await updateCard(channel, seq, update('Release v2', 'agent second note'));

  await expect(page.getByText('Release v2')).toBeVisible();
  await expect(page.getByText('Release v1')).toHaveCount(0);
  await expect(page.getByTestId('agent-card-updated')).toContainText('Updated');
  await expect(page.getByTestId('agent-card-updated').locator('time')).toHaveAttribute('datetime', /^\d{4}-\d\d-\d\dT/);
  // What was typed survives where the agent did not change that path; the agent's value wins where it did, and it says so.
  await expect(field(page, 'Name')).toHaveValue('Ada');
  await expect(field(page, 'Note')).toHaveValue('agent second note');
  await expect(page.getByTestId('agent-card-replaced')).toContainText('Note');
  // The message text did not change and nothing was posted.
  const history = await (await fetch(`http://${getConfig().daemonAddr}/api/v1/channels/${channel}/messages?limit=20`, { headers: { Authorization: `Bearer ${tokens().asker}` } })).json();
  const list = (history.messages ?? history) as { body: string }[];
  expect(list.map((m) => m.body)).toEqual(['Release plan v1 (plain text)']);
  await expect(replies(page)).toHaveCount(0);
  await shots(page, 'updated-and-replaced-field');

  await page.reload();
  await expect(page.locator('.sf-agent-card').last()).toHaveAttribute('data-agent-card-state', 'ready');
  await expect(page.getByText('Release v2')).toBeVisible();
  await expect(page.getByTestId('agent-card-updated')).toContainText('Updated');
});

test('an open confirm step closes when the card is updated, and says why', async ({ page }) => {
  const channel = await newChannel();
  const seq = await send(channel);
  await openAs(page, channel);
  await field(page, 'Note').fill('text from the old card');
  await btn(page, 'Send').click();
  await expect(page.getByTestId('agent-card-confirm-text')).toHaveText('text from the old card');

  await updateCard(channel, seq, update('Release v2'));
  await expect(page.getByTestId('agent-card-confirm')).toHaveCount(0);
  await expect(page.getByTestId('agent-card-notice')).toContainText('updated this card: nothing was posted');
  await expect(replies(page)).toHaveCount(0);
});

test('a click within a second of a live update is ignored; after it the click counts, on the new revision', async ({ page }) => {
  const channel = await newChannel();
  const seq = await send(channel);
  await openAs(page, channel);
  await updateCard(channel, seq, update('Release v2'));
  await expect(page.getByText('Release v2')).toBeVisible();
  await btn(page, 'Approve').click();
  await expect(page.getByTestId('agent-card-notice')).toContainText('just changed');
  await expect(replies(page)).toHaveCount(0);

  await page.waitForTimeout(1100);
  await btn(page, 'Approve').click();
  await expect(replies(page)).toHaveCount(1);
  await expect(replies(page).first().getByTestId('card-action-mark')).toContainText('revision 2');
});

test('an old revision opens from the reply that refers to it, read only', async ({ page }) => {
  const channel = await newChannel();
  const seq = await send(channel);
  await openAs(page, channel);
  await btn(page, 'Approve').click(); // on revision 1
  await expect(replies(page)).toHaveCount(1);
  await updateCard(channel, seq, update('Release v2'));
  await expect(page.getByText('Release v2')).toBeVisible();

  await replies(page).first().getByTestId('card-action-mark-revision').click();
  const rev = page.getByTestId('card-revision');
  await expect(rev).toBeVisible();
  await expect(rev.getByTestId('card-revision-title')).toContainText('Revision 1 of card');
  await expect(rev.locator('.sf-agent-card')).toHaveAttribute('data-agent-card-state', 'ready');
  await expect(rev.getByText('Release v1')).toBeVisible();
  // Nothing on it can be used: the surface is inert (fields take no text, buttons do nothing).
  await expect(rev.locator('void-a2ui-surface')).toHaveJSProperty('inert', true);
  await rev.getByRole('button', { name: 'Approve', exact: true }).click({ force: true });
  await page.waitForTimeout(300);
  await expect(replies(page)).toHaveCount(1);
  await expect(page.getByTestId('agent-card-notice')).toHaveText('Sent to the agent.'); // still the first click's
  await shots(page, 'old-revision');
  await rev.locator('[data-action="close-revision"]').click();
  await expect(rev).toHaveCount(0);
});

test('a closed card shows its plain text and refuses actions, live and after a reload', async ({ page }) => {
  const channel = await newChannel();
  const seq = await send(channel);
  await openAs(page, channel);
  await updateCard(channel, seq, [{ version: '1.0', deleteSurface: { surfaceId: 'main' } }]);
  await expect(page.getByTestId('agent-card-closed')).toContainText('closed');
  await expect(page.locator('void-a2ui-surface')).toHaveCount(0);
  await expect(page.getByText('Release plan v1 (plain text)')).toBeVisible();
  await shots(page, 'closed');
  await page.reload();
  await expect(page.getByTestId('agent-card-closed')).toContainText('closed');
  await expect(page.locator('void-a2ui-surface')).toHaveCount(0);
  await expect(replies(page)).toHaveCount(0);
});

test('the card mark on a phone is one wrapping line', async ({ page }) => {
  const channel = await newChannel();
  await send(channel);
  await openAs(page, channel);
  await btn(page, 'Approve').click();
  await expect(replies(page)).toHaveCount(1);
  await page.setViewportSize({ width: 390, height: 780 });
  const mark = replies(page).first().getByTestId('card-action-mark');
  await expect(mark).toBeVisible();
  // Not a row of narrow columns: it is an ordinary block of text.
  expect(await mark.evaluate((el) => getComputedStyle(el).display)).toBe('inline-block');
  await shots(page, 'card-mark');
});

// ---- Rework after the Lead's review ----

test('typed text survives a second update, and an update that changes that field shows the agent\'s note', async ({ page }) => {
  const channel = await newChannel();
  const seq = await send(channel);
  await openAs(page, channel);
  await field(page, 'Name').fill('Ada');
  await updateCard(channel, seq, update('Release v2'));
  await expect(page.getByText('Release v2')).toBeVisible();
  await expect(field(page, 'Name')).toHaveValue('Ada');
  await updateCard(channel, seq, update('Release v3'));
  await expect(page.getByText('Release v3')).toBeVisible();
  await expect(field(page, 'Name')).toHaveValue('Ada');
  await updateCard(channel, seq, update('Release v4'));
  await expect(page.getByText('Release v4')).toBeVisible();
  await expect(field(page, 'Name')).toHaveValue('Ada');
  // Typed, then an update that changes that very field: the agent's value wins and the card says so.
  await updateCard(channel, seq, [
    ...update('Release v5'),
    { version: '1.0', updateDataModel: { surfaceId: 'main', path: '/name', value: 'agent name' } },
  ]);
  await expect(page.getByText('Release v5')).toBeVisible();
  await expect(field(page, 'Name')).toHaveValue('agent name');
  await expect(page.getByTestId('agent-card-replaced')).toContainText('Name');
});

test('"Try again" sends the revision the person pressed on, not the latest one', async ({ page }) => {
  const channel = await newChannel();
  const seq = await send(channel);
  let dropped = false;
  await page.routeWebSocket(/\/ws(\?|$)/, (ws) => {
    const server = ws.connectToServer();
    ws.onMessage((m) => {
      try {
        const j = JSON.parse(String(m));
        if (!dropped && j.type === 'a2ui_card_action') {
          dropped = true; // lost on the way: the server never sees it
          return;
        }
      } catch { /* not JSON */ }
      server.send(m);
    });
    server.onMessage((m) => ws.send(m));
  });
  await openAs(page, channel);
  await btn(page, 'Approve').click(); // revision 1
  const retry = page.locator('[data-action="retry-action"]');
  await expect(retry).toBeVisible({ timeout: 20000 });
  await updateCard(channel, seq, update('Release v2'));
  await expect(page.getByText('Release v2')).toBeVisible();
  await page.waitForTimeout(1100);
  await retry.click();
  await expect(page.getByTestId('agent-card-notice')).toContainText('updated');
  await expect(replies(page)).toHaveCount(0);
});

test('an update does not take the focus from the field someone is typing in', async ({ page }) => {
  const channel = await newChannel();
  const seq = await send(channel);
  await openAs(page, channel);
  await field(page, 'Name').click();
  await page.keyboard.type('Ad');
  await updateCard(channel, seq, update('Release v2'));
  await expect(page.getByText('Release v2')).toBeVisible();
  await expect(field(page, 'Name')).toBeFocused();
  await page.keyboard.type('a');
  await expect(field(page, 'Name')).toHaveValue('Ada');
});

async function upload(channel: string, name: string, mimeType: string, buffer: Buffer, size: [number, number]): Promise<string> {
  const res = await fetch(
    `http://${getConfig().daemonAddr}/api/v1/channels/${channel}/attachments?filename=${encodeURIComponent(name)}&width=${size[0]}&height=${size[1]}`,
    { method: 'POST', headers: { Authorization: `Bearer ${tokens().asker}`, 'Content-Type': mimeType }, body: new Uint8Array(buffer) },
  );
  expect(res.ok, `upload ${name}: ${res.status}`).toBe(true);
  return ((await res.json()) as { attachment: { id: string } }).attachment.id;
}

test('an old revision of an image card shows its picture, and is inert', async ({ page }) => {
  const channel = await newChannel();
  const pic = await png(page, 'rev-pic.png', 64, 48);
  const id = await upload(channel, pic.name, pic.mimeType, pic.buffer, [64, 48]);
  const c = card();
  const surfaceMsg = c.a2ui[0]!.createSurface;
  surfaceMsg.components[0]!.children = ['title', 'pic', 'name', 'note', 'approve', 'send'];
  surfaceMsg.components.push({ id: 'pic', component: 'Image', url: 'attachment:rev-pic.png', description: 'A blue box' } as never);
  const r = await request('send_message', { channel, ...c, attachment_ids: [id] }, tokens().asker);
  const seq = r.seq as number;
  await openAs(page, channel);
  await btn(page, 'Approve').click();
  await expect(replies(page)).toHaveCount(1);
  await updateCard(channel, seq, update('Release v2'));
  await expect(page.getByText('Release v2')).toBeVisible();

  await replies(page).first().getByTestId('card-action-mark-revision').click();
  const rev = page.getByTestId('card-revision');
  await expect(rev.locator('.sf-agent-card')).toHaveAttribute('data-agent-card-state', 'ready');
  await imageLoaded(rev.locator('.sf-agent-card img').first());
  await expect(rev.locator('void-a2ui-surface')).toHaveJSProperty('inert', true);
  await shots(page, 'old-revision-image');
});

test('a link button is ignored within a second of a live update, like the other buttons', async ({ page }) => {
  const channel = await newChannel();
  const link = [
    {
      version: '1.0',
      createSurface: {
        surfaceId: 'main',
        catalogId: CATALOG,
        components: [
          { id: 'root', component: 'Column', children: ['title', 'go'] },
          { id: 'title', component: 'Text', text: 'Release v1' },
          { id: 'go', component: 'Button', child: 'go_t', action: { functionCall: { '@call': 'openUrl', args: { url: 'https://example.com/notes' } } } },
          { id: 'go_t', component: 'Text', text: 'Read more' },
        ],
      },
    },
  ];
  const r = await request('send_message', { channel, body: 'link card', a2ui: link }, tokens().asker);
  await openAs(page, channel);
  await updateCard(channel, r.seq as number, update('Release v2'));
  await expect(page.getByText('Release v2')).toBeVisible();
  await btn(page, 'Read more').click();
  await expect(page.getByTestId('agent-card-notice')).toContainText('just changed');
  await expect(page.getByTestId('agent-card-open-url')).toHaveCount(0);
  await page.waitForTimeout(1100);
  await btn(page, 'Read more').click();
  await expect(page.getByTestId('agent-card-open-url')).toHaveText('https://example.com/notes');
});

test('"Updated" carries the date when the update was on another day', async ({ page }) => {
  const channel = await newChannel();
  const seq = await send(channel);
  await updateCard(channel, seq, update('Release v2'));
  await page.clock.setFixedTime(new Date(Date.now() + 3 * 86400_000));
  await openAs(page, channel);
  const note = page.getByTestId('agent-card-updated');
  await expect(note).toContainText('Updated');
  // The time alone is not enough three days later: a month and a day come with it.
  await expect(note.locator('time')).toHaveText(/[A-Z][a-z]+ \d+/);
  await shots(page, 'updated-with-date');
});

const rootUpdate = (children: string[], extra: object[] = []) => [
  { version: '1.0', updateComponents: { surfaceId: 'main', components: [{ id: 'root', component: 'Column', children }, ...extra] } },
];
const EMAIL = { id: 'email', component: 'TextField', label: 'Email', value: { '@path': '/email' } };

test('a field added above the one being typed in does not take the typing', async ({ page }) => {
  const channel = await newChannel();
  const seq = await send(channel);
  await openAs(page, channel);
  await field(page, 'Name').click();
  await page.keyboard.type('Ad');
  await updateCard(channel, seq, rootUpdate(['title', 'email', 'name', 'note', 'approve', 'send'], [EMAIL]));
  await expect(field(page, 'Email')).toBeVisible();
  await expect(field(page, 'Name')).toBeFocused();
  await page.keyboard.type('a');
  await expect(field(page, 'Name')).toHaveValue('Ada');
  await expect(field(page, 'Email')).toHaveValue('');
});

test('when the field being typed in is removed, nothing is typed into another field', async ({ page }) => {
  const channel = await newChannel();
  const seq = await send(channel);
  await openAs(page, channel);
  await field(page, 'Name').click();
  await page.keyboard.type('Ad');
  await updateCard(channel, seq, rootUpdate(['title', 'note', 'approve', 'send']));
  await expect(surface(page).getByLabel('Name')).toHaveCount(0);
  await page.keyboard.type('zzz');
  await expect(field(page, 'Note')).toHaveValue('agent first note');
});

test('fields in another order: the typing stays in the same field', async ({ page }) => {
  const channel = await newChannel();
  const seq = await send(channel);
  await openAs(page, channel);
  await field(page, 'Note').click();
  await page.keyboard.press('End');
  await page.keyboard.type('!');
  await updateCard(channel, seq, rootUpdate(['title', 'note', 'name', 'approve', 'send']));
  await expect(field(page, 'Note')).toBeFocused();
  await page.keyboard.type('?');
  await expect(field(page, 'Note')).toHaveValue('agent first note!?');
  await expect(field(page, 'Name')).toHaveValue('');
});

test('the picture of an old revision is not shown as sent by the person who pressed', async ({ page }) => {
  const channel = await newChannel();
  const pic = await png(page, 'rev-pic2.png', 64, 48);
  const id = await upload(channel, pic.name, pic.mimeType, pic.buffer, [64, 48]);
  const c = card();
  const surfaceMsg = c.a2ui[0]!.createSurface;
  surfaceMsg.components[0]!.children = ['title', 'pic', 'name', 'note', 'approve', 'send'];
  surfaceMsg.components.push({ id: 'pic', component: 'Image', url: 'attachment:rev-pic2.png', description: 'A blue box' } as never);
  const r = await request('send_message', { channel, ...c, attachment_ids: [id] }, tokens().asker);
  await openAs(page, channel);
  await btn(page, 'Approve').click();
  await expect(replies(page)).toHaveCount(1);
  await updateCard(channel, r.seq as number, update('Release v2'));
  await expect(page.getByText('Release v2')).toBeVisible();
  await replies(page).first().getByTestId('card-action-mark-revision').click();
  const rev = page.getByTestId('card-revision');
  await imageLoaded(rev.locator('.sf-agent-card img').first());
  // The surface is inert (nobody can click it), so the open is sent as an event: what the viewer shows is what is checked.
  await rev.locator('.sf-agent-card img').first().dispatchEvent('click');
  await expect(page.locator('.sf-viewer-header__file')).toHaveText('rev-pic2.png');
  // Never the person who pressed: the card's own sender sent the picture.
  await expect(page.locator('.sf-viewer-header__author')).toHaveText(`asker-${test.info().project.name}`);
});

// ---- Voidable's public data method and component IDs ----

async function sendCard(channel: string, components: object[], dataModel: object, extra: object = {}): Promise<number> {
  const a2ui = [{ version: '1.0', createSurface: { surfaceId: 'main', catalogId: CATALOG, dataModel, components: [{ id: 'title', component: 'Text', text: 'Release v1' }, ...components], ...extra } }];
  return (await request('send_message', { channel, body: 'card', a2ui }, tokens().asker)).seq as number;
}
const NAME = { id: 'name', component: 'TextField', label: 'Name', value: { '@path': '/name' } };
const NOTE = { id: 'note', component: 'TextField', label: 'Note', value: { '@path': '/note' } };
const active = (page: Page) => page.evaluate(() => document.activeElement?.localName ?? '');

test('typed text survives on a card without sendDataModel, and is never sent to the agent', async ({ page }) => {
  const channel = await newChannel();
  const seq = await sendCard(
    channel,
    [{ id: 'root', component: 'Column', children: ['title', 'name', 'note', 'approve'] }, NAME, NOTE, ...button('approve', 'Approve', { name: 'approve', userMessage: 'Approve' })],
    { name: '', note: '' },
  );
  const frames: string[] = [];
  page.on('websocket', (ws) => ws.on('framesent', (f) => frames.push(String(f.payload))));
  await openAs(page, channel);
  await field(page, 'Name').fill('Ada-private');
  await updateCard(channel, seq, update('Release v2'));
  await expect(page.getByText('Release v2')).toBeVisible();
  await expect(field(page, 'Name')).toHaveValue('Ada-private');
  await page.waitForTimeout(1100);
  await btn(page, 'Approve').click();
  await expect(replies(page)).toHaveCount(1);
  expect(frames.some((f) => f.includes('a2ui_card_action'))).toBe(true);
  expect(frames.filter((f) => f.includes('Ada-private'))).toEqual([]);
});

const LIST = [
  { id: 'root', component: 'Column', children: ['title', 'people'] },
  { id: 'people', component: 'List', children: { componentId: 'person', path: '/items' } },
  { id: 'person', component: 'TextField', label: 'Person', value: { '@path': 'name' } },
];
const ITEMS = { items: [{ name: 'one' }, { name: 'two' }, { name: 'three' }] };

test('the focus stays in the same copy of a field in a list', async ({ page }) => {
  const channel = await newChannel();
  const seq = await sendCard(channel, LIST, ITEMS);
  await openAs(page, channel);
  await field(page, 'Person').nth(1).click();
  await page.keyboard.press('End');
  await page.keyboard.type('!');
  await updateCard(channel, seq, update('Release v2'));
  await expect(page.getByText('Release v2')).toBeVisible();
  await expect(field(page, 'Person').nth(1)).toBeFocused();
  await page.keyboard.type('?');
  await expect(field(page, 'Person').nth(1)).toHaveValue('two!?');
  await expect(field(page, 'Person').nth(0)).toHaveValue('one');
  await expect(field(page, 'Person').nth(2)).toHaveValue('three');
});

test('when the agent changes the list, the focus is not put into whichever copy has that place now', async ({ page }) => {
  const channel = await newChannel();
  const seq = await sendCard(channel, LIST, ITEMS);
  await openAs(page, channel);
  await field(page, 'Person').nth(1).click();
  await updateCard(channel, seq, [
    ...update('Release v2'),
    { version: '1.0', updateDataModel: { surfaceId: 'main', path: '/items', value: [{ name: 'new' }, ...ITEMS.items] } },
  ]);
  await expect(field(page, 'Person')).toHaveCount(4);
  await page.waitForTimeout(500);
  await page.keyboard.type('zzz');
  for (const [i, v] of ['new', 'one', 'two', 'three'].entries()) await expect(field(page, 'Person').nth(i)).toHaveValue(v);
});

test('the focus stays in the same field in a tab, and that tab stays open', async ({ page }) => {
  const channel = await newChannel();
  const seq = await sendCard(
    channel,
    [
      { id: 'root', component: 'Column', children: ['title', 'tabs'] },
      { id: 'tabs', component: 'Tabs', tabs: [{ title: 'First', child: 'name' }, { title: 'Second', child: 'note' }] },
      NAME,
      NOTE,
    ],
    { name: '', note: '' },
  );
  await openAs(page, channel);
  await surface(page).getByRole('tab', { name: 'Second' }).click();
  await field(page, 'Note').click();
  await page.keyboard.type('ab');
  await updateCard(channel, seq, update('Release v2'));
  await expect(page.getByText('Release v2')).toBeVisible();
  await expect(field(page, 'Note')).toBeFocused();
  await expect(surface(page).getByRole('tab', { name: 'Second' })).toHaveAttribute('aria-selected', 'true');
  await page.keyboard.type('c');
  await expect(field(page, 'Note')).toHaveValue('abc');
});

test('the focus stays in the same field in a modal, which stays open and still closes and opens', async ({ page }) => {
  const channel = await newChannel();
  const seq = await sendCard(
    channel,
    [
      { id: 'root', component: 'Column', children: ['title', 'modal'] },
      { id: 'modal', component: 'Modal', trigger: 'open', content: 'form' },
      ...button('open', 'Details', { name: 'details' }),
      { id: 'form', component: 'Column', children: ['name', 'note'] },
      NAME,
      NOTE,
    ],
    { name: '', note: '' },
  );
  await openAs(page, channel);
  await btn(page, 'Details').click();
  await field(page, 'Note').click();
  await page.keyboard.type('ab');
  await updateCard(channel, seq, update('Release v2'));
  await expect(page.getByText('Release v2')).toBeAttached();
  await expect(field(page, 'Note')).toBeFocused();
  await expect(surface(page).locator('void-dialog')).toHaveJSProperty('open', true);
  await page.keyboard.type('c');
  await expect(field(page, 'Note')).toHaveValue('abc');
  await expect(field(page, 'Name')).toHaveValue('');
  await page.keyboard.press('Escape');
  await expect(field(page, 'Note')).toBeHidden();
  await btn(page, 'Details').click();
  await expect(field(page, 'Note')).toBeVisible();
});

for (const [name, props] of Object.entries({
  'radio buttons': {},
  checkboxes: { variant: 'multipleSelection' },
  chips: { displayStyle: 'chips' },
})) {
  test(`the focus stays on the same option of a ChoicePicker (${name}), also when an option is added above`, async ({ page }) => {
    const channel = await newChannel();
    const picker = (options: string[]) => ({
      id: 'pick', component: 'ChoicePicker', label: 'Pick', value: { '@path': '/pick' }, options: options.map((v) => ({ label: `Option ${v}`, value: v })), ...props,
    });
    const seq = await sendCard(channel, [{ id: 'root', component: 'Column', children: ['title', 'pick'] }, picker(['a', 'b', 'c'])], { pick: [] });
    await openAs(page, channel);
    await surface(page).getByText('Option b').click();
    expect(await active(page)).toMatch(/^void-/);
    await updateCard(channel, seq, [
      { version: '1.0', updateComponents: { surfaceId: 'main', components: [{ id: 'title', component: 'Text', text: 'Release v2' }, picker(['new', 'a', 'b', 'c'])] } },
    ]);
    await expect(page.getByText('Release v2')).toBeVisible();
    await expect.poll(() => page.evaluate(() => document.activeElement?.textContent?.trim())).toBe('Option b');
  });
}
