// Coming back to the app goes straight to the newest message instead of streaming what was missed (#scope#3147).
import { test, expect, type Page } from '@playwright/test';
import { getConfig } from './scope-host';
import { archiveChannel, channelWith, request } from './image-viewer';

const token = () => getConfig().notifTokens[test.info().project.name]!;
const post = (body: string): Promise<{ seq: number }> =>
  request(getConfig(), getConfig().adminToken, 'send_message', { channel, body });
async function fill(from: number, to: number) {
  for (let i = from; i <= to; i++) {
    await post(i === 20 ? `filler 20, see #${channel}#30 and #${channel}#95` : `filler ${i}.`);
  }
}

let channel: string;

interface Probe {
  __away: (away: boolean) => void;
  __watch: () => void;
  /** How often rows were added, and where the list was in each frame after its rows changed. */
  __seen: { batches: number; fromBottom: number[] };
}

test.beforeEach(async ({ page }) => {
  channel = await channelWith(getConfig(), 'resume', [token()]);
  await fill(1, 80);
  await page.addInitScript(() => {
    const w = window as unknown as Probe;
    let away = false;
    Object.defineProperty(document, 'hidden', { configurable: true, get: () => away });
    w.__away = (value) => {
      away = value;
      document.dispatchEvent(new Event('visibilitychange'));
      if (!value) window.dispatchEvent(new Event('focus'));
    };
    w.__watch = () => {
      const list = document.querySelector('.sf-messages')!;
      const seen = (w.__seen = { batches: 0, fromBottom: [] as number[] });
      new MutationObserver((records) => {
        const rows = records.flatMap((r) => [...r.addedNodes]).filter((n) => n instanceof Element && n.matches('.sf-msg'));
        if (rows.length > 0) seen.batches++;
      }).observe(list, { childList: true, subtree: true });
      const sample = () => {
        if (seen.batches > 0) seen.fromBottom.push(Math.round(list.scrollHeight - list.scrollTop - list.clientHeight));
        requestAnimationFrame(sample);
      };
      requestAnimationFrame(sample);
    };
  });
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${token()}` });
});
test.afterEach(() => archiveChannel(getConfig(), channel));

const rows = (page: Page) => page.locator('.sf-messages .sf-msg');
const row = (page: Page, seq: number) => page.locator(`.sf-msg[data-message-seq="${seq}"]`);
const setAway = (page: Page, away: boolean) => page.evaluate((v) => (window as unknown as Probe).__away(v), away);

/** Opens the channel, loads the older page and stops in the middle of it. */
async function openScrolledUp(page: Page) {
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  await expect(row(page, 80)).toBeInViewport();
  await page.locator('.sf-messages').hover();
  await expect(async () => {
    await page.mouse.wheel(0, -3000);
    await expect(rows(page)).toHaveCount(80, { timeout: 500 });
  }).toPass();
  await row(page, 20).evaluate((el) => el.scrollIntoView({ block: 'center' }));
  await page.mouse.wheel(0, -1);
  await expect(row(page, 80)).not.toBeInViewport();
  await page.waitForTimeout(300);
}

/** The newest page is there after one change of the list, and it was at the end in every frame since. */
async function expectOneJump(page: Page, newest: number) {
  await expect(row(page, newest)).toBeInViewport();
  await page.waitForTimeout(700);
  await expect(rows(page)).toHaveCount(50);
  await expect(row(page, newest)).toBeInViewport();
  await expect(page.locator('.sf-jump-latest')).toHaveCount(0);
  const seen = await page.evaluate(() => (window as unknown as Probe).__seen);
  expect(seen.batches).toBe(1);
  expect(Math.max(...seen.fromBottom)).toBeLessThanOrEqual(2);
}

test('returning to the tab replaces the backlog with the latest page in one jump', async ({ page }) => {
  await openScrolledUp(page);
  await setAway(page, true);
  await page.evaluate(() => (window as unknown as Probe).__watch());
  await fill(81, 150);
  await page.waitForTimeout(300);
  await expect(row(page, 81)).toHaveCount(0);
  await setAway(page, false);
  await expectOneJump(page, 150);

  // Live again.
  await post('after coming back');
  await expect(page.getByText('after coming back')).toBeInViewport();
});

test('a reconnect replaces the backlog with the latest page in one jump', async ({ page }) => {
  let up = true;
  const open = new Set<() => Promise<void>>();
  await page.routeWebSocket(/\/ws(\?|$)/, (ws) => {
    if (!up) return void ws.close();
    const server = ws.connectToServer();
    open.add(async () => {
      await ws.close();
      await server.close();
    });
  });
  await openScrolledUp(page);
  await page.evaluate(() => (window as unknown as Probe).__watch());
  up = false;
  await Promise.all([...open].map((close) => close()));
  await fill(81, 150);
  up = true;
  await expect(row(page, 150)).toBeAttached({ timeout: 30_000 });
  await expectOneJump(page, 150);
});

test('window focus alone keeps the place of a reader who scrolled up', async ({ page }) => {
  await openScrolledUp(page);
  await page.waitForTimeout(500); // Past the time in which a second refresh is skipped.
  const top = () => page.locator('.sf-messages').evaluate((el) => el.scrollTop);
  const before = await top();
  await page.evaluate(() => window.dispatchEvent(new Event('focus')));
  await page.waitForTimeout(700);
  await expect(rows(page)).toHaveCount(80);
  expect(Math.abs((await top()) - before)).toBeLessThanOrEqual(2);
});

for (const loaded of [true, false]) {
  test(`a message link followed on return still lands on its ${loaded ? 'loaded' : 'missed'} message`, async ({ page }) => {
    await openScrolledUp(page);
    await setAway(page, true);
    await fill(81, 150);
    const seq = loaded ? 30 : 95;
    // Followed at once, while the latest page is still loading.
    await row(page, 20)
      .getByText(`#${channel}#${seq}`)
      .evaluate((el) => {
        (window as unknown as Probe).__away(false);
        (el as HTMLElement).click();
      });
    await expect(row(page, seq)).toHaveClass(/sf-msg--highlighted/);
    await page.waitForTimeout(1000);
    await expect(row(page, seq)).toBeInViewport();
    await expect(row(page, 150)).not.toBeInViewport();
  });
}
