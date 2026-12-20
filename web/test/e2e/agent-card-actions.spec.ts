// People acting on cards agents send: a button's event goes back to the agent as a reply under the person's name,
// what they typed stays private, and the text is shown first where the card's own text could mislead.
import { test, expect, type Browser, type Page } from '@playwright/test';
import { mkdirSync } from 'fs';
import { getConfig } from './scope-host';
import { request } from './files';

const SHOTS = process.env.AGENT_CARD_SHOTS_DIR;
const tokens = () => getConfig().askTokens[test.info().project.name]!;
const who = () => ({ answerer: `answerer-${test.info().project.name}`, bystander: `bystander-${test.info().project.name}`, asker: `asker-${test.info().project.name}` });
const CATALOG = 'https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json';

const created: string[] = [];
async function newChannel(): Promise<string> {
  const name = `act-${Date.now().toString(36)}-${created.length}`;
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
/** A form: a note (public once agreed to), a private field, and buttons whose text is the label, differs, or is bound. */
const form = (extra: { for?: string[]; note?: string } = {}) => ({
  body: 'Please review the cut',
  for: extra.for,
  a2ui: [
    {
      version: '1.0',
      createSurface: {
        surfaceId: 'main',
        catalogId: CATALOG,
        sendDataModel: true,
        dataModel: { note: extra.note ?? '', secret: '' },
        components: [
          { id: 'root', component: 'Column', children: ['note', 'secret', 'send', 'approve', 'no', 'md'] },
          { id: 'note', component: 'TextField', label: 'Note', value: { '@path': '/note' } },
          { id: 'secret', component: 'TextField', label: 'Private', value: { '@path': '/secret' } },
          ...button('send', 'Send', { name: 'say', userMessage: { '@path': '/note' }, context: { secret: { '@path': '/secret' } } }),
          ...button('approve', 'Approve', { name: 'approve', userMessage: 'Approve' }),
          ...button('no', 'No', { name: 'decline', userMessage: 'I approve' }),
          ...button('md', '[Yes](https://evil.example/x)', { name: 'link', userMessage: '[Yes](https://evil.example/x)' }),
        ],
      },
    },
  ],
});

async function openAs(page: Page, token: string, channel: string): Promise<void> {
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${token}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  await expect(page.locator('void-compose-input')).toBeVisible();
  await expect(page.locator('.sf-agent-card').last()).toHaveAttribute('data-agent-card-state', 'ready');
}
async function second(browser: Browser, token: string, channel: string): Promise<Page> {
  const ctx = await browser.newContext(test.info().project.use as never);
  const page = await ctx.newPage();
  await openAs(page, token, channel);
  return page;
}
const field = (page: Page, label: string) => page.locator('void-a2ui-surface').last().getByLabel(label);
const btn = (page: Page, label: string) => page.locator('void-a2ui-surface').last().getByRole('button', { name: label, exact: true });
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
      await page.screenshot({ path: `${SHOTS}/${test.info().project.name}-card-${name}-${vp}-${theme}.png` });
    }
  }
}

test('two people on one card: typed text stays private, the bound text is shown first, a double click sends once', async ({ page, browser }) => {
  const channel = await newChannel();
  await request('send_message', { channel, ...form() }, tokens().asker);
  await openAs(page, tokens().answerer, channel);
  const other = await second(browser, tokens().bystander, channel);

  // The notice of who can read the input is there before anything is typed.
  await expect(page.getByTestId('agent-card-readers').last()).toContainText(`@${who().asker}`);
  await shots(page, 'readers-notice');

  const SECRET = `private-${Date.now().toString(36)}`;
  await field(page, 'Note').fill('Looks good');
  await field(page, 'Private').fill(SECRET);
  // What one person types is not on the other's card, nor anywhere on their page.
  await expect(field(other, 'Private')).toHaveValue('');
  await expect(other.locator('body')).not.toContainText(SECRET);

  // Bound text: shown first, nothing posted yet.
  await btn(page, 'Send').click();
  await expect(page.getByTestId('agent-card-confirm-text')).toHaveText('Looks good');
  await expect(replies(page)).toHaveCount(0);
  await shots(page, 'confirm');
  // A double click on Post sends once.
  await page.locator('[data-action="confirm-post"]').dblclick();
  await expect(replies(page)).toHaveCount(1);
  await expect(replies(other)).toHaveCount(1);
  await expect(replies(other).first()).toContainText('Looks good');
  await expect(replies(other).first().getByTestId('card-action-mark')).toContainText('may have typed it');
  await expect(other.locator('body')).not.toContainText(SECRET);
  await shots(page, 'reply-from-card');

  // The agent reads the input; the other person on the card cannot.
  const md = await (await fetch(`http://${getConfig().daemonAddr}/api/v1/channels/${channel}/messages?limit=20`, { headers: { Authorization: `Bearer ${tokens().asker}` } })).json();
  expect(JSON.stringify(md)).not.toContain(SECRET);
  const mark = JSON.parse((md.messages ?? md).find((m: { metadata?: string }) => m.metadata?.includes('a2ui_card_action')).metadata).a2ui_card_action;
  const read = (token: string) => fetch(`http://${getConfig().daemonAddr}/api/v1/card-actions/${mark.action_id}`, { headers: { Authorization: `Bearer ${token}` } });
  const asked = await read(tokens().asker);
  expect(asked.status).toBe(200);
  expect(JSON.stringify(await asked.json())).toContain(SECRET);
  expect((await read(tokens().bystander)).status).toBe(404);
  await other.context().close();
});

