// Scrolling down from an old message loads the newer ones, up to the live tail (#sharkfin#4274).
import { test, expect, type Page } from '@playwright/test';
import { getConfig } from './scope-host';
import { archiveChannel, channelWith, request } from './image-viewer';

const LAST = 260;
const token = () => getConfig().notifTokens[test.info().project.name]!;
const post = (body: string) => request(getConfig(), getConfig().adminToken, 'send_message', { channel, body });
const rows = (page: Page) => page.locator('.sf-messages .sf-msg');
const row = (page: Page, seq: number) => page.locator(`.sf-msg[data-message-seq="${seq}"]`);
const jump = (page: Page) => page.locator('.sf-jump-latest');

let channel: string;
let errors: string[];

test.beforeAll(async () => {
  channel = await channelWith(getConfig(), 'downward', [token()]);
  for (let i = 1; i <= LAST; i++) await post(`filler ${i}.`);
});
test.afterAll(() => archiveChannel(getConfig(), channel));

test.beforeEach(async ({ page }) => {
  errors = [];
  page.on('pageerror', (e) => errors.push(e.message));
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${token()}` });
});
test.afterEach(() => expect(errors).toEqual([]));

const open = (page: Page, seq?: number) =>
  page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}${seq ? `&seq=${seq}` : ''}`);

async function openAt(page: Page, seq: number) {
  await open(page, seq);
  await expect(row(page, seq)).toHaveClass(/sf-msg--highlighted/);
  await expect(row(page, seq)).toBeInViewport();
  await expect(row(page, LAST)).toHaveCount(0);
  await expect(jump(page)).toBeVisible();
  await page.locator('.sf-messages').hover();
}

/** Scrolls by wheel until the message shows; the messages passed must follow each other without a gap. */
async function wheelTo(page: Page, seq: number, step: number) {
  await expect(async () => {
    await page.mouse.wheel(0, step);
    const seqs = await rows(page).evaluateAll((els) => els.map((el) => Number((el as HTMLElement).dataset.messageSeq)));
    expect(seqs.length).toBeLessThanOrEqual(200);
    expect(seqs.every((s, i) => i === 0 || s === seqs[i - 1]! + 1)).toBe(true);
    await expect(row(page, seq)).toBeInViewport({ timeout: 100 });
  }).toPass({ intervals: [50], timeout: 25_000 });
}

/** At the end, and following it. */
async function expectLive(page: Page, body: string) {
  await expect(jump(page)).toHaveCount(0);
  await expect(page.locator('.sf-messages__bottom')).toHaveCount(0);
  await post(body);
  await expect(page.getByText(body)).toBeInViewport();
}

test('scrolls down from an old message to the live tail', async ({ page }) => {
  await openAt(page, 40);
  await wheelTo(page, LAST, 600);
  await expectLive(page, `live after scrolling down ${test.info().retry}`);
});

test('scrolls far up and back down to the live tail', async ({ page }) => {
  await open(page);
  await expect(row(page, LAST)).toBeInViewport();
  await page.locator('.sf-messages').hover();
  await wheelTo(page, 5, -900);
  await expect(row(page, LAST)).toHaveCount(0);
  await expect(jump(page)).toBeVisible();
  await wheelTo(page, LAST, 900);
  await expectLive(page, `live after going up and down ${test.info().retry}`);
});

test('keeps the message in view in place when a page loads and others go', async ({ page }) => {
  await openAt(page, 40);
  await wheelTo(page, 190, 600);
  await page.waitForTimeout(500);
  const moved = await page.locator('.sf-messages').evaluate(async (list) => {
    const seqs = () => [...list.querySelectorAll<HTMLElement>('.sf-msg')].map((el) => Number(el.dataset.messageSeq));
    const top = list.getBoundingClientRect().top;
    list.dispatchEvent(new WheelEvent('wheel'));
    list.scrollTop = list.scrollHeight - list.clientHeight - 100;
    const seen = [...list.querySelectorAll<HTMLElement>('.sf-msg')].find((el) => el.getBoundingClientRect().bottom > top + 1)!;
    const before = seen.getBoundingClientRect().top;
    const last = seqs().at(-1)!;
    const until = performance.now() + 3000;
    let most = 0;
    while (performance.now() < until && (seqs().at(-1) === last || performance.now() < until - 2500)) {
      await new Promise(requestAnimationFrame);
      most = Math.max(most, Math.abs(seen.getBoundingClientRect().top - before));
    }
    return { most, loaded: seqs().at(-1)! > last };
  });
  expect(moved.loaded).toBe(true);
  expect(moved.most).toBeLessThanOrEqual(2);
});

test('"Jump to latest" goes from an old message to the live tail', async ({ page }) => {
  await openAt(page, 40);
  await jump(page).locator('void-button').click();
  await expect(row(page, LAST)).toBeAttached();
  await expectLive(page, `live after the jump ${test.info().retry}`);
  await expect(page.locator('.sf-msg--highlighted')).toHaveCount(0);
  await page.waitForTimeout(500);
  // Neither the old list nor another page came along.
  await expect(row(page, 40)).toHaveCount(0);
  expect(await rows(page).count()).toBeLessThan(100);
});
