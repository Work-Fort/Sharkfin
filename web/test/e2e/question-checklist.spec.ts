// Checklist cards (sharkfin ask --checklist), against a real daemon: ticks wake the asker with a message, the state
// survives a reload, the last tick completes and locks the card, and a second session of the same person follows live.
import { test, expect, type Page } from '@playwright/test';
import { mkdirSync } from 'fs';
import { getConfig } from './scope-host';
import { request } from './files';
import { installPreferences, savedDrafts } from './host-bridges';

test.beforeEach(({ page }) => installPreferences(page));

const tokens = () => getConfig().askTokens[test.info().project.name]!;
const SHOTS = process.env.QUESTION_SHOTS_DIR;

const created: string[] = [];
async function newChannel(): Promise<string> {
  const name = `chk-${Date.now().toString(36)}-${created.length}`;
  await request('channel_create', { name, public: true }, getConfig().adminToken);
  for (const t of Object.values(tokens())) await request('channel_join', { channel: name }, t);
  created.push(name);
  return name;
}
test.afterAll(async () => {
  for (const channel of created.splice(0)) await request('channel_archive', { channel }, getConfig().adminToken);
});

const user = (role: 'answerer' | 'asker') => `${role}-${test.info().project.name}`;

async function askChecklist(channel: string): Promise<{ id: number; seq: number }> {
  return request(
    'ask',
    {
      channel,
      question: 'Release v0.50 steps',
      options: [{ label: 'Tag the release' }, { label: 'Build the image' }, { label: 'Deploy' }],
      checklist: true,
      for: [user('answerer')],
      other: true,
      other_label: 'Notes',
    },
    tokens().asker,
  );
}

async function open(page: Page, channel: string, token: string): Promise<void> {
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${token}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  await expect(page.locator('void-compose-input')).toBeVisible();
}

const card = (page: Page) => page.locator('.sf-question--checklist').last();
const item = (page: Page, label: string) => card(page).locator('void-checkbox', { hasText: label });
const checkedOf = (page: Page) =>
  card(page)
    .locator('void-checkbox')
    .evaluateAll((els) => els.map((el) => (el as HTMLElement & { checked: boolean }).checked));

/** Waits until no transition is running. */
async function settled(page: Page): Promise<void> {
  await page.evaluate(async () => {
    await new Promise(requestAnimationFrame);
    const finite = document.getAnimations().filter((a) => Number.isFinite(Number(a.effect?.getComputedTiming().endTime)));
    await Promise.all(finite.map((a) => a.finished.catch(() => undefined)));
  });
}

/** Dark and light screenshots of the message list (the card with the wake messages under it). */
async function shot(page: Page, name: string): Promise<void> {
  if (!SHOTS) return;
  mkdirSync(SHOTS, { recursive: true });
  await page.mouse.move(0, 0);
  for (const theme of ['dark', 'light']) {
    await page.evaluate((t) => {
      document.documentElement.dataset.theme = t;
      document.documentElement.dataset.voidTheme = 'aurora';
    }, theme);
    await settled(page);
    await page.screenshot({ path: `${SHOTS}/${test.info().project.name}-checklist-${name}-${theme}.png` });
  }
}

