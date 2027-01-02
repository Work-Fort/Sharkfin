// Accidental taps on question cards (#general#302): touches that were scrolling don't answer, and a one-tap
// answer can be undone for 5 seconds before it is sent.
import { test, expect, type Locator, type Page } from '@playwright/test';
import { mkdirSync } from 'fs';
import { getConfig } from './scope-host';
import { request } from './files';
import { installPreferences } from './host-bridges';

test.use({ viewport: { width: 390, height: 780 }, hasTouch: true });

const SHOTS = process.env.QUESTION_SHOTS_DIR;
const tokens = () => getConfig().askTokens[test.info().project.name]!;
const user = () => `answerer-${test.info().project.name}`;
const card = (page: Page) => page.locator('.sf-question').last();
const option = (page: Page, name: string) => card(page).getByRole('button', { name });
const waiting = (page: Page) => card(page).locator(':scope > .sf-question__waiting');

const created: string[] = [];
test.afterAll(async () => {
  for (const channel of created.splice(0)) await request('channel_archive', { channel }, getConfig().adminToken);
});

/** A channel with enough messages to scroll, and a question last. */
async function asked(d: Record<string, unknown> = {}): Promise<{ channel: string; id: number }> {
  const channel = `taps-${Date.now().toString(36)}-${created.length}`;
  await request('channel_create', { name: channel, public: true }, getConfig().adminToken);
  for (const t of Object.values(tokens())) await request('channel_join', { channel }, t);
  created.push(channel);
  for (let i = 0; i < 12; i++) await request('send_message', { channel, body: `Line ${i}\n\nmore\n\nand more` }, tokens().asker);
  const { id } = await request('ask', {
    channel, question: 'When should it go?', options: [{ label: 'Now' }, { label: 'Tonight' }], other: true, for: [user()], ...d,
  }, tokens().asker);
  return { channel, id };
}

/** Opens the channel; the returned list fills with the answers the page sends. */
async function open(page: Page, channel: string): Promise<string[]> {
  const sent: string[] = [];
  page.on('websocket', (ws) => ws.on('framesent', (f) => String(f.payload).includes('"a2ui_respond"') && sent.push(String(f.payload))));
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${tokens().answerer}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  await expect(card(page)).toHaveAttribute('data-question-state', 'open');
  await expect(card(page).locator('void-button').first()).toBeVisible();
  // The list has settled at its end.
  await page.waitForTimeout(600);
  return sent;
}

/** A touch on `target` that moves `dy` px and still ends in a click, as a short drag does on a phone. */
async function drag(target: Locator, dy: number): Promise<void> {
  await target.evaluate((el, dy) => {
    const r = el.getBoundingClientRect();
    const x = r.x + r.width / 2;
    const y = r.y + r.height / 2;
    const at = (top: number) => ({ bubbles: true, composed: true, cancelable: true, pointerId: 5, pointerType: 'touch', isPrimary: true, clientX: x, clientY: top });
    el.dispatchEvent(new PointerEvent('pointerdown', at(y)));
    el.dispatchEvent(new PointerEvent('pointermove', at(y + dy / 2)));
    el.dispatchEvent(new PointerEvent('pointermove', at(y + dy)));
    el.dispatchEvent(new PointerEvent('pointerup', at(y + dy)));
    el.dispatchEvent(new MouseEvent('click', { bubbles: true, composed: true, cancelable: true, detail: 1, clientX: x, clientY: y + dy }));
  }, dy);
}

/** Scrolls the message list, as a finger or as the app does, then taps the middle of `target` at once. */
async function scrollThenTap(page: Page, target: Locator, by: 'finger' | 'app'): Promise<void> {
  const box = await target.evaluate(async (el, by) => {
    const list = document.querySelector('.sf-messages')!;
    if (by === 'finger') {
      const touch = { bubbles: true, composed: true, pointerId: 6, pointerType: 'touch', isPrimary: true };
      el.dispatchEvent(new PointerEvent('pointerdown', touch));
      el.dispatchEvent(new PointerEvent('pointercancel', touch));
      el.dispatchEvent(new Event('touchend', { bubbles: true, composed: true }));
    }
    const before = list.scrollTop;
    list.scrollTop -= 30;
    await new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)));
    const r = el.getBoundingClientRect();
    return { x: r.x + r.width / 2, y: r.y + r.height / 2, moved: before - list.scrollTop };
  }, by);
  expect(box.moved, 'the list scrolled').toBeGreaterThan(0);
  await page.touchscreen.tap(box.x, box.y);
}

