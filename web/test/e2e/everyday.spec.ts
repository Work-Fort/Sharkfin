// The things people do every day in Chat, with real key presses and clicks, on its own page and
// mounted in Scope: writing and sending, switching channels, finding a channel, drafts, replies,
// reactions, unread counts and mentions, notification settings, and links.
// Completing names in the message box has its own spec (mention-completion.spec.ts).
import { test, expect, type Page } from '@playwright/test';
import WebSocket from 'ws';
import { routeUntilClosed } from './route';
import { getConfig, openScopeHost } from './scope-host';
import { chimes, installChimeCounter } from './chime-counter';
import { installPreferences } from './host-bridges';

test.beforeEach(({ page }) => installPreferences(page));

const browser = () => test.info().project.name;
const tokens = () => getConfig().everydayTokens[browser()]!;
/** Who uses the page, and who writes to them. */
const reader = () => `reader-${browser()}`;
const writer = () => `writer-${browser()}`;

async function request(token: string, type: string, d: object): Promise<any> {
  const ws = new WebSocket(`ws://${getConfig().daemonAddr}/ws`, { headers: { Authorization: `Bearer ${token}` } });
  try {
    return await new Promise((resolve, reject) => {
      ws.once('error', reject);
      ws.once('open', () => ws.send(JSON.stringify({ type, d, ref: '1' })));
      ws.on('message', (raw) => {
        const msg = JSON.parse(String(raw));
        if (msg.ref !== '1') return;
        if (msg.ok) resolve(msg.d);
        else reject(new Error(`${type}: ${JSON.stringify(msg.d)}`));
      });
    });
  } finally {
    ws.close();
  }
}

/** The writer posts to a channel; returns the message's seq. */
async function post(channel: string, body: string): Promise<number> {
  const res = await fetch(`http://${getConfig().daemonAddr}/api/v1/channels/${channel}/messages`, {
    method: 'POST',
    headers: { Authorization: `Bearer ${tokens().writer}`, 'Content-Type': 'application/json' },
    body: JSON.stringify({ body }),
  });
  expect(res.ok).toBe(true);
  const sent = await res.json();
  return sent.seq;
}

const box = (page: Page) => page.locator('void-compose-input textarea');
// The page on its own also draws the sidebar in a drawer for narrow screens. Mentions repeats channels.
const row = (page: Page, channel: string) =>
  page.locator(`void-list-item[aria-label="#${channel}"]:not([data-section="mentions"] *)`).filter({ visible: true });
const messages = (page: Page) => page.locator('.sf-msg');
const message = (page: Page, text: string) => messages(page).filter({ hasText: text });

async function expectOpen(page: Page, channel: string) {
  await expect(box(page)).toHaveAttribute('placeholder', `Message #${channel}`);
  await expect(row(page, channel)).toHaveAttribute('aria-current', 'page');
}

async function expectBox(page: Page, text: string) {
  await expect(box(page)).toBeFocused();
  await expect(box(page)).toHaveValue(text);
}

/** Opens the message's toolbar with the mouse. */
async function hover(page: Page, text: string) {
  const msg = message(page, text);
  await msg.hover();
  return msg.getByRole('toolbar', { name: 'Message actions' });
}

const mounts: Record<string, (page: Page, channel: string) => Promise<unknown>> = {
  'on its own page': async (page, channel) => {
    await page.setExtraHTTPHeaders({ Authorization: `Bearer ${tokens().reader}` });
    await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  },
  'in Scope': (page, channel) => openScopeHost(page, { token: tokens().reader, channel }),
};

