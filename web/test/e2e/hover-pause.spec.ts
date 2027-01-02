// While the mouse is on a message's action bar or on a decision card, what comes in never moves it: a click always goes
// to what the reader aimed at (#sharkfin#5107). Once the mouse leaves, the list follows the latest again.
import { test, expect, type Locator, type Page } from '@playwright/test';
import { request, saveNewestFirst } from './files';
import { getConfig } from './scope-host';

const me = () => getConfig().superAdminToken;
const asker = () => getConfig().aliceToken;

const created: string[] = [];
async function newChannel(prefix: string): Promise<string> {
  const name = `${prefix}-${Date.now().toString(36)}-${created.length}`;
  await request('channel_create', { name, public: true }, me());
  await request('channel_join', { channel: name }, asker());
  created.push(name);
  return name;
}
test.beforeEach(async () => {
  await closeAll();
  await saveNewestFirst(true, me());
});
test.afterAll(async () => {
  await closeAll();
  await saveNewestFirst(true, me());
  for (const channel of created.splice(0)) await request('channel_archive', { channel }, me());
});

const post = (channel: string, body: string) => request('send_message', { channel, body }, asker());
const ask = (channel: string, question: string) =>
  request('ask', { channel, question, options: [{ label: 'Approve' }, { label: 'Reject' }], for: ['overseer'] }, asker());

async function resolve(id: string | number): Promise<void> {
  const res = await fetch(`http://${getConfig().daemonAddr}/api/v1/messages/${id}/a2ui-resolve`, {
    method: 'POST',
    headers: { Authorization: `Bearer ${me()}`, 'Content-Type': 'application/json' },
    body: JSON.stringify({ resolved_by: 'overseer', summary: 'done' }),
  });
  expect(res.ok).toBe(true);
}

/** Closes what is open for the reader, so that the Decisions page has only the cards of the test. */
async function closeAll(): Promise<void> {
  const res = await fetch(`http://${getConfig().daemonAddr}/api/v1/me/decisions?limit=200&scope=for_me`, {
    headers: { Authorization: `Bearer ${me()}` },
  });
  const { decisions = [] } = (await res.json()) as { decisions?: { message: { id: string } }[] };
  for (const d of decisions) await resolve(d.message.id);
}

async function open(page: Page, channel: string): Promise<void> {
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${me()}` });
  await page.goto(`http://${getConfig().daemonAddr}/?channel=${channel}`);
  await expect(page.locator('void-compose-input')).toBeVisible();
}

const list = (page: Page) => page.locator('.sf-messages');
const cards = (page: Page) => page.locator('.sf-decisions__scroll:visible');
const row = (page: Page, text: string) => page.locator('.sf-msg', { hasText: text });
const decision = (page: Page, text: string) => page.locator('.sf-decisions__item', { hasText: text });
const fromBottom = (scroller: Locator) => scroller.evaluate((el) => Math.round(el.scrollHeight - el.scrollTop - el.clientHeight));
const top = (target: Locator) => target.evaluate((el) => el.getBoundingClientRect().top);

/** Puts the mouse on `target`, and returns a check that it is still there, under the mouse. */
async function aim(page: Page, target: Locator): Promise<() => Promise<void>> {
  const box = (await target.boundingBox())!;
  const [x, y] = [box.x + box.width / 2, box.y + box.height / 2];
  await page.mouse.move(x, y, { steps: 4 });
  const before = await top(target);
  return async () => {
    // Long enough for a card to draw and for every scroll that follows a new message.
    await page.waitForTimeout(300);
    expect(Math.abs((await top(target)) - before)).toBeLessThanOrEqual(1);
    expect(await target.evaluate((el, at) => el.contains(document.elementFromPoint(at.x, at.y)), { x, y })).toBe(true);
  };
}

/** Moves the mouse off the list. */
const leave = (page: Page) => page.mouse.move(2, 2, { steps: 3 });