test('ticks wake the asker, survive a reload, and the last tick completes and locks the card', async ({ page }) => {
  const channel = await newChannel();
  await askChecklist(channel);
  const sent: string[] = [];
  page.on('websocket', (ws) =>
    ws.on('framesent', (f) => String(f.payload).includes('"a2ui_checklist_toggle"') && sent.push(String(f.payload))),
  );
  await open(page, channel, tokens().answerer);
  await expect(card(page)).toHaveAttribute('data-question-state', 'open');
  await expect(card(page).locator('void-checkbox')).toHaveCount(3);
  await expect(card(page).locator('[data-checklist-progress]')).toHaveText('0 / 3 completed');

  await item(page, 'A: Tag the release').click();
  await expect(page.locator('.sf-msg').filter({ hasText: `@${user('asker')} Checked off [1/3]` })).toBeVisible();
  await expect(card(page).locator('[data-checklist-progress]')).toHaveText('1 / 3 completed');
  expect(sent).toHaveLength(1);
  await shot(page, 'in-progress');

  await page.reload();
  await expect(card(page).locator('void-checkbox')).toHaveCount(3);
  await expect.poll(() => checkedOf(page)).toEqual([true, false, false]);
  await expect(card(page).locator('[data-checklist-progress]')).toHaveText('1 / 3 completed');

  // A note leaves the checklist open.
  const notes = card(page).getByRole('textbox', { name: 'Notes' });
  await notes.fill('image build is slow today');
  await notes.press('Enter');
  await expect(page.locator('.sf-msg').filter({ hasText: `@${user('asker')} Note on` })).toBeVisible();
  // The field is empty for the next one, though it still has focus.
  await expect(notes).toHaveValue('');
  await expect(card(page)).toHaveAttribute('data-question-state', 'open');

  await item(page, 'B: Build the image').click();
  await expect(card(page).locator('[data-checklist-progress]')).toHaveText('2 / 3 completed');
  await item(page, 'C: Deploy').click();
  await expect(page.locator('.sf-msg').filter({ hasText: `@${user('asker')} Completed checklist` })).toBeVisible();
  await expect(card(page)).toHaveAttribute('data-question-state', 'answered');
  await expect(card(page).getByRole('status')).toContainText(`Completed by @${user('answerer')}`);
  await expect.poll(() => checkedOf(page)).toEqual([true, true, true]);
  await expect
    .poll(() => card(page).locator('void-checkbox').evaluateAll((els) => els.every((el) => (el as HTMLElement & { disabled: boolean }).disabled)))
    .toBe(true);
  await expect(card(page).getByRole('textbox')).toHaveCount(0);
  await shot(page, 'completed');

  await page.reload();
  await expect(card(page)).toHaveAttribute('data-question-state', 'answered');
  await expect.poll(() => checkedOf(page)).toEqual([true, true, true]);
});

test('a second session of the same person follows ticks live, without a reload', async ({ browser }) => {
  const channel = await newChannel();
  await askChecklist(channel);
  const a = await browser.newContext();
  const b = await browser.newContext();
  try {
    const pageA = await a.newPage();
    const pageB = await b.newPage();
    await open(pageA, channel, tokens().answerer);
    await open(pageB, channel, tokens().answerer);
    await expect(card(pageB).locator('void-checkbox')).toHaveCount(3);
    await expect.poll(() => checkedOf(pageB)).toEqual([false, false, false]);

    await item(pageA, 'A: Tag the release').click();
    await expect.poll(() => checkedOf(pageB)).toEqual([true, false, false]);
    await expect(card(pageB).locator('[data-checklist-progress]')).toHaveText('1 / 3 completed');

    // And back: unticking in B shows in A.
    await item(pageB, 'A: Tag the release').click();
    await expect.poll(() => checkedOf(pageA)).toEqual([false, false, false]);
    await expect(pageA.locator('.sf-msg').filter({ hasText: `@${user('asker')} Unchecked [0/3]` })).toBeVisible();
  } finally {
    await a.close();
    await b.close();
  }
});

test('a sent note does not come back when the next item is ticked, and a failed send keeps it', async ({ page }) => {
  const channel = await newChannel();
  await askChecklist(channel);
  let refuse = true;
  await page.routeWebSocket(/\/ws/, (ws) => {
    const server = ws.connectToServer();
    ws.onMessage((raw) => {
      const msg = JSON.parse(String(raw));
      if (msg.type === 'a2ui_respond' && refuse) {
        refuse = false;
        ws.send(JSON.stringify({ type: 'a2ui_respond', ref: msg.ref, ok: false, d: { message: 'boom' } }));
        return;
      }
      server.send(raw);
    });
    server.onMessage((raw) => ws.send(raw));
  });
  await open(page, channel, tokens().answerer);
  const field = card(page).getByRole('textbox', { name: 'Notes' });
  const value = () =>
    field.evaluate((el) => ((el instanceof HTMLTextAreaElement ? el : el.shadowRoot!.querySelector('textarea')!) as HTMLTextAreaElement).value);
  await field.fill('image build is slow');
  await card(page).getByRole('button', { name: 'Send', exact: true }).click();
  await expect(card(page).getByRole('alert')).toContainText('boom');
  expect(await value()).toBe('image build is slow');
  // Sent for real this time: the field is empty, and stays empty when an item is ticked.
  await card(page).getByRole('button', { name: 'Send', exact: true }).click();
  await expect.poll(value).toBe('');
  await item(page, 'Tag the release').click();
  await expect.poll(async () => (await checkedOf(page))[0]).toBe(true);
  await settled(page);
  expect(await value()).toBe('');
  expect(JSON.stringify(await savedDrafts(page))).not.toContain('image build');
});
