// Going to a message (View in the Latest feed, a message link) only scrolls to it and highlights it: a reference an
// earlier Reply put in the composer is not put in again on arrival (#sharkfin#2499).
import { test, expect, type Page } from '@playwright/test';
import { getConfig } from './scope-host';
import { request } from './files';
import { installPreferences } from './host-bridges';

test.beforeEach(({ page }) => installPreferences(page));

type Room = { name: string; seq: number; body: string };
let home: Room;
let preview: Room;
let target: Room;

// Alice has joined home and target. She only previews the third one, which has no composer.
test.beforeEach(async () => {
  const { adminToken, aliceToken } = getConfig();
  const run = `${test.info().project.name}-${Date.now().toString(36)}`;
  const room = async (kind: string, link: string, join: boolean): Promise<Room> => {
    const name = `lkc-${kind}-${run}`;
    await request('channel_create', { name, public: true }, adminToken);
    if (join) await request('channel_join', { channel: name }, aliceToken);
    const body = `${kind} message ${run}`;
    const { seq } = await request('send_message', { channel: name, body: `${body} ${link}` }, adminToken);
    return { name, seq, body };
  };
  target = await room('target', '', true);
  preview = await room('preview', `#${target.name}#${target.seq}`, false);
  home = await room('home', `#${preview.name}#${preview.seq}`, true);
});
test.afterEach(async () => {
  for (const { name } of [home, preview, target]) {
    await request('channel_archive', { channel: name }, getConfig().adminToken);
  }
});

const box = (page: Page) => page.locator('void-compose-input textarea');
const message = (page: Page, room: Room) => page.locator('.sf-msg').filter({ hasText: room.body });

async function open(page: Page, room: Room): Promise<void> {
  const { daemonAddr, aliceToken } = getConfig();
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${aliceToken}` });
  await page.goto(`http://${daemonAddr}/ui/?channel=${room.name}`);
  await expect(box(page)).toBeVisible();
}

/** Replies to the room's message from the action bar and sends the reply, which empties the composer. */
async function reply(page: Page, room: Room): Promise<void> {
  const msg = message(page, room);
  await msg.hover();
  await msg.getByRole('button', { name: 'Reply options' }).click();
  await page.getByRole('menuitem', { name: 'Put in message' }).click();
  await expect(box(page)).toHaveValue(`@admin #${room.name}#${room.seq} `);
  await box(page).press('Enter');
  await expect(box(page)).toHaveValue('');
}

async function viewFromFeed(page: Page, room: Room): Promise<void> {
  await page.getByRole('link', { name: 'Latest feed' }).filter({ visible: true }).click();
  await expect(page.locator('.sf-feed__header')).toBeVisible();
  const msg = message(page, room);
  await msg.hover();
  await msg.getByRole('button', { name: 'View in channel' }).click();
}

async function followLink(page: Page, from: Room, to: Room): Promise<void> {
  await message(page, from).getByText(`#${to.name}#${to.seq}`).click();
  await expect(message(page, to)).toHaveClass(/sf-msg--highlighted/);
}

/** The composer holds `draft`, also once everything the arrival queued has run. */
async function expectDraft(page: Page, draft: string): Promise<void> {
  await expect(box(page)).toBeVisible();
  await page.evaluate(() => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done))));
  await expect(box(page)).toHaveValue(draft);
}

/**
 * The message is highlighted and the composer holds `draft`, also after a reload: a reference that went only into the
 * channel's saved draft shows up the next time the composer loads.
 */
async function expectArrived(page: Page, room: Room, draft: string): Promise<void> {
  await expect(message(page, room)).toHaveClass(/sf-msg--highlighted/);
  await expectDraft(page, draft);
  await page.reload();
  await expect(message(page, room)).toBeVisible();
  await expectDraft(page, draft);
}

test('View in the Latest feed leaves the composer empty', async ({ page }) => {
  await open(page, home);
  await reply(page, home);
  await viewFromFeed(page, target);
  await expectArrived(page, target, '');
});

test('View in the Latest feed keeps the draft of the channel', async ({ page }) => {
  await open(page, target);
  await reply(page, target);
  await box(page).fill('half a thought');
  await viewFromFeed(page, target);
  await expectArrived(page, target, 'half a thought');

  // Reply still puts a reference in, after what is there.
  const msg = message(page, target);
  await msg.hover();
  await msg.getByRole('button', { name: 'Reply options' }).click();
  await page.getByRole('menuitem', { name: 'Put in message' }).click();
  await expect(box(page)).toHaveValue(`half a thought @admin #${target.name}#${target.seq} `);
});

test('a message link to another channel leaves the composer empty', async ({ page }) => {
  await open(page, home);
  await reply(page, home);
  await followLink(page, home, preview);
  await expect(page.getByRole('button', { name: 'Join channel' })).toBeVisible();
  await followLink(page, preview, target);
  await expectArrived(page, target, '');
});