async function openAtTail(page: Page, prefix: string, card?: string): Promise<string> {
  const channel = await newChannel(prefix);
  for (let n = 1; n <= 25; n++) await post(channel, `Line ${n}: ${'long enough to fill the list well past its end. '.repeat(3)}`);
  if (card) await ask(channel, card);
  await open(page, channel);
  await expect(page.locator('.sf-msg').last()).toContainText(card ?? 'Line 25');
  if (card) await expect(row(page, card).getByRole('button', { name: /Approve/ })).toBeVisible();
  await expect.poll(() => fromBottom(list(page))).toBeLessThanOrEqual(2);
  return channel;
}

test('HoverOnActionBarPausesChannelAutoScroll', async ({ page }) => {
  const channel = await openAtTail(page, 'hover-bar');
  const line = row(page, 'Line 24:');
  await line.hover();
  const still = await aim(page, line.locator('.sf-msg__actions void-button[aria-label="Copy message text"]'));
  for (let n = 1; n <= 6; n++) await post(channel, `Incoming ${n}`);
  await expect(row(page, 'Incoming 6')).toBeAttached();
  await still();
  expect(await fromBottom(list(page))).toBeGreaterThan(40);
  // Its button would come up over the action bars.
  await expect(page.locator('.sf-jump-latest')).toHaveCount(0);

  // Off the bar: back to the latest, and following it.
  await leave(page);
  await expect.poll(() => fromBottom(list(page))).toBeLessThanOrEqual(2);
  await expect(row(page, 'Incoming 6')).toBeInViewport();
  await post(channel, 'After leaving');
  await expect(row(page, 'After leaving')).toBeInViewport();
  await expect(page.locator('.sf-jump-latest')).toHaveCount(0);
});

test('HoverOnActionBarKeepsScrolledUpPlace', async ({ page }) => {
  const channel = await openAtTail(page, 'hover-up');
  await list(page).hover();
  await page.mouse.wheel(0, -600);
  await page.waitForTimeout(1200);
  const seq = await list(page).evaluate((el) => {
    const { top, height } = el.getBoundingClientRect();
    const rows = [...el.querySelectorAll<HTMLElement>('.sf-msg')];
    return rows.find((r) => r.getBoundingClientRect().top > top + height / 2)!.dataset.messageSeq;
  });
  const line = page.locator(`.sf-msg[data-message-seq="${seq}"]`);
  await line.hover();
  const still = await aim(page, line.locator('.sf-msg__actions void-button').first());
  const before = await top(line);
  await post(channel, 'While scrolled up');
  await expect(page.locator('.sf-jump-latest')).toContainText('1 new');
  await still();
  await leave(page);
  await page.waitForTimeout(500);
  expect(Math.abs((await top(line)) - before)).toBeLessThanOrEqual(1);

  // Scrolling up with the mouse on a bar at the end: stays there after it leaves.
  await page.locator('.sf-jump-latest void-button').click();
  await expect.poll(() => fromBottom(list(page))).toBeLessThanOrEqual(2);
  const last = row(page, 'Line 25:');
  await last.hover();
  await aim(page, last.locator('.sf-msg__actions void-button').first());
  await page.mouse.wheel(0, -500);
  await page.waitForTimeout(1200);
  const at = await list(page).evaluate((el) => el.scrollTop);
  await leave(page);
  await page.waitForTimeout(500);
  expect(Math.abs((await list(page).evaluate((el) => el.scrollTop)) - at)).toBeLessThanOrEqual(1);
  expect(await fromBottom(list(page))).toBeGreaterThan(200);
});