test('a drag that starts on an option does not answer; a still touch does', async ({ page }) => {
  const { channel } = await asked();
  const sent = await open(page, channel);
  await drag(option(page, 'A: Now'), 14);
  await page.waitForTimeout(300);
  expect(sent).toHaveLength(0);
  await expect(card(page)).toHaveAttribute('data-question-state', 'open');
  await drag(option(page, 'A: Now'), 4);
  await expect(card(page)).toHaveAttribute('data-question-state', 'waiting');
});

test('a tap right after a scroll does not answer; one after the list has stopped does', async ({ page }) => {
  const { channel } = await asked();
  const sent = await open(page, channel);
  await scrollThenTap(page, option(page, 'A: Now'), 'finger');
  await page.waitForTimeout(400);
  expect(sent).toHaveLength(0);
  await expect(card(page)).toHaveAttribute('data-question-state', 'open');
  await option(page, 'A: Now').tap();
  await expect(card(page)).toHaveAttribute('data-question-state', 'waiting');
});

test('a tap right after the app scrolled the list answers', async ({ page }) => {
  const { channel } = await asked();
  await open(page, channel);
  await scrollThenTap(page, option(page, 'A: Now'), 'app');
  await expect(card(page)).toHaveAttribute('data-question-state', 'waiting');
});

test('Undo after a tap sends nothing and gives the card back', async ({ page }) => {
  const { channel } = await asked();
  const sent = await open(page, channel);
  await option(page, 'A: Now').tap();
  await page.waitForTimeout(400);
  expect(sent, 'nothing is sent by the tap itself').toHaveLength(0);
  await expect(waiting(page)).toContainText('Answering: A: Now');
  await expect(card(page).locator('[data-question-live]')).toHaveText('Answering: A: Now. Undo within 5 seconds.');
  await expect(option(page, 'B: Tonight')).toBeDisabled();
  await waiting(page).getByRole('button', { name: 'Undo' }).tap();
  await expect(card(page)).toHaveAttribute('data-question-state', 'open');
  await expect(card(page).locator('[data-question-live]')).toHaveText('Answer undone. Nothing was sent.');
  await expect(option(page, 'B: Tonight')).toBeEnabled();
  await page.waitForTimeout(5300);
  expect(sent).toHaveLength(0);
  await expect(card(page)).toHaveAttribute('data-question-state', 'open');
});

test('while an answer waits the note and its Send are off, and Enter in the note sends nothing', async ({ page }) => {
  const { channel } = await asked();
  const sent = await open(page, channel);
  const note = card(page).getByRole('textbox', { name: 'Or write your own answer' });
  const send = card(page).getByRole('button', { name: 'Send', exact: true });
  await option(page, 'A: Now').tap();
  await expect(card(page)).toHaveAttribute('data-question-state', 'waiting');
  await expect(note).toBeDisabled();
  await expect(send).toBeDisabled();
  // Even an Enter that still reaches the field is refused.
  await note.dispatchEvent('keydown', { key: 'Enter', bubbles: true, composed: true, cancelable: true });
  await page.waitForTimeout(300);
  expect(sent).toHaveLength(0);
  await expect(card(page)).toHaveAttribute('data-question-state', 'waiting');
  await waiting(page).getByRole('button', { name: 'Undo' }).tap();
  await expect(note).toBeEnabled();
  await expect(send).toBeEnabled();
  expect(sent).toHaveLength(0);
});

