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
    const field = card(page).getByRole('textbox', { name: 'Or write your own answer' });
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

  // Under Scope the applied message link is gone from the page URL; only the open channel stays (#scope#924, #sharkfin#1686).
  expect(new URL(page.url()).search).toBe(`?channel=${second}`);
  // Scope remounts the chat with the same route.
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

  // A full page reload (Force Refresh, a rollout) finds no deep link to replay either.
  await page.reload();
  await expect(page.locator('void-compose-input')).toBeVisible();
  await page.waitForTimeout(1000);
  await expect(page.locator('.sf-msg--highlighted')).toHaveCount(0);
  await expect(page.getByText('the other channel')).toBeVisible();
  expect(new URL(page.url()).search).toBe(`?channel=${second}`);
});

// The caret stays where the writer put it (#sharkfin#1571): live messages here and elsewhere and a
// refresh (what a reconnect or tab focus runs) never move it to the end, and a host remount puts it back.
const composer = (page: Page) => page.locator('void-compose-input textarea');
const caret = (field: ReturnType<Page['locator']>) =>
  field.evaluate((el) => [(el as HTMLInputElement).selectionStart, (el as HTMLInputElement).selectionEnd]);

/** What a reconnect, tab focus or network return runs: the stores' refreshAll(). */
async function refreshAll(page: Page): Promise<void> {
  await page.waitForTimeout(600);
  await page.evaluate(() => window.dispatchEvent(new Event('online')));
  await page.waitForTimeout(500);
}

async function caretToOffset(field: ReturnType<Page['locator']>, offset: number): Promise<void> {
  await field.press('Home');
  for (let i = 0; i < offset; i++) await field.press('ArrowRight');
}

for (const [where, open] of Object.entries(hosts)) {
  test(`the composer keeps a mid-text caret across live messages and a refresh (${where})`, async ({ page }) => {
    const channel = await newChannel('caret');
    const elsewhere = await newChannel('caret-other');
    await seed(channel, 1, 3);
    await open(page, channel);

    const field = composer(page);
    await field.click();
    await field.pressSequentially('hello brave new world');
    await caretToOffset(field, 5);
    expect(await caret(field)).toEqual([5, 5]);

    await post(channel, 'a new message in this channel');
    await expect(page.getByText('a new message in this channel')).toBeVisible();
    await post(elsewhere, 'a new message in another channel');
    await refreshAll(page);

    await expect(field).toBeFocused();
    expect(await caret(field)).toEqual([5, 5]);
    await field.pressSequentially(',');
    await expect(field).toHaveValue('hello, brave new world');
    expect(await caret(field)).toEqual([6, 6]);
  });

  test(`a question card's Other field keeps a mid-text caret and the list stays put (${where})`, async ({ page }) => {
    const channel = await newChannel('caret-q');
    const elsewhere = await newChannel('caret-q-other');
    await seed(channel, 1, 6);
    await request(
      'ask',
      { channel, question: 'Anything else?', options: [{ label: 'No' }, { label: 'Maybe' }], other: true, for: [user('answerer')] },
      tokens().asker,
    );
    await seed(channel, 7, 30);
    await open(page, channel);
    await expect(card(page)).toHaveAttribute('data-question-state', 'open');

    await scroller(page).hover();
    await card(page).evaluate((el) => el.scrollIntoView({ block: 'center' }));
    await page.mouse.wheel(0, -1);
    await page.waitForTimeout(1200);
    const field = card(page).getByRole('textbox', { name: 'Or write your own answer' });
    await field.click();
    await field.pressSequentially('maybe next week');
    await caretToOffset(field, 5);
    expect(await caret(field)).toEqual([5, 5]);
    const before = await scrollTop(page);

    await post(channel, 'a new message in this channel');
    await post(elsewhere, 'a new message in another channel');
    await expect(page.locator('.sf-jump-latest')).toBeVisible();
    await refreshAll(page);

    await expect(field).toBeFocused();
    expect(await caret(field)).toEqual([5, 5]);
    await field.pressSequentially(',');
    await expect(field).toHaveValue('maybe, next week');
    expect(await caret(field)).toEqual([6, 6]);
    expect(Math.abs((await scrollTop(page)) - before)).toBeLessThanOrEqual(2);
  });
}

test('a remount of the chat by Scope keeps the channel, highlights nothing and puts the caret back', async ({ page }) => {
  const first = await newChannel('caret-a');
  const second = await newChannel('caret-b');
  await seed(first, 1, 5);
  await post(second, 'the other channel');
  await openScopeHost(page, { token: tokens().answerer, channel: first, seq: 3 });
  await expect(page.locator('.sf-msg--highlighted')).toHaveAttribute('data-message-seq', '3');
  await page.locator(`#sidebar void-list-item[data-channel="${second}"]`).click();
  await expect(page.getByText('the other channel')).toBeVisible();

  const field = composer(page);
  await field.click();
  await field.pressSequentially('hello brave new world');
  await caretToOffset(field, 5);
  expect(await caret(field)).toEqual([5, 5]);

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
  // Still the second channel: none of the first one's rows came back.
  await expect(page.locator('.sf-msg', { hasText: 'Line 1:' })).toHaveCount(0);
  const again = composer(page);
  await expect(again).toHaveValue('hello brave new world');
  await expect(again).toBeFocused();
  await expect.poll(() => caret(again)).toEqual([5, 5]);
  await again.pressSequentially(',');
  await expect(again).toHaveValue('hello, brave new world');
  expect(await caret(again)).toEqual([6, 6]);
  expect(await page.evaluate(() => (window as unknown as { __highlightSeen: boolean }).__highlightSeen)).toBe(false);
});

