// Coming back to a channel full of messages is quick (#scope#5003, #scope#5010): a message's action bar, tooltips and
// hover cards are mounted when the pointer or the keyboard reaches it, not for every message in the list.
import { test, expect, type Page } from '@playwright/test';
import { archiveChannel, channelWith, request } from './image-viewer';
import { getConfig, openScopeHost } from './scope-host';

const MESSAGES = 120;
/** Far above what it takes (well under a second), so that only going back to mounting everything fails on a slow CI machine. */
const REMOUNT_BUDGET_MS = 4000;

const tokens = () => getConfig().docTokens[test.info().project.name]!;
const rows = (page: Page) => page.locator('#chat .sf-msg');

const channels: string[] = [];
test.afterAll(async () => {
  for (const channel of channels) await archiveChannel(getConfig(), channel);
});

/** A channel of rich messages: Markdown, written timestamps, mentions, code, reactions and question cards. */
async function busyChannel(): Promise<string> {
  const config = getConfig();
  const { reader, poster } = tokens();
  const channel = await channelWith(config, 'busy', [reader, poster]);
  channels.push(channel);
  for (let i = 1; i <= MESSAGES; i++) {
    if (i % 20 === 0) {
      await request(config, poster, 'ask', { channel, question: `Question ${i}?`, options: [{ label: 'One' }, { label: 'Two' }] });
      continue;
    }
    const body = `**Message ${i}.** \`code\`, [a link](https://example.com), @doc-poster-${test.info().project.name}, 2026-01-20T09:00:00Z\n\n- one\n- two`;
    // Three in a row from each, so most messages continue the one before.
    const { id } = await request(config, i % 6 < 3 ? poster : reader, 'send_message', { channel, body });
    if (i % 2 === 0) for (const emoji of ['👍', '🎉']) await request(config, poster, 'reaction_add', { message_id: id, emoji });
  }
  return channel;
}

/** What the list has mounted. */
const mounted = (page: Page) =>
  page.locator('#chat .sf-messages').evaluate((list) => ({
    rows: list.querySelectorAll('.sf-msg').length,
    bars: list.querySelectorAll('.sf-msg__actions').length,
    overlays: list.querySelectorAll('void-popover, void-tooltip, void-hover-card').length,
    custom: [...list.querySelectorAll('*')].filter((el) => el.localName.includes('-')).length,
  }));

async function expectOnlyMessagesInUseMounted(page: Page): Promise<void> {
  const now = await mounted(page);
  expect(now.rows).toBeGreaterThanOrEqual(MESSAGES);
  // The first and last message have theirs for the keyboard, and one may be under the pointer.
  expect(now.bars, 'action bars').toBeLessThanOrEqual(5);
  expect(now.overlays, 'popovers, tooltips and hover cards').toBeLessThanOrEqual(40);
  // It was about 30 a message when each had them all.
  expect(now.custom / now.rows, 'custom elements per message').toBeLessThan(8);
}

/** Leaves Chat for another Scope app and comes back. Returns how long the messages took to be on screen. */
const remount = (page: Page) =>
  page.evaluate(async () => {
    type Remote = { mount(el: HTMLElement, props: object): void; unmount(el: HTMLElement): void };
    const remote = (window as unknown as { __sharkfinRemote: Remote }).__sharkfinRemote;
    const chat = document.getElementById('chat')!;
    remote.unmount(chat);
    if (chat.querySelector('.sf-msg')) throw new Error('still mounted');
    await new Promise((r) => setTimeout(r, 200));
    const start = performance.now();
    remote.mount(chat, { connected: true, route: '/chat' });
    while (!chat.querySelector('.sf-msg')) await new Promise(requestAnimationFrame);
    // The frame with them has been drawn.
    await new Promise((r) => requestAnimationFrame(() => setTimeout(r)));
    return performance.now() - start;
  });

const fromEnd = (page: Page) =>
  page.locator('#chat .sf-messages').evaluate((list) => Math.round(list.scrollHeight - list.scrollTop - list.clientHeight));