for (const [where, mount] of Object.entries(mounts)) {
  test.describe(`everyday chat ${where}`, () => {
    const stamp = `${Date.now().toString(36)}${where === 'in Scope' ? 's' : 'p'}`;
    /** Channels of this mount's own, so counts and drafts from the other mount stay out. */
    const A = `daily-a-${stamp}`;
    const B = `daily-b-${stamp}`;
    const C = `daily-c-${stamp}`;
    let errors: string[] = [];

    test.beforeAll(async () => {
      const { adminToken } = getConfig();
      for (const name of [A, B, C]) {
        await request(adminToken, 'channel_create', { name, public: true });
        await request(tokens().reader, 'channel_join', { channel: name });
        await request(tokens().writer, 'channel_join', { channel: name });
      }
    });

    // Other specs measure the sidebar.
    test.afterAll(async () => {
      const { adminToken } = getConfig();
      for (const name of [A, B, C]) await request(adminToken, 'channel_archive', { channel: name });
    });

    const open = async (page: Page, channel = A) => {
      errors = [];
      page.on('pageerror', (err) => errors.push(err.message));
      await mount(page, channel);
      await expectOpen(page, channel);
    };

    test.afterEach(() => {
      expect(errors).toEqual([]);
    });

    test('sends with Enter or the Send button, and Shift+Enter starts a new line', async ({ page }) => {
      await open(page);
      await box(page).click();
      await page.keyboard.type('first line');
      await page.keyboard.press('Shift+Enter');
      await page.keyboard.type('second line');
      await expectBox(page, 'first line\nsecond line');
      await page.keyboard.press('Enter');
      await expect(message(page, 'second line')).toContainText('first line');
      await expectBox(page, '');

      // An empty box sends nothing.
      const count = await messages(page).count();
      await page.keyboard.press('Enter');
      await page.keyboard.type('   ');
      await page.keyboard.press('Enter');
      await page.waitForTimeout(500);
      await expect(messages(page)).toHaveCount(count);

      await page.keyboard.press('ControlOrMeta+a');
      await page.keyboard.type('sent with the button');
      await page.getByRole('button', { name: 'Send message' }).click();
      await expect(message(page, 'sent with the button')).toHaveCount(1);
      await expect(messages(page)).toHaveCount(count + 1);
      await expect(box(page)).toHaveValue('');

      // What was sent is there after a reload.
      await page.reload();
      await expect(message(page, 'sent with the button')).toBeVisible();
      await expect(message(page, 'second line')).toContainText('first line');
    });

    test('switches channels with a click, Alt+arrows, Ctrl+K and the sidebar search', async ({ page }) => {
      await post(B, `in b ${stamp}`);
      await post(C, `in c ${stamp}`);
      await open(page);

      await row(page, B).click();
      await expectOpen(page, B);
      await expect(message(page, `in b ${stamp}`)).toBeVisible();

      await box(page).click();
      await page.keyboard.press('Alt+ArrowDown');
      // The next conversation may be one the reader has not joined, without a message box.
      const current = page.locator('void-list-item[aria-current="page"]').filter({ visible: true });
      await expect(current).toHaveCount(1);
      await expect(current).not.toHaveAttribute('aria-label', `#${B}`);
      await page.keyboard.press('Alt+ArrowUp');
      await expectOpen(page, B);

      await page.keyboard.press('ControlOrMeta+k');
      const switcher = page.getByRole('searchbox', { name: 'Jump to channel or DM' });
      await expect(switcher).toBeFocused();
      await page.keyboard.type(C);
      await page.keyboard.press('Enter');
      await expect(page.locator('void-dialog[open]')).toHaveCount(0);
      await expectOpen(page, C);
      await expect(message(page, `in c ${stamp}`)).toBeVisible();

      const search = page.getByRole('searchbox', { name: 'Filter channels' });
      await search.click();
      await page.keyboard.type(`daily-a-${stamp}`);
      await expect(row(page, B)).toBeHidden();
      await row(page, A).click();
      await expectOpen(page, A);
    });

    test('keeps a draft in each channel, through a reload, until it is sent', async ({ page }) => {
      await open(page);
      await box(page).click();
      await page.keyboard.type('half a thought');
      await row(page, B).click();
      await expectOpen(page, B);
      await expectBox(page, '');
      await page.keyboard.type('another one');

      await row(page, A).click();
      await expectOpen(page, A);
      await expectBox(page, 'half a thought');

      await page.reload();
      await expectOpen(page, A);
      await expect(box(page)).toHaveValue('half a thought');
      await row(page, B).click();
      await expectBox(page, 'another one');

      await row(page, A).click();
      await expectBox(page, 'half a thought');
      await page.keyboard.type(', finished');
      await page.keyboard.press('Enter');
      await expect(message(page, 'half a thought, finished')).toBeVisible();
      await row(page, B).click();
      await expectBox(page, 'another one');
      await row(page, A).click();
      await expectBox(page, '');
    });

    test('replies by putting a link to the message in the box', async ({ page }) => {
      const question = `which build ${stamp}?`;
      const seq = await post(A, question);
      await open(page);

      const actions = await hover(page, question);
      await actions.getByRole('button', { name: 'Reply options' }).click();
      await page.getByRole('menuitem', { name: 'Put in message' }).click();
      await expectBox(page, `@${writer()} #${A}#${seq} `);
      await page.keyboard.type('the green one');
      await page.keyboard.press('Enter');

      const reply = message(page, 'the green one');
      await expect(reply).toContainText(`@${writer()} #${A}#${seq}`);
      // The link in the reply leads back to the message.
      await reply.getByRole('button', { name: `#${A}#${seq}` }).click();
      const original = page.locator(`.sf-msg[data-message-seq="${seq}"]`);
      await expect(original).toHaveClass(/sf-msg--highlighted/);
      await expect(original).toBeInViewport();
    });

    test("reacts, sees someone else's reaction arrive, and takes its own back", async ({ page }) => {
      const text = `ship it ${stamp}`;
      const seq = await post(A, text);
      await open(page);

      const actions = await hover(page, text);
      await actions.getByRole('button', { name: 'Add reaction' }).click();
      await page.getByRole('group', { name: 'Quick reactions' }).getByRole('button', { name: 'Thumbs up' }).click();
      const pill = message(page, text).locator('void-reaction[value="👍"]');
      await expect(pill).toHaveAttribute('count', '1');
      await expect(pill).toHaveAttribute('pressed', '');

      await request(tokens().writer, 'reaction_add', { channel: A, seq, emoji: '👍' });
      await expect(pill).toHaveAttribute('count', '2');

      await pill.click();
      await expect(pill).toHaveAttribute('count', '1');
      await expect(pill).not.toHaveAttribute('pressed');

      await page.reload();
      await expect(pill).toHaveAttribute('count', '1');
      await expect(pill).not.toHaveAttribute('pressed');
    });

    test('counts unread messages and mentions, and clears them when the channel is opened', async ({ page }) => {
      await open(page);
      const badges = row(page, C).locator('void-badge');
      await expect(badges).toHaveCount(0);

      await post(C, `news one ${stamp}`);
      await post(C, `news two ${stamp}`);
      await expect(badges).toHaveText(['2']);
      await post(C, `@${reader()} have a look ${stamp}`);
      await expect(badges).toHaveText(['3', '@1']);
      if (where === 'on its own page') await expect(page).toHaveTitle(/^\(@1\) /);

      await row(page, C).click();
      await expectOpen(page, C);
      await expect(badges).toHaveCount(0);
      await expect(page.locator('.sf-unread-divider')).toBeVisible();
      await expect(message(page, 'have a look')).toHaveClass(/sf-msg--mentioned/);
      await expect(message(page, 'have a look').locator('.sf-mention[data-self]')).toHaveText(`@${reader()}`);
      if (where === 'on its own page') await expect(page).not.toHaveTitle(/^\(/);

      // A message in the open channel counts for nothing.
      await post(C, `while reading ${stamp}`);
      await expect(message(page, 'while reading')).toBeVisible();
      await expect(badges).toHaveCount(0);

      // The server remembers what was read.
      await row(page, A).click();
      await expectOpen(page, A);
      await page.reload();
      await expectOpen(page, A);
      await expect(row(page, B)).toBeVisible();
      await expect(badges).toHaveCount(0);
    });

    test('the notification setting decides which messages chime', async ({ page }) => {
      await installChimeCounter(page);
      await open(page, B);
      const setting = page.getByRole('button', { name: 'Channel notifications' });
      const choose = async (label: string) => {
        await setting.click();
        await page.getByRole('radio', { name: label }).click();
        await expect(setting).toHaveText(label);
        await page.keyboard.press('Escape');
      };
      const arrives = async (body: string) => {
        await post(B, body);
        await expect(message(page, body)).toBeVisible();
      };

      // Where a channel starts, for someone who chose no other default.
      await expect(setting).toHaveText('Mentions only');
      await choose('All messages');
      await arrives(`plain, all ${stamp}`);
      await expect.poll(() => chimes(page)).toBe(1);

      await choose('Mentions only');
      await page.waitForTimeout(1300); // Past the chime cooldown.
      await arrives(`plain, mentions only ${stamp}`);
      await page.waitForTimeout(300);
      expect(await chimes(page)).toBe(1);
      await arrives(`@${reader()} mention, mentions only ${stamp}`);
      await expect.poll(() => chimes(page)).toBe(2);

      await choose('Muted');
      await page.waitForTimeout(1300);
      await arrives(`@${reader()} mention, muted ${stamp}`);
      await page.waitForTimeout(300);
      expect(await chimes(page)).toBe(2);

      // The server keeps the setting.
      await page.reload();
      await expectOpen(page, B);
      await expect(setting).toHaveText('Muted');
      await choose('All messages');
      await arrives(`plain, all again ${stamp}`);
      await expect.poll(() => chimes(page)).toBe(1);
    });

    test('web links open in a new tab, and a copied message link pastes short', async ({ page, context }) => {
      const text = `notes at https://example.com/everyday-${stamp} today`;
      const seq = await post(A, text);
      await routeUntilClosed(context, 'https://example.com/**', (route) =>
        route.fulfill({ contentType: 'text/html', body: '<title>Example</title>' }),
      );
      await open(page);

      const popup = page.waitForEvent('popup');
      await message(page, text).getByRole('link', { name: `https://example.com/everyday-${stamp}` }).click();
      await expect(await popup).toHaveURL(`https://example.com/everyday-${stamp}`);
      await page.bringToFront();

      // WebKit has no clipboard permissions to grant.
      if (browser() !== 'chromium') return;
      await context.grantPermissions(['clipboard-read', 'clipboard-write']);
      const actions = await hover(page, text);
      await actions.getByRole('button', { name: 'Reply options' }).click();
      await page.getByRole('menuitem', { name: 'Copy link to clipboard' }).click();
      await expect(actions.getByRole('button', { name: 'Reply options' })).toHaveText('Copied');
      await box(page).click();
      await page.keyboard.type('see ');
      await page.keyboard.press('ControlOrMeta+v');
      await expectBox(page, `see #${A}#${seq} `);
    });
  });
}
