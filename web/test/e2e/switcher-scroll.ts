// Shared quick switcher scrolling check: the row selected with the arrow keys
// stays inside the list's visible area, and hovering never scrolls the list.
import { expect, type Page } from '@playwright/test';
import WebSocket from 'ws';

const LIST = '.sf-quick-switcher__list';
const CHANNEL_COUNT = 20;

/**
 * Adds more channels than the list can show. Returns the prefix that only their names have, and a
 * function that archives them again. The switcher matches anywhere in a name, so a bare `sw-` would
 * also find another test's channel whose base-36 timestamp ends in `sw`.
 */
export async function seedManyChannels(daemonAddr: string, adminToken: string) {
  const prefix = `sw-${Date.now().toString(36)}-`;
  const names = Array.from({ length: CHANNEL_COUNT }, (_, i) => `${prefix}${i + 10}`);
  const each = async (type: string, payload: (name: string) => object) => {
    const ws = new WebSocket(`ws://${daemonAddr}/ws`, { headers: { Authorization: `Bearer ${adminToken}` } });
    await new Promise<void>((resolve, reject) => {
      ws.once('open', () => resolve());
      ws.once('error', reject);
    });
    for (const name of names) {
      await new Promise<void>((resolve, reject) => {
        const onMessage = (raw: unknown) => {
          const msg = JSON.parse(String(raw));
          if (msg.ref !== name) return;
          ws.off('message', onMessage);
          if (msg.ok) resolve();
          else reject(new Error(`${type}: ${JSON.stringify(msg.d)}`));
        };
        ws.on('message', onMessage);
        ws.send(JSON.stringify({ type, d: payload(name), ref: name }));
      });
    }
    ws.close();
  };
  await each('channel_create', (name) => ({ name, public: true }));
  return { prefix, cleanup: () => each('channel_archive', (channel) => ({ channel })) };
}

/** Which row is selected, and whether it is fully inside the list and the viewport. */
function selection(page: Page) {
  return page.locator(LIST).evaluate((list) => {
    const rows = [...list.querySelectorAll('void-list-item')];
    const index = rows.findIndex((row) => row.hasAttribute('selected'));
    const row = rows[index].getBoundingClientRect();
    const box = list.getBoundingClientRect();
    const visible =
      row.top >= Math.max(0, box.top) - 1 && row.bottom <= Math.min(innerHeight, box.bottom) + 1;
    return { index, visible };
  });
}

const scrollTop = (page: Page) => page.locator(LIST).evaluate((list) => list.scrollTop);

/**
 * Opens the switcher on an already loaded page and walks the list both ways, wrapping at each end.
 * `prefix` is the one `seedManyChannels` returned.
 */
export async function checkSwitcherKeepsSelectionInView(page: Page, prefix: string) {
  await page.keyboard.press('Control+k');
  const rows = page.locator(`${LIST} void-list-item`);
  await expect(rows.first()).toBeVisible();
  await expect(page.locator('void-dialog[open] void-input input')).toBeFocused();
  const last = (await rows.count()) - 1;
  expect(last).toBeGreaterThanOrEqual(CHANNEL_COUNT);
  expect(await page.locator(LIST).evaluate((el) => el.scrollHeight - el.clientHeight)).toBeGreaterThan(0);

  const press = async (key: string, index: number) => {
    await page.keyboard.press(key);
    await expect.poll(() => selection(page), `${key} to row ${index}`).toEqual({ index, visible: true });
  };
  await expect.poll(() => selection(page)).toEqual({ index: 0, visible: true });
  for (let i = 1; i <= last; i++) await press('ArrowDown', i);
  await press('ArrowDown', 0);
  await press('ArrowUp', last);
  for (let i = last - 1; i >= 0; i--) await press('ArrowUp', i);

  // Hovering a partly clipped row must not pull it into view.
  await page.locator(LIST).evaluate((el) => { el.scrollTop = 20; });
  const box = (await page.locator(LIST).boundingBox())!;
  await page.mouse.move(box.x + box.width / 2, box.y + 3);
  await page.mouse.move(box.x + box.width / 2, box.y + box.height - 3);
  await page.evaluate(() => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r))));
  expect(await scrollTop(page)).toBe(20);

  // Typing and reopening both go back to the first row, which must be visible.
  await page.keyboard.press('ArrowUp');
  await page.keyboard.press('ArrowUp');
  expect(await scrollTop(page)).toBeGreaterThan(20);
  await page.keyboard.type(prefix);
  await expect(rows).toHaveCount(CHANNEL_COUNT);
  await expect.poll(() => selection(page)).toEqual({ index: 0, visible: true });
  await page.keyboard.press('ArrowUp');
  expect(await scrollTop(page)).toBeGreaterThan(20);
  await page.keyboard.press('Escape');
  await expect(page.locator(LIST)).toBeHidden();
  await page.keyboard.press('Control+k');
  await expect(page.locator(LIST)).toBeVisible();
  await expect.poll(() => selection(page)).toEqual({ index: 0, visible: true });
}