test('a tap on an option with unsent text in Other sends nothing and keeps the text', async ({ page }) => {
  await installPreferences(page);
  const { channel } = await asked();
  const sent = await open(page, channel);
  const note = card(page).getByRole('textbox', { name: 'Or write your own answer' });
  await note.fill('maybe later\nor not');
  await page.waitForTimeout(400);
  await option(page, 'A: Now').tap();
  await expect(card(page).getByRole('alert')).toHaveText(
    'You typed text in Other. Press Send to submit your note, or clear the field before picking an option.',
  );
  await expect(card(page)).toHaveAttribute('data-question-state', 'open');
  await expect(waiting(page)).toHaveCount(0);
  await page.waitForTimeout(5300);
  expect(sent).toHaveLength(0);
  await expect(note).toHaveValue('maybe later\nor not');
  await page.reload();
  await expect(note).toHaveValue('maybe later\nor not');
  await note.fill('');
  await page.waitForTimeout(400);
  await option(page, 'A: Now').tap();
  await expect(card(page).getByRole('alert')).toHaveCount(0);
  await expect(card(page)).toHaveAttribute('data-question-state', 'waiting');
});

test('a tap is sent once, after 5 seconds', async ({ page }) => {
  const { channel } = await asked();
  const sent = await open(page, channel);
  await option(page, 'B: Tonight').tap();
  await expect(waiting(page)).toBeVisible();
  await page.waitForTimeout(4000);
  expect(sent).toHaveLength(0);
  await expect(card(page)).toHaveAttribute('data-question-state', 'answered', { timeout: 3000 });
  await expect(card(page).getByRole('status')).toContainText('B: Tonight');
  await page.waitForTimeout(500);
  expect(sent).toHaveLength(1);
});

test('keyboard: Enter chooses, focus goes to Undo, Send now sends once at once', async ({ page }) => {
  const { channel } = await asked();
  const sent = await open(page, channel);
  // A scroll just before never blocks a key.
  await option(page, 'A: Now').focus();
  await page.evaluate(() => (document.querySelector('.sf-messages')!.scrollTop -= 5));
  await page.keyboard.press('Enter');
  await expect(waiting(page).getByRole('button', { name: 'Undo' })).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(card(page)).toHaveAttribute('data-question-state', 'open');
  await expect(option(page, 'A: Now')).toBeFocused();
  expect(sent).toHaveLength(0);
  await page.keyboard.press('Enter');
  await expect(waiting(page).getByRole('button', { name: 'Undo' })).toBeFocused();
  await waiting(page).getByRole('button', { name: 'Send now' }).focus();
  await page.keyboard.press('Enter');
  await expect(card(page)).toHaveAttribute('data-question-state', 'answered', { timeout: 2000 });
  await expect(card(page)).toBeFocused();
  await page.waitForTimeout(5200);
  expect(sent).toHaveLength(1);
});

test('leaving the channel, or hiding the app, sends nothing', async ({ page }) => {
  const { channel } = await asked();
  const sent = await open(page, channel);
  await option(page, 'A: Now').tap();
  await expect(waiting(page)).toBeVisible();
  await page.evaluate(() => {
    Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => 'hidden' });
    document.dispatchEvent(new Event('visibilitychange'));
    delete (document as { visibilityState?: unknown }).visibilityState;
  });
  await expect(card(page)).toHaveAttribute('data-question-state', 'open');

  await page.setViewportSize({ width: 1280, height: 800 });
  await page.waitForTimeout(600);
  await option(page, 'A: Now').click();
  await expect(waiting(page)).toBeVisible();
  await page.locator('.sf-sidebar, void-sidebar').getByText('lounge', { exact: true }).first().click();
  await expect(page.locator('.sf-question')).toHaveCount(0);
  await page.waitForTimeout(5300);
  expect(sent).toHaveLength(0);
  await page.goBack();
  await expect(card(page)).toHaveAttribute('data-question-state', 'open');
});