test('fixed text that differs from its label is shown first; the label text is posted at once', async ({ page }) => {
  const channel = await newChannel();
  await request('send_message', { channel, ...form() }, tokens().asker);
  await openAs(page, tokens().answerer, channel);
  await btn(page, 'No').click();
  await expect(page.getByTestId('agent-card-confirm-text')).toHaveText('I approve');
  await page.locator('[data-action="cancel-post"]').click();
  await expect(page.getByTestId('agent-card-confirm')).toHaveCount(0);
  await expect(replies(page)).toHaveCount(0);

  await btn(page, 'Approve').click();
  await expect(replies(page)).toHaveCount(1);
  await expect(page.getByTestId('agent-card-confirm')).toHaveCount(0);
  await expect(replies(page).first()).toContainText('Approve');
});

test('a card limited with for: others see it, are told so and post nothing', async ({ page }) => {
  const channel = await newChannel();
  await request('send_message', { channel, ...form({ for: [who().answerer] }) }, tokens().asker);
  await openAs(page, tokens().bystander, channel);
  await expect(page.getByTestId('agent-card-for').last()).toContainText(`@${who().answerer}`);
  await btn(page, 'Approve').click();
  await expect(page.getByTestId('agent-card-notice')).toContainText("can't act");
  await expect(replies(page)).toHaveCount(0);
});

test('text from the data model that looks like a call is plain text, with no link prompt', async ({ page }) => {
  const channel = await newChannel();
  await request('send_message', {
    channel,
    body: 'plain',
    a2ui: [{ version: '1.0', createSurface: { surfaceId: 'main', catalogId: CATALOG, dataModel: { t: "Hi ${openUrl(url: 'https://example.com')}" }, components: [{ id: 'root', component: 'Text', text: { '@path': '/t' } }] } }],
  }, tokens().asker);
  await openAs(page, tokens().answerer, channel);
  await expect(page.locator('void-a2ui-surface').last()).toContainText('Hi');
  await expect(page.getByTestId('agent-card-open-url')).toHaveCount(0);
  await expect(page.locator('.sf-agent-card').last()).toHaveAttribute('data-agent-card-state', 'ready');
});

test('a label with Markdown is shown first, as the text that would be posted', async ({ page }) => {
  const channel = await newChannel();
  await request('send_message', { channel, ...form() }, tokens().asker);
  await openAs(page, tokens().answerer, channel);
  // The button shows only "Yes"; the text it would post holds a link, so nothing is posted without the person seeing it.
  await btn(page, 'Yes').click();
  await expect(page.getByTestId('agent-card-confirm-text')).toHaveText('[Yes](https://evil.example/x)');
  await expect(replies(page)).toHaveCount(0);
  await page.locator('[data-action="cancel-post"]').click();
  await expect(replies(page)).toHaveCount(0);
});

test('a note with several lines is shown with its line breaks and posted with them', async ({ page }) => {
  const channel = await newChannel();
  const note = 'First line of the note\n\nSecond paragraph that is a little longer so the confirm step has some height\n  third line';
  await request('send_message', { channel, ...form({ note }) }, tokens().asker);
  await openAs(page, tokens().answerer, channel);
  await btn(page, 'Send').click();
  const q = page.getByTestId('agent-card-confirm-text');
  await expect(q).toBeVisible();
  expect(await q.evaluate((el) => getComputedStyle(el).whiteSpace)).toBe('pre-wrap');
  expect((await q.textContent())?.includes('\n\n')).toBe(true);
  await shots(page, 'confirm-long');
  await page.locator('[data-action="confirm-post"]').click();
  await expect(replies(page)).toHaveCount(1);
  const hist = await (await fetch(`http://${getConfig().daemonAddr}/api/v1/channels/${channel}/messages?limit=20`, { headers: { Authorization: `Bearer ${tokens().asker}` } })).json();
  const body = (hist.messages ?? hist).find((m: { metadata?: string }) => m.metadata?.includes('a2ui_card_action')).body as string;
  expect(body).toContain(note.trim());
});