test('HoverOnDecisionCardButtonPausesAutoScroll (channel)', async ({ page }) => {
  const channel = await openAtTail(page, 'hover-card', 'Ship it?');
  const approve = row(page, 'Ship it?').getByRole('button', { name: /Approve/ });
  const still = await aim(page, approve);
  for (let n = 1; n <= 3; n++) {
    await post(channel, `Incoming ${n}`);
    await ask(channel, `Another ${n}?`);
  }
  await expect(row(page, 'Another 3?').getByRole('button', { name: /Approve/ })).toBeAttached();
  await still();

  await leave(page);
  await expect.poll(() => fromBottom(list(page))).toBeLessThanOrEqual(2);
  await expect(row(page, 'Another 3?')).toBeInViewport();

  // A click where the mouse rests goes to the card it was aimed at.
  const again = await aim(page, row(page, 'Another 3?').getByRole('button', { name: /Approve/ }));
  await ask(channel, 'Too late?');
  await expect(row(page, 'Too late?').getByRole('button', { name: /Approve/ })).toBeAttached();
  await again();
  await page.mouse.down();
  await page.mouse.up();
  await expect(row(page, 'Another 3?').locator('.sf-question')).not.toHaveAttribute('data-question-state', 'open');
  await expect(row(page, 'Too late?').locator('.sf-question')).toHaveAttribute('data-question-state', 'open');
});

for (const [size, count] of [['long', 9], ['short', 1]] as const) {
  test(`HoverOnDecisionCardButtonPausesAutoScroll (Decisions page, ${size} list)`, async ({ page }) => {
    const channel = await newChannel(`hover-dec-${size}`);
    const ids: (string | number)[] = [];
    for (let n = 1; n <= count; n++) ids.push((await ask(channel, `Card ${n}?`)).id);
    await open(page, channel);
    await page.locator('.sf-sidebar__decisions-item:visible').click();
    const target = `Card ${count}?`;
    const approve = decision(page, target).getByRole('button', { name: /Approve/ });
    await expect(approve).toBeVisible();
    await expect.poll(() => fromBottom(cards(page))).toBe(0);
    await page.waitForTimeout(300);

    const still = await aim(page, approve);
    for (let n = 1; n <= 4; n++) {
      await ask(channel, `Newer ${n}?`);
      await expect(decision(page, `Newer ${n}?`).getByRole('button', { name: /Approve/ })).toBeAttached();
      await still();
    }
    // One above goes.
    if (count > 1) {
      await resolve(ids[count - 2]!);
      await expect(decision(page, `Card ${count - 1}?`)).toHaveCount(0);
      await still();
    }

    // Off the card: back to the newest, and following it.
    await leave(page);
    await expect.poll(() => fromBottom(cards(page))).toBe(0);
    await expect(decision(page, 'Newer 4?')).toBeInViewport({ ratio: 1 });
    await ask(channel, 'After leaving?');
    await expect(decision(page, 'After leaving?')).toBeInViewport({ ratio: 1 });
    await expect.poll(() => fromBottom(cards(page))).toBe(0);
  });
}

for (const [size, count] of [['long', 9], ['short', 1]] as const) {
  test(`HoverOnDecisionCardButtonPausesAutoScroll (Decisions page, oldest first, ${size} list)`, async ({ page }) => {
    const channel = await newChannel(`hover-old-${size}`);
    for (let n = 1; n <= count; n++) await ask(channel, `Card ${n}?`);
    await saveNewestFirst(false, me());
    await open(page, channel);
    await page.locator('.sf-sidebar__decisions-item:visible').click();
    // The oldest is at the bottom, and new ones come in at the top.
    await expect(page.locator('.sf-decisions__item').last()).toContainText('Card 1?');
    const approve = decision(page, 'Card 1?').getByRole('button', { name: /Approve/ });
    await expect(approve).toBeVisible();
    await expect.poll(() => fromBottom(cards(page))).toBe(0);
    await page.waitForTimeout(300);

    const still = await aim(page, approve);
    for (let n = 1; n <= 4; n++) {
      await ask(channel, `Newer ${n}?`);
      await expect(page.locator('.sf-decisions__item').first()).toContainText(`Newer ${n}?`);
      await still();
    }
    await leave(page);
    await expect.poll(() => fromBottom(cards(page))).toBe(0);
    await expect(decision(page, 'Card 1?')).toBeInViewport({ ratio: 1 });
  });
}