test('an answer from elsewhere wins over one that waits', async ({ page }) => {
  const { channel, id } = await asked();
  const sent = await open(page, channel);
  await option(page, 'A: Now').tap();
  await expect(waiting(page)).toBeVisible();
  await request('a2ui_respond', { message_id: id, choices: ['B'] }, tokens().answerer);
  await expect(card(page)).toHaveAttribute('data-question-state', 'answered');
  await expect(waiting(page)).toHaveCount(0);
  await expect(card(page).getByRole('status')).toContainText('B: Tonight');
  await page.waitForTimeout(5300);
  expect(sent).toHaveLength(0);
});

test('several: the guard covers the boxes and Submit, and Submit sends without a wait', async ({ page }) => {
  const { channel } = await asked({ multi: true, other: false });
  const sent = await open(page, channel);
  const box = card(page).getByRole('checkbox', { name: 'A: Now' });
  await drag(card(page).locator('void-checkbox').first(), 14);
  await expect(box).not.toBeChecked();
  await box.tap();
  await expect(box).toBeChecked();
  await drag(option(page, 'Submit'), 14);
  await page.waitForTimeout(300);
  expect(sent).toHaveLength(0);
  await option(page, 'Submit').tap();
  await expect(card(page)).toHaveAttribute('data-question-state', 'answered', { timeout: 2000 });
  expect(sent).toHaveLength(1);
});

test('on a phone, the action bar stays off the next card while an answer waits', async ({ page }) => {
  const { channel } = await asked();
  await request('ask', { channel, question: 'Which release?', options: [{ label: 'One' }], other: true, for: [user()] }, tokens().asker);
  await open(page, channel);
  const message = page.locator('.sf-msg', { hasText: 'When should it go?' });
  const bar = message.locator('.sf-msg__actions');
  await message.getByRole('button', { name: 'A: Now' }).tap();
  await expect(message.locator('.sf-question')).toHaveAttribute('data-question-state', 'waiting');
  await expect(message.getByRole('button', { name: 'Undo' })).toBeFocused();
  // Longer than the bar's fade.
  await page.waitForTimeout(300);
  // opacity: a transparent bar still counts as visible to Playwright.
  const shown = () => bar.evaluate((el) => el.checkVisibility({ opacityProperty: true, visibilityProperty: true }));
  expect(await shown(), 'the bar shows while waiting').toBe(false);
  // Nor does a tap on the message itself open it.
  await message.locator('.sf-question__waiting').first().getByText('Answering:').tap();
  await page.waitForTimeout(300);
  expect(await shown(), 'the bar shows after a tap').toBe(false);
  await expect(message.locator('.sf-question')).toHaveAttribute('data-question-state', 'waiting');
});

test('screenshots: waiting beside an open and an answered card', async ({ page }) => {
  test.skip(!SHOTS, 'screenshots only when QUESTION_SHOTS_DIR is set');
  mkdirSync(SHOTS!, { recursive: true });
  const { channel, id } = await asked({ question: 'Which day?', other: false });
  await request('a2ui_respond', { message_id: id, choices: ['B'] }, tokens().answerer);
  for (const question of ['Restart the service?', 'Which release?']) {
    await request('ask', { channel, question, options: [{ label: 'Now' }, { label: 'Tonight' }], other: true, for: [user()] }, tokens().asker);
  }
  await open(page, channel);
  const middle = page.locator('.sf-question').nth(1);
  for (const [name, size] of [['desktop', { width: 1280, height: 1000 }], ['phone', { width: 390, height: 1200 }]] as const) {
    await page.setViewportSize(size);
    for (const theme of ['dark', 'light']) {
      await page.evaluate((t) => {
        document.documentElement.dataset.theme = t;
        document.documentElement.dataset.voidTheme = 'aurora';
      }, theme);
      await page.waitForTimeout(500);
      await middle.getByRole('button', { name: 'A: Now' }).click();
      await expect(middle).toHaveAttribute('data-question-state', 'waiting');
      await page.mouse.move(0, 0);
      await page.waitForTimeout(400);
      await page.screenshot({ path: `${SHOTS}/${test.info().project.name}-waiting-${name}-${theme}.png` });
      await middle.getByRole('button', { name: 'Undo' }).click();
    }
  }
});