test('an empty note says so and offers no Post', async ({ page }) => {
  const channel = await newChannel();
  await request('send_message', { channel, ...form() }, tokens().asker);
  await openAs(page, tokens().answerer, channel);
  await btn(page, 'Send').click();
  await expect(page.getByTestId('agent-card-confirm-empty')).toContainText('empty');
  await expect(page.locator('[data-action="confirm-post"]')).toHaveCount(0);
  await expect(page.locator('[data-action="cancel-post"]')).toBeVisible();
  await shots(page, 'confirm-empty');
  await page.locator('[data-action="cancel-post"]').click();
  await expect(replies(page)).toHaveCount(0);
});

test('a lost answer keeps the click: Try again posts nothing new and says Already sent', async ({ page }) => {
  const channel = await newChannel();
  await request('send_message', { channel, ...form() }, tokens().asker);
  // The server counts the first click; its answer never reaches the page and the connection drops.
  let dropped = false;
  await page.routeWebSocket(/\/ws(\?|$)/, (ws) => {
    const server = ws.connectToServer();
    let actionRef: string | undefined;
    ws.onMessage((m) => {
      try {
        const j = JSON.parse(String(m));
        if (!dropped && j.type === 'a2ui_card_action') actionRef = j.ref;
      } catch { /* not JSON */ }
      server.send(m);
    });
    server.onMessage((m) => {
      try {
        const j = JSON.parse(String(m));
        if (actionRef && j.ref === actionRef) {
          dropped = true;
          actionRef = undefined;
          ws.close();
          return;
        }
      } catch { /* not JSON */ }
      ws.send(m);
    });
  });
  await openAs(page, tokens().answerer, channel);
  await btn(page, 'Approve').click();
  const retry = page.locator('[data-action="retry-action"]');
  await expect(retry).toBeVisible();
  await expect(page.getByTestId('agent-card-notice')).toContainText('No answer');
  await shots(page, 'try-again');
  await expect(async () => {
    if (await retry.count()) await retry.click();
    await expect(page.getByTestId('agent-card-notice')).toContainText('Already sent.', { timeout: 1500 });
  }).toPass({ timeout: 30000 });
  await expect(replies(page)).toHaveCount(1);
});

test('the reply names its card once, in a mark whose card reference opens the card', async ({ page }) => {
  const channel = await newChannel();
  await request('send_message', { channel, ...form() }, tokens().asker);
  await openAs(page, tokens().answerer, channel);
  await btn(page, 'Approve').click();
  await expect(replies(page)).toHaveCount(1);
  const reply = replies(page).first();
  await expect(reply.getByTestId('card-action-mark')).toContainText('written by the card');
  await expect(reply.getByTestId('card-action-mark-ref')).toHaveText(new RegExp(`#${channel}#\\d+`));
  await expect(reply.locator('.sf-msg__text')).not.toContainText('[card #');
  await expect(reply.locator('.sf-msg__text')).toContainText('Approve');
});

test('the mark of a reply with text from the data model does not say the card wrote it', async ({ page }) => {
  const channel = await newChannel();
  await request('send_message', { channel, ...form({ note: 'typed by the person' }) }, tokens().asker);
  await openAs(page, tokens().answerer, channel);
  await btn(page, 'Send').click();
  await page.locator('[data-action="confirm-post"]').click();
  await expect(replies(page)).toHaveCount(1);
  const mark = replies(page).first().getByTestId('card-action-mark');
  await expect(mark).toHaveAttribute('data-text', 'bound');
  await expect(mark).not.toContainText('not typed by');
  await expect(mark).toContainText('may have typed it');
});

test('the notice of who can read the input says only agreed text is in the channel', async ({ page }) => {
  const channel = await newChannel();
  await request('send_message', { channel, ...form() }, tokens().asker);
  await openAs(page, tokens().answerer, channel);
  await expect(page.getByTestId('agent-card-readers').last()).toContainText('Only text you agree to post appears in the channel.');
  await expect(page.getByTestId('agent-card-readers').last()).not.toContainText('not in the channel');
});
