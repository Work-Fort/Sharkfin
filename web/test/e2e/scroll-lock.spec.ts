// The list stays where the reader left it while they answer a question card, and a remount of the
// chat by the host never replays an old deep link (#sharkfin#1549, #sharkfin#1557, #sharkfin#1564,
// #sharkfin#1565). Against a real daemon, standalone and in the Scope host.
import { test, expect, type Page } from '@playwright/test';
import { getConfig, openScopeHost } from './scope-host';
import { request } from './files';

const tokens = () => getConfig().askTokens[test.info().project.name]!;
const user = (role: 'answerer') => `${role}-${test.info().project.name}`;

const created: string[] = [];
async function newChannel(prefix: string): Promise<string> {
  const name = `${prefix}-${Date.now().toString(36)}-${created.length}`;
  await request('channel_create', { name, public: true }, getConfig().adminToken);
  for (const t of Object.values(tokens())) await request('channel_join', { channel: name }, t);
  created.push(name);
  return name;
}
test.afterAll(async () => {
  for (const channel of created.splice(0)) await request('channel_archive', { channel }, getConfig().adminToken);
});

async function post(channel: string, body: string): Promise<void> {
  await request('send_message', { channel, body }, tokens().asker);
}

async function seed(channel: string, from: number, count: number): Promise<void> {
  for (let i = from; i < from + count; i++) {
    await post(channel, `Line ${i}: ${'a fairly long message so that the list scrolls well past the viewport. '.repeat(2)}`);
  }
}

const scroller = (page: Page) => page.locator('.sf-messages');
const card = (page: Page) => page.locator('.sf-question').last();
const scrollTop = (page: Page) => scroller(page).evaluate((el) => el.scrollTop);

async function openStandalone(page: Page, channel: string): Promise<void> {
  const { daemonAddr } = getConfig();
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${tokens().answerer}` });
  await page.goto(`http://${daemonAddr}/ui/?channel=${channel}`);
  await expect(page.locator('void-compose-input')).toBeVisible();
}

const hosts: Record<string, (page: Page, channel: string) => Promise<unknown>> = {
  standalone: openStandalone,
  'in Scope': (page, channel) => openScopeHost(page, { token: tokens().answerer, channel }),
};

for (const [where, open] of Object.entries(hosts)) {
  test(`typing in a question card while scrolled up keeps the list in place (${where})`, async ({ page }) => {
    const channel = await newChannel('lock');
    const elsewhere = await newChannel('lock-other');
    await seed(channel, 1, 6);
    await request(
      'ask',
      { channel, question: 'Anything else?', options: [{ label: 'No' }, { label: 'Maybe' }], other: true, for: [user('answerer')] },
      tokens().asker,
    );
    await seed(channel, 7, 30);
    await open(page, channel);
    await expect(card(page)).toHaveAttribute('data-question-state', 'open');

    // Scrolled up, the card in the middle of the pane.
    await scroller(page).hover();
    await card(page).evaluate((el) => el.scrollIntoView({ block: 'center' }));
    await page.mouse.wheel(0, -1);
    await page.waitForTimeout(1200);
    const field = card(page).getByRole('textbox', { name: 'Other' });
    await field.click();
    await field.pressSequentially('maybe next week');
    await expect(field).toBeFocused();
    const before = await scrollTop(page);
    expect(await scroller(page).evaluate((el) => el.scrollHeight - el.scrollTop - el.clientHeight)).toBeGreaterThan(200);

    // New messages in this channel and in another one.
    await post(channel, 'a new message in this channel');
    await post(elsewhere, 'a new message in another channel');
    await expect(page.locator('.sf-jump-latest')).toBeVisible();

    // Right after typing, the rows below the card fold away for two frames (the browser clamps the
    // list towards its new bottom) and come back.
    await field.press('s');
    await page.evaluate(async () => {
      const list = document.querySelector('.sf-messages')!;
      const cardRow = document.querySelector('.sf-question')!.closest('.sf-msg')!;
      const rows = [...list.querySelectorAll<HTMLElement>('.sf-msg')];
      const below = rows.slice(rows.indexOf(cardRow as HTMLElement) + 1);
      for (const row of below) row.style.display = 'none';
      await new Promise(requestAnimationFrame);
      await new Promise(requestAnimationFrame);
      for (const row of below) row.style.display = '';
      await new Promise(requestAnimationFrame);
      await new Promise(requestAnimationFrame);
    });
    await page.waitForTimeout(300);

    expect(Math.abs((await scrollTop(page)) - before)).toBeLessThanOrEqual(2);
    await expect(field).toBeFocused();
    await expect(field).toHaveValue('maybe next weeks');
  });
}

test('a remount of the chat by Scope does not replay the deep link it was opened with', async ({ page }) => {
  const first = await newChannel('kick-a');
  const second = await newChannel('kick-b');
  await seed(first, 1, 5);
  await post(second, 'the other channel');
  await openScopeHost(page, { token: tokens().answerer, channel: first, seq: 3 });
  await expect(page.locator('.sf-msg--highlighted')).toHaveAttribute('data-message-seq', '3');

  // The reader moves on to another channel.
  await page.locator(`#sidebar void-list-item[data-channel="${second}"]`).click();
  await expect(page.getByText('the other channel')).toBeVisible();
  await expect(page.locator('.sf-msg--highlighted')).toHaveCount(0);

  // Scope remounts the chat with the same route, the page URL still holding the old deep link.
  expect(page.url()).toContain(`seq=3`);
  await page.evaluate(() => {
    const w = window as unknown as {
      __sharkfinRemote: { unmount(el: HTMLElement): void; mount(el: HTMLElement, p: object): void };
      __highlightSeen?: boolean;
    };
    w.__highlightSeen = false;
    new MutationObserver(() => {
      if (document.querySelector('.sf-msg--highlighted')) w.__highlightSeen = true;
    }).observe(document.body, { subtree: true, childList: true, attributes: true, attributeFilter: ['class'] });
    const chat = document.getElementById('chat')!;
    w.__sharkfinRemote.unmount(chat);
    w.__sharkfinRemote.mount(chat, { connected: true, route: '/chat' });
  });
  await expect(page.getByText('the other channel')).toBeVisible();
  await page.waitForTimeout(1000);
  await expect(page.getByText('the other channel')).toBeVisible();
  await expect(page.locator(`.sf-msg[data-message-seq="3"]`)).toHaveCount(0);
  expect(await page.evaluate(() => (window as unknown as { __highlightSeen: boolean }).__highlightSeen)).toBe(false);
});