// While a message's emoji picker or Reply menu is open, new messages never move it (#sharkfin#2496).
const fromBottom = (page: Page) => scroller(page).evaluate((el) => el.scrollHeight - el.scrollTop - el.clientHeight);
const overlays = {
  'emoji picker': { trigger: 'Add reaction', content: 'void-emoji-picker', pick: (page: Page) => page.locator('void-emoji-picker').getByRole('button').first().click() },
  'reply menu': { trigger: 'Reply options', content: 'void-menu.sf-msg__reply-menu', pick: (page: Page) => page.getByRole('menuitem', { name: 'Put in message' }).click() },
};
type Overlay = (typeof overlays)[keyof typeof overlays];

/** Opens the picker or menu of a message and returns where the message and it are on screen. */
async function openOverlay(page: Page, overlay: Overlay, seq: number) {
  const row = page.locator(`.sf-msg[data-message-seq="${seq}"]`);
  await row.hover();
  await row.locator(`.sf-msg__actions void-button[aria-label="${overlay.trigger}"]`).click();
  const content = row.locator(`.sf-msg__actions ${overlay.content}`);
  await expect(content).toBeVisible();
  await page.waitForTimeout(400); // Its opening animation.
  return async () => {
    const [message, open] = [await row.boundingBox(), await content.boundingBox()];
    return { message: Math.round(message!.y), overlay: Math.round(open!.y) };
  };
}

async function openAtTail(page: Page): Promise<string> {
  const channel = await newChannel('held');
  await seed(channel, 1, 25);
  await openStandalone(page, channel);
  await expect(page.locator('.sf-msg[data-message-seq="25"]')).toBeVisible();
  await page.waitForTimeout(500);
  expect(await fromBottom(page)).toBeLessThanOrEqual(2);
  return channel;
}

for (const [name, overlay] of Object.entries(overlays)) {
  test(`new messages do not move a message whose ${name} is open`, async ({ page }) => {
    const channel = await openAtTail(page);
    const jump = page.locator('.sf-jump-latest');

    // Hovering alone changes nothing: the list follows the tail.
    await page.locator('.sf-msg[data-message-seq="22"]').hover();
    await post(channel, 'while only hovering');
    await expect(page.getByText('while only hovering')).toBeInViewport();
    await expect(jump).toHaveCount(0);

    const position = await openOverlay(page, overlay, 23);
    const before = await position();
    await post(channel, 'short');
    await expect(page.locator('.sf-msg[data-message-seq="27"]')).toBeAttached();
    await page.waitForTimeout(300);
    expect(await position()).toEqual(before);
    await seed(channel, 28, 3);
    await expect(page.locator('.sf-msg[data-message-seq="30"]')).toBeAttached();
    await page.waitForTimeout(300);
    expect(await position()).toEqual(before);
    await expect(jump).toContainText('4 new');
    if (process.env.HELD_SHOTS) {
      for (const colorScheme of ['dark', 'light'] as const) {
        await page.emulateMedia({ colorScheme });
        await page.evaluate((t) => document.documentElement.setAttribute('data-theme', t), colorScheme);
        await page.waitForTimeout(300);
        await page.screenshot({ path: `${process.env.HELD_SHOTS}/${name.replace(' ', '-')}-${test.info().project.name}-${colorScheme}.png` });
      }
    }

    // Closed again: back to the latest, and following it.
    await page.keyboard.press('Escape');
    await expect(jump).toHaveCount(0);
    await expect.poll(() => fromBottom(page)).toBeLessThanOrEqual(2);
    await post(channel, 'after closing');
    await expect(page.getByText('after closing')).toBeInViewport();
  });

  test(`picking from or clicking outside the ${name} goes back to the latest`, async ({ page }) => {
    const channel = await openAtTail(page);
    const jump = page.locator('.sf-jump-latest');
    await openOverlay(page, overlay, 23);
    await seed(channel, 26, 2);
    await expect(jump).toContainText('2 new');
    await overlay.pick(page);
    await expect(jump).toHaveCount(0);
    await expect.poll(() => fromBottom(page)).toBeLessThanOrEqual(2);

    await openOverlay(page, overlay, 25);
    await seed(channel, 28, 2);
    await expect(jump).toContainText('2 new');
    await page.locator('void-compose-input textarea').click();
    await expect(jump).toHaveCount(0);
    await expect.poll(() => fromBottom(page)).toBeLessThanOrEqual(2);
  });

  test(`closing the ${name} while scrolled up leaves the list where it is`, async ({ page }) => {
    const channel = await openAtTail(page);
    await scroller(page).hover();
    await page.mouse.wheel(0, -500);
    await page.waitForTimeout(1200);
    const seq = await scroller(page).evaluate((list) => {
      const { top, height } = list.getBoundingClientRect();
      const row = [...list.querySelectorAll<HTMLElement>('.sf-msg')].find((r) => r.getBoundingClientRect().top > top + height / 2);
      return Number(row!.dataset.messageSeq);
    });
    const position = await openOverlay(page, overlay, seq);
    const [before, top] = [await position(), await scrollTop(page)];
    await seed(channel, 26, 2);
    await expect(page.locator('.sf-jump-latest')).toContainText('2 new');
    expect(await position()).toEqual(before);
    await page.keyboard.press('Escape');
    await page.waitForTimeout(500);
    expect(Math.abs((await scrollTop(page)) - top)).toBeLessThanOrEqual(2);
    await expect(page.locator('.sf-jump-latest')).toContainText('2 new');
  });
}