/** Hovering and focusing a message brings up all it had before. */
async function expectMessageWorks(page: Page, n: number): Promise<void> {
  const msg = rows(page).filter({ hasText: `Message ${n}.` });
  await msg.scrollIntoViewIfNeeded();
  await page.mouse.move(1, 1);
  await expect(msg.locator('.sf-msg__actions')).toHaveCount(0);
  const before = (await msg.boundingBox())!;
  const atEnd = (await fromEnd(page)) === 0;

  await msg.locator('.sf-msg__text li').first().hover();
  const bar = msg.getByRole('toolbar', { name: 'Message actions' });
  await expect(bar).toHaveCSS('opacity', '1');
  const after = (await msg.boundingBox())!;
  expect(after.height, 'the message keeps its height').toBeCloseTo(before.height, 1);
  expect(after.y, 'the message stays where it is').toBeCloseTo(before.y, 1);

  await bar.getByRole('button', { name: 'Copy message text' }).click();
  await expect(bar.getByRole('button', { name: 'Copy message text' })).toHaveText('Copied');
  await bar.getByRole('button', { name: 'Reply options' }).click();
  await expect(page.getByRole('menuitem', { name: 'Message info' })).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(page.getByRole('menuitem', { name: 'Message info' })).toBeHidden();
  await bar.getByRole('button', { name: 'Add reaction' }).click();
  await page.locator('void-emoji-picker').getByRole('button').first().click();
  await expect(msg.locator('void-reaction[pressed]')).toHaveCount(1);
  // The first reaction makes the message taller, and the list goes back to its end only once the picker has closed, which
  // can be later: what the mouse is put on before that moves away from under it.
  if (atEnd) await expect.poll(() => fromEnd(page)).toBe(0);

  for (const [what, text] of [['.sf-msg__time', /20\d\d/], ['.sf-msg__text time.sf-timestamp', /2026-01-20T09:00:00Z/], ['void-reaction >> nth=0', /doc-/]] as const) {
    const tip = page.locator('void-tooltip-content').filter({ visible: true });
    await page.mouse.move(1, 1);
    await expect(tip).toHaveCount(0);
    await msg.locator(what).first().hover();
    await expect(tip, what).toHaveText(text);
  }
  await page.mouse.move(1, 1);
}

test('ChannelRemountAndSwitchAreFast', async ({ page }) => {
  test.setTimeout(120_000);
  const { reader } = tokens();
  const channel = await busyChannel();
  const quiet = await channelWith(getConfig(), 'quiet', [reader]);
  channels.push(quiet);
  const errors = await openScopeHost(page, { token: reader, channel });
  const list = page.locator('#chat .sf-messages');
  await expect(rows(page).filter({ hasText: `Message ${MESSAGES - 1}.` })).toBeVisible();
  await expect
    .poll(async () => {
      await list.evaluate((el) => {
        el.scrollTop = 200;
        el.scrollTop = 0;
      });
      return rows(page).count();
    }, { timeout: 20_000 })
    .toBeGreaterThanOrEqual(MESSAGES);
  await expectOnlyMessagesInUseMounted(page);

  // Another Scope app and back.
  const times: number[] = [];
  for (let i = 0; i < 3; i++) times.push(await remount(page));
  test.info().annotations.push({ type: 'remount ms', description: times.map(Math.round).join(', ') });
  expect(Math.min(...times), `remounts took ${times.map(Math.round).join(', ')} ms`).toBeLessThan(REMOUNT_BUDGET_MS);
  await expectOnlyMessagesInUseMounted(page);
  // At the latest message, with the cards drawn.
  await expect(rows(page).last()).toBeInViewport();
  await expect(rows(page).last().getByRole('button', { name: 'A: One' })).toBeVisible();
  await expectMessageWorks(page, MESSAGES - 1);

  // The keyboard goes through a message's action bar both ways.
  const msg = (n: number) => rows(page).filter({ hasText: `Message ${n}.` });
  await msg(MESSAGES - 4).locator('.sf-msg__time').first().focus();
  await page.keyboard.press('Shift+Tab');
  const previousBar = msg(MESSAGES - 5).getByRole('toolbar', { name: 'Message actions' });
  await expect(previousBar.getByRole('button', { name: 'Reply options' })).toBeFocused();
  await expect(previousBar).toHaveCSS('opacity', '1');
  await page.keyboard.press('Tab');
  await expect(msg(MESSAGES - 4).locator('.sf-msg__time').first()).toBeFocused();
  await expect(page.locator('void-tooltip-content').filter({ visible: true })).toHaveCount(1);

  // Another channel and back.
  const open = (name: string) => page.locator(`#sidebar void-list-item[data-channel="${name}"]`).first().click();
  await open(quiet);
  await expect(rows(page)).toHaveCount(0);
  await open(channel);
  await expect(rows(page).last()).toBeInViewport();
  const back = await mounted(page);
  expect(back.bars, 'action bars after a channel switch').toBeLessThanOrEqual(5);
  // Not next to the one focused above, which is mounted ahead for the keyboard.
  await expectMessageWorks(page, MESSAGES - 8);
  expect(errors).toEqual([]);
});
