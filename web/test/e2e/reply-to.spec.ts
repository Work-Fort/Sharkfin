// Reply routing (sharkfin send/ask --reply-to), against a real daemon: the Reply menu's "Put in message" mentions
// the message's reply_to targets, "Reply to @sender only" mentions the sender, and answers to a question asked with
// reply_to mention those targets instead of the asker.
import { test, expect, type Page } from '@playwright/test';
import { mkdirSync } from 'fs';
import { getConfig } from './scope-host';
import { request } from './files';

const tokens = () => getConfig().askTokens[test.info().project.name]!;
const SHOTS = process.env.REPLY_TO_SHOTS_DIR;
const user = (role: 'answerer' | 'asker') => `${role}-${test.info().project.name}`;

const created: string[] = [];
async function newChannel(): Promise<string> {
  const name = `rto-${Date.now().toString(36)}-${created.length}`;
  await request('channel_create', { name, public: true }, getConfig().adminToken);
  for (const t of Object.values(tokens())) await request('channel_join', { channel: name }, t);
  created.push(name);
  return name;
}
test.afterAll(async () => {
  for (const channel of created.splice(0)) await request('channel_archive', { channel }, getConfig().adminToken);
});

async function open(page: Page, channel: string, token: string): Promise<void> {
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${token}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  await expect(page.locator('void-compose-input')).toBeVisible();
}

const box = (page: Page) => page.locator('void-compose-input textarea');
const message = (page: Page, text: string) => page.locator('.sf-msg').filter({ hasText: text });

async function openReplyMenu(page: Page, text: string): Promise<void> {
  const msg = message(page, text);
  await msg.hover();
  await msg.getByRole('toolbar', { name: 'Message actions' }).getByRole('button', { name: 'Reply options' }).click();
  await expect(page.getByRole('menuitem', { name: 'Put in message' })).toBeVisible();
}

test('Put in message mentions reply_to targets; Reply to @sender only mentions the sender', async ({ page }) => {
  const channel = await newChannel();
  const text = `who reviews this ${Date.now().toString(36)}?`;
  const sent = await request(
    'send_message',
    { channel, body: text, reply_to: [`@${user('answerer')}`, 'flow'] },
    tokens().asker,
  );
  await open(page, channel, tokens().answerer);

  await openReplyMenu(page, text);
  const items = page.getByRole('menuitem');
  await expect(items).toHaveText(['Put in message', `Reply to @${user('asker')} only`, 'Copy link to clipboard', 'References', 'Message info']);
  if (SHOTS) {
    mkdirSync(SHOTS, { recursive: true });
    for (const theme of ['dark', 'light']) {
      await page.evaluate((t) => {
        document.documentElement.dataset.theme = t;
        document.documentElement.dataset.voidTheme = 'aurora';
      }, theme);
      await page.waitForTimeout(250);
      await page.screenshot({ path: `${SHOTS}/${test.info().project.name}-reply-menu-${theme}.png` });
    }
  }
  await page.getByRole('menuitem', { name: 'Put in message' }).click();
  await expect(box(page)).toHaveValue(`@${user('answerer')} @flow #${channel}#${sent.seq} `);

  await box(page).fill('');
  await openReplyMenu(page, text);
  await page.getByRole('menuitem', { name: `Reply to @${user('asker')} only` }).click();
  await expect(box(page)).toHaveValue(`@${user('asker')} #${channel}#${sent.seq} `);
});

test('answers to a question asked with reply_to mention the reply_to targets', async ({ page }) => {
  const channel = await newChannel();
  const q = await request(
    'ask',
    {
      channel,
      question: 'Ship the reply routing?',
      options: [{ label: 'Yes' }, { label: 'Not yet' }],
      for: [user('answerer')],
      reply_to: ['flow', user('answerer')],
    },
    tokens().asker,
  );
  await open(page, channel, tokens().answerer);
  await page.locator('.sf-question').last().getByRole('button', { name: 'A: Yes' }).click();
  await page.locator('.sf-question').last().getByRole('button', { name: 'Send now' }).click();
  await expect(message(page, `@flow @${user('answerer')} Answer to #${channel}#${q.seq}: A - Yes`)).toBeVisible();
});

test('Reply on a handle holder\'s message inserts the handle; Reply to @sender only inserts the sender', async ({ page }) => {
  const channel = await newChannel();
  const browser = test.info().project.name;
  const holder = `reply-holder-${browser}`;
  const handle = `rtoh-${browser}`;
  const holderToken = getConfig().replyHolderTokens[browser]!;
  await request('channel_join', { channel }, holderToken);
  const api = (action: 'claim' | 'release') =>
    fetch(`http://${getConfig().daemonAddr}/api/v1/handles/${handle}/${action}`, {
      method: 'POST',
      headers: { Authorization: `Bearer ${holderToken}` },
    });
  const claim = await api('claim');
  expect(claim.ok, await claim.clone().text()).toBeTruthy();
  try {
    const text = `handle holder says ${Date.now().toString(36)}`;
    const sent = await request('send_message', { channel, body: text }, holderToken);
    await open(page, channel, tokens().answerer);

    await openReplyMenu(page, text);
    await expect(page.getByRole('menuitem')).toHaveText([
      'Put in message',
      `Reply to @${holder} only`,
      'Copy link to clipboard',
      'References',
      'Message info',
    ]);
    await page.getByRole('menuitem', { name: 'Put in message' }).click();
    await expect(box(page)).toHaveValue(`@${handle} #${channel}#${sent.seq} `);

    await box(page).fill('');
    await openReplyMenu(page, text);
    await page.getByRole('menuitem', { name: `Reply to @${holder} only` }).click();
    await expect(box(page)).toHaveValue(`@${holder} #${channel}#${sent.seq} `);
  } finally {
    await api('release');
  }
});
